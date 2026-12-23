// Package holding 为持有模拟准备数据：不复权日线、分红送转事件和复权因子，合并、核对后交给 backtest.Hold 计算。
// sec simulate 使用它，以后的 Desktop 和 MCP 入口也复用它。口径见 docs/simulate.md。
package holding

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/alwqx/sec/backtest"
	"github.com/alwqx/sec/corpaction"
	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/history"
	"github.com/alwqx/sec/provider/sina"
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

// ratioTolerance 是核对除权比例时允许的相对误差。
const ratioTolerance = 0.005

// staleDays 是最后一根 K 线早于结束日超过多少天时提示停牌或退市。
const staleDays = 30

// 测试替换上游请求。
var (
	getHistory       = history.Get
	getDividendPlans = eastmoney.GetDividendPlans
	getSinaDividends = sina.QueryDividends
	getAdjustFactors = sina.QueryAdjustFactors
)

// Supported 判断能否做持有模拟：目前只支持沪深 A 股个股。
func Supported(exCode string) error {
	code := strings.ToUpper(strings.TrimSpace(exCode))
	if err := backtest.Supported(code); err != nil {
		return fmt.Errorf("模拟投资目前只支持沪深 A 股个股，%s 不支持", exCode)
	}
	if !strings.HasPrefix(code, "SH") && !strings.HasPrefix(code, "SZ") {
		return fmt.Errorf("模拟投资目前只支持沪深 A 股个股，北交所 %s 暂不支持", exCode)
	}
	return nil
}

func quoteReq(exCode, begin, end string, fqt eastmoney.FuQuanType) *eastmoney.GetQuoteHistoryReq {
	req := &eastmoney.GetQuoteHistoryReq{Code: exCode[2:], MarketCode: int(eastmoney.MarketTypeSzSe), FQT: fqt, Freq: eastmoney.FreqDay, Begin: compact(begin), End: compact(end)}
	if strings.HasPrefix(exCode, "SH") {
		req.MarketCode = int(eastmoney.MarketTypeSse)
	}
	return req
}

func compact(date string) string { return strings.ReplaceAll(date, "-", "") }

// Load 并发读取 begin 到 end（YYYY-MM-DD，含）的数据。不复权日线和东方财富分红送转是必需的，取不到时报错；
// 新浪分红、新浪复权因子和等比复权对照取不到时只写 Warning。
func Load(ctx context.Context, exCode, begin, end string) (*Data, error) {
	exCode = strings.ToUpper(strings.TrimSpace(exCode))
	if err := Supported(exCode); err != nil {
		return nil, err
	}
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
	return data, nil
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
// 读取数据失败时返回 *LoadError。
func Simulate(ctx context.Context, exCode string, order backtest.Order, end string, opts backtest.HoldOptions) (*backtest.HoldResult, error) {
	if err := Supported(exCode); err != nil {
		return nil, err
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
	data, err := Load(ctx, exCode, order.Date, end)
	if err != nil {
		return nil, &LoadError{err}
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
