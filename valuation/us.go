package valuation

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/edgar"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/usstock"
	"github.com/alwqx/sec/utils"
)

// ErrStaleShares 表示 SEC 没有最近的流通股数，无法计算市值。
var ErrStaleShares = fmt.Errorf("%w：SEC 没有最近 15 个月的流通股数（封面股数、按类别申报的封面股数和季度稀释加权股数都没有）", ErrNoData)

// ErrForeign 表示外国公司，美股估值暂不支持：估值用 ADS 价格乘 SEC 封面的普通股数，ADS 和普通股的比例
// （比如网易 1 股 ADS = 5 股普通股）、财报的汇率换算都没有可靠的数据来源，估出的市值会出错。
var ErrForeign = errors.New("美股估值暂只支持美国本土公司（按 US GAAP 以美元列报，不提交 20-F、40-F 年报，不以 ADS 上市），外国公司的 ADS 与普通股比例、汇率换算暂未处理")

// usHistoryYears 是美股估值历史的年数，和 A 股的估值历史长度相近。
const usHistoryYears = 10

// AnalyzeUS 的上游请求函数，测试时替换。
var (
	loadUSProfile = func(ctx context.Context, client *edgar.Client, cik int) (*edgar.Profile, error) {
		return client.Profile(ctx, cik)
	}
	queryUSQuote     = sina.QueryUSQuote
	queryUSDailyBars = sina.QueryUSDailyBars
)

// AnalyzeUS 计算美股估值：价格来自新浪美股日线（不复权），利润、收入、净资产、股息和股本来自 SEC XBRL。
// 每天的市值 = 收盘价 × 当时的流通股数，估值倍数只用当天之前已经申报的数据，不用后来才公布的数值。
// loadFacts 用来复用调用方缓存的 XBRL 数据，为 nil 时直接下载。
func AnalyzeUS(ctx context.Context, client *edgar.Client, exCode string, params DCFParams, loadFacts func(context.Context, int) (*edgar.Facts, error)) (*Result, error) {
	company, err := client.Lookup(ctx, exCode)
	if errors.Is(err, edgar.ErrNotFound) {
		return nil, ErrNoData
	}
	if err != nil {
		return nil, err
	}
	if loadFacts == nil {
		loadFacts = client.CompanyFacts
	}
	// 外国公司不估值，财务数据一返回就取消其他请求，不必等日线下载完。
	fetchCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		facts             *edgar.Facts
		profile           *edgar.Profile
		quote             *sina.USQuote
		bars              []*sina.Bar
		factsErr, barsErr error
		foreign           string // 不估值的外国公司的原因，见 foreignReason
		wg                sync.WaitGroup
	)
	var inputs DCFInputs
	wg.Add(5)
	go func() {
		defer wg.Done()
		// 国债收益率用于收益率对照和可选的国债折现；取不到时只写入说明，DCF 回退为固定折现率，不影响其他估值。
		loadTreasury(fetchCtx, marketUS, &inputs)
	}()
	go func() {
		defer wg.Done()
		factsErr = utils.Recover(fetchCtx, "valuation.loadUSFacts", func() error {
			var err error
			facts, err = loadFacts(fetchCtx, company.CIK)
			if err == nil {
				foreign = foreignReason(facts)
			}
			return err
		})
		if factsErr != nil || foreign != "" {
			cancel()
		}
	}()
	go func() {
		defer wg.Done()
		// 行业只用于显示和判断金融业，获取失败不影响估值。
		_ = utils.Recover(fetchCtx, "edgar.Profile", func() error {
			var err error
			profile, err = loadUSProfile(fetchCtx, client, company.CIK)
			return err
		})
	}()
	go func() {
		defer wg.Done()
		// 新浪的当前股数用来核对拆股和多类股票的折算，获取失败时不核对。
		_ = utils.Recover(fetchCtx, "sina.QueryUSQuote", func() error {
			var err error
			quote, err = queryUSQuote(fetchCtx, exCode)
			return err
		})
	}()
	go func() {
		defer wg.Done()
		barsErr = utils.Recover(fetchCtx, "sina.QueryUSDailyBars", func() error {
			var err error
			bars, err = queryUSDailyBars(fetchCtx, exCode)
			return err
		})
	}()
	wg.Wait()
	if factsErr != nil {
		return nil, fmt.Errorf("获取 SEC 财务数据失败: %w", factsErr)
	}
	if foreign != "" {
		return nil, fmt.Errorf("%s：%w；可以查看这家公司的年度财报", foreign, ErrForeign)
	}
	if barsErr != nil {
		return nil, fmt.Errorf("获取美股日线失败: %w", barsErr)
	}
	industry, sic := "", ""
	if profile != nil {
		industry, sic = profile.Industry, profile.SIC
	}
	current := 0.0
	if quote != nil && quote.Shares != nil {
		current = *quote.Shares
	}
	code, now := strings.ToUpper(exCode), time.Now()
	// companyfacts 里最后一天没有可用的股数时（比如伯克希尔、Visa 只按类别申报），才逐份读取申报封面页：第一次较慢，之后读缓存。
	if len(bars) == 0 || hasRecentShares(facts, bars[len(bars)-1].Date) {
		return computeUS(code, industry, sic, facts, nil, nil, bars, current, params, inputs, now)
	}
	since := now.AddDate(-usHistoryYears, -15, 0).Format(time.DateOnly)
	covers, coverErr := client.CoverShares(ctx, company.CIK, since)
	if coverErr != nil {
		// 两个错误都包装，调用方能用 errors.Is 识别股数过期、取消和超时。
		return nil, fmt.Errorf("%w（读取申报封面股数：%w）", ErrStaleShares, coverErr)
	}
	// 这类公司的每股收益和稀释股数往往也只按类别申报，年报缺这两项时从各份 10-K 的利润表读取；读不到时年报表的这两项留空，不影响估值。
	var earnings []edgar.ClassEarnings
	earningsMissing := false
	if missingAnnualEPS(facts, since) {
		list, err := client.ClassEarnings(ctx, company.CIK, since)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err == nil {
			earnings, earningsMissing = list.Earnings, list.Failed > 0
		} else {
			earningsMissing = true
		}
	}
	result, err := computeUS(code, industry, sic, facts, covers.Points, earnings, bars, current, params, inputs, now)
	if err != nil {
		return nil, err
	}
	if covers.Failed > 0 {
		result.SharesNote += fmt.Sprintf("有 %d 份申报的封面没有读到（可能被 SEC 限流），对应时期的股数缺失，估值历史有缺口，稍后重试可以补齐。", covers.Failed)
	}
	if earningsMissing {
		result.SharesNote += "部分年报的利润表没有读到或无法解析，对应年度的每股收益、每股净资产留空。"
	}
	return result, nil
}

// ForeignReason 返回不按美国本土公司处理的原因（IFRS、外国发行人、非美元列报、ADS），本土公司返回空字符串。质量面板等其他包共用。
func ForeignReason(facts *edgar.Facts) string { return foreignReason(facts) }

// foreignReason 返回不按美国本土公司估值的原因，本土公司返回空字符串。
func foreignReason(facts *edgar.Facts) string {
	switch {
	case facts.Standard == edgar.IFRS:
		return "这家公司按国际会计准则（IFRS）申报"
	case facts.ForeignIssuer():
		return fmt.Sprintf("这家公司是提交 %s 年报的外国公司", facts.AnnualForm)
	case facts.Currency != "USD":
		return fmt.Sprintf("这家公司的财报以%s列报", edgar.CurrencyName(facts.Currency))
	}
	// 提交 10-K 但以 ADS 上市的公司：价格是 ADS 的，封面股数是普通股，比例不是 1 时市值出错。
	if ratio, ok := facts.DepositaryReceiptRatio(); ok && ratio != 1 {
		return fmt.Sprintf("这家公司以 ADS 上市（1 股 ADS = %g 股普通股）", ratio)
	}
	return ""
}

// hasRecentShares 判断 companyfacts 的封面股数或加权股数在 date 当天是否可用（不超过 15 个月），
// 和 computeUS 选股数的规则一致；不可用时才需要读取申报封面页。
func hasRecentShares(facts *edgar.Facts, date string) bool {
	return newUSShares(coverShares(facts.SharesOutstanding()), weightedShares(facts.WeightedDilutedShares())).at(date) != nil
}

// available 是一个在某天申报后才能看到的数值。
type available struct {
	filed, end string
	value      float64
}

// asOf 按申报日顺序扫描，返回在 date 当天能看到的、截止日最新的数值。entries 须按申报日升序，dates 须升序。
type asOf struct {
	entries []available
	next    int
	best    *available
}

func newAsOf(entries []available) *asOf {
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].filed < entries[j].filed })
	return &asOf{entries: entries}
}

func (a *asOf) at(date string) *available {
	for a.next < len(a.entries) && a.entries[a.next].filed <= date {
		entry := a.entries[a.next]
		// 后来的申报重述了较早的报告期时，不能把"最新"退回到较早的期间。
		if a.best == nil || entry.end >= a.best.end {
			a.best = &entry
		}
		a.next++
	}
	return a.best
}

// ttmEntries 把季度数整理成滚动四个季度的合计：每个季度和前三个季度连续（相隔约 3 个月）且都有数值时才有合计，
// 申报日取四个季度中最晚的。periods 须按截止日升序。
func ttmEntries(periods []edgar.Period, key string) []available {
	entries := []available{}
	for i := 3; i < len(periods); i++ {
		sum, filed, ok := 0.0, "", true
		for j := i - 3; j <= i; j++ {
			value := periods[j].Values[key]
			if value == nil || periods[j].Filed[key] == "" || (j > i-3 && !isQuarterGap(periods[j-1].End, periods[j].End)) {
				ok = false
				break
			}
			sum += *value
			filed = max(filed, periods[j].Filed[key])
		}
		if ok {
			entries = append(entries, available{filed, periods[i].End, sum})
		}
	}
	return entries
}

func isQuarterGap(a, b string) bool {
	x, err1 := time.Parse(time.DateOnly, a)
	y, err2 := time.Parse(time.DateOnly, b)
	d := y.Sub(x).Hours() / 24
	return err1 == nil && err2 == nil && d >= 80 && d <= 100
}

// pointEntries 取时点数（比如股东权益）。
func pointEntries(periods []edgar.Period, key string) []available {
	entries := []available{}
	for _, p := range periods {
		if value := p.Values[key]; value != nil && p.Filed[key] != "" {
			entries = append(entries, available{p.Filed[key], p.End, *value})
		}
	}
	return entries
}

func ascending(periods []edgar.Period) []edgar.Period {
	result := make([]edgar.Period, len(periods))
	for i, p := range periods {
		result[len(periods)-1-i] = p
	}
	return result
}

// shareSource 是股数的来源。
type shareSource int

const (
	fromCover    shareSource = iota // companyfacts 里的封面股数，多类股票直接相加
	fromClasses                     // 申报封面页按类别列出的股数，已折算成所查这类股票
	fromWeighted                    // 单季稀释加权股数
)

// sharePoint 是一次申报的股数。since 之后发生的拆股还没有反映在 shares 里：封面股数从统计日算起；
// 加权股数从申报日算起，因为申报前发生的拆股已经追溯调整。
type sharePoint struct {
	end, since, filed string
	shares            float64
	classes           int // 封面列出的普通股类别数，加权股数为 0
	source            shareSource
}

func coverShares(list []edgar.SharePoint) []sharePoint {
	points := make([]sharePoint, 0, len(list))
	for _, p := range list {
		points = append(points, sharePoint{p.Date, p.Date, p.Filed, p.Shares, p.Classes, fromCover})
	}
	return points
}

func weightedShares(list []edgar.SharePoint) []sharePoint {
	points := make([]sharePoint, 0, len(list))
	for _, p := range list {
		points = append(points, sharePoint{p.Date, p.Filed, p.Filed, p.Shares, 0, fromWeighted})
	}
	return points
}

// symbolKey 去掉交易代码里的分隔符，BRK.B、BRK-B、BRK/B 都是 BRKB。
func symbolKey(symbol string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, strings.ToUpper(symbol))
}

// classShares 把申报封面页按类别列出的股数折算成所查这类股票（code）的股数：
// 股数 = 这类股票的股数 + w × 其他类别股数之和。各类别之间的折算比例不在封面上（比如伯克希尔 1 股 A 折 1500 股 B，
// Visa 的 B、C 类按不同比例折成 A 类），w 用最近一次申报和新浪的当前股数 current（已按所查这类股票折算）解出，
// 历史上各类别的构成变化时会有误差。所查这类股票按封面上的交易代码识别，2019 年以前的封面没有交易代码，
// 按同一个类别成员对应。识别不出、没有当前股数或解出的 w 不是正数时返回 nil 和原因。
// 新浪的当前股数已经包含最近一次申报之后的拆股，解 w 之前先按 splits 还原到那次申报的统计日。
func classShares(list []edgar.ClassShares, code string, current float64, splits []split) ([]sharePoint, string) {
	key := symbolKey(code)
	member, found := "", false
	for _, p := range list {
		for _, c := range p.Classes {
			if c.Symbol != "" && symbolKey(c.Symbol) == key {
				member, found = c.Member, true
			}
		}
	}
	if !found {
		return nil, ""
	}
	type part struct{ own, others float64 }
	parts := make([]part, len(list))
	for i, p := range list {
		for _, c := range p.Classes {
			if c.Member == member {
				parts[i].own = c.Shares
			} else {
				parts[i].others += c.Shares
			}
		}
	}
	w := 0.0
	for i := len(list) - 1; i >= 0; i-- {
		if parts[i].own > 0 {
			if parts[i].others > 0 {
				if current <= 0 {
					return nil, "没有新浪的当前股本，无法把其他类别的股数折算成所查这类股票"
				}
				atCover := current
				for _, s := range splits {
					if s.date > list[i].Date {
						atCover /= s.factor
					}
				}
				if w = (atCover - parts[i].own) / parts[i].others; w <= 0 {
					return nil, fmt.Sprintf("新浪的当前股本（%.0f）不大于申报封面上这类股票的股数（%.0f），可能只统计了这一类，无法按类别折算", atCover, parts[i].own)
				}
			}
			break
		}
	}
	points := []sharePoint{}
	for i, p := range list {
		if parts[i].own <= 0 || p.Date == "" {
			continue
		}
		points = append(points, sharePoint{p.Date, p.Date, p.Filed, parts[i].own + w*parts[i].others, len(p.Classes), fromClasses})
	}
	return points, ""
}

// ownClassShares 返回申报封面页上所查这类股票自身的股数，不折算其他类别，只用来核对拆股：
// 折算比例要用拆股之后的当前股本解出，识别拆股时还不能用折算后的股数。
func ownClassShares(list []edgar.ClassShares, code string) []sharePoint {
	member := classMember(list, code)
	points := []sharePoint{}
	for _, p := range list {
		for _, c := range p.Classes {
			if member != "" && c.Member == member && c.Shares > 0 && p.Date != "" {
				points = append(points, sharePoint{p.Date, p.Date, p.Filed, c.Shares, len(p.Classes), fromClasses})
			}
		}
	}
	return points
}

// missingAnnualEPS 判断 since 之后的年报是否缺稀释每股收益或稀释股数。
func missingAnnualEPS(facts *edgar.Facts, since string) bool {
	for _, p := range facts.Build(edgar.Income, false, 0).Periods {
		if p.End >= since && (p.Values["eps_diluted"] == nil || p.Values["diluted_shares"] == nil) {
			return true
		}
	}
	return false
}

// classMember 按封面上的交易代码找到所查这类股票（code）的类别成员，比如 us-gaap_CommonClassBMember；找不到时为空。
func classMember(list []edgar.ClassShares, code string) string {
	key, member := symbolKey(code), ""
	for _, p := range list {
		for _, c := range p.Classes {
			if c.Symbol != "" && symbolKey(c.Symbol) == key {
				member = c.Member
			}
		}
	}
	return member
}

// classLetter 取类别成员名里的类别代号，比如 CommonClassBMember、EquivalentClassBMember 都是 B，CommonClassB1Member 是 B1。
var classLetter = regexp.MustCompile(`Class([A-Z][0-9]*)Member$`)

// classEarningsAt 返回截止日为 end、所查这类股票（member）的每股收益和稀释股数。利润表的类别成员可能和封面不同
// （伯克希尔封面是 CommonClassBMember，利润表是 EquivalentClassBMember），成员相同的优先，没有时按类别代号对应；
// 同一年有多份年报时用最新申报的，同一份里有多个候选时取第一个（list 的顺序固定，见 edgar.ClassEarnings）。
func classEarningsAt(list []edgar.ClassEarnings, member, end string) (edgar.ClassEarnings, bool) {
	if member == "" {
		return edgar.ClassEarnings{}, false
	}
	letter := classLetter.FindStringSubmatch(member)
	var best edgar.ClassEarnings
	bestRank := 0 // 2 是成员相同，1 是类别代号相同
	for _, e := range list {
		if e.End != end {
			continue
		}
		rank := 0
		if e.Member == member {
			rank = 2
		} else if m := classLetter.FindStringSubmatch(e.Member); letter != nil && m != nil && m[1] == letter[1] {
			rank = 1
		}
		if rank > bestRank || (rank > 0 && rank == bestRank && e.Filed > best.Filed) {
			best, bestRank = e, rank
		}
	}
	return best, bestRank > 0
}

// shareAsOf 和 asOf 一样按申报日扫描，返回 date 当天能看到的、统计日最新的股数。
type shareAsOf struct {
	points []sharePoint
	next   int
	best   *sharePoint
}

func newShareAsOf(points []sharePoint) *shareAsOf {
	sorted := append([]sharePoint(nil), points...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].filed < sorted[j].filed })
	return &shareAsOf{points: sorted}
}

func (a *shareAsOf) at(date string) *sharePoint {
	for a.next < len(a.points) && a.points[a.next].filed <= date {
		p := a.points[a.next]
		if a.best == nil || p.end >= a.best.end {
			a.best = &p
		}
		a.next++
	}
	return a.best
}

// usShares 选每天用的股数：优先用封面股数；封面股数超过 15 个月没有更新时（比如伯克希尔、谷歌、Meta
// 只按股票类别申报，companyfacts 里没有），依次改用申报封面页按类别列出的股数、最近的单季稀释加权股数；
// 都没有时返回 nil。
type usShares struct{ sources []*shareAsOf }

func newUSShares(sources ...[]sharePoint) *usShares {
	u := &usShares{}
	for _, points := range sources {
		u.sources = append(u.sources, newShareAsOf(points))
	}
	return u
}

func (u *usShares) at(date string) *sharePoint {
	stale := monthsBefore(date, 15)
	var found *sharePoint
	// 每个来源都要扫描到 date，后面的日期才能接着用。
	for _, source := range u.sources {
		if p := source.at(date); found == nil && p != nil && p.end >= stale {
			found = p
		}
	}
	return found
}

// adjusted 返回 date 当天按 p 之后的拆股调整后的股数。
func (p *sharePoint) adjusted(date string, splits []split) float64 {
	shares := p.shares
	for _, s := range splits {
		if s.date > p.since && s.date <= date {
			shares *= s.factor
		}
	}
	return shares
}

// split 是一次拆股或合股：date 当天起，股数乘以 factor。
type split struct {
	date   string
	factor float64
}

// detectSplits 识别拆股，规则见 usstock.DetectSplits；sources 里每个来源的股数从 since 那天起可用。
func detectSplits(bars []*sina.Bar, sources [][]sharePoint, current float64) []split {
	converted := make([][]usstock.SharePoint, 0, len(sources))
	for _, points := range sources {
		list := make([]usstock.SharePoint, 0, len(points))
		for _, p := range points {
			list = append(list, usstock.SharePoint{Since: p.since, Shares: p.shares})
		}
		converted = append(converted, list)
	}
	splits := []split{}
	for _, s := range usstock.DetectSplits(bars, converted, current) {
		splits = append(splits, split{s.Date, s.Factor})
	}
	return splits
}

// computeUS 用 XBRL 数据和日线构造估值序列，交给 Compute 计算分位、PEG、格雷厄姆数、DCF 和规则评估。
// current 是新浪的当前股数，没有时为 0；covers 是申报封面页按类别列出的股数，earnings 是 10-K 利润表按类别列出的每股收益和稀释股数，
// 没有读取时为 nil。
// in 是国债收益率，年报现金流由 computeUS 从 XBRL 整理。
func computeUS(code, industry, sic string, facts *edgar.Facts, covers []edgar.ClassShares, earnings []edgar.ClassEarnings, bars []*sina.Bar, current float64, params DCFParams, in DCFInputs, now time.Time) (*Result, error) {
	if len(bars) == 0 {
		return nil, ErrNoData
	}
	income := ascending(facts.Build(edgar.Income, true, 0).Periods)
	balance := ascending(facts.Build(edgar.Balance, true, 0).Periods)
	profit := newAsOf(ttmEntries(income, "net_income"))
	revenue := newAsOf(ttmEntries(income, "revenue"))
	// 股息率和 A 股一样用最近一个完整财年：季度划分会让最近四个季度包含 5 次派息（比如可口可乐 53 周的财年）。
	annualCashPeriods := facts.Build(edgar.CashFlow, false, 0).Periods
	dividends := newAsOf(pointEntries(annualCashPeriods, "dividends"))
	// 最近申报的财年没有支付股息时（比如停止分红），股息率是 0，不能一直沿用更早财年的股息。
	fiscalYears := newAsOf(pointEntries(annualCashPeriods, "operating_cash_flow"))
	equity := newAsOf(pointEntries(balance, "equity"))
	cover, weighted := coverShares(facts.SharesOutstanding()), weightedShares(facts.WeightedDilutedShares())
	// 先用不需要折算的股数识别拆股，再用拆股前的当前股本解类别折算比例。
	splits := detectSplits(bars, [][]sharePoint{cover, weighted, ownClassShares(covers, code)}, current)
	classes, classNote := classShares(covers, code, current, splits)
	scale, scaleSource := 1.0, shareSource(-1)
	var sharesAt *usShares
	sharesNote := ""
	if len(classes) > 0 {
		// 能按类别折算时整段历史只用折算后的股数：其他来源是各类别直接相加或按 A 股折算的，口径不同，混用会让估值序列跳变；
		// 缺少封面股数的日子不计算。
		sharesAt = newUSShares(classes)
		sharesNote = "股数按申报封面上各类别的股数折算成所查这类股票，折算比例由新浪的当前股本推算，历史上各类别构成变化时有误差。"
	} else {
		// 多类普通股按不同比例折算时（比如伯克希尔 1 股 A 折 1500 股 B），封面股数直接相加没有意义，加权股数按 A 股折算；
		// 最后一天用的股数和新浪的当前股数（按所查这类股票折算）相差超过 25% 时，同一来源的股数都按新浪校准。
		// 只有一类普通股的封面股数不校准。
		if last := newUSShares(cover, weighted).at(bars[len(bars)-1].Date); last != nil && current > 0 &&
			!(last.source == fromCover && last.classes == 1) {
			if latest := last.adjusted(bars[len(bars)-1].Date, splits); math.Abs(latest/current-1) > 0.25 {
				scale, scaleSource = current/latest, last.source
			}
		}
		sharesAt = newUSShares(cover, weighted)
	}

	if strings.HasPrefix(sic, "6") && len(sic) == 4 && sic < "6800" {
		industry += "（金融业）"
	}
	since := now.AddDate(-usHistoryYears, 0, 0).Format(time.DateOnly)
	points := []*eastmoney.ValuationPoint{}
	yields := []float64{}
	yieldSince := ""
	var lastDividend *available
	for _, bar := range bars {
		date := bar.Date
		p, rv, dv, eq, sh := profit.at(date), revenue.at(date), dividends.at(date), equity.at(date), sharesAt.at(date)
		if fy := fiscalYears.at(date); fy != nil && dv != nil && fy.end > dv.end {
			dv = &available{fy.filed, fy.end, 0}
		}
		if date < since || sh == nil || bar.Close <= 0 {
			continue
		}
		// 申报之后发生的拆股，在下一次申报前按比例调整。
		shares := sh.adjusted(date, splits)
		if sh.source == scaleSource {
			shares *= scale
		}
		marketCap := bar.Close * shares
		point := &eastmoney.ValuationPoint{Date: date, Name: facts.Name, Board: industry, Close: bar.Close, MarketCap: marketCap, Shares: shares}
		if p != nil && p.value != 0 {
			point.PE = ptr(marketCap / p.value)
		}
		if eq != nil && eq.value != 0 {
			point.PB = ptr(marketCap / eq.value)
		}
		if rv != nil && rv.value > 0 {
			point.PS = ptr(marketCap / rv.value)
		}
		points = append(points, point)
		lastDividend = dv
		if dv != nil && dv.value > 0 {
			yields = append(yields, dv.value/marketCap*100)
			if yieldSince == "" {
				yieldSince = date
			}
		}
	}
	if len(points) == 0 || points[len(points)-1].Date != bars[len(bars)-1].Date {
		if classNote != "" {
			return nil, fmt.Errorf("%w；%s", ErrStaleShares, classNote)
		}
		return nil, ErrStaleShares
	}

	annualIncome := facts.Build(edgar.Income, false, 0).Periods
	annualBalance := map[string]edgar.Period{}
	for _, p := range facts.Build(edgar.Balance, false, 0).Periods {
		annualBalance[p.End] = p
	}
	annualCash := map[string]edgar.Period{}
	for _, p := range annualCashPeriods {
		annualCash[p.End] = p
	}
	reports := []*eastmoney.PerformanceReport{}
	years := []DividendYear{}
	member, fromEarnings := classMember(covers, code), false
	for _, p := range annualIncome {
		eps, dilutedShares := p.Values["eps_diluted"], p.Values["diluted_shares"]
		// 只按类别申报每股收益和稀释股数的公司（比如伯克希尔、Visa），两项都用 10-K 利润表上所查这类股票的数，同一行口径一致。
		// 这类股票的股数是折算后的（每股收益 × 股数 ≈ 归母净利润，比如 Visa 的 A 类、伯克希尔的等值 B 股）时，才用于每股净资产和每股分红；
		// 各类只列自己股数的公司，用全公司的权益除以一类的股数会偏大，留空。
		if eps == nil || dilutedShares == nil {
			if e, ok := classEarningsAt(earnings, member, p.End); ok {
				eps, dilutedShares = ptr(e.EPS), nil
				if profit := p.Values["net_income"]; profit != nil && *profit != 0 && math.Abs(e.EPS*e.Shares / *profit - 1) <= 0.1 {
					dilutedShares = ptr(e.Shares)
				}
				fromEarnings = true
			}
		}
		report := &eastmoney.PerformanceReport{Date: fmt.Sprintf("%d%s", p.FiscalYear, p.End[4:]), Annual: true,
			EPS: eps, Revenue: p.Values["revenue"], Profit: p.Values["net_income"]}
		equity := annualBalance[p.End].Values["equity"]
		if equity != nil && *equity != 0 {
			if shares := dilutedShares; shares != nil && *shares > 0 {
				report.BPS = ptr(*equity / *shares)
			}
			if profit := p.Values["net_income"]; profit != nil && *equity > 0 {
				report.ROE = ptr(*profit / *equity * 100)
			}
		}
		reports = append(reports, report)
		paid := annualCash[p.End].Values["dividends"]
		if paid == nil || *paid <= 0 {
			continue
		}
		year := DividendYear{Year: strconv.Itoa(p.FiscalYear), EPS: eps}
		if dps := p.Values["dps"]; dps != nil && *dps > 0 {
			year.PerShare = *dps
		} else if shares := dilutedShares; shares != nil && *shares > 0 {
			year.PerShare = *paid / *shares
		}
		if profit := p.Values["net_income"]; profit != nil && *profit > 0 {
			year.Payout = ptr(*paid / *profit * 100)
		}
		years = append(years, year)
	}

	in.CashFlows, in.CashFlowsNote = usCashFlows(annualIncome, annualCash), "SEC 数据中没有年报现金流量表"
	result := ComputeWith(points, reports, params, in)
	result.Code = code
	result.Currency = "USD"
	// 年报的报告期按财年编号拼成，非自然年财年（比如截至次年 1 月）的实际截止日以 SEC 申报为准。
	ends := map[string]string{}
	for _, p := range annualIncome {
		ends[strconv.Itoa(p.FiscalYear)] = p.End
	}
	for i := range result.Annuals {
		if end := ends[result.Annuals[i].Year]; end != "" {
			result.Annuals[i].End = end
		}
	}
	result.ProfitTTMEnd = ""
	if p := profit.at(bars[len(bars)-1].Date); p != nil && result.ProfitTTM != nil {
		result.ProfitTTMEnd = p.end
	}
	result.Disclaimer = "美股估值由 SEC XBRL 财务数据和新浪不复权日线计算：市值 = 收盘价 × 当时申报的流通股数（封面股数；只按类别申报时从申报封面页读取各类股数，按新浪的当前股数折算成所查这类股票；都没有时用季度稀释加权股数；拆股后按比例调整），PE、PS 用最近四个季度，PB 用最近一期股东权益，股息率用最近一个完整财年支付的现金股息，都只用当天之前已经申报的数值；报告期后来被重述时，历史估值也用重述后的数字。" + result.Disclaimer
	result.PeersNote = "美股暂无同行业对比，规则汇总未计入行业规则"
	result.SharesNote = sharesNote
	if fromEarnings {
		result.SharesNote += "公司只按类别申报每股收益和稀释股数，年报的每股收益用 10-K 利润表上所查这类股票的稀释每股收益；这类股票的稀释加权股数是折算后的数时，每股净资产也用它计算，否则留空。"
	}
	result.Dividends, result.DividendsNote = usDividends(years, lastDividend, result, yields, yieldSince, annualCash)
	// 股息率规则依赖分红数据，Compute 时还没有，补上后重新汇总。
	if result.Dividends != nil {
		if signal, ok := dividendSignal(result.Dividends); ok {
			result.Signals = append(result.Signals, signal)
			result.Assessment = assess(result.Signals)
		}
	}
	return result, nil
}

// usDividends 汇总美股分红：股息率 = 最近一个完整财年支付的现金股息 ÷ 市值，不受拆股影响；
// 每股股息取年报披露的每股宣告股息，没有时用支付总额除以稀释股数。
func usDividends(years []DividendYear, latest *available, r *Result, yields []float64, since string, annualCash map[string]edgar.Period) (*Dividends, string) {
	hasHistory := false
	for _, p := range annualCash {
		if p.Values["dividends"] != nil {
			hasHistory = true
		}
	}
	if !hasHistory && latest == nil {
		return nil, "SEC 数据中没有现金股息记录，可能不分红"
	}
	d := &Dividends{Years: years, Pending: []PendingDividend{}, Mismatches: []DividendMismatch{}}
	// 财年和连续分红从最近申报的财年算起：最近财年没有分红时连续分红为 0。
	if latest != nil {
		if p, ok := annualCash[latest.end]; ok {
			d.FiscalYear = strconv.Itoa(p.FiscalYear)
		}
	}
	if len(years) > 0 && years[0].Year == d.FiscalYear {
		d.ConsecutiveYears = consecutiveYears(years)
	}
	if r.MarketCap > 0 {
		paid := 0.0
		if latest != nil {
			paid = latest.value
		}
		d.Yield = ptr(paid / r.MarketCap * 100)
		if r.Shares > 0 {
			d.PerShare = paid / r.Shares
		}
		// 近 5 个完整财年平均支付的股息对应的股息率，没有分红的财年算 0。
		ends := make([]string, 0, len(annualCash))
		for end := range annualCash {
			ends = append(ends, end)
		}
		sort.Sort(sort.Reverse(sort.StringSlice(ends)))
		if len(ends) >= 5 {
			total := 0.0
			for _, end := range ends[:5] {
				if value := annualCash[end].Values["dividends"]; value != nil {
					total += *value
				}
			}
			d.Average5Y = ptr(total / 5 / r.MarketCap * 100)
		}
	}
	if len(yields) > 0 {
		d.History = buildHistory(yields, since, d.Yield)
	}
	return d, ""
}

// usCashFlows 整理最近 3 个财年的归母净利润、折旧摊销、资本支出和经营活动现金流，按财年降序。annualIncome 按报告期降序。
func usCashFlows(annualIncome []edgar.Period, annualCash map[string]edgar.Period) []CashFlowYear {
	years := []CashFlowYear{}
	for _, p := range annualIncome {
		if len(years) >= dcfAverageYears {
			break
		}
		cash := annualCash[p.End].Values
		years = append(years, CashFlowYear{Year: strconv.Itoa(p.FiscalYear), NetProfit: p.Values["net_income"],
			DA: cash["depreciation"], Capex: cash["capex"], OCF: cash["operating_cash_flow"]})
	}
	return years
}
