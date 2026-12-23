// Package holding 为持有模拟准备数据：不复权日线、分红送转事件和复权因子，合并、核对后交给 backtest.Hold 计算。
// sec simulate 使用它，以后的 Desktop 和 MCP 入口也复用它。口径见 docs/simulate.md。
package holding

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/alwqx/sec/backtest"
	"github.com/alwqx/sec/corpaction"
	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/history"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/types"
	"github.com/alwqx/sec/utils"
)

// Data 是一次持有模拟需要的数据。
type Data struct {
	ExCode    string
	Bars      []backtest.Bar    // 不复权日线
	Actions   []backtest.Action // 区间内的除权除息，按日期升序
	Reference []backtest.Point  // 等比前复权收盘价（Equity 字段），取不到时为空
	Warnings  []string
}

// MarketKind 区分持有模拟支持的证券类型。
type MarketKind int

const (
	MarketUnsupported MarketKind = iota
	MarketCNStock                // 沪深 A 股个股
	MarketCNFund                 // 沪深场内基金（ETF / LOF）
	MarketUSStock                // 美股个股
	MarketHKStock                // 港股（东方财富港股分红派息 + 新浪等比因子核对）
)

// ratioTolerance 是核对除权比例时允许的相对误差。
const ratioTolerance = 0.005

// factorSplitEps / factorCashEps 是差价复权因子反推拆合股和现金分红时过滤浮点噪声的阈值。
const (
	factorSplitEps = 1e-6
	factorCashEps  = 1e-6
)

// HKStampTax 是港股的印花税率（0.1%，买卖双方各付），没有显式指定时用于「期末卖出净额」；
// 引擎只在卖出时收印花税，买入和分红再投入的那一半没有计入，在输出里说明。
const HKStampTax = 0.001

// staleDays 是最后一根 K 线早于结束日超过多少天时提示停牌或退市。
const staleDays = 30

var (
	cnDigits      = regexp.MustCompile(`^[0-9]{6}$`)
	usStockSymbol = regexp.MustCompile(`^[A-Z][A-Z0-9.\-]*$`)
)

// 测试替换上游请求。
var (
	getHistory       = history.Get
	getDividendPlans = eastmoney.GetDividendPlans
	getSinaDividends = sina.QueryDividends
	getAdjustFactors = sina.QueryAdjustFactors
)

// isCNFundCode 判断是否为沪深场内基金（ETF / LOF / 封基 / REITs）代码：
// 上交所 50/51（排除 519 场外申购号段）/52/56/58 开头，深交所 15/16/18 开头。
func isCNFundCode(code string) bool {
	if len(code) != 8 || !cnDigits.MatchString(code[2:]) {
		return false
	}
	switch code[:2] {
	case "SH":
		if strings.HasPrefix(code, "SH519") {
			return false
		}
		for _, prefix := range []string{"SH50", "SH51", "SH52", "SH56", "SH58"} {
			if strings.HasPrefix(code, prefix) {
				return true
			}
		}
	case "SZ":
		for _, prefix := range []string{"SZ15", "SZ16", "SZ18"} {
			if strings.HasPrefix(code, prefix) {
				return true
			}
		}
	}
	return false
}

// Classify 判断 exCode 对应的市场类型：支持沪深 A 股个股、沪深 ETF/LOF、美股个股和港股；
// 指数、北交所和场外基金返回 MarketUnsupported 和中文原因。
func Classify(exCode string) (MarketKind, error) {
	code := strings.ToUpper(strings.TrimSpace(exCode))
	if sina.IsIndexCode(code) {
		return MarketUnsupported, fmt.Errorf("模拟投资不支持指数 %s", exCode)
	}
	if types.IsHCode(code) {
		if hkStockCode.MatchString(code) {
			return MarketHKStock, nil
		}
		return MarketUnsupported, fmt.Errorf("模拟投资不支持港股代码 %s，请使用 5 位数字代码，如 HK00700", exCode)
	}
	if strings.HasPrefix(code, "BJ") {
		return MarketUnsupported, fmt.Errorf("模拟投资目前支持沪深 A 股个股、沪深 ETF/LOF、美股个股和港股，北交所 %s 暂不支持", exCode)
	}
	if strings.HasPrefix(code, "OF") {
		return MarketUnsupported, fmt.Errorf("模拟投资目前支持沪深 A 股个股、沪深 ETF/LOF、美股个股和港股，场外基金 %s 不支持（场内 ETF/LOF 请使用 SH/SZ 代码，如 SH510300）", exCode)
	}
	if (strings.HasPrefix(code, "SH") || strings.HasPrefix(code, "SZ")) && len(code) == 8 && cnDigits.MatchString(code[2:]) {
		if backtest.Supported(code) == nil {
			return MarketCNStock, nil
		}
		if isCNFundCode(code) {
			return MarketCNFund, nil
		}
	}
	if types.IsMCode(code) && usStockSymbol.MatchString(code[1:]) {
		return MarketUSStock, nil
	}
	return MarketUnsupported, fmt.Errorf("模拟投资目前只支持沪深 A 股个股、沪深 ETF/LOF、美股个股和港股，%s 不支持", exCode)
}

// Supported 判断能否做持有模拟：支持沪深 A 股个股、沪深 ETF/LOF、美股个股和港股。
func Supported(exCode string) error {
	_, err := Classify(exCode)
	return err
}

// Currency 返回证券的计价币种：美股为 USD，港股为 HKD，沪深证券为 CNY。
func Currency(exCode string) string {
	switch kind, _ := Classify(exCode); kind {
	case MarketUSStock:
		return "USD"
	case MarketHKStock:
		return "HKD"
	}
	return "CNY"
}

// Lot 返回证券的一手股数（份数）：美股 1 股，沪深 A 股和沪深基金 100 股/份；
// 港股每手股数不固定，返回 0，由 Simulate 从新浪行情读取。
func Lot(exCode string) int64 {
	switch kind, _ := Classify(exCode); kind {
	case MarketUSStock:
		return 1
	case MarketHKStock:
		return 0
	}
	return 100
}

// IsCNFund 报告 exCode 是否为沪深场内基金（ETF / LOF）。
func IsCNFund(exCode string) bool {
	kind, _ := Classify(exCode)
	return kind == MarketCNFund
}

// ListedFundExCode 把新浪搜索返回的场内基金别名（如 OF510300、OF159915、OF161725）
// 转成带交易所前缀的代码（SH510300、SZ159915、SZ161725）。场外基金（如 OF005827）返回空和 false。
func ListedFundExCode(exCode string) (string, bool) {
	code := strings.ToUpper(strings.TrimSpace(exCode))
	if !strings.HasPrefix(code, "OF") || len(code) != 8 || !cnDigits.MatchString(code[2:]) {
		return "", false
	}
	digits := code[2:]
	if isCNFundCode("SH" + digits) {
		return "SH" + digits, true
	}
	if isCNFundCode("SZ" + digits) {
		return "SZ" + digits, true
	}
	return "", false
}

// PickSecurity 从搜索结果选出证券：新浪搜索把沪深 ETF / LOF 也返回为 OF 开头（如 OF510300），
// 若同代码存在 SH/SZ 条目则优先使用；若用户未显式输入 OF 且属于沪深场内基金号段，则映射为 SH/SZ 代码。
func PickSecurity(rawArg string, secs []*sina.BasicSecurity) *sina.BasicSecurity {
	sec := secs[0]
	if sina.IsFundCode(sec.ExCode) {
		for _, candidate := range secs[1:] {
			if candidate != nil && candidate.Code == sec.Code && Supported(candidate.ExCode) == nil {
				return candidate
			}
		}
		if !strings.HasPrefix(strings.ToUpper(strings.TrimSpace(rawArg)), "OF") {
			if listed, ok := ListedFundExCode(sec.ExCode); ok {
				copied := *sec
				copied.ExCode = listed
				return &copied
			}
		}
	}
	return sec
}

// DefaultStampTax 是没有显式指定印花税率时「期末卖出净额」用的税率：沪深 A 股个股 0.05%，港股 0.1%，
// 沪深基金免征、美股没有印花税，都是 0。
func DefaultStampTax(kind MarketKind) float64 {
	switch kind {
	case MarketCNStock:
		return backtest.DefaultConfig().StampTax
	case MarketHKStock:
		return HKStampTax
	}
	return 0
}

// IsUSStock 报告 exCode 是否为美股个股。
func IsUSStock(exCode string) bool {
	kind, _ := Classify(exCode)
	return kind == MarketUSStock
}

func quoteReq(exCode, begin, end string, fqt eastmoney.FuQuanType) *eastmoney.GetQuoteHistoryReq {
	req := &eastmoney.GetQuoteHistoryReq{FQT: fqt, Freq: eastmoney.FreqDay, Begin: compact(begin), End: compact(end)}
	switch {
	case strings.HasPrefix(exCode, "SH"):
		req.Code, req.MarketCode = exCode[2:], int(eastmoney.MarketTypeSse)
	case strings.HasPrefix(exCode, "SZ"):
		req.Code, req.MarketCode = exCode[2:], int(eastmoney.MarketTypeSzSe)
	case strings.HasPrefix(exCode, "$"):
		req.Code, req.MarketCode = exCode[1:], int(eastmoney.MarketTypeNasdaq)
	case strings.HasPrefix(exCode, "HK"):
		req.Code, req.MarketCode = exCode[2:], int(eastmoney.MarketTypeHK)
	}
	return req
}

func compact(date string) string { return strings.ReplaceAll(date, "-", "") }

// Load 并发读取 begin 到 end（YYYY-MM-DD，含）的数据。
// 沪深 A 股个股用东方财富 + 新浪分红送转并用等比因子核对；
// 沪深 ETF/LOF 和美股用新浪差价复权因子反推分红与拆合股（份额折算），并用东方财富前复权逐段核对；
// 港股用东方财富港股分红派息（折合港币）并用新浪等比因子核对，补上送股和拆合股。
func Load(ctx context.Context, exCode, begin, end string) (*Data, error) {
	exCode = strings.ToUpper(strings.TrimSpace(exCode))
	kind, err := Classify(exCode)
	if err != nil {
		return nil, err
	}
	switch kind {
	case MarketCNStock:
		return loadCNStock(ctx, exCode, begin, end)
	case MarketHKStock:
		return loadHKStock(ctx, exCode, begin, end)
	}
	return loadFactorMarket(ctx, exCode, begin, end)
}

func loadCNStock(ctx context.Context, exCode, begin, end string) (*Data, error) {
	var (
		bars, reference                     *history.Result
		plans                               []*eastmoney.DividendPlan
		dividends                           []sina.Dividend
		segments                            []sina.AdjustSegment
		barsErr, plansErr, sinaErr, factErr error
		refErr                              error
	)
	ff := utils.NewFailFast(ctx)
	ff.Required("history.Get", &barsErr, func(ctx context.Context) error {
		var err error
		bars, err = getHistory(ctx, quoteReq(exCode, begin, end, eastmoney.QuoteFQTDefault))
		return err
	})
	ff.Required("eastmoney.GetDividendPlans", &plansErr, func(ctx context.Context) error {
		var err error
		plans, err = getDividendPlans(ctx, exCode)
		return err
	})
	ff.Optional("sina.QueryDividends", &sinaErr, func(ctx context.Context) error {
		var err error
		dividends, err = getSinaDividends(ctx, exCode[2:])
		return err
	})
	ff.Optional("sina.QueryAdjustFactors", &factErr, func(ctx context.Context) error {
		var err error
		segments, err = getAdjustFactors(ctx, exCode)
		return err
	})
	ff.Optional("history.Get ratio", &refErr, func(ctx context.Context) error {
		var err error
		reference, err = getHistory(ctx, quoteReq(exCode, begin, end, eastmoney.QuoteFQTRatio))
		return err
	})
	ff.Wait()
	if barsErr != nil {
		return nil, fmt.Errorf("查询不复权日线失败: %w", barsErr)
	}
	if plansErr != nil {
		return nil, fmt.Errorf("查询东方财富分红送转失败: %w", plansErr)
	}
	data := &Data{ExCode: exCode, Warnings: []string{}}
	if bars.Note != "" {
		data.Warnings = append(data.Warnings, bars.Note)
	}
	for _, quote := range bars.Quotes {
		if quote == nil {
			continue
		}
		date := quote.Date.Format(time.DateOnly)
		if date >= begin && date <= end {
			data.Bars = append(data.Bars, backtest.Bar{Date: date, Open: quote.Open, Close: quote.Close, Volume: quote.Volume})
		}
	}
	if len(data.Bars) == 0 {
		return nil, fmt.Errorf("%s 至 %s 没有交易日", begin, end)
	}
	if sinaErr != nil {
		data.Warnings = append(data.Warnings, fmt.Sprintf("新浪分红记录取不到，只用东方财富的分红送转，特别分红可能缺失: %v", sinaErr))
		dividends = nil
	}
	actions, warnings := MergeActions(plans, dividends, begin, end)
	data.Actions = actions
	data.Warnings = append(data.Warnings, warnings...)
	if factErr != nil {
		data.Warnings = append(data.Warnings, fmt.Sprintf("新浪复权因子取不到，没有核对除权比例，配股等没有记录的除权不会提示: %v", factErr))
	} else {
		data.Warnings = append(data.Warnings, CheckActions(data.Bars, actions, segments)...)
	}
	appendCommonWarningsAndRef(data, end, reference, refErr)
	return data, nil
}

// loadFactorMarket 读取沪深 ETF/LOF 或美股的数据：不复权日线和新浪差价复权因子是必需的；
// 东方财富前复权（核对用）和等比复权对照取不到时只写 Warning。
func loadFactorMarket(ctx context.Context, exCode, begin, end string) (*Data, error) {
	var (
		bars, qfq, reference     *history.Result
		segments                 []sina.AdjustSegment
		barsErr, factErr, qfqErr error
		refErr                   error
	)
	ff := utils.NewFailFast(ctx)
	ff.Required("history.Get", &barsErr, func(ctx context.Context) error {
		var err error
		bars, err = getHistory(ctx, quoteReq(exCode, begin, end, eastmoney.QuoteFQTDefault))
		return err
	})
	ff.Required("sina.QueryAdjustFactors", &factErr, func(ctx context.Context) error {
		var err error
		segments, err = getAdjustFactors(ctx, exCode)
		return err
	})
	ff.Optional("history.Get qfq", &qfqErr, func(ctx context.Context) error {
		var err error
		qfq, err = getHistory(ctx, quoteReq(exCode, begin, end, eastmoney.QuoteFQTFront))
		return err
	})
	ff.Optional("history.Get ratio", &refErr, func(ctx context.Context) error {
		var err error
		reference, err = getHistory(ctx, quoteReq(exCode, begin, end, eastmoney.QuoteFQTRatio))
		return err
	})
	ff.Wait()
	if barsErr != nil {
		return nil, fmt.Errorf("查询不复权日线失败: %w", barsErr)
	}
	if factErr != nil {
		return nil, fmt.Errorf("查询新浪复权因子失败: %w", factErr)
	}
	data := &Data{ExCode: exCode, Warnings: []string{}}
	if bars.Note != "" {
		data.Warnings = append(data.Warnings, bars.Note)
	}
	rawQuotes := make([]*eastmoney.Quote, 0, len(bars.Quotes))
	for _, quote := range bars.Quotes {
		if quote == nil {
			continue
		}
		date := quote.Date.Format(time.DateOnly)
		if date >= begin && date <= end {
			rawQuotes = append(rawQuotes, quote)
			data.Bars = append(data.Bars, backtest.Bar{Date: date, Open: quote.Open, Close: quote.Close, Volume: quote.Volume})
		}
	}
	if len(data.Bars) == 0 {
		return nil, fmt.Errorf("%s 至 %s 没有交易日", begin, end)
	}
	if len(segments) > 0 {
		switch {
		case bars.Note != "":
			data.Warnings = append(data.Warnings, "东方财富行情暂不可用，未用东方财富前复权核对新浪复权因子")
		case qfqErr != nil:
			data.Warnings = append(data.Warnings, fmt.Sprintf("东方财富前复权日线取不到，未核对新浪复权因子: %v", qfqErr))
		case qfq == nil || len(qfq.Quotes) == 0:
			data.Warnings = append(data.Warnings, "东方财富前复权日线为空，未核对新浪复权因子")
		default:
			kept, mismatches, err := history.CheckAdjustSegments(segments, rawQuotes, qfq.Quotes)
			if err != nil {
				data.Warnings = append(data.Warnings, fmt.Sprintf("新浪复权因子核对失败（%v），反推的事件未经东方财富前复权核对", err))
			} else {
				segments = kept
				for _, m := range mismatches {
					data.Warnings = append(data.Warnings, fmt.Sprintf("%s 起的新浪复权因子与东方财富前复权对不上，反推的分红或拆股事件可能有误差", m.Date))
				}
			}
		}
	}
	actions, warnings := actionsFromFactors(segments, begin, data.Bars[0].Date, end)
	data.Actions = actions
	data.Warnings = append(data.Warnings, warnings...)
	appendCommonWarningsAndRef(data, end, reference, refErr)
	return data, nil
}

func appendCommonWarningsAndRef(data *Data, end string, reference *history.Result, refErr error) {
	if last := data.Bars[len(data.Bars)-1].Date; daysBetween(last, end) > staleDays {
		data.Warnings = append(data.Warnings, fmt.Sprintf("最后一个交易日是 %s，比结束日 %s 早 %d 天以上，可能长期停牌或已退市，之后的资产按 %s 收盘价计算", last, end, staleDays, last))
	}
	switch {
	case refErr != nil:
		data.Warnings = append(data.Warnings, fmt.Sprintf("等比复权对照不可用: %v", refErr))
	default:
		for _, quote := range reference.Quotes {
			if quote != nil {
				data.Reference = append(data.Reference, backtest.Point{Date: quote.Date.Format(time.DateOnly), Equity: quote.Close})
			}
		}
	}
}

func roundFloat(value float64, digits int) float64 {
	scale := math.Pow10(digits)
	v := math.Round(value*scale) / scale
	if v == 0 {
		return 0
	}
	return v
}

// ActionsFromFactors 从新浪差价复权因子（前复权价 = 不复权价 × Scale + Offset）反推 [begin, end] 区间内的权益事件。
// 相邻两段（旧段 f_prev, c_prev，新段 f_new, c_new）：
//   - 拆合股（份额折算）比例 R = f_new / f_prev，R ≠ 1 时生成 Split。
//   - 每股现金分红 D = (c_new − c_prev) / f_prev，D > 0 时生成 Cash。
//   - 同一天既有拆股又有分红时，按先分红后拆股处理（D 按拆股前股数计，随后按 R 拆合股）。
func ActionsFromFactors(segments []sina.AdjustSegment, begin, end string) ([]backtest.Action, []string) {
	return actionsFromFactors(segments, begin, begin, end)
}

// actionsFromFactors 仅对晚于 firstBar 的段发出负偏移告警，避免以除权日当天（或紧邻其前的非交易日）作为买入日时，
// 前一段多出的基准日记录（如 510500 的 2022-08-26）因不在核对窗口内而对不会被结算的买入日产生假告警。
func actionsFromFactors(segments []sina.AdjustSegment, begin, firstBar, end string) ([]backtest.Action, []string) {
	actions := []backtest.Action{}
	warnings := []string{}
	for k := 1; k < len(segments); k++ {
		prev, curr := segments[k-1], segments[k]
		if curr.Date < begin || curr.Date > end {
			continue
		}
		if prev.Scale <= 0 || curr.Scale <= 0 {
			if curr.Date > firstBar {
				warnings = append(warnings, fmt.Sprintf("%s 的复权因子比例无效，已跳过", curr.Date))
			}
			continue
		}
		r := roundFloat(curr.Scale/prev.Scale, 8)
		d := roundFloat((curr.Offset-prev.Offset)/prev.Scale, 8)
		hasSplit := math.Abs(r-1) > factorSplitEps
		hasCash := d > factorCashEps
		if d < -factorCashEps && curr.Date > firstBar {
			warnings = append(warnings, fmt.Sprintf("%s 复权因子偏移异常（反推每股现金 %.4f 为负），已忽略现金分红", curr.Date, d))
		}
		if !hasSplit && !hasCash {
			continue
		}
		action := backtest.Action{ExDate: curr.Date, Source: "factor"}
		if hasCash {
			action.Cash = d
		}
		if hasSplit {
			action.Split = r
		}
		actions = append(actions, action)
	}
	return actions, warnings
}

func daysBetween(from, to string) int {
	a, err1 := time.Parse(time.DateOnly, from)
	b, err2 := time.Parse(time.DateOnly, to)
	if err1 != nil || err2 != nil {
		return 0
	}
	return int(b.Sub(a).Hours() / 24)
}

// sinaStock 是新浪一个除权日每股送股和转增的合计。
type sinaStock struct{ bonus, transfer float64 }

// MergeActions 按除权除息日合并两边的记录，只保留 begin 到 end（含）之间的：
//   - 东方财富已实施的分红送转为主，同一天的多条合计。
//   - 东方财富的送转股数不分送股和转增，新浪同一天的送股加转增和它一致时按新浪拆分，否则全部记为转增并提示。
//   - 新浪多出来的现金分红（东方财富那天没有现金）作为补充，Source 为 sina；金额不同时按东方财富计算并提示。
//   - 新浪有、东方财富那天没有任何记录的送转也作为补充。
//
// dividends 为 nil 表示没有新浪记录。
func MergeActions(plans []*eastmoney.DividendPlan, dividends []sina.Dividend, begin, end string) ([]backtest.Action, []string) {
	inRange := func(date string) bool { return date >= begin && date <= end }
	events := corpaction.Events(plans)
	byDate := map[string]*backtest.Action{}
	for _, event := range events {
		if !inRange(event.ExDate) {
			continue
		}
		a := byDate[event.ExDate]
		if a == nil {
			a = &backtest.Action{ExDate: event.ExDate, Source: "eastmoney"}
			byDate[event.ExDate] = a
		}
		a.Cash += event.Cash / 10
		a.Transfer += event.Ratio / 10
	}
	stocks := map[string]sinaStock{}
	for _, item := range dividends {
		if date := strings.TrimSpace(item.DividendedDate); len(date) == 10 && inRange(date) && item.Shares+item.AddShares > 0 {
			s := stocks[date]
			s.bonus += item.Shares / 10
			s.transfer += item.AddShares / 10
			stocks[date] = s
		}
	}
	warnings := []string{}
	extra := []backtest.Action{}
	for date, s := range stocks {
		a := byDate[date]
		switch {
		case a == nil:
			extra = append(extra, backtest.Action{ExDate: date, Bonus: s.bonus, Transfer: s.transfer, Source: "sina"})
		case a.Transfer == 0:
			// 东方财富那天只有现金，送转按新浪补上。
			a.Bonus, a.Transfer = s.bonus, s.transfer
			a.Source = "eastmoney+sina"
		case math.Abs(a.Transfer-(s.bonus+s.transfer)) < 1e-6:
			a.Bonus, a.Transfer = s.bonus, s.transfer
		default:
			warnings = append(warnings, fmt.Sprintf("%s 送转比例不一致：东方财富每 10 股 %s 股，新浪送 %s 转 %s，按东方财富计算", date, trim(a.Transfer*10), trim(s.bonus*10), trim(s.transfer*10)))
		}
	}
	if dividends != nil {
		for _, m := range corpaction.Mismatches(corpaction.CashByDate(events), corpaction.SinaCash(dividends, "", end)) {
			if !inRange(m.ExDate) {
				continue
			}
			if m.EastMoney != nil {
				warnings = append(warnings, fmt.Sprintf("%s 每股现金分红不一致：东方财富 %s 元，新浪 %s 元，按东方财富计算", m.ExDate, trim(*m.EastMoney), trim(m.Sina)))
				continue
			}
			if a := byDate[m.ExDate]; a != nil {
				a.Cash = m.Sina
				a.Source = "eastmoney+sina"
				continue
			}
			found := false
			for i := range extra {
				if extra[i].ExDate == m.ExDate {
					extra[i].Cash, found = m.Sina, true
				}
			}
			if !found {
				extra = append(extra, backtest.Action{ExDate: m.ExDate, Cash: m.Sina, Source: "sina"})
			}
		}
	}
	for _, a := range extra {
		if a.Source == "sina" {
			warnings = append(warnings, fmt.Sprintf("%s 东方财富没有这次分红送转，按新浪记录（%s）补充", a.ExDate, describe(a)))
		}
	}
	actions := make([]backtest.Action, 0, len(byDate)+len(extra))
	for _, a := range byDate {
		actions = append(actions, *a)
	}
	actions = append(actions, extra...)
	sort.Slice(actions, func(i, j int) bool { return actions[i].ExDate < actions[j].ExDate })
	sort.Strings(warnings)
	return actions, warnings
}

func describe(a backtest.Action) string {
	parts := []string{}
	if a.Cash > 0 {
		parts = append(parts, "派 "+trim(a.Cash*10)+" 元")
	}
	if a.Bonus > 0 {
		parts = append(parts, "送 "+trim(a.Bonus*10))
	}
	if a.Transfer > 0 {
		parts = append(parts, "转 "+trim(a.Transfer*10))
	}
	return "10 " + strings.Join(parts, " ")
}

func trim(value float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.4f", value), "0"), ".")
}

// CheckActions 用新浪复权因子核对每次除权。沪深股票的因子只按比例调整，相邻两段 Scale 之比就是除权比例；
// 事件推出的比例是 (前收 − 每股现金) ÷ ((1 + 送转) × 拆合股 × 前收)。两者按结算的交易日分组比较（停牌期间可能不止一次），
// 相差超过 0.5% 时提示；因子里有、事件里没有的除权（配股、股改）单独提示，不自动修正。
func CheckActions(bars []backtest.Bar, actions []backtest.Action, segments []sina.AdjustSegment) []string {
	warnings := []string{}
	if len(segments) == 0 {
		return warnings
	}
	for _, s := range segments {
		if s.Offset != 0 || s.Scale <= 0 {
			return append(warnings, "新浪复权因子不是等比口径，没有核对除权比例")
		}
	}
	type window struct {
		date          string // 结算的交易日
		dates         []string
		factor, event float64
		hasEvent      bool
		prevClose     float64
	}
	windows := map[int]*window{}
	locate := func(date string) int {
		i := sort.Search(len(bars), func(k int) bool { return bars[k].Date >= date })
		if i == 0 || i == len(bars) {
			return -1
		}
		return i
	}
	get := func(i int) *window {
		w := windows[i]
		if w == nil {
			prev := 0.0
			for k := i - 1; k >= 0 && prev <= 0; k-- {
				prev = bars[k].Close
			}
			w = &window{date: bars[i].Date, factor: 1, event: 1, prevClose: prev}
			windows[i] = w
		}
		return w
	}
	for k := 1; k < len(segments); k++ {
		ratio := segments[k-1].Scale / segments[k].Scale
		if math.Abs(ratio-1) < 1e-9 {
			continue
		}
		if i := locate(segments[k].Date); i > 0 {
			w := get(i)
			w.factor *= ratio
			w.dates = append(w.dates, segments[k].Date)
		}
	}
	// 同一个窗口里先合计现金和送转，再算比例，和引擎的结算顺序一致。
	cash, stock, split := map[int]float64{}, map[int]float64{}, map[int]float64{}
	for _, a := range actions {
		i := locate(a.ExDate)
		if i <= 0 {
			continue
		}
		get(i).hasEvent = true
		cash[i] += a.Cash
		stock[i] += a.Bonus + a.Transfer
		if a.Split > 0 {
			if split[i] == 0 {
				split[i] = 1
			}
			split[i] *= a.Split
		}
	}
	indexes := make([]int, 0, len(windows))
	for i := range windows {
		indexes = append(indexes, i)
	}
	sort.Ints(indexes)
	for _, i := range indexes {
		w := windows[i]
		if !w.hasEvent {
			date := w.date
			if len(w.dates) > 0 {
				date = w.dates[0]
			}
			warnings = append(warnings, fmt.Sprintf("%s 有除权但没有分红送转记录，可能是配股，当日总资产会出现虚假下跌", date))
			continue
		}
		if w.prevClose <= 0 {
			continue
		}
		s := split[i]
		if s == 0 {
			s = 1
		}
		w.event = (w.prevClose - cash[i]) / ((1 + stock[i]) * s * w.prevClose)
		if diff := math.Abs(w.event/w.factor - 1); diff > ratioTolerance {
			warnings = append(warnings, fmt.Sprintf("%s 除权比例对不上：按分红送转推算 %.4f，按复权因子 %.4f，相差 %.2f%%，可能有遗漏或错误的记录", w.date, w.event, w.factor, diff*100))
		}
	}
	return warnings
}

// LoadError 表示读取行情或分红送转失败（上游问题），和参数、区间等输入错误区分开；错误文字不变。
type LoadError struct{ Err error }

func (e *LoadError) Error() string { return e.Err.Error() }

func (e *LoadError) Unwrap() error { return e.Err }

// Simulate 读取数据并模拟，附上等比复权对照和数据核对的提示。end 为空时取上海时区今天。
// 港股的每手股数从新浪行情读取（忽略 opts.Lot）；读不到时只给 --cash 报错，给了股数时按 1 股一手计算并提示；
// 不是港币交易的柜台（人民币柜台等）报错。
// 读取数据失败时返回 *LoadError。
func Simulate(ctx context.Context, exCode string, order backtest.Order, end string, opts backtest.HoldOptions) (*backtest.HoldResult, error) {
	exCode = strings.ToUpper(strings.TrimSpace(exCode))
	kind, err := Classify(exCode)
	if err != nil {
		return nil, err
	}
	if kind == MarketHKStock {
		// 先按 1 股一手做联网前的检查，读到每手股数后再检查一次。
		opts.Lot = 1
	}
	if opts.Lot == 0 {
		opts.Lot = Lot(exCode)
	}
	if kind == MarketCNFund {
		// 沪深基金卖出免征印花税。
		opts.Fees.StampTax = 0
	}
	if tax, _, err := backtest.ParseTax(opts.Tax); err == nil && tax == backtest.TaxCN && kind != MarketCNStock {
		return nil, errors.New("A 股差别化红利税（--tax cn）只适用于沪深 A 股个股，沪深基金、美股和港股请使用 none 或固定税率（如 0.1）")
	}
	if err := backtest.ValidateHold(order, opts); err != nil {
		return nil, err
	}
	if end == "" {
		end = utils.ShanghaiToday().Format(time.DateOnly)
	}
	if _, err := time.Parse(time.DateOnly, end); err != nil {
		return nil, fmt.Errorf("结束日须为 YYYY-MM-DD: %q", end)
	}
	if end < order.Date {
		return nil, fmt.Errorf("结束日 %s 早于买入日 %s", end, order.Date)
	}
	lotWarning := ""
	if kind == MarketHKStock {
		lot, currency, err := getHKLot(ctx, exCode)
		if currency != "" && currency != "HKD" {
			// 人民币柜台（如 HK80700）、美元柜台的价格不是港币，和按折合港币计入的派息混在一起没有意义。
			return nil, fmt.Errorf("%s 以 %s 交易，模拟投资只支持港币柜台（如 HK00700）", exCode, currency)
		}
		switch {
		case err == nil:
			opts.Lot = lot
			if err := backtest.ValidateHold(order, opts); err != nil {
				return nil, err
			}
		case !errors.Is(err, sina.ErrNoLotSize):
			// 新浪行情请求失败（不是行情里没有这一列）时不降级：交易币种也没有读到，人民币柜台的检查会被跳过。
			return nil, &LoadError{fmt.Errorf("查询 %s 的每手股数失败: %w", exCode, err)}
		case order.Shares == 0:
			return nil, fmt.Errorf("读不到 %s 的每手股数（%v），不能按投入现金计算能买多少手，请改用 --shares 指定买入股数", exCode, err)
		default:
			lotWarning = fmt.Sprintf("读不到每手股数（%v），买入股数没有按整手检查，分红再投入按 1 股一手计算", err)
		}
	}
	data, err := Load(ctx, exCode, order.Date, end)
	if err != nil {
		return nil, &LoadError{err}
	}
	if lotWarning != "" {
		data.Warnings = append([]string{lotWarning}, data.Warnings...)
	}
	result, err := backtest.Hold(data.Bars, data.Actions, order, opts)
	if err != nil {
		if errors.Is(err, backtest.ErrNoBars) {
			return nil, fmt.Errorf("%s 至 %s 没有交易日", order.Date, end)
		}
		return nil, err
	}
	result.Reference = backtest.HoldReference(data.Reference, result.Summary.Begin, result.Summary.Invested)
	result.ReferenceCurve = backtest.HoldReferenceCurve(data.Reference, result.Summary.Begin, result.Summary.Invested)
	result.Warnings = append(result.Warnings, data.Warnings...)
	return result, nil
}
