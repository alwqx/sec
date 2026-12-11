package quality

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alwqx/sec/classify"
	"github.com/alwqx/sec/financials"
	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/edgar"
	"github.com/alwqx/sec/utils"
	"github.com/alwqx/sec/valuation"
)

const (
	// minQualityPeerSamples 是计算行业中位数、排名和分位最少需要的有效公司数（含本公司）。
	minQualityPeerSamples = 5
	// peerCacheTTL 是同行年报质量指标的本地缓存有效期。
	peerCacheTTL = 24 * time.Hour
	// cnPeerConcurrency 限制同时向东方财富请求同行主要财务指标的并发数，避免触发上游限流或断连。
	cnPeerConcurrency = 4
	// usPeerConcurrency 限制同时下载 SEC XBRL 数据的并发数；实际请求间隔仍受 edgar.Client 全局 10 次/秒限流器约束。
	usPeerConcurrency = 3
	// usTargetSectorPeers 是本地美股 SIC 缓存中同 GICS 板块最少期望凑够的候选公司数，不足时按 SEC 代码表顺序增量补查。
	usTargetSectorPeers = 18
	// maxUSPeers 是单次美股同行质量比较最多取的本土公司数（按 SEC 代码表顺序，包含本公司）。
	maxUSPeers = 25
	// maxUSSICLookups 是单次命令为补齐美股 GICS 板块最多新查的 SIC 个数，查到的结果写入 ~/.sec/classify/us_sic.json。
	maxUSSICLookups = 100
	// usSICLookupBudget 是单次命令补查美股 SIC 的最长时间。
	usSICLookupBudget = 12 * time.Second
	// cnClassifyFetchTimeout 是加载申万/中证行业分类时的上游超时时间，超时退回本地旧数据。
	cnClassifyFetchTimeout = 10 * time.Second
)

// 同行比较的上游依赖，测试时替换。
var (
	newClassifyStore = classify.NewStore
	getMainFinance   = eastmoney.GetMainFinance
	qualityCacheDir  = func() (string, error) { return utils.SecDir("cache", "quality") }
	loadUSCompanies  = func(ctx context.Context, client *edgar.Client) ([]edgar.Company, error) {
		return client.Companies(ctx)
	}
	peerToday = func() string { return utils.ShanghaiToday().Format(time.DateOnly) }
)

// PeerMetric 是一项质量指标在同行业（同一财年年报）中的位置。
// 无法计算或不适用（如金融企业的毛利率与现金含量、净利润不为正时的现金含量、净资产不为正时的 ROE）的公司不参与比较（计入 Excluded），不用 0 代替。
type PeerMetric struct {
	Key        string   `json:"key"`        // roe、gross_margin、net_margin、cash_to_profit
	Name       string   `json:"name"`       // ROE、毛利率、净利率、经营现金流 ÷ 净利润
	Unit       string   `json:"unit"`       // %、倍
	Value      *float64 `json:"value"`      // 本公司该财年的数值
	Samples    int      `json:"samples"`    // 有效样本数
	Excluded   int      `json:"excluded"`   // 缺数据或不适用的同行数
	Short      bool     `json:"short"`      // 有效样本少于 minQualityPeerSamples，样本不足
	Median     *float64 `json:"median"`     // 行业中位数
	Rank       *int     `json:"rank"`       // 从高到低排名，1 为最高（并列取最高名次）
	Percentile *float64 `json:"percentile"` // 中位秩分位 =（低于本公司的公司数 + 并列公司数 ÷ 2）÷ 有效样本数 × 100，单位 %
	Rule       string   `json:"rule"`
	Note       string   `json:"note,omitempty"`
}

// PeerItem 是一家同行业公司在比较财年的质量指标。缺失或不适用时为 nil。
type PeerItem struct {
	Code         string   `json:"code"`
	Name         string   `json:"name"`
	Self         bool     `json:"self"`
	Year         string   `json:"year,omitempty"`
	Financial    bool     `json:"financial,omitempty"`
	ROE          *float64 `json:"roe"`
	GrossMargin  *float64 `json:"gross_margin"`
	NetMargin    *float64 `json:"net_margin"`
	CashToProfit *float64 `json:"cash_to_profit"`
	Note         string   `json:"note,omitempty"`
}

// Peers 是同行业质量分位比较：A 股按查询日期的申万 2021 二级行业，美股按 SEC SIC 映射的 GICS 一级板块。
type Peers struct {
	Scheme       string       `json:"scheme"`              // sw2021 或 gics
	SchemeLabel  string       `json:"scheme_label"`        // 申万2021二级 或 GICS一级
	IndustryCode string       `json:"industry_code"`       // 如 340500 或 45
	Industry     string       `json:"industry"`            // 如 食品饮料 > 白酒Ⅱ 或 信息技术（Information Technology）
	Date         string       `json:"date"`                // 行业归属查询日期 YYYY-MM-DD
	DataDate     string       `json:"data_date,omitempty"` // 行业分类数据更新日期
	Year         string       `json:"year"`                // 比较所用的年报财年，如 2025
	Total        int          `json:"total"`               // 纳入比较范围的同行业公司总数（含本公司）
	Available    int          `json:"available"`           // 有该财年年报数据的公司数
	MissingData  int          `json:"missing_data"`        // 缺少该财年年报或获取失败的公司数
	Metrics      []PeerMetric `json:"metrics"`
	Items        []PeerItem   `json:"items"`
	Notes        []string     `json:"notes"`
}

// PeerYear 是一家同行公司某一财年的质量指标输入。
type PeerYear struct {
	Year         string   `json:"year"`
	End          string   `json:"end"`
	Disclosed    string   `json:"disclosed,omitempty"` // 首次披露日 YYYY-MM-DD，用于按查询日期过滤未披露年报
	Financial    bool     `json:"financial,omitempty"`
	ROE          *float64 `json:"roe"`
	GrossMargin  *float64 `json:"gross_margin"`
	NetMargin    *float64 `json:"net_margin"`
	CashToProfit *float64 `json:"cash_to_profit"`
}

// PeerCompany 是一家参与同行业比较的候选公司及其历年年报指标。
type PeerCompany struct {
	Code      string
	Name      string
	Self      bool
	Financial bool
	Years     []PeerYear
	Err       string
}

// PeerInput 是 ComputePeers 的纯计算输入，不依赖网络或本地文件。
type PeerInput struct {
	Scheme       string
	SchemeLabel  string
	IndustryCode string
	Industry     string
	Date         string
	DataDate     string
	Year         string // 为空时按 Date 自动选择最近一个可比财年
	Companies    []PeerCompany
	Notes        []string
}

// PeerOptions 配置同行业质量比较的加载参数。
type PeerOptions struct {
	// Date 是查询行业归属和可用年报的日期（YYYY-MM-DD），为空时取北京时间今天。
	Date string
	// US 在查询美股时提供 EDGAR 客户端和 XBRL 读取函数。
	US USClient
}

// yearEligibleOn 判断一期年报在查询日 date 是否已经截止并披露，避免历史日期查询混入未来年报。
func yearEligibleOn(py PeerYear, date string) bool {
	if date == "" {
		return true
	}
	if py.End != "" {
		// 财年截止日当天年报尚未披露（如 2022-12-31 查询时只能用 2021 年及更早年报）。
		if py.End >= date {
			return false
		}
	} else if py.Year != "" && len(date) >= 4 && py.Year >= date[:4] {
		return false
	}
	// 首次披露日在截止日后约半年内；超过 200 天的多为后续年份重述更新日期，不能用来倒推当年未披露。
	if py.Disclosed != "" && (py.End == "" || (py.Disclosed > py.End && daysBetween(py.End, py.Disclosed) <= 200)) {
		return py.Disclosed <= date
	}
	return true
}

// choosePeerYear 选择比较所用的财年：优先取本公司在 date 已披露的最新财年；
// 若最新财年处于年报披露季（或美股不同财年截止月），已披露同行不足 minQualityPeerSamples 或不足上一财年的一半，
// 且上一财年覆盖更多同行，则回退到上一财年并写入说明。
func choosePeerYear(companies []PeerCompany, date string) (string, string) {
	countYear := func(year string) int {
		n := 0
		for _, c := range companies {
			for _, y := range c.Years {
				if y.Year == year && yearEligibleOn(y, date) {
					n++
					break
				}
			}
		}
		return n
	}

	var selfYears []string
	for _, c := range companies {
		if !c.Self {
			continue
		}
		for _, y := range c.Years {
			if y.Year != "" && yearEligibleOn(y, date) {
				selfYears = append(selfYears, y.Year)
			}
		}
		break
	}
	sort.Slice(selfYears, func(i, j int) bool { return selfYears[i] > selfYears[j] })
	// 去重
	candidates := make([]string, 0, len(selfYears))
	for _, y := range selfYears {
		if len(candidates) == 0 || candidates[len(candidates)-1] != y {
			candidates = append(candidates, y)
		}
	}

	if len(candidates) == 0 {
		// 本公司没有在 date 之前披露的年报时，选同行中覆盖最多的最新财年。
		counts := map[string]int{}
		for _, c := range companies {
			seen := map[string]bool{}
			for _, y := range c.Years {
				if y.Year != "" && !seen[y.Year] && yearEligibleOn(y, date) {
					seen[y.Year] = true
					counts[y.Year]++
				}
			}
		}
		best, bestCount := "", 0
		for y, cnt := range counts {
			if cnt > bestCount || (cnt == bestCount && y > best) {
				best, bestCount = y, cnt
			}
		}
		return best, ""
	}

	latest := candidates[0]
	latestCount := countYear(latest)
	if len(candidates) >= 2 {
		prev := candidates[1]
		prevCount := countYear(prev)
		if prevCount > latestCount && (latestCount < minQualityPeerSamples || latestCount*2 < prevCount) {
			note := fmt.Sprintf("%s 财年年报仅 %d / %d 家同行业公司已披露，改用披露更完整的 %s 财年年报比较",
				latest, latestCount, len(companies), prev)
			return prev, note
		}
	}
	return latest, ""
}

func medianFloat64(sorted []float64) float64 {
	n := len(sorted)
	if n%2 == 1 {
		return sorted[n/2]
	}
	return (sorted[n/2-1] + sorted[n/2]) / 2
}

type peerMetricSpec struct {
	key             string
	name            string
	unit            string
	financialExempt bool
	get             func(PeerItem) *float64
	excludeHint     string
}

var peerMetricSpecs = []peerMetricSpec{
	{
		key:         "roe",
		name:        "ROE",
		unit:        "%",
		get:         func(p PeerItem) *float64 { return p.ROE },
		excludeHint: "缺少该年年报或期末净资产不为正的公司不计入",
	},
	{
		key:             "gross_margin",
		name:            "毛利率",
		unit:            "%",
		financialExempt: true,
		get:             func(p PeerItem) *float64 { return p.GrossMargin },
		excludeHint:     "缺少营业成本、营业收入不为正或金融企业不计入",
	},
	{
		key:         "net_margin",
		name:        "净利率",
		unit:        "%",
		get:         func(p PeerItem) *float64 { return p.NetMargin },
		excludeHint: "缺少该年年报或营业收入不为正的公司不计入",
	},
	{
		key:             "cash_to_profit",
		name:            "经营现金流 ÷ 净利润",
		unit:            "倍",
		financialExempt: true,
		get:             func(p PeerItem) *float64 { return p.CashToProfit },
		excludeHint:     "净利润不为正、缺数据或金融企业不计入",
	},
}

func formatPeerVal(v float64, unit string) string {
	if unit == "%" {
		return fmt.Sprintf("%.1f%%", v)
	}
	return fmt.Sprintf("%.2f", v)
}

func buildQualityPeerMetric(items []PeerItem, self *PeerItem, year string, spec peerMetricSpec) PeerMetric {
	m := PeerMetric{Key: spec.key, Name: spec.name, Unit: spec.unit}
	if self != nil {
		m.Value = spec.get(*self)
	}
	valid := make([]float64, 0, len(items))
	for _, item := range items {
		if v := spec.get(item); v != nil {
			valid = append(valid, *v)
		}
	}
	m.Samples = len(valid)
	m.Excluded = len(items) - len(valid)

	selfMissingNote := func() string {
		if self == nil {
			return "本公司不在同行业样本列表内，不计算排名和分位"
		}
		if spec.financialExempt && self.Financial {
			if spec.key == "gross_margin" {
				return "本公司为金融企业，没有营业成本，不计毛利率"
			}
			return "本公司为金融企业，经营现金流含存贷款及客户资金变动，不计这一指标"
		}
		if self.Year == "" {
			if year != "" {
				return fmt.Sprintf("本公司缺少 %s 财年年报数据", year)
			}
			return "本公司缺少可比年报数据"
		}
		if spec.key == "cash_to_profit" {
			return fmt.Sprintf("本公司 %s 财年净利润不为正或缺少经营现金流，不计现金含量", year)
		}
		return fmt.Sprintf("本公司 %s 财年该指标缺失或分母不为正，无法计算", year)
	}

	if len(valid) < minQualityPeerSamples {
		m.Short = true
		notes := []string{}
		if m.Samples == 0 && self != nil && self.Financial && spec.financialExempt {
			notes = append(notes, "金融行业不计"+spec.name)
		} else {
			notes = append(notes, fmt.Sprintf("有效样本仅 %d 家（少于 %d 家），样本不足，不计算行业中位数和分位", m.Samples, minQualityPeerSamples))
		}
		if m.Value == nil && !(m.Samples == 0 && self != nil && self.Financial && spec.financialExempt) {
			notes = append(notes, selfMissingNote())
		}
		m.Note = strings.Join(notes, "；")
		return m
	}

	sort.Float64s(valid)
	n := len(valid)
	med := medianFloat64(valid)
	m.Median = ptr(med)

	yearLabel := "同行业"
	if year != "" {
		yearLabel = year + " 年报同行业"
	}
	if m.Value == nil {
		m.Rule = fmt.Sprintf("%s %d 家有效样本（排除 %d 家），中位数 %s", yearLabel, m.Samples, m.Excluded, formatPeerVal(med, spec.unit))
		m.Note = selfMissingNote()
		return m
	}

	below := sort.SearchFloat64s(valid, *m.Value)
	notAbove := sort.Search(n, func(i int) bool { return valid[i] > *m.Value })
	above := n - notAbove
	rank := above + 1
	pct := (float64(below) + float64(notAbove-below)/2) / float64(n) * 100
	m.Rank = &rank
	m.Percentile = ptr(pct)
	m.Rule = fmt.Sprintf("%s %d 家有效样本（排除 %d 家），中位数 %s；本公司 %s，从高到低第 %d / %d（%.0f%% 分位）",
		yearLabel, m.Samples, m.Excluded, formatPeerVal(med, spec.unit), formatPeerVal(*m.Value, spec.unit), rank, m.Samples, pct)
	if m.Excluded > 0 {
		m.Note = spec.excludeHint
	}
	return m
}

// ComputePeers 计算同行业质量分位、中位数和样本数。计算完全确定性，不依赖外部状态。
func ComputePeers(in PeerInput) *Peers {
	notes := append([]string{}, in.Notes...)
	year := in.Year
	if year == "" {
		var yearNote string
		year, yearNote = choosePeerYear(in.Companies, in.Date)
		if yearNote != "" {
			notes = append(notes, yearNote)
		}
	}

	items := make([]PeerItem, 0, len(in.Companies))
	available, missing := 0, 0
	var selfItem *PeerItem
	for _, c := range in.Companies {
		item := PeerItem{Code: c.Code, Name: c.Name, Self: c.Self, Financial: c.Financial}
		var matched *PeerYear
		if year != "" {
			for i := range c.Years {
				if c.Years[i].Year == year && yearEligibleOn(c.Years[i], in.Date) {
					matched = &c.Years[i]
					break
				}
			}
		}
		switch {
		case matched != nil:
			available++
			item.Year = matched.Year
			item.Financial = item.Financial || matched.Financial
			item.ROE = matched.ROE
			item.GrossMargin = matched.GrossMargin
			item.NetMargin = matched.NetMargin
			item.CashToProfit = matched.CashToProfit
			if item.Financial {
				item.GrossMargin = nil
				item.CashToProfit = nil
			}
		default:
			missing++
			switch {
			case c.Err != "":
				item.Note = c.Err
			case year != "":
				item.Note = fmt.Sprintf("缺少 %s 财年年报数据", year)
			default:
				item.Note = "缺少可比年报数据"
			}
		}
		items = append(items, item)
	}

	// 按 ROE 从高到低确定性排序，缺少 ROE 的排在后面，相同 ROE 按代码升序。
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if (a.ROE != nil) != (b.ROE != nil) {
			return a.ROE != nil
		}
		if a.ROE != nil && b.ROE != nil && *a.ROE != *b.ROE {
			return *a.ROE > *b.ROE
		}
		return a.Code < b.Code
	})
	for i := range items {
		if items[i].Self {
			selfItem = &items[i]
			break
		}
	}

	if year == "" {
		notes = append(notes, "同行业公司均没有可用的年报数据")
	} else if missing > 0 {
		notes = append(notes, fmt.Sprintf("共 %d 家同行业公司中 %d 家有 %s 财年年报，%d 家缺少该年年报或读取失败", len(items), available, year, missing))
	}
	notes = append(notes, fmt.Sprintf("行业分位采用中位秩 =（低于本公司的有效同行数 + 并列公司数 ÷ 2）÷ 有效样本数 × 100%%；有效样本少于 %d 家时标为样本不足，不计算中位数、排名和分位", minQualityPeerSamples))

	metrics := make([]PeerMetric, 0, len(peerMetricSpecs))
	for _, spec := range peerMetricSpecs {
		metrics = append(metrics, buildQualityPeerMetric(items, selfItem, year, spec))
	}

	return &Peers{
		Scheme:       in.Scheme,
		SchemeLabel:  in.SchemeLabel,
		IndustryCode: in.IndustryCode,
		Industry:     in.Industry,
		Date:         in.Date,
		DataDate:     in.DataDate,
		Year:         year,
		Total:        len(items),
		Available:    available,
		MissingData:  missing,
		Metrics:      metrics,
		Items:        items,
		Notes:        notes,
	}
}

// selfPeerYears 把本公司的 Result.Years 转成同行比较输入，保证本公司数值与面板逐年表完全一致。
func selfPeerYears(r *Result, noticeDates map[string]string) []PeerYear {
	out := make([]PeerYear, 0, len(r.Years))
	for _, y := range r.Years {
		py := PeerYear{
			Year:         y.Year,
			End:          y.End,
			Disclosed:    noticeDates[y.Year],
			Financial:    r.Financial,
			ROE:          y.ROE,
			GrossMargin:  y.GrossMargin,
			NetMargin:    y.NetMargin,
			CashToProfit: y.CashToProfit,
		}
		out = append(out, py)
	}
	return out
}

/* ------------------------------ 本地磁盘缓存 ------------------------------ */

type cachedPeerData struct {
	FetchedAt string     `json:"fetched_at"`
	Name      string     `json:"name,omitempty"`
	Financial bool       `json:"financial,omitempty"`
	Foreign   bool       `json:"foreign,omitempty"`
	Years     []PeerYear `json:"years"`
}

// peerCacheKeyPattern 是缓存文件名允许的字符：A 股代码（SH600519）或美股 CIK（320193）。
var peerCacheKeyPattern = regexp.MustCompile(`^[A-Z0-9]{1,16}$`)

// peerCachePaths 校验 market 和 key 后返回缓存目录和文件路径，不合法时返回 false，防止写出缓存目录。
// key 来自 HTTP 参数等外部输入；保留 filepath.Base 和子串检查是为了让 CodeQL 识别这里的路径清洗（go/path-injection）。
func peerCachePaths(market, key string) (string, string, bool) {
	if market != "cn" && market != "us" {
		return "", "", false
	}
	if !peerCacheKeyPattern.MatchString(key) || key != filepath.Base(key) || strings.ContainsAny(key, `/\`) || strings.Contains(key, "..") {
		return "", "", false
	}
	root, err := qualityCacheDir()
	if err != nil || root == "" {
		return "", "", false
	}
	dir := filepath.Join(root, market)
	return dir, filepath.Join(dir, key+".json"), true
}

func readPeerCache(market, key string, nowFn func() time.Time) (*cachedPeerData, bool) {
	_, path, ok := peerCachePaths(market, key)
	if !ok {
		return nil, false
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) || err != nil {
		return nil, false
	}
	var cached cachedPeerData
	if err := json.Unmarshal(data, &cached); err != nil {
		return nil, false
	}
	at, err := time.Parse(time.RFC3339, cached.FetchedAt)
	if err != nil {
		return nil, false
	}
	cur := nowFn()
	if cur.Sub(at) >= peerCacheTTL || at.After(cur.Add(time.Hour)) {
		return nil, false
	}
	return &cached, true
}

func writePeerCache(market, key string, entry cachedPeerData) {
	dir, path, ok := peerCachePaths(market, key)
	if !ok {
		return
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return
	}
	f, err := os.CreateTemp(dir, ".peer-*")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		f.Close()
		return
	}
	if err := f.Close(); err != nil {
		return
	}
	_ = os.Rename(f.Name(), path)
}

/* ------------------------------ LoadPeers ------------------------------ */

// LoadPeers 加载同行业公司的质量指标并写入 r.Peers（无法确定行业时写入 r.PeersNote）。
// A 股按查询日期（opts.Date，默认今天）查申万 2021 二级行业成分股；美股按 SEC SIC 映射的 GICS 一级板块取同行。
func LoadPeers(ctx context.Context, r *Result, opts PeerOptions) {
	if r == nil || len(r.Years) == 0 {
		return
	}
	date := strings.TrimSpace(opts.Date)
	if date == "" {
		date = peerToday()
	}
	switch r.Market {
	case "cn":
		loadCNPeers(ctx, r, date)
	case "us":
		loadUSPeers(ctx, r, date, opts.US)
	default:
		r.PeersNote = "该市场暂不支持同行业质量比较"
	}
}

/* ------------------------------ A 股：申万二级 ------------------------------ */

func loadCNPeers(ctx context.Context, r *Result, date string) {
	store, err := newClassifyStore(false)
	if err != nil {
		r.PeersNote = "初始化行业分类存储失败：" + err.Error()
		return
	}
	store.FetchTimeout = cnClassifyFetchTimeout
	sw, err := store.Load(ctx, classify.SW2021)
	if err != nil {
		r.PeersNote = "获取申万行业分类数据失败：" + err.Error()
		return
	}
	assignment, err := sw.Lookup(r.Code, date)
	if err != nil {
		r.PeersNote = fmt.Sprintf("查询 %s 在 %s 的申万行业归属失败：%v", r.Code, date, err)
		return
	}
	if assignment.Legacy {
		r.PeersNote = fmt.Sprintf("%s 早于申万 2021 版实施日（%s），只有旧版代码，无法按申万二级取同行", date, classify.SW2021Since)
		return
	}
	if assignment.UnknownCode {
		r.PeersNote = fmt.Sprintf("%s 的申万行业代码 %s 不在 2021 版代码表里（代码表与归属文件可能不同步），无法按申万二级取同行", r.Code, assignment.Code)
		return
	}
	var sw2 *classify.Industry
	for i := range assignment.Levels {
		if assignment.Levels[i].Level == 2 {
			sw2 = &assignment.Levels[i]
			break
		}
	}
	if sw2 == nil {
		r.PeersNote = fmt.Sprintf("%s 在 %s 的申万归属（%s）没有二级行业", r.Code, date, assignment.Code)
		return
	}
	path := sw.Path(sw2.Code)
	pathNames := make([]string, 0, len(path))
	for _, item := range path {
		pathNames = append(pathNames, item.Name)
	}
	industryLabel := strings.Join(pathNames, " > ")

	members, err := sw.Members(sw2.Code, date)
	if err != nil {
		r.PeersNote = fmt.Sprintf("获取申万二级行业 %s（%s）在 %s 的成分股失败：%v", industryLabel, sw2.Code, date, err)
		return
	}

	notes := []string{}
	names := sw.Names
	var listed map[string]bool
	var csiDate string
	today := peerToday()
	if csi, err := store.Load(ctx, classify.CSI); err == nil && csi != nil {
		names = csi.Names
		csiDate = csi.DataDate
		if date == today {
			listed = map[string]bool{}
			for _, m := range csi.Memberships {
				if m.EndDate == "" {
					listed[m.Security] = true
				}
			}
		}
	}

	selfSec, _ := classify.NormalizeSecurity(r.Code)
	retained := make([]classify.Member, 0, len(members))
	excludedDelisted := 0
	for _, m := range members {
		if m.Security != selfSec && listed != nil && sw.FirstSeen(m.Security) < csiDate && !listed[m.Security] {
			excludedDelisted++
			continue
		}
		retained = append(retained, m)
	}
	if date == today && listed != nil {
		if excludedDelisted > 0 {
			notes = append(notes, fmt.Sprintf("按 %s 的中证在市证券列表排除 %d 只已不在市的股票（之后上市的新股保留）", csiDate, excludedDelisted))
		} else {
			notes = append(notes, fmt.Sprintf("已按 %s 的中证在市证券列表核对在市状态", csiDate))
		}
	} else if date == today {
		notes = append(notes, fmt.Sprintf("中证在市证券列表暂不可用（本机没有缓存时首次下载约需 1 分钟，这里最多等待 %s），未排除已退市的股票；可先运行 sec industry list -s csi 下载后重试", cnClassifyFetchTimeout))
	} else {
		notes = append(notes, "按查询日期当时的申万归属取成分股；申万归属记录不含退市日期，历史成分可能包含当时已退市的股票")
	}

	// 历史日期落在年报披露窗口（1–5 月）时，顺便取本公司的年报首次披露日，避免本公司用到尚未披露的当年年报。
	var selfNotices map[string]string
	if date < today {
		if list, err := loadCNPeerYears(ctx, r.Code); err != nil {
			notes = append(notes, "未能读取本公司的年报首次披露日，本公司按报告期末早于查询日期选取年报，年报季的历史查询可能用到当时尚未披露的年报")
		} else {
			selfNotices = map[string]string{}
			for _, py := range list.Years {
				if py.Disclosed != "" {
					selfNotices[py.Year] = py.Disclosed
				}
			}
		}
	}

	companies := make([]PeerCompany, len(retained))
	sem := make(chan struct{}, cnPeerConcurrency)
	var wg sync.WaitGroup
	for i, m := range retained {
		exCode := m.ExCode
		name := names[m.Security]
		if m.Security == selfSec || strings.EqualFold(exCode, r.Code) {
			if r.Name != "" {
				name = r.Name
			}
			companies[i] = PeerCompany{
				Code:      r.Code,
				Name:      name,
				Self:      true,
				Financial: r.Financial,
				Years:     selfPeerYears(r, selfNotices),
			}
			continue
		}
		wg.Add(1)
		go func(idx int, code, fallbackName string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				companies[idx] = PeerCompany{Code: code, Name: fallbackName, Err: "请求取消或超时"}
				return
			}
			defer func() { <-sem }()

			var (
				data *cachedPeerData
				err  error
			)
			panicked := utils.Recover(ctx, "quality.loadCNPeerYears", func() error {
				data, err = loadCNPeerYears(ctx, code)
				return nil
			})
			if panicked != nil {
				err = panicked
			}
			if err != nil || data == nil {
				msg := "获取财务指标失败"
				if err != nil {
					msg += "：" + err.Error()
				}
				companies[idx] = PeerCompany{Code: code, Name: fallbackName, Err: msg}
				return
			}
			peerName := data.Name
			if peerName == "" {
				peerName = fallbackName
			}
			companies[idx] = PeerCompany{
				Code:      code,
				Name:      peerName,
				Financial: data.Financial,
				Years:     data.Years,
			}
		}(i, exCode, name)
	}
	wg.Wait()
	if peersInterrupted(ctx, r) {
		return
	}

	notes = append(notes, "A 股同行按查询日期的申万 2021 二级行业（含下属三级行业）归属，财务指标来自东方财富 F10 年报主要财务指标，与面板逐年数据同口径")
	r.Peers = ComputePeers(PeerInput{
		Scheme:       string(classify.SW2021),
		SchemeLabel:  "申万2021二级",
		IndustryCode: sw2.Code,
		Industry:     industryLabel,
		Date:         date,
		DataDate:     sw.DataDate,
		Companies:    companies,
		Notes:        notes,
	})
}

func loadCNPeerYears(ctx context.Context, exCode string) (*cachedPeerData, error) {
	code := strings.ToUpper(strings.TrimSpace(exCode))
	if cached, ok := readPeerCache("cn", code, now); ok {
		return cached, nil
	}
	rows, err := getMainFinance(ctx, code, panelYears+2)
	if err != nil {
		return nil, err
	}
	entry := peerYearsFromMainFinance(rows)
	entry.FetchedAt = now().Format(time.RFC3339)
	writePeerCache("cn", code, entry)
	return &entry, nil
}

// peerYearsFromMainFinance 把东方财富 F10 主要指标表整理成与 AnalyzeA 同一口径的逐年质量指标。
func peerYearsFromMainFinance(rows []*eastmoney.MainFinance) cachedPeerData {
	var out cachedPeerData
	if len(rows) == 0 {
		return out
	}
	type tmpYear struct {
		Year         Year
		Disclosed    string
		ParentEquity *float64
	}
	tmp := make([]tmpYear, 0, len(rows))
	financial := false
	for _, row := range rows {
		if row == nil || len(row.ReportDate) < 4 {
			continue
		}
		if out.Name == "" && row.Name != "" {
			out.Name = row.Name
		}
		if row.OrgType != "" && row.OrgType != "通用" {
			financial = true
		}
	}
	out.Financial = financial

	for _, row := range rows {
		if row == nil || len(row.ReportDate) < 4 {
			continue
		}
		var revenue *float64
		if financial {
			revenue = row.OperateIncome
			if revenue == nil {
				revenue = row.TotalRevenue
			}
		} else {
			revenue = row.TotalRevenue
			if revenue == nil {
				revenue = row.OperateIncome
			}
		}
		// XSJLL = 净利润（含少数股东损益）÷ 营业收入 × 100；一般企业含财务子公司时营业总收入 > 营业收入，换算回营业总收入分母以对齐 financials.Build。
		var netProfit, netMargin *float64
		if row.NetMarginRate != nil && row.OperateIncome != nil && *row.OperateIncome > 0 {
			np := *row.NetMarginRate / 100 * *row.OperateIncome
			netProfit = &np
			netMargin = div(netProfit, revenue, 100)
		} else if row.NetMarginRate != nil && revenue != nil && *revenue > 0 {
			netMargin = ptr(*row.NetMarginRate)
		}

		var gm, ctp *float64
		if !financial {
			gm = row.GrossMargin
			// 与面板一致：净利润不为正时现金含量没有意义，不采信上游的 NCO_NETPROFIT。
			profitPositive := true
			switch {
			case netProfit != nil:
				profitPositive = *netProfit > 0
			case row.NetMarginRate != nil:
				profitPositive = *row.NetMarginRate > 0
			case row.ParentProfit != nil:
				profitPositive = *row.ParentProfit > 0
			}
			if profitPositive {
				if row.CashToProfit != nil {
					ctp = ptr(*row.CashToProfit)
				} else if netProfit != nil {
					ctp = div(row.OperatingCash, netProfit, 1)
				}
			}
		}

		var parentEq *float64
		if row.BPS != nil && row.TotalShares != nil && *row.TotalShares > 0 {
			eq := *row.BPS * *row.TotalShares
			parentEq = &eq
		}
		y := Year{
			Year:            row.ReportDate[:4],
			End:             row.ReportDate,
			ParentNetProfit: row.ParentProfit,
			ParentEquity:    parentEq,
			ROE:             row.ROE,
			GrossMargin:     gm,
			NetMargin:       netMargin,
			CashToProfit:    ctp,
		}
		tmp = append(tmp, tmpYear{Year: y, Disclosed: row.NoticeDate, ParentEquity: parentEq})
	}

	years := make([]Year, len(tmp))
	for i := range tmp {
		years[i] = tmp[i].Year
	}
	fillComputedROE(years, func(y Year) *float64 { return y.ParentEquity }, 400)

	out.Years = make([]PeerYear, 0, len(years))
	for i, y := range years {
		out.Years = append(out.Years, PeerYear{
			Year:         y.Year,
			End:          y.End,
			Disclosed:    tmp[i].Disclosed,
			Financial:    financial,
			ROE:          y.ROE,
			GrossMargin:  y.GrossMargin,
			NetMargin:    y.NetMargin,
			CashToProfit: y.CashToProfit,
		})
	}
	sort.Slice(out.Years, func(i, j int) bool { return out.Years[i].End > out.Years[j].End })
	return out
}

/* ------------------------------ 美股：GICS 一级 ------------------------------ */

type usPeerCandidate struct {
	Ticker string
	CIK    int
	Name   string
	SIC    string
	Rank   int
	Self   bool
}

func loadUSPeers(ctx context.Context, r *Result, date string, us USClient) {
	if us == nil {
		r.PeersNote = "没有配置 SEC EDGAR 客户端，无法获取美股同行质量数据"
		return
	}
	client, loadFacts, err := us(ctx)
	if err != nil || client == nil {
		if err != nil {
			r.PeersNote = "初始化 SEC EDGAR 客户端失败：" + err.Error()
		} else {
			r.PeersNote = "初始化 SEC EDGAR 客户端失败"
		}
		return
	}
	if loadFacts == nil {
		loadFacts = client.CompanyFacts
	}

	selfTicker := edgar.NormalizeTicker(r.Code)
	selfCompany, err := client.Lookup(ctx, selfTicker)
	if err != nil {
		r.PeersNote = fmt.Sprintf("查询 %s 的 SEC CIK 失败：%v", selfTicker, err)
		return
	}
	selfProfile, err := loadUSProfile(ctx, client, selfCompany.CIK)
	if err != nil || selfProfile == nil {
		if err != nil {
			r.PeersNote = fmt.Sprintf("查询 %s 的 SEC SIC 失败：%v", selfTicker, err)
		} else {
			r.PeersNote = fmt.Sprintf("SEC EDGAR 没有 %s 的公司资料", selfTicker)
		}
		return
	}
	if strings.TrimSpace(selfProfile.SIC) == "" {
		r.PeersNote = fmt.Sprintf("SEC EDGAR 没有 %s 的 SIC 行业代码，无法映射到 GICS 一级板块", selfTicker)
		return
	}
	mapping, err := classify.SICMapping(selfProfile.SIC, selfProfile.Industry)
	if err != nil {
		r.PeersNote = fmt.Sprintf("%s 的 SIC %s 无法映射到 GICS 一级板块：%v", selfTicker, selfProfile.SIC, err)
		return
	}
	sector := mapping.Sector
	industryLabel := fmt.Sprintf("%s（%s）", sector.Name, sector.EnName)

	ordered, err := loadUSCompanies(ctx, client)
	if err != nil {
		slog.WarnContext(ctx, "读取 SEC 代码对照表顺序失败", "error", err)
	}
	cikRank := make(map[int]int, len(ordered))
	tickerCompany := make(map[string]edgar.Company, len(ordered))
	for i, c := range ordered {
		cikRank[c.CIK] = i
		tickerCompany[c.Ticker] = c
	}

	notes := []string{}
	if date != peerToday() {
		notes = append(notes, "美股 SEC SIC 没有历史调整记录，按当前 SIC 归属列出同行，年报数据仍按查询日之前已披露的财年选取")
	}

	store, storeErr := newClassifyStore(false)
	var sicCompanies map[string]classify.USCompany
	if storeErr == nil && store != nil {
		store.FetchUS = func(ctx context.Context, ticker string) (classify.USCompany, error) {
			comp, ok := tickerCompany[ticker]
			if !ok {
				var err error
				comp, err = client.Lookup(ctx, ticker)
				if errors.Is(err, edgar.ErrNotFound) {
					return classify.USCompany{}, fmt.Errorf("%w：%s", classify.ErrUSNotFound, ticker)
				}
				if err != nil {
					return classify.USCompany{}, err
				}
			}
			prof, err := loadUSProfile(ctx, client, comp.CIK)
			if err != nil {
				return classify.USCompany{}, err
			}
			return classify.USCompany{
				Ticker:         ticker,
				CIK:            comp.CIK,
				Name:           prof.Name,
				SIC:            prof.SIC,
				SICDescription: prof.Industry,
			}, nil
		}
		cache, err := store.ReadUSSIC()
		if err == nil && cache != nil {
			sicCompanies = cache.Items
		}
		if sicCompanies == nil {
			sicCompanies = map[string]classify.USCompany{}
		}
		// 把本公司写入查询列表，若本地缓存中同板块候选不足则按 SEC 代码表顺序增量补查。
		if _, ok := sicCompanies[selfTicker]; !ok {
			_, _ = store.LookupUSSIC(ctx, []string{selfTicker}, true)
			if refreshed, err := store.ReadUSSIC(); err == nil && refreshed != nil {
				sicCompanies = refreshed.Items
			}
		}
		countInSector := func() int {
			seen := map[int]bool{selfCompany.CIK: true}
			count := 1
			for _, item := range sicCompanies {
				if item.NotFound || item.CIK <= 0 || seen[item.CIK] {
					continue
				}
				if s, err := classify.SICToGICS(item.SIC); err == nil && s == sector {
					seen[item.CIK] = true
					count++
				}
			}
			return count
		}
		if countInSector() < usTargetSectorPeers && len(ordered) > 0 {
			knownCIK := map[int]bool{selfCompany.CIK: true}
			for _, item := range sicCompanies {
				if item.CIK > 0 {
					knownCIK[item.CIK] = true
				}
			}
			lookupCtx, cancel := context.WithTimeout(ctx, usSICLookupBudget)
			lookedUp := 0
			const batchSize = 15
			for pos := 0; pos < len(ordered) && countInSector() < usTargetSectorPeers && lookedUp < maxUSSICLookups && lookupCtx.Err() == nil; {
				batch := make([]string, 0, batchSize)
				for pos < len(ordered) && len(batch) < batchSize && lookedUp < maxUSSICLookups {
					cand := ordered[pos]
					pos++
					if knownCIK[cand.CIK] {
						continue
					}
					if _, exists := sicCompanies[cand.Ticker]; exists {
						continue
					}
					knownCIK[cand.CIK] = true
					batch = append(batch, cand.Ticker)
					lookedUp++
				}
				if len(batch) == 0 {
					break
				}
				res, err := store.LookupUSSIC(lookupCtx, batch, true)
				if err != nil {
					break
				}
				for k, v := range res.Companies {
					sicCompanies[k] = v
				}
			}
			cancel()
		}
	}

	// 按 CIK 去重收集同 GICS 一级板块的候选公司，确保本公司保留原查询代码。
	byCIK := map[int]usPeerCandidate{
		selfCompany.CIK: {
			Ticker: "$" + selfTicker,
			CIK:    selfCompany.CIK,
			Name:   r.Name,
			SIC:    selfProfile.SIC,
			Rank:   rankOrMax(cikRank, selfCompany.CIK),
			Self:   true,
		},
	}
	for ticker, item := range sicCompanies {
		if item.NotFound {
			continue
		}
		s, err := classify.SICToGICS(item.SIC)
		if err != nil || s != sector {
			continue
		}
		cik := item.CIK
		if cik == 0 {
			if c, ok := tickerCompany[ticker]; ok {
				cik = c.CIK
			}
		}
		if cik <= 0 || cik == selfCompany.CIK {
			continue
		}
		rank := rankOrMax(cikRank, cik)
		prev, exists := byCIK[cik]
		if !exists || rank < prev.Rank || (rank == prev.Rank && ticker < strings.TrimPrefix(prev.Ticker, "$")) {
			byCIK[cik] = usPeerCandidate{
				Ticker: "$" + ticker,
				CIK:    cik,
				Name:   item.Name,
				SIC:    item.SIC,
				Rank:   rank,
			}
		}
	}

	candidates, totalInSector, cachedForeign := selectUSPeerWindow(byCIK, maxUSPeers, func(cik int) bool {
		cached, ok := readPeerCache("us", strconv.Itoa(cik), now)
		return ok && cached.Foreign
	})
	if totalInSector > maxUSPeers {
		notes = append(notes, fmt.Sprintf("本地共匹配到 %d 家同板块美股，受 SEC EDGAR 请求速率限制，按 SEC 代码表顺序取前 %d 家（含本公司）比较", totalInSector, maxUSPeers))
	}

	// 若本公司为历史日期查询，从已缓存的 Facts 取出各财年首次申报日以防前视偏差。
	var selfFiled map[string]string
	if date < peerToday() {
		if facts, err := loadFacts(ctx, selfCompany.CIK); err != nil || facts == nil {
			notes = append(notes, "未能读取本公司各财年的首次申报日，本公司按财年截止日早于查询日期选取年报，年报季的历史查询可能用到当时尚未申报的年报")
		} else {
			selfFiled = map[string]string{}
			for _, p := range facts.Build(edgar.Income, false, 0).Periods {
				yr := strconv.Itoa(p.FiscalYear)
				if p.FiscalYear == 0 && len(p.End) >= 4 {
					yr = p.End[:4]
				}
				if d := p.Filed["net_income"]; d != "" {
					selfFiled[yr] = d
				} else if d := p.Filed["revenue"]; d != "" {
					selfFiled[yr] = d
				}
			}
		}
	}

	type peerResult struct {
		company PeerCompany
		foreign bool
	}
	results := make([]peerResult, len(candidates))
	sem := make(chan struct{}, usPeerConcurrency)
	var wg sync.WaitGroup
	for i, cand := range candidates {
		if cand.Self {
			name := cand.Name
			if name == "" {
				name = selfProfile.Name
			}
			results[i] = peerResult{
				company: PeerCompany{
					Code:      r.Code,
					Name:      name,
					Self:      true,
					Financial: r.Financial,
					Years:     selfPeerYears(r, selfFiled),
				},
			}
			continue
		}
		wg.Add(1)
		go func(idx int, c usPeerCandidate) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				results[idx] = peerResult{company: PeerCompany{Code: c.Ticker, Name: c.Name, Err: "请求取消或超时"}}
				return
			}
			defer func() { <-sem }()

			var (
				data *cachedPeerData
				err  error
			)
			panicked := utils.Recover(ctx, "quality.loadUSPeerYears", func() error {
				data, err = loadUSPeerYears(ctx, c, loadFacts)
				return nil
			})
			if panicked != nil {
				err = panicked
			}
			if err != nil || data == nil {
				msg := "获取 SEC XBRL 失败"
				if err != nil {
					msg += "：" + err.Error()
				}
				results[idx] = peerResult{company: PeerCompany{Code: c.Ticker, Name: c.Name, Err: msg}}
				return
			}
			if data.Foreign {
				results[idx] = peerResult{foreign: true}
				return
			}
			name := data.Name
			if name == "" {
				name = c.Name
			}
			results[idx] = peerResult{
				company: PeerCompany{
					Code:      c.Ticker,
					Name:      name,
					Financial: data.Financial,
					Years:     data.Years,
				},
			}
		}(i, cand)
	}
	wg.Wait()
	if peersInterrupted(ctx, r) {
		return
	}

	companies := make([]PeerCompany, 0, len(results))
	excludedForeign := cachedForeign
	for _, res := range results {
		if res.foreign {
			excludedForeign++
			continue
		}
		companies = append(companies, res.company)
	}
	if excludedForeign > 0 {
		notes = append(notes, fmt.Sprintf("已排除 %d 家在美上市的外国公司（20-F/40-F、IFRS 或非美元列报），只比较美国本土上市公司", excludedForeign))
	}
	notes = append(notes, fmt.Sprintf("美股按 SEC SIC（本公司 SIC %s）映射 GICS 一级板块（近似归类，非 MSCI/标普官方归属）；样本来自本地 SIC 缓存及 SEC 代码表头部在市公司（按 CIK 去重）", selfProfile.SIC))

	r.Peers = ComputePeers(PeerInput{
		Scheme:       string(classify.GICS),
		SchemeLabel:  "GICS一级",
		IndustryCode: sector.Code,
		Industry:     industryLabel,
		Date:         date,
		Companies:    companies,
		Notes:        notes,
	})
}

// peersInterrupted 在同行取数中途超时或取消时放弃计算：只用先返回的部分同行算出的分位有偏，不如不给。
// 已取到的同行已写入本地缓存，重试时只需补齐剩下的。
func peersInterrupted(ctx context.Context, r *Result) bool {
	if ctx.Err() == nil {
		return false
	}
	r.Peers = nil
	r.PeersNote = "获取同行数据时超时或被取消，部分同行没有取到，为避免分位偏斜不输出行业比较；已取到的同行已缓存，稍后重试即可补齐"
	return true
}

// selectUSPeerWindow 按 SEC 代码表顺序取前 limit 家候选（本公司一定在内），再排除窗口内已缓存为外国公司的候选。
// 先截取窗口再排除，冷缓存（外国公司下载后才排除）和热缓存（直接按缓存排除）比较的是同一批公司，结果可复现。
// 返回比较窗口、同板块候选总数和窗口内按缓存排除的外国公司数。
func selectUSPeerWindow(byCIK map[int]usPeerCandidate, limit int, cachedForeign func(cik int) bool) ([]usPeerCandidate, int, int) {
	candidates := make([]usPeerCandidate, 0, len(byCIK))
	for _, cand := range byCIK {
		candidates = append(candidates, cand)
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Rank != candidates[j].Rank {
			return candidates[i].Rank < candidates[j].Rank
		}
		return candidates[i].Ticker < candidates[j].Ticker
	})
	total := len(candidates)
	if len(candidates) > limit {
		trimmed := make([]usPeerCandidate, 0, limit)
		hasSelf := false
		for _, c := range candidates {
			if len(trimmed) < limit {
				trimmed = append(trimmed, c)
				hasSelf = hasSelf || c.Self
			} else if c.Self && !hasSelf {
				trimmed[len(trimmed)-1] = c
				hasSelf = true
			}
		}
		candidates = trimmed
	}
	window, foreign := make([]usPeerCandidate, 0, len(candidates)), 0
	for _, cand := range candidates {
		if !cand.Self && cachedForeign(cand.CIK) {
			foreign++
			continue
		}
		window = append(window, cand)
	}
	return window, total, foreign
}

func rankOrMax(ranks map[int]int, cik int) int {
	if r, ok := ranks[cik]; ok {
		return r
	}
	return 1 << 30
}

func loadUSPeerYears(ctx context.Context, cand usPeerCandidate, loadFacts func(context.Context, int) (*edgar.Facts, error)) (*cachedPeerData, error) {
	key := strconv.Itoa(cand.CIK)
	if cached, ok := readPeerCache("us", key, now); ok {
		return cached, nil
	}
	facts, err := loadFacts(ctx, cand.CIK)
	if err != nil {
		return nil, err
	}
	if valuation.ForeignReason(facts) != "" {
		entry := cachedPeerData{FetchedAt: now().Format(time.RFC3339), Name: facts.Name, Foreign: true}
		writePeerCache("us", key, entry)
		return &entry, nil
	}
	entry := peerYearsFromUSFacts(cand.Ticker, facts, cand.SIC)
	entry.FetchedAt = now().Format(time.RFC3339)
	writePeerCache("us", key, entry)
	return &entry, nil
}

// peerYearsFromUSFacts 按 AnalyzeUS 同一口径从 SEC XBRL 提取逐年质量指标（不需要日线和封面股数）。
func peerYearsFromUSFacts(code string, facts *edgar.Facts, sic string) cachedPeerData {
	out := cachedPeerData{Name: facts.Name}
	income := facts.Build(edgar.Income, false, 0).Periods
	if len(income) == 0 {
		return out
	}
	income = income[:min(panelYears+2, len(income))]
	balance := map[string]map[string]*float64{}
	for _, p := range facts.Build(edgar.Balance, false, 0).Periods {
		balance[p.End] = p.Values
	}
	cash := map[string]map[string]*float64{}
	for _, p := range facts.Build(edgar.CashFlow, false, 0).Periods {
		cash[p.End] = p.Values
	}
	metrics := map[string]financials.Metrics{}
	kind := "general"
	if analysis, err := financials.FromSEC(code, facts, false); err == nil {
		kind = analysis.CompanyType
		for _, p := range analysis.Periods {
			metrics[p.Date] = p.Metrics
		}
	}
	if kind == "general" && financialSIC(sic) {
		kind = "financial"
	}
	financial := kind != "general"
	out.Financial = financial

	years := make([]Year, 0, len(income))
	disclosed := make([]string, 0, len(income))
	for _, p := range income {
		b, c := balance[p.End], cash[p.End]
		year := strconv.Itoa(p.FiscalYear)
		if p.FiscalYear == 0 && len(p.End) >= 4 {
			year = p.End[:4]
		}
		y := Year{
			Year:            year,
			End:             p.End,
			Revenue:         p.Values["revenue"],
			NetProfit:       p.Values["net_income"],
			ParentNetProfit: p.Values["net_income"],
			TotalAssets:     b["total_assets"],
			TotalEquity:     b["total_equity"],
			ParentEquity:    b["equity"],
			OperatingCash:   c["operating_cash_flow"],
		}
		if y.TotalEquity == nil {
			y.TotalEquity = y.ParentEquity
		}
		if m, ok := metrics[p.End]; ok {
			y.GrossMargin, y.NetMargin = m.GrossMargin, m.NetMargin
		} else {
			y.NetMargin = div(y.NetProfit, y.Revenue, 100)
		}
		years = append(years, y)
		filed := p.Filed["net_income"]
		if filed == "" {
			filed = p.Filed["revenue"]
		}
		disclosed = append(disclosed, filed)
	}
	fillComputedROE(years, func(y Year) *float64 { return y.ParentEquity }, 400)
	for i := range years {
		derive(&years[i], financial)
		out.Years = append(out.Years, PeerYear{
			Year:         years[i].Year,
			End:          years[i].End,
			Disclosed:    disclosed[i],
			Financial:    financial,
			ROE:          years[i].ROE,
			GrossMargin:  years[i].GrossMargin,
			NetMargin:    years[i].NetMargin,
			CashToProfit: years[i].CashToProfit,
		})
	}
	sort.Slice(out.Years, func(i, j int) bool { return out.Years[i].End > out.Years[j].End })
	return out
}
