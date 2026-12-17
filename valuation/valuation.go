// Package valuation 提供 CLI 与 Desktop 共用的估值计算。
//
// 当前 PE、PB、PS 及其历史来自东方财富每日估值，年度数据来自业绩报表。每股收益、每股净资产、
// TTM 净利润和营收由估值倍数反推，与倍数同一口径。
package valuation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/utils"
)

const (
	growthYears   = 5
	minGrowthSpan = 2
	// 少于约一年的样本不足以判断估值高低。
	minPercentileSamples = 250
)

// ErrNoData 表示没有这只证券的估值，通常是指数、基金或缺少财报的证券。
var ErrNoData = errors.New("暂无估值数据（估值支持沪深北 A 股、港股和美股，不含指数和基金）")

// History 是估值倍数的历史分布，只统计大于 0 的交易日。
type History struct {
	Since      string   `json:"since"`
	Samples    int      `json:"samples"`
	Min        float64  `json:"min"`
	Median     float64  `json:"median"`
	Max        float64  `json:"max"`
	Percentile *float64 `json:"percentile"` // 不高于当前值的交易日占比；当前值不可用或样本不足时为 nil
	Short      bool     `json:"short"`      // 样本不足，不计算分位和情景
}

// Scenario 是把估值倍数调整到历史水平后对应的股价。
type Scenario struct {
	Label    string  `json:"label"`
	Multiple float64 `json:"multiple"`
	Price    float64 `json:"price"`
	Change   float64 `json:"change"` // 相对当前价，单位 %
}

// Multiple 是一种估值倍数。Current 只在大于 0 时有值，Raw 保留上游原值；不适用或暂不计算时由 Note 说明原因。
type Multiple struct {
	Current   *float64   `json:"current"`
	Raw       *float64   `json:"raw"`
	Note      string     `json:"note,omitempty"`
	History   *History   `json:"history"`
	Series    []*float64 `json:"series"` // 与 Result.Dates 对齐，小于等于 0 或缺失时为 null
	Scenarios []Scenario `json:"scenarios"`
}

// Annual 是一期年报，数值原样来自业绩报表。
type Annual struct {
	Year    string   `json:"year"`
	End     string   `json:"end,omitempty"` // 报告期末 YYYY-MM-DD，美股为非自然年财年的实际截止日
	EPS     *float64 `json:"eps"`
	BPS     *float64 `json:"bps"`
	ROE     *float64 `json:"roe"`
	Revenue *float64 `json:"revenue"`
	Profit  *float64 `json:"profit"`
}

// Growth 是归母净利润的复合增长率。
type Growth struct {
	Rate     *float64 `json:"rate"`
	FromYear string   `json:"from_year"`
	ToYear   string   `json:"to_year"`
	Note     string   `json:"note"`
}

// Signal 是综合评估用到的一条规则结果。Level 取 low、neutral 或 high。
type Signal struct {
	Name  string `json:"name"`
	Level string `json:"level"`
	Rule  string `json:"rule"`
}

// Result 是一只证券的完整估值。无法计算的指标为 nil，不用 0 表示。
type Result struct {
	Code          string     `json:"code"`
	Currency      string     `json:"currency"` // 价格和金额的币种：A 股 CNY，美股 USD
	Name          string     `json:"name"`
	Industry      string     `json:"industry"`
	TradeDate     string     `json:"trade_date"`
	Price         float64    `json:"price"`
	MarketCap     float64    `json:"market_cap"`
	Shares        float64    `json:"shares"`
	PE            Multiple   `json:"pe"`
	PB            Multiple   `json:"pb"`
	PS            Multiple   `json:"ps"`
	Dates         []string   `json:"dates"`
	EPS           *float64   `json:"eps"`
	BVPS          *float64   `json:"bvps"`
	ProfitTTM     *float64   `json:"profit_ttm"`
	ProfitTTMEnd  string     `json:"profit_ttm_end,omitempty"` // TTM 归母净利润对应的最近报告期末，未知时为空
	RevenueTTM    *float64   `json:"revenue_ttm"`
	ROE           *float64   `json:"roe"`
	ROEYear       string     `json:"roe_year"`
	Growth        Growth     `json:"growth"`
	PEG           *float64   `json:"peg"`
	Graham        *float64   `json:"graham"`
	GrahamMargin  *float64   `json:"graham_margin"` // 格雷厄姆数相对当前价，单位 %
	Annuals       []Annual   `json:"annuals"`
	Peers         *Peers     `json:"peers"`          // 不可用时为 nil，原因见 PeersNote
	PeersNote     string     `json:"peers_note"`     // 同行业数据不可用时说明原因
	Dividends     *Dividends `json:"dividends"`      // 不可用时为 nil，原因见 DividendsNote
	DividendsNote string     `json:"dividends_note"` // 分红数据不可用时说明原因
	SharesNote    string     `json:"shares_note"`    // 股数的来源和可能的误差，比如美股按类别折算；没有需要说明的时为空
	DCF           DCF        `json:"dcf"`
	Yields        *Yields    `json:"yields"` // 盈利收益率、所有者收益率与 10 年期国债收益率对照，港股为暂不支持的说明
	Signals       []Signal   `json:"signals"`
	Assessment    string     `json:"assessment"`
	Disclaimer    string     `json:"disclaimer"`
}

// sinaCheckTimeout 是核对用的新浪请求的超时时间。
var sinaCheckTimeout = 5 * time.Second

// aShareCode 判断是不是 SH600036 这样的沪深北代码。
func aShareCode(exCode string) bool {
	exCode = strings.ToUpper(strings.TrimSpace(exCode))
	return len(exCode) == 8 && (strings.HasPrefix(exCode, "SH") || strings.HasPrefix(exCode, "SZ") || strings.HasPrefix(exCode, "BJ"))
}

// Analyze 的上游请求函数，测试时替换。
var (
	getValuationHistory   = eastmoney.GetValuationHistory
	getPerformanceReports = eastmoney.GetPerformanceReports
	getDividendPlans      = eastmoney.GetDividendPlans
	querySinaDividends    = sina.QueryDividends
)

// Analyze 查询数据并计算估值，params 应已通过 Validate。估值或业绩报表失败时返回错误，不输出部分结果；分红或同行业数据失败时只写入对应的说明。
func Analyze(ctx context.Context, exCode string, params DCFParams) (*Result, error) {
	var (
		points  []*eastmoney.ValuationPoint
		reports []*eastmoney.PerformanceReport
		plans   []*eastmoney.DividendPlan
		check   []sina.Dividend
		err1    error
		err2    error
		err3    error
		err4    error
		inputs  DCFInputs
	)
	// 东方财富数据中心只支持沪深北代码。先在本地判断，不发请求；否则估值和业绩报表会同时报错，
	// 先返回的错误会取消另一个请求，返回 ErrNoData 还是"获取业绩报表失败"就取决于谁先返回。
	if !aShareCode(exCode) {
		return nil, ErrNoData
	}
	// 估值和业绩报表是必需的，任一失败就取消其余请求，不必等它们超时。
	ff := utils.NewFailFast(ctx)
	// 国债收益率用于收益率对照和可选的国债折现；失败时只写入说明，DCF 回退为固定折现率，不影响其他估值。
	ff.Optional("valuation.loadTreasury", nil, func(ctx context.Context) error {
		loadTreasury(ctx, marketCN, &inputs)
		return nil
	})
	ff.Required("eastmoney.GetValuationHistory", &err1, func(ctx context.Context) error {
		var err error
		points, err = getValuationHistory(ctx, exCode)
		return err
	})
	ff.Required("eastmoney.GetPerformanceReports", &err2, func(ctx context.Context) error {
		var err error
		reports, err = getPerformanceReports(ctx, exCode)
		return err
	})
	ff.Optional("eastmoney.GetDividendPlans", &err3, func(ctx context.Context) error {
		var err error
		plans, err = getDividendPlans(ctx, exCode)
		return err
	})
	// 新浪的分红记录只用来核对东方财富是否缺记录，获取失败或超时不影响结果，也不应拖慢估值。
	ff.Optional("sina.QueryDividends", &err4, func(ctx context.Context) error {
		checkCtx, cancel := context.WithTimeout(ctx, sinaCheckTimeout)
		defer cancel()
		var err error
		check, err = querySinaDividends(checkCtx, exCode[2:])
		return err
	})
	ff.Wait()
	if errors.Is(err1, eastmoney.ErrUnsupportedCode) {
		return nil, ErrNoData
	}
	if err1 != nil {
		return nil, fmt.Errorf("获取估值数据失败: %w", err1)
	}
	if err2 != nil {
		return nil, fmt.Errorf("获取业绩报表失败: %w", err2)
	}
	if len(points) == 0 {
		return nil, ErrNoData
	}
	// 年报现金流量表的格式由行业决定，拿到估值的行业后再读取，和同行业估值同时请求；所有者收益率、FCF 收益率也要用，所以 profit 口径也读取。
	// 失败时 DCF 和收益率对照说明原因，不影响其他估值。
	latest := points[len(points)-1]
	var (
		rows     []*eastmoney.PeerValuation
		peersErr error
		cashWait sync.WaitGroup
	)
	cashWait.Add(1)
	go func() {
		defer cashWait.Done()
		cash := loadAShareCashFlows(ctx, exCode, eastmoney.CompanyTypeOfBoard(latest.Board))
		inputs.CashFlows, inputs.CashFlowsNote = cash.CashFlows, cash.CashFlowsNote
	}()
	if latest.BoardCode != "" {
		rows, peersErr = eastmoney.GetBoardValuations(ctx, latest.BoardCode, latest.Date)
	}
	cashWait.Wait()
	result := ComputeWith(points, reports, params, inputs)
	result.Code = strings.ToUpper(exCode)
	// 分红和同行业对比是附加信息，失败时不影响其他结果，但要说明规则汇总少了对应的规则。
	if err3 != nil {
		slog.WarnContext(ctx, "获取分红数据失败", "code", exCode, "error", err3)
		result.DividendsNote = "分红数据获取失败，规则汇总未计入股息率"
	} else {
		// 新浪返回空列表可能是页面被拦截或改版，和请求失败一样算没有核对。
		checked := err4 == nil && len(check) > 0
		if !checked {
			slog.WarnContext(ctx, "没有拿到新浪分红记录，不核对", "code", exCode, "error", err4)
		}
		applyDividends(result, points, plans, check, checked)
	}
	if peersErr != nil {
		slog.WarnContext(ctx, "获取同行业估值失败", "code", exCode, "error", peersErr)
		result.PeersNote = "同行业数据获取失败，规则汇总未计入行业规则"
		return result, nil
	}
	applyPeers(result, rows)
	return result, nil
}

// Compute 根据按日期升序的估值和按报告期降序的业绩报表计算估值，没有年报现金流和国债收益率。points 不能为空。
func Compute(points []*eastmoney.ValuationPoint, reports []*eastmoney.PerformanceReport, params DCFParams) *Result {
	return ComputeWith(points, reports, params, DCFInputs{})
}

// ComputeWith 和 Compute 相同，in 是 DCF 用到的年报现金流和国债收益率。
func ComputeWith(points []*eastmoney.ValuationPoint, reports []*eastmoney.PerformanceReport, params DCFParams, in DCFInputs) *Result {
	latest := points[len(points)-1]
	r := &Result{Currency: "CNY", Name: latest.Name, Industry: latest.Board, TradeDate: latest.Date, Price: latest.Close, MarketCap: latest.MarketCap, Shares: latest.Shares,
		Annuals: []Annual{}, Disclaimer: "估值结果由规则和假设机械计算，不构成投资建议。"}
	r.Dates = make([]string, len(points))
	for i, point := range points {
		r.Dates[i] = point.Date
	}
	r.PE = buildMultiple(points, r.Price, func(p *eastmoney.ValuationPoint) *float64 { return p.PE })
	r.PB = buildMultiple(points, r.Price, func(p *eastmoney.ValuationPoint) *float64 { return p.PB })
	r.PS = buildMultiple(points, r.Price, func(p *eastmoney.ValuationPoint) *float64 { return p.PS })

	// 亏损时 PE 为负，反推出的每股收益和净利润也为负。
	if raw := r.PE.Raw; raw != nil && *raw != 0 {
		r.EPS = ptr(r.Price / *raw)
		if r.MarketCap > 0 {
			r.ProfitTTM = ptr(r.MarketCap / *raw)
		}
	}
	// 东方财富的 PE TTM 按最近一期已披露的报告计算；reports 按报告期降序。
	if r.ProfitTTM != nil && len(reports) > 0 {
		r.ProfitTTMEnd = reports[0].Date
	}
	if raw := r.PB.Raw; raw != nil && *raw != 0 {
		r.BVPS = ptr(r.Price / *raw)
	}
	if current := r.PS.Current; current != nil && r.MarketCap > 0 {
		r.RevenueTTM = ptr(r.MarketCap / *current)
	}

	for _, report := range reports {
		if report.IsAnnual() {
			r.Annuals = append(r.Annuals, Annual{Year: report.Date[:4], End: report.Date, EPS: report.EPS, BPS: report.BPS, ROE: report.ROE, Revenue: report.Revenue, Profit: report.Profit})
		}
	}
	if len(r.Annuals) > 0 {
		r.ROE, r.ROEYear = r.Annuals[0].ROE, r.Annuals[0].Year
	}
	r.Growth = computeGrowth(r.Annuals)
	if r.PE.Current != nil && r.Growth.Rate != nil && *r.Growth.Rate > 0 {
		r.PEG = ptr(*r.PE.Current / *r.Growth.Rate)
	}
	if r.EPS != nil && r.BVPS != nil && *r.EPS > 0 && *r.BVPS > 0 {
		r.Graham = ptr(math.Sqrt(22.5 * *r.EPS * *r.BVPS))
		if r.Price > 0 {
			r.GrahamMargin = ptr((*r.Graham/r.Price - 1) * 100)
		}
	}
	r.DCF = computeDCF(r, params, in)
	r.Yields = computeYields(r, in)
	r.Signals = computeSignals(r)
	r.Assessment = assess(r.Signals)
	return r
}

func ptr(value float64) *float64 { return &value }

// buildHistory 计算非空样本的分布，会把 values 排成升序。样本不足或当前值不可用时不计算分位。
func buildHistory(values []float64, since string, current *float64) *History {
	return buildHistoryWithMin(values, since, current, minPercentileSamples)
}

// buildHistoryWithMin 计算非空样本的分布，允许调用方指定最小样本数（如港股要求约 3 年）。
func buildHistoryWithMin(values []float64, since string, current *float64, minSamples int) *History {
	sort.Float64s(values)
	n := len(values)
	history := &History{Since: since, Samples: n, Min: values[0], Median: medianSorted(values), Max: values[n-1]}
	if n < minSamples {
		history.Short = true
		return history
	}
	if current != nil {
		notAbove := sort.Search(n, func(i int) bool { return values[i] > *current })
		history.Percentile = ptr(float64(notAbove) / float64(n) * 100)
	}
	return history
}

func buildMultiple(points []*eastmoney.ValuationPoint, price float64, field func(*eastmoney.ValuationPoint) *float64) Multiple {
	m := Multiple{Series: make([]*float64, len(points)), Scenarios: []Scenario{}}
	valid := []float64{}
	since := ""
	for i, point := range points {
		if value := field(point); value != nil && *value > 0 {
			m.Series[i] = value
			valid = append(valid, *value)
			if since == "" {
				since = point.Date
			}
		}
	}
	m.Raw = field(points[len(points)-1])
	if m.Raw != nil && *m.Raw > 0 {
		m.Current = m.Raw
	}
	if len(valid) == 0 {
		return m
	}
	m.History = buildHistory(valid, since, m.Current)
	if m.History.Short || m.Current == nil {
		return m
	}
	median, n := m.History.Median, len(valid)
	for _, item := range []struct {
		label string
		value float64
	}{{"历史最低", valid[0]}, {"历史中位", median}, {"历史最高", valid[n-1]}} {
		target := price * item.value / *m.Current
		m.Scenarios = append(m.Scenarios, Scenario{item.label, item.value, target, (item.value / *m.Current - 1) * 100})
	}
	return m
}

// computeGrowth 用最近年报和最多 5 年前的年报计算 CAGR。亏损年份不能开方，也不跳过，否则跨度和结果都不对。
func computeGrowth(annuals []Annual) Growth {
	if len(annuals) == 0 {
		return Growth{Note: "没有年报数据"}
	}
	latest := annuals[0]
	latestYear, err := strconv.Atoi(latest.Year)
	if err != nil {
		return Growth{Note: "年报日期无效"}
	}
	base, span := latest, 0
	for _, annual := range annuals[1:] {
		year, err := strconv.Atoi(annual.Year)
		if err != nil || latestYear-year > growthYears {
			break
		}
		base, span = annual, latestYear-year
	}
	growth := Growth{FromYear: base.Year, ToYear: latest.Year}
	if span < minGrowthSpan {
		growth.Note = fmt.Sprintf("年报少于 %d 年，无法计算增长率", minGrowthSpan+1)
		return growth
	}
	if latest.Profit == nil || base.Profit == nil {
		growth.Note = "起止年份的净利润缺失"
		return growth
	}
	if *latest.Profit <= 0 || *base.Profit <= 0 {
		growth.Note = "起止年份存在亏损，增长率没有意义"
		return growth
	}
	growth.Rate = ptr((math.Pow(*latest.Profit / *base.Profit, 1/float64(span)) - 1) * 100)
	return growth
}

// percentileBands 说明 percentileLevel 的区间。
const percentileBands = "低于 30% 偏低，高于 70% 偏高"

func percentileLevel(value float64) string {
	switch {
	case value < 30:
		return "low"
	case value > 70:
		return "high"
	}
	return "neutral"
}

// medianSorted 返回升序非空切片的中位数。
func medianSorted(values []float64) float64 {
	n := len(values)
	if n%2 == 0 {
		return (values[n/2-1] + values[n/2]) / 2
	}
	return values[n/2]
}

func percentileSignal(name string, m Multiple) (Signal, bool) {
	if m.History == nil || m.History.Percentile == nil {
		return Signal{}, false
	}
	value := *m.History.Percentile
	return Signal{name, percentileLevel(value), fmt.Sprintf("处于 %s 以来 %.0f%% 分位（%s）", m.History.Since, value, percentileBands)}, true
}

func computeSignals(r *Result) []Signal {
	signals := []Signal{}
	if signal, ok := percentileSignal("PE", r.PE); ok {
		signals = append(signals, signal)
	}
	if signal, ok := percentileSignal("PB", r.PB); ok {
		signals = append(signals, signal)
	}
	if r.PEG != nil {
		level := "neutral"
		if *r.PEG < 0.8 {
			level = "low"
		} else if *r.PEG > 2 {
			level = "high"
		}
		signals = append(signals, Signal{"PEG", level, fmt.Sprintf("%.2f（低于 0.8 偏低，高于 2 偏高）", *r.PEG)})
	}
	if r.Graham != nil {
		level := "neutral"
		if r.Price < *r.Graham {
			level = "low"
		}
		signals = append(signals, Signal{"格雷厄姆数", level, fmt.Sprintf("%.2f，当前价 %.2f（低于它偏低，否则不计入高估）", *r.Graham, r.Price)})
	}
	return signals
}

func assess(signals []Signal) string {
	if len(signals) < 2 {
		return "数据不足"
	}
	low, high := 0, 0
	for _, signal := range signals {
		switch signal.Level {
		case "low":
			low++
		case "high":
			high++
		}
	}
	switch {
	case low > high:
		return "偏低区间"
	case high > low:
		return "偏高区间"
	}
	return "合理区间"
}
