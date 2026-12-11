package valuation

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alwqx/sec/provider/cninfo"
	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/forex"
	"github.com/alwqx/sec/provider/fred"
	"github.com/alwqx/sec/provider/history"
	"github.com/alwqx/sec/provider/hkma"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/types"
	"github.com/alwqx/sec/utils"
)

const (
	// hkHistoryYears 是港股历史估值分位的默认窗口（近 10 年）。
	hkHistoryYears = 10
	// hkMinPercentileSamples 是港股计算历史分位的最少样本交易日数（约 3 年，港股每年约 245 个交易日）。
	hkMinPercentileSamples = 720
	// hkFXMaxGapDays 是交易日向前匹配汇率观测值的最大日历天差（HKMA 月报日度数据滞后约 1 个月）。
	hkFXMaxGapDays = 60
	// hkMaxAnnPages 是从巨潮查询业绩公告的最大页数（每页 30 条，5 页足够覆盖 10 年以上的季报/中报/年报）。
	hkMaxAnnPages = 5
	// hkPendingNoticeMonths 是无除净日分红公告纳入「待除净」列表的最大公告时效窗口（月）。
	hkPendingNoticeMonths = 12
	// hkFinalDivCloseMonths 是年报期末后判定该财年末期派息窗口已结束的月数。
	hkFinalDivCloseMonths = 8
)

var hkExCodeRe = regexp.MustCompile(`^HK\d{5}$`)

// hkCode 判断是不是 HK00700 这样的 5 位港股代码。
func hkCode(exCode string) bool {
	return hkExCodeRe.MatchString(strings.ToUpper(strings.TrimSpace(exCode)))
}

// hkFXPoint 是一条汇率观测值（1 单位列报币种 = Rate 港元）。
type hkFXPoint struct {
	Date string // YYYY-MM-DD
	Rate float64
}

// hkFXSeries 是某种币种兑港元按日期升序的汇率序列。
type hkFXSeries struct {
	Source string
	Points []hkFXPoint
}

// at 返回不晚于 date（且相隔不超过 hkFXMaxGapDays 天）的最新汇率。
func (s *hkFXSeries) at(date string) (float64, bool) {
	if s == nil || len(s.Points) == 0 {
		return 0, false
	}
	idx := sort.Search(len(s.Points), func(i int) bool { return s.Points[i].Date > date }) - 1
	if idx < 0 {
		return 0, false
	}
	if daysBetween(s.Points[idx].Date, date) > hkFXMaxGapDays {
		return 0, false
	}
	return s.Points[idx].Rate, true
}

// latest 返回最新一条汇率。
func (s *hkFXSeries) latest() (float64, bool) {
	if s == nil || len(s.Points) == 0 {
		return 0, false
	}
	return s.Points[len(s.Points)-1].Rate, true
}

// AnalyzeHK 的上游请求函数，测试时替换。
var (
	getHKFinancials   = eastmoney.GetHKFinancials
	getHKDividends    = eastmoney.GetHKDividends
	getHKValuation    = eastmoney.GetHKValuation
	getHKProfile      = eastmoney.GetHKProfile
	getHKQuoteHistory = history.Get
	getHKFallbackBars = fetchHKTencentDailyBars
	getHKQuoteProfile = sina.Profile
	getHKResultsAnns  = fetchHKResultsAnns
	getHKFXToHKD      = fetchHKFXToHKD
	hkNow             = time.Now
)

// AnalyzeHK 计算港股估值：
// 当前 PE、PB 来自东方财富港股行情（GetHKValuation）；历史 PE、PB 按每股口径由原币财报、不复权日线和汇率计算，
// 股息率按过去 12 个月除净的每股现金分红（港元）÷ 不复权收盘价计算。
// 金融机构（银行、保险）只给 PB 和股息率，不做 DCF；美元列报、US GAAP 和亏损公司暂不做 DCF；样本少于 3 年不给分位。
func AnalyzeHK(ctx context.Context, exCode string, params DCFParams) (*Result, error) {
	code := strings.ToUpper(strings.TrimSpace(exCode))
	if !hkCode(code) {
		return nil, ErrNoData
	}
	code5 := code[2:]
	now := hkNow()
	since := now.AddDate(-hkHistoryYears, 0, 0).Format("20060102")
	end := now.Format("20060102")

	var (
		fin       *eastmoney.HKFinancials
		hist      *history.Result
		dividends []*eastmoney.HKDividend
		curPE     *float64
		curPB     *float64
		hkProfile *eastmoney.HKProfile
		sinaProf  *sina.CorpProfile
		annItems  []hkResultAnn
		finErr    error
		histErr   error
		divErr    error
		valErr    error
		wg        sync.WaitGroup
	)
	wg.Add(6)
	go func() {
		defer wg.Done()
		finErr = utils.Recover(ctx, "eastmoney.GetHKFinancials", func() error {
			var err error
			fin, err = getHKFinancials(ctx, &eastmoney.HKFinancialsReq{
				Code:       code5,
				Statements: []eastmoney.HKStatement{eastmoney.HKIncome, eastmoney.HKBalance},
				Limit:      52,
			})
			return err
		})
	}()
	go func() {
		defer wg.Done()
		histErr = utils.Recover(ctx, "history.Get(HK)", func() error {
			var err error
			hist, err = getHKQuoteHistory(ctx, &eastmoney.GetQuoteHistoryReq{
				Code:       code5,
				MarketCode: int(eastmoney.MarketTypeHK),
				Freq:       eastmoney.FreqDay,
				FQT:        eastmoney.QuoteFQTDefault,
				Begin:      since,
				End:        end,
			})
			needFallback := err != nil && !errors.Is(err, eastmoney.ErrNoData)
			if err == nil && (hist == nil || len(cleanHKBars(hist.Quotes, now)) == 0) {
				needFallback = true
			}
			if needFallback && ctx.Err() == nil && getHKFallbackBars != nil {
				slog.WarnContext(ctx, "东方财富港股日线不可用或无有效收盘价，改用腾讯行情备用日线", "code", code, "error", err)
				fbQuotes, fbErr := getHKFallbackBars(ctx, code5, now.AddDate(-hkHistoryYears, 0, 0), now)
				if fbErr == nil && len(cleanHKBars(fbQuotes, now)) > 0 {
					hist = &history.Result{Quotes: fbQuotes}
					return nil
				}
				if err != nil && fbErr != nil {
					return fmt.Errorf("东方财富: %w；腾讯备用: %w", err, fbErr)
				}
			}
			return err
		})
	}()
	go func() {
		defer wg.Done()
		divErr = utils.Recover(ctx, "eastmoney.GetHKDividends", func() error {
			var err error
			dividends, err = getHKDividends(ctx, code5)
			return err
		})
	}()
	go func() {
		defer wg.Done()
		valErr = utils.Recover(ctx, "eastmoney.GetHKValuation", func() error {
			var err error
			curPE, curPB, err = getHKValuation(ctx, code5)
			return err
		})
	}()
	go func() {
		defer wg.Done()
		// 公司资料和新浪行情只用于补充行业名和总市值，失败不阻塞估值。
		_ = utils.Recover(ctx, "eastmoney.GetHKProfile", func() error {
			var err error
			hkProfile, err = getHKProfile(ctx, code5)
			return err
		})
		_ = utils.Recover(ctx, "sina.Profile(HK)", func() error {
			var err error
			sinaProf, err = getHKQuoteProfile(ctx, &types.InfoOptions{Code: code5, ExCode: code})
			return err
		})
	}()
	go func() {
		defer wg.Done()
		// 巨潮业绩公告日用于点位切换，获取失败时退回报告期末后 3 个月近似。
		_ = utils.Recover(ctx, "cninfo.HKResultsAnns", func() error {
			var err error
			annItems, err = getHKResultsAnns(ctx, code5, now.AddDate(-hkHistoryYears-1, 0, 0).Format(time.DateOnly), now.Format(time.DateOnly))
			return err
		})
	}()
	wg.Wait()

	if errors.Is(finErr, eastmoney.ErrHKNoFinancials) {
		return nil, ErrNoData
	}
	if finErr != nil {
		return nil, fmt.Errorf("获取港股财务报表失败: %w", finErr)
	}
	if errors.Is(histErr, eastmoney.ErrNoData) {
		return nil, ErrNoData
	}
	if histErr != nil {
		return nil, fmt.Errorf("获取港股历史行情失败: %w", histErr)
	}
	if hist == nil {
		return nil, ErrNoData
	}
	bars := cleanHKBars(hist.Quotes, now)
	if len(bars) == 0 {
		return nil, ErrNoData
	}
	if valErr != nil {
		slog.WarnContext(ctx, "获取港股当前 PE/PB 失败，将使用财报与收盘价推算", "code", code, "error", valErr)
	}

	// 收集需要换算成港元的币种。
	currencies := collectHKCurrencies(fin, dividends)
	fxMap := map[string]*hkFXSeries{}
	fxBegin := now.AddDate(-hkHistoryYears-2, 0, 0).Format("20060102")
	var fxMu sync.Mutex
	var fxErrs []error
	var fxWG sync.WaitGroup
	for _, ccy := range currencies {
		if ccy == "" || ccy == "HKD" {
			continue
		}
		fxWG.Add(1)
		go func(currency string) {
			defer fxWG.Done()
			var series *hkFXSeries
			err := utils.Recover(ctx, "hk.FX("+currency+")", func() error {
				var err error
				series, err = getHKFXToHKD(ctx, currency, fxBegin, end)
				return err
			})
			fxMu.Lock()
			defer fxMu.Unlock()
			if err != nil {
				fxErrs = append(fxErrs, fmt.Errorf("%s/HKD: %w", currency, err))
				return
			}
			fxMap[currency] = series
		}(ccy)
	}
	fxWG.Wait()
	if len(fxErrs) > 0 && fin.Currency != "HKD" && fxMap[fin.Currency] == nil {
		return nil, fmt.Errorf("获取汇率失败: %w", errors.Join(fxErrs...))
	}

	industry := ""
	if hkProfile != nil && hkProfile.Industry != "" {
		industry = hkProfile.Industry
	}
	if industry == "" {
		industry = hkOrgTypeLabel(fin.OrgType)
	}
	marketCap := 0.0
	if sinaProf != nil && sinaProf.MarketCap > 0 {
		marketCap = sinaProf.MarketCap
	}

	return computeHK(code, industry, fin, bars, dividends, divErr, curPE, curPB, marketCap, annItems, fxMap, params, now)
}

func collectHKCurrencies(fin *eastmoney.HKFinancials, dividends []*eastmoney.HKDividend) []string {
	seen := map[string]bool{}
	add := func(c string) {
		c = strings.ToUpper(strings.TrimSpace(c))
		if c != "" && c != "HKD" {
			seen[c] = true
		}
	}
	if fin != nil {
		add(fin.Currency)
		for _, stmt := range fin.Statements {
			for _, p := range stmt.Periods {
				add(p.Currency)
			}
		}
	}
	for _, d := range dividends {
		if d != nil && d.HKDAmount == nil && d.Amount != nil && d.Currency != "" {
			add(d.Currency)
		}
	}
	out := make([]string, 0, len(seen))
	for c := range seen {
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}

func hkOrgTypeLabel(orgType string) string {
	switch orgType {
	case "bank":
		return "银行"
	case "insurance":
		return "保险"
	case "financial":
		return "其他金融"
	default:
		return ""
	}
}

func isHKFinancial(orgType string) bool {
	return orgType == "bank" || orgType == "insurance"
}

type hkAvailable struct {
	filed    string
	end      string
	value    float64
	currency string
}

type hkAsOf struct {
	entries []hkAvailable
	next    int
	best    *hkAvailable
}

func newHKAsOf(entries []hkAvailable) *hkAsOf {
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].filed != entries[j].filed {
			return entries[i].filed < entries[j].filed
		}
		return entries[i].end < entries[j].end
	})
	return &hkAsOf{entries: entries}
}

func (a *hkAsOf) at(date string) *hkAvailable {
	for a.next < len(a.entries) && a.entries[a.next].filed <= date {
		entry := a.entries[a.next]
		if a.best == nil || entry.end >= a.best.end {
			a.best = &entry
		}
		a.next++
	}
	return a.best
}

// hkPeriodRef 标识一个待匹配公告日的报告期及其期间类型（Q1、Q6、Q9、FY）。
type hkPeriodRef struct {
	ReportDate   string
	FiscalPeriod string
}

// hkResultAnn 是一条巨潮港股业绩公告（日期与标题）。
type hkResultAnn struct {
	Date  string // YYYY-MM-DD
	Title string // 剥离 <em> 后的公告标题；为空时不按标题过滤期间类型
}

// hkMaxAnnLagDays 返回不同类型港股财报在报告期末后的最大合理业绩公告滞后天数：
// 季报通常在 1–2 个月内发布（不超过 75 天，避免跨入下一期），中报法定期限 2–3 个月（95 天），年报法定期限 3 个月（允许延期至 125 天）。
func hkMaxAnnLagDays(fiscalPeriod string) int {
	switch fiscalPeriod {
	case "Q1", "Q9":
		return 75
	case "Q6":
		return 95
	case "FY":
		return 125
	default:
		return 120
	}
}

// hkAnnPeriodKind 从港股业绩公告标题识别报告期类型（FY、Q6、Q9、Q1、泛指季报 Q，或空字符串表示未指明）。
func hkAnnPeriodKind(title string) string {
	t := strings.TrimSpace(strings.NewReplacer("<em>", "", "</em>", "").Replace(title))
	if t == "" {
		return ""
	}
	// 「第四季度及全年业绩」「三月止季度及财年业绩」属于年报（FY），优先判断全年/年度/末期。
	for _, kw := range []string{"全年", "年度", "末期", "十二个月", "12个月", "财年业绩"} {
		if strings.Contains(t, kw) {
			return "FY"
		}
	}
	// 「第二季度及中期业绩」「三个月及六个月业绩」属于中报（Q6）。
	for _, kw := range []string{"中期", "半年", "六个月", "6个月"} {
		if strings.Contains(t, kw) {
			return "Q6"
		}
	}
	for _, kw := range []string{"第三季", "三季度", "九个月", "9个月", "前三季"} {
		if strings.Contains(t, kw) {
			return "Q9"
		}
	}
	for _, kw := range []string{"第一季", "一季度", "首季"} {
		if strings.Contains(t, kw) {
			return "Q1"
		}
	}
	for _, kw := range []string{"季度", "三个月", "3个月"} {
		if strings.Contains(t, kw) {
			return "Q"
		}
	}
	return ""
}

func hkTitleMatchesPeriod(title, fiscalPeriod string) bool {
	kind := hkAnnPeriodKind(title)
	if kind == "" || fiscalPeriod == "" {
		return true
	}
	if kind == "Q" {
		return fiscalPeriod == "Q1" || fiscalPeriod == "Q9"
	}
	return kind == fiscalPeriod
}

// matchHKFiledDates 按报告期末升序为每个报告期匹配业绩公告日，已消费的公告不会重复用于后续报告期；
// 匹配不到时按报告期末后 3 个月近似。返回 map[reportDate]filedDate，以及巨潮匹配期数与近似期数。
func matchHKFiledDates(periods []hkPeriodRef, anns []hkResultAnn) (map[string]string, int, int) {
	byDate := make(map[string]string, len(periods))
	uniqueDates := make([]string, 0, len(periods))
	for _, p := range periods {
		if p.ReportDate == "" {
			continue
		}
		if prev, exists := byDate[p.ReportDate]; !exists {
			byDate[p.ReportDate] = p.FiscalPeriod
			uniqueDates = append(uniqueDates, p.ReportDate)
		} else if prev == "" && p.FiscalPeriod != "" {
			byDate[p.ReportDate] = p.FiscalPeriod
		}
	}
	sort.Strings(uniqueDates)

	sortedAnns := make([]hkResultAnn, 0, len(anns))
	seenAnn := make(map[string]bool, len(anns))
	for _, a := range anns {
		if len(a.Date) != 10 {
			continue
		}
		key := a.Date + "\x00" + a.Title
		if !seenAnn[key] {
			seenAnn[key] = true
			sortedAnns = append(sortedAnns, a)
		}
	}
	sort.SliceStable(sortedAnns, func(i, j int) bool { return sortedAnns[i].Date < sortedAnns[j].Date })
	used := make([]bool, len(sortedAnns))

	result := make(map[string]string, len(uniqueDates))
	matched, approx := 0, 0
	for _, end := range uniqueDates {
		t, err := time.Parse(time.DateOnly, end)
		if err != nil {
			continue
		}
		fiscalPeriod := byDate[end]
		minDate := t.AddDate(0, 0, 10).Format(time.DateOnly)
		maxDate := t.AddDate(0, 0, hkMaxAnnLagDays(fiscalPeriod)).Format(time.DateOnly)
		startIdx := sort.Search(len(sortedAnns), func(i int) bool { return sortedAnns[i].Date >= minDate })
		picked := -1
		for i := startIdx; i < len(sortedAnns) && sortedAnns[i].Date <= maxDate; i++ {
			if used[i] || !hkTitleMatchesPeriod(sortedAnns[i].Title, fiscalPeriod) {
				continue
			}
			picked = i
			break
		}
		if picked >= 0 {
			used[picked] = true
			result[end] = sortedAnns[picked].Date
			matched++
		} else {
			result[end] = t.AddDate(0, 3, 0).Format(time.DateOnly)
			approx++
		}
	}
	return result, matched, approx
}

// cleanHKBars 过滤空指针、零日期和非正收盘价，并按日期升序排列；近 10 年窗口内无数据时退回全部有效日线。
func cleanHKBars(quotes []*eastmoney.Quote, now time.Time) []*eastmoney.Quote {
	bars := make([]*eastmoney.Quote, 0, len(quotes))
	sinceDate := now.AddDate(-hkHistoryYears, 0, 0).Format(time.DateOnly)
	validQuote := func(q *eastmoney.Quote) bool {
		return q != nil && !q.Date.IsZero() && q.Close > 0 && !math.IsNaN(q.Close) && !math.IsInf(q.Close, 0)
	}
	for _, q := range quotes {
		if validQuote(q) && q.Date.Format(time.DateOnly) >= sinceDate {
			bars = append(bars, q)
		}
	}
	if len(bars) == 0 {
		for _, q := range quotes {
			if validQuote(q) {
				bars = append(bars, q)
			}
		}
	}
	sort.Slice(bars, func(i, j int) bool { return bars[i].Date.Before(bars[j].Date) })
	return bars
}

func fxRateAt(fxMap map[string]*hkFXSeries, currency, date string) (float64, bool) {
	if currency == "" || currency == "HKD" {
		return 1, true
	}
	series := fxMap[currency]
	if series == nil {
		return 0, false
	}
	return series.at(date)
}

func computeHK(
	code, industry string,
	fin *eastmoney.HKFinancials,
	quotes []*eastmoney.Quote,
	dividends []*eastmoney.HKDividend,
	divErr error,
	curPE, curPB *float64,
	sinaMarketCap float64,
	annItems []hkResultAnn,
	fxMap map[string]*hkFXSeries,
	params DCFParams,
	now time.Time,
) (*Result, error) {
	bars := cleanHKBars(quotes, now)
	if len(bars) == 0 {
		return nil, ErrNoData
	}

	income := fin.Statement(eastmoney.HKIncome)
	balance := fin.Statement(eastmoney.HKBalance)

	// 收集全部报告期及期间类型，按报告期升序匹配业绩公告日。
	allPeriods := []hkPeriodRef{}
	fyReportDates := map[int]string{}
	if income != nil {
		for _, p := range income.Periods {
			allPeriods = append(allPeriods, hkPeriodRef{ReportDate: p.ReportDate, FiscalPeriod: p.FiscalPeriod})
			if p.FiscalPeriod == "FY" && p.FiscalYear > 0 && fyReportDates[p.FiscalYear] == "" {
				fyReportDates[p.FiscalYear] = p.ReportDate
			}
		}
	}
	if balance != nil {
		for _, p := range balance.Periods {
			allPeriods = append(allPeriods, hkPeriodRef{ReportDate: p.ReportDate, FiscalPeriod: p.FiscalPeriod})
			if p.FiscalPeriod == "FY" && p.FiscalYear > 0 && fyReportDates[p.FiscalYear] == "" {
				fyReportDates[p.FiscalYear] = p.ReportDate
			}
		}
	}
	filedDates, cninfoMatched, approxCount := matchHKFiledDates(allPeriods, annItems)

	// 计算每期隐含股本（股东应占溢利 ÷ 每股基本盈利）及 TTM 每股收益。
	impliedShares := computeHKImpliedShares(income)
	epsEntries := buildHKTTMEPSEntries(income, filedDates)
	bvpsEntries := buildHKBVPSEntries(balance, impliedShares, filedDates)

	epsAsOf := newHKAsOf(epsEntries)
	bvpsAsOf := newHKAsOf(bvpsEntries)

	financial := isHKFinancial(fin.OrgType)
	firstDate := bars[0].Date.Format(time.DateOnly)
	latestBar := bars[len(bars)-1]
	latestDate := latestBar.Date.Format(time.DateOnly)
	latestPrice := latestBar.Close

	// 整理已除净现金分红（折合港元），用于逐日滚动 12 个月股息率。
	cashDivs := buildHKCashDividends(dividends, fxMap)

	dates := make([]string, len(bars))
	pePoints := make([]*float64, len(bars))
	pbPoints := make([]*float64, len(bars))
	yields := make([]float64, 0, len(bars))
	yieldSince := ""

	for i, bar := range bars {
		date := bar.Date.Format(time.DateOnly)
		dates[i] = date
		if !financial {
			if e := epsAsOf.at(date); e != nil {
				if rate, ok := fxRateAt(fxMap, e.currency, date); ok && e.value*rate != 0 {
					pePoints[i] = ptr(bar.Close / (e.value * rate))
				}
			}
		}
		if b := bvpsAsOf.at(date); b != nil {
			if rate, ok := fxRateAt(fxMap, b.currency, date); ok && b.value*rate != 0 {
				pbPoints[i] = ptr(bar.Close / (b.value * rate))
			}
		}
		if divErr == nil {
			if sum := hkTrailing12MDividend(cashDivs, date); sum > 0 {
				yields = append(yields, sum/bar.Close*100)
				if yieldSince == "" {
					yieldSince = date
				}
			}
		}
	}

	// 确定总股本与总市值（港元）。
	latestShares := latestHKImpliedShares(income, impliedShares)
	marketCap := sinaMarketCap
	if marketCap <= 0 && latestShares > 0 {
		marketCap = latestPrice * latestShares
	}
	shares := latestShares
	if shares <= 0 && marketCap > 0 && latestPrice > 0 {
		shares = marketCap / latestPrice
	}

	r := &Result{
		Code:      code,
		Currency:  "HKD",
		Name:      fin.Name,
		Industry:  industry,
		TradeDate: latestDate,
		Price:     latestPrice,
		MarketCap: marketCap,
		Shares:    shares,
		Dates:     dates,
		Annuals:   []Annual{},
		PeersNote: "港股暂无同行业对比，规则汇总未计入行业规则",
	}

	// PE（金融机构不给 PE）。
	if financial {
		r.PE = Multiple{Note: "金融机构不适用", Series: make([]*float64, len(dates)), Scenarios: []Scenario{}}
	} else {
		rawPE := curPE
		if rawPE == nil {
			rawPE = pePoints[len(pePoints)-1]
		}
		r.PE = buildHKMultiple(dates, pePoints, latestPrice, rawPE)
	}
	// PB（所有公司都给 PB）。
	rawPB := curPB
	if rawPB == nil {
		rawPB = pbPoints[len(pbPoints)-1]
	}
	r.PB = buildHKMultiple(dates, pbPoints, latestPrice, rawPB)
	// PS 港股暂不计算。
	r.PS = Multiple{Note: "港股暂不计算", Series: make([]*float64, len(dates)), Scenarios: []Scenario{}}

	// 反推每股收益（港元）、每股净资产（港元）与 TTM 归母净利润（港元）。
	if !financial && r.PE.Raw != nil && *r.PE.Raw != 0 {
		r.EPS = ptr(r.Price / *r.PE.Raw)
		if r.Shares > 0 {
			r.ProfitTTM = ptr(*r.EPS * r.Shares)
		} else if r.MarketCap > 0 {
			r.ProfitTTM = ptr(r.MarketCap / *r.PE.Raw)
		}
	} else if !financial && income != nil && income.TTM != nil {
		if eps := income.Value(income.TTM.Values, "每股基本盈利"); eps != nil {
			if rate, ok := fxRateAt(fxMap, fin.Currency, latestDate); ok {
				r.EPS = ptr(*eps * rate)
			}
		}
		if profit := income.Value(income.TTM.Values, "股东应占溢利"); profit != nil {
			if rate, ok := fxRateAt(fxMap, fin.Currency, latestDate); ok {
				r.ProfitTTM = ptr(*profit * rate)
			}
		}
	}
	if r.ProfitTTM != nil && income != nil && income.TTM != nil {
		r.ProfitTTMEnd = income.TTM.End
	}
	if r.PB.Raw != nil && *r.PB.Raw != 0 {
		r.BVPS = ptr(r.Price / *r.PB.Raw)
	}

	// 整理年报（折合港元用于展示）与原币利润增长率（不受汇率波动干扰）。
	origAnnuals := []Annual{}
	r.Annuals, origAnnuals = buildHKAnnuals(income, balance, impliedShares, fxMap)
	if len(r.Annuals) > 0 {
		r.ROE, r.ROEYear = r.Annuals[0].ROE, r.Annuals[0].Year
	}
	r.Growth = computeGrowth(origAnnuals)
	if !financial && r.PE.Current != nil && r.Growth.Rate != nil && *r.Growth.Rate > 0 {
		r.PEG = ptr(*r.PE.Current / *r.Growth.Rate)
	}
	if !financial && r.EPS != nil && r.BVPS != nil && *r.EPS > 0 && *r.BVPS > 0 {
		r.Graham = ptr(math.Sqrt(22.5 * *r.EPS * *r.BVPS))
		if r.Price > 0 {
			r.GrahamMargin = ptr((*r.Graham/r.Price - 1) * 100)
		}
	}

	// DCF 适用边界：金融机构、非港元/非人民币列报（如美元）、US GAAP、亏损公司不做 DCF。
	r.DCF = computeHKDCF(r, fin, params)
	r.Yields = unsupportedYields(r, "港股暂不支持盈利收益率、所有者收益率与国债收益率对照")

	// 分红与股息率。
	if divErr != nil {
		r.DividendsNote = "分红数据获取失败，规则汇总未计入股息率"
	} else {
		r.Dividends, r.DividendsNote = buildHKDividendsSummary(dividends, cashDivs, r.Annuals, fyReportDates, latestPrice, firstDate, latestDate, yields, yieldSince)
	}

	// 规则汇总：金融机构只含 PB 和股息率，非金融机构含 PE、PB、PEG、格雷厄姆数和股息率。
	r.Signals = computeSignals(r)
	if r.Dividends != nil {
		if signal, ok := dividendSignal(r.Dividends); ok {
			r.Signals = append(r.Signals, signal)
		}
	}
	r.Assessment = assess(r.Signals)

	// 说明文字。
	r.Disclaimer = buildHKDisclaimer(fin, fxMap, cninfoMatched, approxCount, financial)
	return r, nil
}

func buildHKMultiple(dates []string, series []*float64, price float64, raw *float64) Multiple {
	m := Multiple{Series: make([]*float64, len(dates)), Scenarios: []Scenario{}, Raw: raw}
	valid := make([]float64, 0, len(dates))
	since := ""
	for i, v := range series {
		if v != nil && *v > 0 {
			m.Series[i] = v
			valid = append(valid, *v)
			if since == "" {
				since = dates[i]
			}
		}
	}
	if raw != nil && *raw > 0 {
		m.Current = raw
	}
	if len(valid) == 0 {
		return m
	}
	m.History = buildHistoryWithMin(valid, since, m.Current, hkMinPercentileSamples)
	if m.History.Short || m.Current == nil {
		return m
	}
	n := len(valid)
	for _, item := range []struct {
		label string
		value float64
	}{{"历史最低", valid[0]}, {"历史中位", m.History.Median}, {"历史最高", valid[n-1]}} {
		target := price * item.value / *m.Current
		m.Scenarios = append(m.Scenarios, Scenario{item.label, item.value, target, (item.value / *m.Current - 1) * 100})
	}
	return m
}

func computeHKDCF(r *Result, fin *eastmoney.HKFinancials, params DCFParams) DCF {
	params.Base = params.CashBase()
	if isHKFinancial(fin.OrgType) {
		return DCF{Params: params, Note: "金融机构（银行、保险）只参考 PB 和股息率，不做 DCF"}
	}
	if fin.Currency != "HKD" && fin.Currency != "CNY" {
		name := fin.CurrencyName
		if name == "" {
			name = fin.Currency
		}
		return DCF{Params: params, Note: fmt.Sprintf("港股 DCF 暂只支持以港元或人民币列报、按 IFRS/HKFRS 编制的公司（当前以%s列报）", name)}
	}
	if strings.Contains(fin.Standard, "美国") {
		return DCF{Params: params, Note: "港股 DCF 暂只支持按国际会计准则（IFRS）或香港会计准则（HKFRS）编制的公司（当前为美国会计准则）"}
	}
	// 港股的年报现金流和港元无风险利率暂未接入：未显式指定现金基数时回退为 profit 并注明，显式指定 owner/fcf 时不计算；国债收益率折现回退为固定折现率。
	fallbackProfit := !params.BaseExplicit && params.Base == BaseOwner
	if fallbackProfit {
		params.Base = BaseProfit
	}
	in := DCFInputs{CashFlowsNote: "港股暂不支持所有者收益和自由现金流口径", TreasuryNote: "港股暂不支持按国债收益率折现"}
	dcf := computeDCF(r, params, in)
	if fallbackProfit {
		dcf.BasePeriod = "最近四个季度（TTM，港股暂只支持 profit）"
		if dcf.Applicable {
			dcf.Note = "港股暂只支持 profit 口径，已按 TTM 归母净利润 × 70% 计算"
		} else if dcf.Note != "" {
			dcf.Note = "港股暂只支持 profit 口径；" + dcf.Note
		}
	}
	return dcf
}

// computeHKImpliedShares 由每期「股东应占溢利 ÷ 每股基本盈利」推算加权平均股本。
// 若某期中期/季度 EPS 绝对值极小导致反推股本相对最近年报偏离超过 50%，则舍弃该期反推值。
func computeHKImpliedShares(income *eastmoney.HKReport) map[string]float64 {
	out := map[string]float64{}
	if income == nil {
		return out
	}
	annualShares := map[int]float64{}
	for _, p := range income.Periods {
		if p.FiscalPeriod != "FY" {
			continue
		}
		profit := income.Value(p.Values, "股东应占溢利")
		eps := income.Value(p.Values, "每股基本盈利")
		if profit != nil && eps != nil && *eps != 0 && *profit / *eps > 0 {
			s := *profit / *eps
			out[p.ReportDate] = s
			annualShares[p.FiscalYear] = s
		}
	}
	for _, p := range income.Periods {
		if p.FiscalPeriod == "FY" {
			continue
		}
		profit := income.Value(p.Values, "股东应占溢利")
		eps := income.Value(p.Values, "每股基本盈利")
		if profit == nil || eps == nil || *eps == 0 || *profit / *eps <= 0 {
			continue
		}
		s := *profit / *eps
		// 对照同财年或上一财年年报股本，防止极小 EPS 四舍五入造成股本失真。
		ref := annualShares[p.FiscalYear]
		if ref == 0 {
			ref = annualShares[p.FiscalYear-1]
		}
		if ref > 0 && math.Abs(*eps) < 0.05 && (s > ref*1.5 || s < ref*0.5) {
			continue
		}
		out[p.ReportDate] = s
	}
	return out
}

func latestHKImpliedShares(income *eastmoney.HKReport, implied map[string]float64) float64 {
	if income == nil {
		return 0
	}
	for _, p := range income.Periods {
		if s := implied[p.ReportDate]; s > 0 {
			return s
		}
	}
	return 0
}

// buildHKTTMEPSEntries 按每期利润表构造历史 TTM 基本每股收益（原币），每条带公告日。
func buildHKTTMEPSEntries(income *eastmoney.HKReport, filedDates map[string]string) []hkAvailable {
	if income == nil {
		return nil
	}
	type fyKey struct {
		year   int
		period string
		ccy    string
	}
	byKey := map[fyKey]*float64{}
	for _, p := range income.Periods {
		if eps := income.Value(p.Values, "每股基本盈利"); eps != nil {
			byKey[fyKey{p.FiscalYear, p.FiscalPeriod, p.Currency}] = eps
		}
	}
	entries := []hkAvailable{}
	for _, p := range income.Periods {
		filed := filedDates[p.ReportDate]
		eps := income.Value(p.Values, "每股基本盈利")
		if filed == "" || eps == nil {
			continue
		}
		if p.FiscalPeriod == "FY" {
			entries = append(entries, hkAvailable{filed: filed, end: p.ReportDate, value: *eps, currency: p.Currency})
			continue
		}
		ann := byKey[fyKey{p.FiscalYear - 1, "FY", p.Currency}]
		prior := byKey[fyKey{p.FiscalYear - 1, p.FiscalPeriod, p.Currency}]
		if ann != nil && prior != nil {
			entries = append(entries, hkAvailable{filed: filed, end: p.ReportDate, value: *eps + *ann - *prior, currency: p.Currency})
		}
	}
	return entries
}

// buildHKBVPSEntries 按每期资产负债表构造历史每股净资产（原币）= 归母股东权益 ÷ 隐含股本。
func buildHKBVPSEntries(balance *eastmoney.HKReport, implied map[string]float64, filedDates map[string]string) []hkAvailable {
	if balance == nil {
		return nil
	}
	// 把有隐含股本的报告期按日期升序排列，当某期利润表缺少 EPS 时取不晚于该期的最近股本。
	shareDates := make([]string, 0, len(implied))
	for d := range implied {
		shareDates = append(shareDates, d)
	}
	sort.Strings(shareDates)
	sharesFor := func(date string) float64 {
		if s := implied[date]; s > 0 {
			return s
		}
		idx := sort.SearchStrings(shareDates, date) - 1
		if idx >= 0 {
			return implied[shareDates[idx]]
		}
		if len(shareDates) > 0 {
			return implied[shareDates[0]]
		}
		return 0
	}

	entries := []hkAvailable{}
	for _, p := range balance.Periods {
		filed := filedDates[p.ReportDate]
		eq := hkParentEquity(balance, p.Values)
		sh := sharesFor(p.ReportDate)
		if filed == "" || eq == nil || sh <= 0 {
			continue
		}
		entries = append(entries, hkAvailable{filed: filed, end: p.ReportDate, value: *eq / sh, currency: p.Currency})
	}
	return entries
}

func hkParentEquity(balance *eastmoney.HKReport, values map[string]*float64) *float64 {
	return balance.Value(values, "归属于母公司股东权益", "股东权益", "股东权益合计", "净资产")
}

func hkRevenue(income *eastmoney.HKReport, values map[string]*float64) *float64 {
	return income.Value(values, "营运收入", "营业额", "经营收入总额", "经营收入")
}

// buildHKAnnuals 返回按财年降序的年报：第一份折合港元用于展示，第二份保留原币净利润用于计算 CAGR。
func buildHKAnnuals(income, balance *eastmoney.HKReport, implied map[string]float64, fxMap map[string]*hkFXSeries) (hkdAnnuals, origAnnuals []Annual) {
	if income == nil {
		return []Annual{}, []Annual{}
	}
	balByDate := map[string]*eastmoney.HKPeriod{}
	if balance != nil {
		for _, p := range balance.Periods {
			balByDate[p.ReportDate] = p
		}
	}
	baseCcy := ""
	for _, p := range income.Periods {
		if p.FiscalPeriod != "FY" || p.FiscalYear == 0 {
			continue
		}
		if baseCcy == "" {
			baseCcy = p.Currency
		}
		year := strconv.Itoa(p.FiscalYear)
		profit := income.Value(p.Values, "股东应占溢利")
		eps := income.Value(p.Values, "每股基本盈利")
		rev := hkRevenue(income, p.Values)

		var bps, roe *float64
		if bp := balByDate[p.ReportDate]; bp != nil {
			if eq := hkParentEquity(balance, bp.Values); eq != nil {
				if sh := implied[p.ReportDate]; sh > 0 {
					bps = ptr(*eq / sh)
				}
				if profit != nil && *eq > 0 && bp.Currency == p.Currency {
					roe = ptr(*profit / *eq * 100)
				}
			}
		}

		// 原币年报用于计算增长率：仅保留与最新年报同币种的年份，避免切换列报币种导致 CAGR 失真。
		if p.Currency == baseCcy {
			origAnnuals = append(origAnnuals, Annual{Year: year, EPS: eps, BPS: bps, ROE: roe, Revenue: rev, Profit: profit})
		}

		rate, ok := fxRateAt(fxMap, p.Currency, p.ReportDate)
		if !ok {
			if s := fxMap[p.Currency]; s != nil {
				rate, ok = s.latest()
			}
		}
		conv := func(v *float64) *float64 {
			if v == nil || !ok {
				return nil
			}
			return ptr(*v * rate)
		}
		hkdAnnuals = append(hkdAnnuals, Annual{
			Year: year, End: p.ReportDate, EPS: conv(eps), BPS: conv(bps), ROE: roe, Revenue: conv(rev), Profit: conv(profit),
		})
	}
	return hkdAnnuals, origAnnuals
}

type hkCashDiv struct {
	exDate     string
	fiscalYear string
	divType    string
	hkdAmount  float64
}

func isHKFinalDividendType(divType string) bool {
	for _, kw := range []string{"年度", "末期", "全年", "四季度", "第四季"} {
		if strings.Contains(divType, kw) {
			return true
		}
	}
	return false
}

func isHKInterimDividendType(divType string) bool {
	for _, kw := range []string{"中期", "半年", "一季", "首季", "二季", "三季"} {
		if strings.Contains(divType, kw) {
			return true
		}
	}
	return false
}

func buildHKCashDividends(dividends []*eastmoney.HKDividend, fxMap map[string]*hkFXSeries) []hkCashDiv {
	out := []hkCashDiv{}
	for _, d := range dividends {
		if d == nil || d.ExDate == "" {
			continue
		}
		var amount float64
		switch {
		case d.HKDAmount != nil && *d.HKDAmount > 0:
			amount = *d.HKDAmount
		case d.Amount != nil && *d.Amount > 0 && d.Currency != "":
			rate, ok := fxRateAt(fxMap, d.Currency, d.ExDate)
			if !ok {
				continue
			}
			amount = *d.Amount * rate
		default:
			continue
		}
		out = append(out, hkCashDiv{exDate: d.ExDate, fiscalYear: d.FiscalYear, divType: d.Type, hkdAmount: amount})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].exDate < out[j].exDate })
	return out
}

// hkTrailing12MDividend 返回 (date - 12 个月, date] 内除净的每股现金分红合计（港元）。
func hkTrailing12MDividend(divs []hkCashDiv, date string) float64 {
	start := monthsBefore(date, 12)
	if start == "" {
		return 0
	}
	idx := sort.Search(len(divs), func(i int) bool { return divs[i].exDate > start })
	sum := 0.0
	for i := idx; i < len(divs) && divs[i].exDate <= date; i++ {
		sum += divs[i].hkdAmount
	}
	return sum
}

func buildHKDividendsSummary(
	raw []*eastmoney.HKDividend,
	cash []hkCashDiv,
	annuals []Annual,
	fyReportDates map[int]string,
	price float64,
	firstTradeDate string,
	tradeDate string,
	yields []float64,
	yieldSince string,
) (*Dividends, string) {
	if len(raw) == 0 {
		return nil, "没有分红记录，规则汇总未计入股息率"
	}
	d := &Dividends{
		Years:           []DividendYear{},
		Pending:         []PendingDividend{},
		Mismatches:      []DividendMismatch{},
		MismatchChecked: true,
	}

	// 待除净分配（已宣派但未到除净日，或近 12 个月内宣派尚未确定除净日的现金分红）。
	pendingNoticeMin := monthsBefore(tradeDate, hkPendingNoticeMonths)
	pendingYears := map[int]bool{}
	for _, item := range raw {
		if item == nil || (item.Amount == nil && item.HKDAmount == nil) {
			continue
		}
		if item.NoticeDate != "" && item.NoticeDate > tradeDate {
			continue
		}
		switch {
		case item.ExDate > tradeDate:
			d.Pending = append(d.Pending, PendingDividend{
				Report:   item.FiscalYear,
				Progress: "已宣派待除净",
				Plan:     item.Plan,
				PerShare: item.HKDAmount,
				ExDate:   item.ExDate,
			})
			if y, err := strconv.Atoi(item.FiscalYear); err == nil && y > 0 {
				pendingYears[y] = true
			}
		case item.ExDate == "":
			if item.NoticeDate == "" || pendingNoticeMin == "" || item.NoticeDate < pendingNoticeMin {
				continue
			}
			if item.PayDate != "" && item.PayDate <= tradeDate {
				continue
			}
			if item.BookClose != "" && item.BookClose <= tradeDate {
				continue
			}
			d.Pending = append(d.Pending, PendingDividend{
				Report:   item.FiscalYear,
				Progress: "已宣派未定除净日",
				Plan:     item.Plan,
				PerShare: item.HKDAmount,
				ExDate:   "",
			})
			if y, err := strconv.Atoi(item.FiscalYear); err == nil && y > 0 {
				pendingYears[y] = true
			}
		}
	}

	// 按财年汇总截至 tradeDate 已除净的每股现金分红（港元），并识别最近完整分红财年。
	byYear := map[string]float64{}
	hasFinal := map[int]bool{}
	hasInterim := map[int]bool{}
	earliestDivFY, latestCashFY, latestFinalFY := 0, 0, 0
	latestExDate := ""
	for _, c := range cash {
		if c.exDate > tradeDate {
			continue
		}
		if c.exDate > latestExDate {
			latestExDate = c.exDate
		}
		if c.fiscalYear == "" {
			continue
		}
		byYear[c.fiscalYear] += c.hkdAmount
		y, err := strconv.Atoi(c.fiscalYear)
		if err != nil || y <= 0 {
			continue
		}
		if earliestDivFY == 0 || y < earliestDivFY {
			earliestDivFY = y
		}
		if y > latestCashFY {
			latestCashFY = y
		}
		if isHKFinalDividendType(c.divType) || c.divType == "" {
			hasFinal[y] = true
			if y > latestFinalFY {
				latestFinalFY = y
			}
		}
		if isHKInterimDividendType(c.divType) {
			hasInterim[y] = true
		}
	}

	finalCloseCutoff := monthsBefore(tradeDate, hkFinalDivCloseMonths)
	latestClosedReportFY := 0
	for fy, repDate := range fyReportDates {
		if fy > latestClosedReportFY && !pendingYears[fy] && finalCloseCutoff != "" && repDate != "" && repDate <= finalCloseCutoff {
			latestClosedReportFY = fy
		}
	}

	anchorYear := latestCashFY
	switch {
	case anchorYear > 0 && pendingYears[anchorYear]:
		anchorYear--
	case latestFinalFY > 0 && anchorYear > 0 && anchorYear <= latestFinalFY+1:
		if anchorYear > latestFinalFY {
			if repDate, ok := fyReportDates[anchorYear]; !ok || finalCloseCutoff == "" || repDate > finalCloseCutoff {
				anchorYear = latestFinalFY
			}
		}
	case latestFinalFY == 0 && anchorYear > 0 && hasInterim[anchorYear] && !hasFinal[anchorYear]:
		if repDate, ok := fyReportDates[anchorYear]; !ok || finalCloseCutoff == "" || repDate > finalCloseCutoff {
			anchorYear--
		}
	}
	if latestClosedReportFY > anchorYear {
		anchorYear = latestClosedReportFY
	}

	epsByYear := map[string]*float64{}
	for _, a := range annuals {
		epsByYear[a.Year] = a.EPS
	}
	for year, perShare := range byYear {
		item := DividendYear{Year: year, PerShare: perShare, EPS: epsByYear[year]}
		yearInt, err := strconv.Atoi(year)
		complete := anchorYear == 0 || (err == nil && yearInt <= anchorYear)
		if complete && item.EPS != nil && *item.EPS > 0 {
			item.Payout = ptr(perShare / *item.EPS * 100)
		}
		d.Years = append(d.Years, item)
	}
	sort.Slice(d.Years, func(i, j int) bool { return d.Years[i].Year > d.Years[j].Year })

	// 已经停止分红（近 18 个月无除净现金分红，或最近完整年报财年已停派）时，不沿用早年连续分红年数。
	staleCutoff := monthsBefore(tradeDate, dividendStaleMonths)
	if latestExDate != "" && (staleCutoff == "" || latestExDate > staleCutoff) &&
		(anchorYear == 0 || len(d.Years) > 0 && d.Years[0].Year >= strconv.Itoa(anchorYear)) {
		d.ConsecutiveYears = consecutiveYears(d.Years)
	}

	trailing := hkTrailing12MDividend(cash, tradeDate)
	d.PerShare = trailing
	if price > 0 {
		d.Yield = ptr(trailing / price * 100)
	}
	// 近 5 个完整财年平均股息率：锚定最近完整财年往前连续 5 个财年计算，停派年份按 0 计入；
	// 上市或分红历史不足 5 年时不计算，避免把上市前年份当作 0。
	fiveYearTradeCutoff := monthsBefore(tradeDate, 60)
	has5YSpan := (earliestDivFY > 0 && anchorYear > 0 && earliestDivFY <= anchorYear-4) ||
		(firstTradeDate != "" && fiveYearTradeCutoff != "" && firstTradeDate <= fiveYearTradeCutoff)
	if anchorYear > 0 && has5YSpan && price > 0 {
		total := 0.0
		for y := anchorYear; y > anchorYear-5; y-- {
			total += byYear[strconv.Itoa(y)]
		}
		d.Average5Y = ptr(total / 5 / price * 100)
	}
	if len(yields) > 0 {
		var cur *float64
		if d.Yield != nil && *d.Yield > 0 {
			cur = d.Yield
		}
		d.History = buildHistoryWithMin(yields, yieldSince, cur, hkMinPercentileSamples)
	}
	return d, ""
}

func buildHKDisclaimer(fin *eastmoney.HKFinancials, fxMap map[string]*hkFXSeries, cninfoMatched, approxCount int, financial bool) string {
	var parts []string
	parts = append(parts, fmt.Sprintf("港股估值：当前 PE、PB 来自东方财富行情；历史序列按每股口径由东方财富原币财报（%s，%s）与不复权日线计算", fin.CurrencyName, fin.Standard))
	switch {
	case cninfoMatched > 0 && approxCount == 0:
		parts = append(parts, "财报切换日采用巨潮港股业绩公告日")
	case cninfoMatched > 0 && approxCount > 0:
		parts = append(parts, fmt.Sprintf("财报切换日优先采用巨潮港股业绩公告日（%d 期），未匹配到的 %d 期按报告期末后 3 个月近似", cninfoMatched, approxCount))
	default:
		parts = append(parts, "未获取到巨潮业绩公告日，财报切换日按报告期末后 3 个月近似")
	}
	if fin.Currency != "HKD" {
		if s := fxMap[fin.Currency]; s != nil && s.Source != "" {
			parts = append(parts, fmt.Sprintf("列报币种兑港元汇率采用 %s", s.Source))
		}
	}
	parts = append(parts, "股息率按过去 12 个月除净的每股现金分红（港元）÷ 不复权收盘价计算")
	if financial {
		parts = append(parts, "金融机构（银行、保险）只参考 PB 和股息率，不做 DCF")
	}
	parts = append(parts, "历史分位要求样本不少于 3 年（720 个交易日）")
	return strings.Join(parts, "；") + "。估值结果由规则和假设机械计算，不构成投资建议。"
}

func daysBetween(a, b string) int {
	t1, err1 := time.Parse(time.DateOnly, a)
	t2, err2 := time.Parse(time.DateOnly, b)
	if err1 != nil || err2 != nil {
		return hkFXMaxGapDays + 1
	}
	return int(t2.Sub(t1).Hours() / 24)
}

// isHKResultsTitle 判断巨潮港股公告标题是否为定期业绩公布（过滤董事会通知、业绩发布会、盈利预警等）。
func isHKResultsTitle(title string) bool {
	// 巨潮按 searchkey 查询时会在匹配词外包 <em>...</em>。
	title = strings.NewReplacer("<em>", "", "</em>", "").Replace(title)
	if !strings.Contains(title, "业绩") {
		return false
	}
	for _, bad := range []string{"董事会", "召开", "发布会", "演示", "展示", "预警", "警告", "预喜", "预盈", "预亏", "快报", "延期", "更正", "澄清", "补充", "会议日期"} {
		if strings.Contains(title, bad) {
			return false
		}
	}
	return strings.Contains(title, "业绩公布") ||
		strings.Contains(title, "业绩公告") ||
		strings.Contains(title, "全年业绩") ||
		strings.Contains(title, "年度业绩") ||
		strings.Contains(title, "财年业绩") ||
		strings.Contains(title, "中期业绩") ||
		strings.Contains(title, "季度业绩") ||
		strings.Contains(title, "第一季业绩") ||
		strings.Contains(title, "第三季业绩") ||
		strings.Contains(title, "首季业绩") ||
		strings.Contains(title, "末期业绩")
}

// fetchHKResultsAnns 从巨潮资讯网拉取港股历史业绩公告（日期与标题）。
func fetchHKResultsAnns(ctx context.Context, code5, startDate, endDate string) ([]hkResultAnn, error) {
	orgID, _, err := cninfo.LookupOrgID(ctx, code5)
	if err != nil {
		return nil, err
	}
	stockParam := code5 + "," + orgID
	anns := []hkResultAnn{}
	seen := map[string]bool{}
	for page := 1; page <= hkMaxAnnPages; page++ {
		resp, err := cninfo.QueryAnnouncements(ctx, &cninfo.QueryRequest{
			StockCode: stockParam,
			StartDate: startDate,
			EndDate:   endDate,
			SearchKey: "业绩",
			PageNum:   page,
			PageSize:  30,
		})
		if err != nil {
			if page == 1 {
				return nil, err
			}
			break
		}
		if resp == nil || len(resp.Data) == 0 {
			break
		}
		for _, a := range resp.Data {
			if a == nil || !isHKResultsTitle(a.Title) {
				continue
			}
			d := ""
			switch {
			case len(a.Date) == 10:
				d = a.Date
			case len(a.Date) == 8:
				d = a.Date[:4] + "-" + a.Date[4:6] + "-" + a.Date[6:8]
			case a.Time > 0:
				d = time.Unix(a.Time/1000, 0).In(forex.Beijing).Format(time.DateOnly)
			}
			if len(d) != 10 {
				continue
			}
			cleanTitle := strings.TrimSpace(strings.NewReplacer("<em>", "", "</em>", "").Replace(a.Title))
			key := d + "\x00" + cleanTitle
			if !seen[key] {
				seen[key] = true
				anns = append(anns, hkResultAnn{Date: d, Title: cleanTitle})
			}
		}
		if !resp.HasMore {
			break
		}
	}
	sort.SliceStable(anns, func(i, j int) bool { return anns[i].Date < anns[j].Date })
	return anns, nil
}

// fredCurrencySeries 是 FRED H.10 支持的其他外币序列。usdPerForeign 为 true 表示 1 外币 = X 美元。
var fredCurrencySeries = map[string]struct {
	id            string
	usdPerForeign bool
}{
	"EUR": {"DEXUSEU", true},
	"GBP": {"DEXUSUK", true},
	"AUD": {"DEXUSAL", true},
	"SGD": {"DEXSIUS", false},
	"JPY": {"DEXJPUS", false},
	"CAD": {"DEXCAUS", false},
}

// fetchHKFXToHKD 返回 1 单位 currency 兑换多少港元的日度汇率序列。
// USD/HKD 优先使用 HKMA（1981 年起）；CNY/HKD 使用 FRED H.10 同源推导（DEXHKUS ÷ DEXCHUS，单次请求覆盖 10 年以上历史）；
// 其他币种同样由 FRED H.10 同源推导。
func fetchHKFXToHKD(ctx context.Context, currency, begin, end string) (*hkFXSeries, error) {
	ccy := strings.ToUpper(strings.TrimSpace(currency))
	if ccy == "" || ccy == "HKD" {
		return &hkFXSeries{Source: "HKD"}, nil
	}
	today := time.Now().In(forex.Beijing).Format("20060102")
	if end > today {
		end = today
	}
	cacheBase := ""
	if dir, err := utils.SecDir(); err == nil {
		cacheBase = filepath.Join(dir, "cache")
	}

	switch ccy {
	case "USD":
		hkmaDir := ""
		if cacheBase != "" {
			hkmaDir = filepath.Join(cacheBase, "hkma")
		}
		res, err := hkma.NewClient(hkmaDir).ForexHistory(ctx, &forex.Request{Pairs: []string{"USD/HKD"}, Begin: begin, End: end})
		if err == nil {
			return observationsToHKFX("HKMA USD/HKD", res.Observations), nil
		}
		slog.WarnContext(ctx, "HKMA USD/HKD 获取失败，改用 FRED H.10", "error", err)
		fredDir := ""
		if cacheBase != "" {
			fredDir = filepath.Join(cacheBase, "fred")
		}
		fres, ferr := fred.NewClient(fredDir).ForexHistory(ctx, &forex.Request{Pairs: []string{"USD/HKD"}, Begin: begin, End: end})
		if ferr != nil {
			return nil, fmt.Errorf("HKMA: %w; FRED: %w", err, ferr)
		}
		return observationsToHKFX("FRED H.10 USD/HKD", fres.Observations), nil

	case "CNY":
		fredDir := ""
		if cacheBase != "" {
			fredDir = filepath.Join(cacheBase, "fred")
		}
		raw, err := fred.NewClient(fredDir).ForexHistory(ctx, &forex.Request{Pairs: []string{"USD/CNY", "USD/HKD"}, Begin: begin, End: end})
		if err != nil {
			return nil, err
		}
		derived, err := forex.CrossRates(raw, []string{"CNY/HKD"}, forex.QuotePolicy{})
		if err != nil {
			return nil, err
		}
		return observationsToHKFX("FRED H.10 同源推导（DEXHKUS ÷ DEXCHUS）", derived.Observations), nil

	default:
		spec, ok := fredCurrencySeries[ccy]
		if !ok {
			return nil, fmt.Errorf("暂不支持列报币种 %s 兑港元的历史汇率", ccy)
		}
		return fetchFREDGenericCrossToHKD(ctx, ccy, spec.id, spec.usdPerForeign, cacheBase, begin, end)
	}
}

func observationsToHKFX(source string, obs []forex.Observation) *hkFXSeries {
	pts := make([]hkFXPoint, 0, len(obs))
	for _, o := range obs {
		if o.Value != nil && *o.Value > 0 && len(o.Date) >= 10 {
			pts = append(pts, hkFXPoint{Date: o.Date[:10], Rate: *o.Value})
		}
	}
	sort.Slice(pts, func(i, j int) bool { return pts[i].Date < pts[j].Date })
	return &hkFXSeries{Source: source, Points: pts}
}

func fetchFREDGenericCrossToHKD(ctx context.Context, ccy, seriesID string, usdPerForeign bool, cacheBase, begin, end string) (*hkFXSeries, error) {
	address := fmt.Sprintf("https://fred.stlouisfed.org/graph/fredgraph.csv?id=DEXHKUS,%s", seriesID)
	cacheDir := ""
	if cacheBase != "" {
		cacheDir = filepath.Join(cacheBase, "fred")
	}
	cache := forex.Cache{CacheDir: cacheDir}
	var points []hkFXPoint
	_, _, err := cache.Snapshot(ctx, address, 24*time.Hour, http.Header{}, func(raw []byte) error {
		r := csv.NewReader(strings.NewReader(string(raw)))
		header, err := r.Read()
		if err != nil || len(header) != 3 {
			return fmt.Errorf("FRED %s CSV 表头无效", seriesID)
		}
		pts := []hkFXPoint{}
		for {
			row, err := r.Read()
			if err == io.EOF {
				break
			}
			if err != nil || len(row) != 3 {
				return fmt.Errorf("FRED %s CSV 记录无效", seriesID)
			}
			hkd, err1 := forex.Number(row[1])
			other, err2 := forex.Number(row[2])
			if err1 != nil || err2 != nil || hkd == nil || other == nil {
				continue
			}
			d := strings.ReplaceAll(row[0], "-", "")
			if d < begin || d > end {
				continue
			}
			rate := *hkd / *other
			if usdPerForeign {
				rate = *hkd * *other
			}
			pts = append(pts, hkFXPoint{Date: row[0], Rate: rate})
		}
		if len(pts) == 0 {
			return fmt.Errorf("FRED %s 未包含有效汇率", seriesID)
		}
		points = pts
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(points, func(i, j int) bool { return points[i].Date < points[j].Date })
	return &hkFXSeries{Source: fmt.Sprintf("FRED H.10 同源推导（DEXHKUS 与 %s）", seriesID), Points: points}, nil
}

// fetchHKTencentDailyBars 从腾讯公开行情接口按 2 年分段拉取港股不复权日线，作为东方财富 push2his 不可用时的备用源。
func fetchHKTencentDailyBars(ctx context.Context, code5 string, start, end time.Time) ([]*eastmoney.Quote, error) {
	type chunk struct{ b, e string }
	chunks := []chunk{}
	cur := start
	for !cur.After(end) {
		next := cur.AddDate(2, 0, 0).AddDate(0, 0, -1)
		if next.After(end) {
			next = end
		}
		chunks = append(chunks, chunk{cur.Format(time.DateOnly), next.Format(time.DateOnly)})
		cur = next.AddDate(0, 0, 1)
	}
	symbol := "hk" + code5
	results := make([][]*eastmoney.Quote, len(chunks))
	errs := make([]error, len(chunks))
	var wg sync.WaitGroup
	for i, ch := range chunks {
		wg.Add(1)
		go func(idx int, c chunk) {
			defer wg.Done()
			reqURL := fmt.Sprintf("https://web.ifzq.gtimg.cn/appstock/app/kline/kline?param=%s,day,%s,%s,640", symbol, c.b, c.e)
			resp, err := utils.MakeRequest(ctx, http.MethodGet, reqURL, nil, nil, 15*time.Second)
			if err != nil {
				errs[idx] = err
				return
			}
			defer resp.Body.Close()
			if err := utils.CheckStatus(resp); err != nil {
				errs[idx] = err
				return
			}
			body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
			if err != nil {
				errs[idx] = err
				return
			}
			var env struct {
				Code int                                   `json:"code"`
				Data map[string]map[string]json.RawMessage `json:"data"`
			}
			if err := json.Unmarshal(body, &env); err != nil || env.Code != 0 {
				errs[idx] = fmt.Errorf("腾讯港股日线响应无效")
				return
			}
			var rows [][]json.RawMessage
			if rawDay := env.Data[symbol]["day"]; len(rawDay) > 0 {
				if err := json.Unmarshal(rawDay, &rows); err != nil {
					errs[idx] = fmt.Errorf("解析腾讯港股日线失败: %w", err)
					return
				}
			}
			out := make([]*eastmoney.Quote, 0, len(rows))
			for _, row := range rows {
				if len(row) < 5 {
					continue
				}
				var dateStr, openStr, closeStr, highStr, lowStr string
				if json.Unmarshal(row[0], &dateStr) != nil ||
					json.Unmarshal(row[1], &openStr) != nil ||
					json.Unmarshal(row[2], &closeStr) != nil ||
					json.Unmarshal(row[3], &highStr) != nil ||
					json.Unmarshal(row[4], &lowStr) != nil {
					continue
				}
				dt, err := time.Parse(time.DateOnly, dateStr)
				cl, err2 := strconv.ParseFloat(closeStr, 64)
				if err != nil || err2 != nil || cl <= 0 {
					continue
				}
				op, _ := strconv.ParseFloat(openStr, 64)
				hi, _ := strconv.ParseFloat(highStr, 64)
				lo, _ := strconv.ParseFloat(lowStr, 64)
				out = append(out, &eastmoney.Quote{Date: dt, Open: op, Close: cl, High: hi, Low: lo})
			}
			results[idx] = out
		}(i, ch)
	}
	wg.Wait()
	seen := map[string]bool{}
	all := []*eastmoney.Quote{}
	for i, part := range results {
		if errs[i] != nil {
			return nil, errs[i]
		}
		for _, q := range part {
			k := q.Date.Format(time.DateOnly)
			if !seen[k] {
				seen[k] = true
				all = append(all, q)
			}
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Date.Before(all[j].Date) })
	return all, nil
}
