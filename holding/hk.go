package holding

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/alwqx/sec/backtest"
	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/history"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/utils"
)

// hkStockCode 匹配港股数字代码，如 HK00700。港股指数（HKHSI）在 Classify 里先按指数排除。
var hkStockCode = regexp.MustCompile(`^HK[0-9]{5}$`)

// 测试替换上游请求。
var (
	getHKDividends = eastmoney.GetHKDividends
	getHKLot       = sina.QueryHKLotSize
)

// bonusDenominators 是送股比例（1 股变 n/m 股，n > m）允许的分母：1 拆 5 是 5/1，2 送 1 是 3/2，10 送 1 是 11/10，20 送 1 是 21/20。
// 合股只认 1/m（如 10 合 1 是 1/10）。其余比例（如 0.9 推出的 10/9）多半是供股等没有记录的除权，不当作股数变化。
var bonusDenominators = []int{1, 2, 4, 5, 10, 20}

// maxConsolidation 是合股比例 1/m 的最大 m。
const maxConsolidation = 100

// splitSnapTolerance 是把因子推出的股数比例归到简单分数时允许的相对误差。它比核对阈值 ratioTolerance（0.5%）小，
// 刚超过 0.5% 的数据误差（如 1.006）归不到任何允许的比例；而且只有因子里在这个窗口确实有除权（len(w.dates) > 0）时才补 Split，
// 并总会写 Warning，误归类的风险较低。
const splitSnapTolerance = 0.003

// snapRatio 把股数比例归到港股常见的送股、拆股或合股比例，归不上时返回 false。
func snapRatio(value float64) (float64, bool) {
	if value <= 0 || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, false
	}
	near := func(snapped float64) bool { return math.Abs(snapped/value-1) < splitSnapTolerance }
	if value < 1 {
		m := math.Round(1 / value)
		if m >= 2 && m <= maxConsolidation && near(1/m) {
			return 1 / m, true
		}
		return 0, false
	}
	for _, m := range bonusDenominators {
		n := math.Round(value * float64(m))
		if n > float64(m) && near(n/float64(m)) {
			return n / float64(m), true
		}
	}
	return 0, false
}

// hkCurrencyNames 是流水里的币种名称。
var hkCurrencyNames = map[string]string{
	"HKD": "港币", "CNY": "人民币", "USD": "美元", "GBP": "英镑", "EUR": "欧元",
	"SGD": "新加坡元", "AUD": "澳元", "JPY": "日元", "CAD": "加元",
}

func hkLabel(d *eastmoney.HKDividend) string {
	return strings.TrimSpace(d.FiscalYear + " " + d.Type)
}

// HKActions 把东方财富港股分红派息换成 begin 到 end（含）之间的现金事件，金额用折合港币的每股金额（HKDAmount）：
//   - HKDEstimated 时在流水里标注「港币金额为折算值」；可选择以股代息的按现金处理并标注。
//   - 实物分派、送股、红利认股权证等没有金额的分配，以及没有折合港币金额的分配不计入，写 Warning。
//
// 送股和拆合股不在这里处理，由 CheckHKActions 按复权因子补上。第三个返回值是有实物分派或红利认股权证的除净日：
// 这些日子复权因子里的除权来自分派的股份或权证，不是股数变化，CheckHKActions 不据此补送股或拆合股。
func HKActions(dividends []*eastmoney.HKDividend, begin, end string) ([]backtest.Action, []string, []string) {
	actions := []backtest.Action{}
	warnings := []string{}
	inSpecie := []string{}
	for _, d := range dividends {
		if d == nil || len(d.ExDate) != 10 || d.ExDate < begin || d.ExDate > end {
			continue
		}
		label := hkLabel(d)
		switch {
		case d.HKDAmount != nil && *d.HKDAmount > 0:
			note := fmt.Sprintf("每股派港币 %s 元", trim(*d.HKDAmount))
			if d.Currency != "" && d.Currency != "HKD" && d.Amount != nil {
				name := hkCurrencyNames[d.Currency]
				if name == "" {
					name = d.Currency
				}
				note = fmt.Sprintf("每股派%s %s 元，折合港币 %s 元", name, trim(*d.Amount), trim(*d.HKDAmount))
			}
			if label != "" {
				note = label + "：" + note
			}
			if d.HKDEstimated {
				note += "（港币金额为折算值）"
			}
			if d.Scrip {
				note += "（可选择以股代息，按现金计算）"
			}
			actions = append(actions, backtest.Action{ExDate: d.ExDate, Cash: *d.HKDAmount, Source: "eastmoney", Note: note})
		case d.Amount != nil:
			warnings = append(warnings, fmt.Sprintf("%s %s「%s」没有折合港币的金额，没有计入", d.ExDate, label, d.Plan))
		case isInSpecie(d.Plan):
			inSpecie = append(inSpecie, d.ExDate)
			warnings = append(warnings, fmt.Sprintf("%s %s「%s」是实物分派或红利认股权证，没有金额，没有计入，当日总资产会出现虚假下跌", d.ExDate, label, d.Plan))
		default:
			warnings = append(warnings, fmt.Sprintf("%s %s「%s」不是现金分配，没有金额，没有计入；送股和拆合股按复权因子核对补上", d.ExDate, label, d.Plan))
		}
	}
	sort.SliceStable(actions, func(i, j int) bool { return actions[i].ExDate < actions[j].ExDate })
	sort.Strings(inSpecie)
	sort.Strings(warnings)
	return actions, warnings, inSpecie
}

// isInSpecie 判断非现金方案是不是实物分派（如「每10股分派1股美团B类普通股股份」）或红利认股权证（如「每12股派送1股红利认股权证」）。
// 送股写作「每10股派送10股」，不含「分派」。
func isInSpecie(plan string) bool {
	return strings.Contains(plan, "认股权证") || strings.Contains(plan, "分派") || strings.Contains(plan, "实物")
}

// CheckHKActions 用新浪港股等比复权因子核对现金事件，口径同 CheckActions：按结算的交易日分组，
// 事件推出的比例 (前收 − 每股现金) ÷ 前收 和因子相邻两段 Scale 之比相差超过 0.5% 时：
//   - 差额能归成港股常见的股数比例（见 snapRatio）时，认为是送股或拆合股，生成 Split 事件（Source 为 factor）并写 Warning；
//   - 归不上时只写 Warning，不修正（供股、实物分派等）。
//
// inSpecie 是有实物分派或红利认股权证的除净日（HKActions 的第三个返回值），这些日子所在的窗口不补股数变化、不再提示，
// HKActions 已经写了 Warning。返回的是补出的 Split 事件，调用方并入现金事件。
func CheckHKActions(bars []backtest.Bar, actions []backtest.Action, segments []sina.AdjustSegment, inSpecie []string) ([]backtest.Action, []string) {
	splits := []backtest.Action{}
	warnings := []string{}
	if len(segments) == 0 {
		return splits, warnings
	}
	for _, s := range segments {
		if s.Offset != 0 || s.Scale <= 0 {
			return splits, append(warnings, "新浪复权因子不是等比口径，没有核对除权比例，送股和拆合股不会计入")
		}
	}
	type window struct {
		date      string // 结算的交易日
		dates     []string
		factor    float64
		cash      float64
		hasEvent  bool
		inSpecie  bool
		prevClose float64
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
			w = &window{date: bars[i].Date, factor: 1, prevClose: prev}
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
	for _, a := range actions {
		if i := locate(a.ExDate); i > 0 {
			w := get(i)
			w.hasEvent = true
			w.cash += a.Cash
		}
	}
	for _, date := range inSpecie {
		if i := locate(date); i > 0 {
			get(i).inSpecie = true
		}
	}
	indexes := make([]int, 0, len(windows))
	for i := range windows {
		indexes = append(indexes, i)
	}
	sort.Ints(indexes)
	for _, i := range indexes {
		w := windows[i]
		if w.prevClose <= 0 || w.inSpecie {
			continue
		}
		event := (w.prevClose - w.cash) / w.prevClose
		if math.Abs(event/w.factor-1) <= ratioTolerance {
			continue
		}
		date := w.date
		if len(w.dates) > 0 {
			date = w.dates[0]
		}
		// 先分红后拆股：除权后价格 = (前收 − 现金) ÷ 股数比例，所以股数比例 = 事件比例 ÷ 因子比例。
		if ratio, ok := snapRatio(event / w.factor); ok && len(w.dates) > 0 {
			splits = append(splits, backtest.Action{ExDate: date, Split: ratio, Source: "factor"})
			kind := "送股或拆股"
			if ratio < 1 {
				kind = "合股"
			}
			warnings = append(warnings, fmt.Sprintf("%s 按现金分红推算的除权比例 %.4f 和复权因子 %.4f 对不上，按复权因子补一次%s（1 股变 %s 股），请以公司公告为准", date, event, w.factor, kind, trim(ratio)))
			continue
		}
		if !w.hasEvent {
			warnings = append(warnings, fmt.Sprintf("%s 有除权但没有分红记录，可能是供股或实物分派，当日总资产会出现虚假下跌", date))
			continue
		}
		warnings = append(warnings, fmt.Sprintf("%s 除权比例对不上：按分红推算 %.4f，按复权因子 %.4f，相差 %.2f%%，可能有遗漏或错误的记录", w.date, event, w.factor, math.Abs(event/w.factor-1)*100))
	}
	return splits, warnings
}

// loadHKStock 读取港股的数据：不复权日线和东方财富港股分红派息是必需的；
// 新浪港股复权因子（核对、补送股和拆合股）和等比复权对照取不到时只写 Warning。
func loadHKStock(ctx context.Context, exCode, begin, end string) (*Data, error) {
	var (
		bars, reference                *history.Result
		dividends                      []*eastmoney.HKDividend
		segments                       []sina.AdjustSegment
		barsErr, divErr, factErr, refE error
	)
	ff := utils.NewFailFast(ctx)
	ff.Required("history.Get", &barsErr, func(ctx context.Context) error {
		var err error
		bars, err = getHistory(ctx, quoteReq(exCode, begin, end, eastmoney.QuoteFQTDefault))
		return err
	})
	ff.Required("eastmoney.GetHKDividends", &divErr, func(ctx context.Context) error {
		var err error
		dividends, err = getHKDividends(ctx, exCode[2:])
		return err
	})
	ff.Optional("sina.QueryAdjustFactors", &factErr, func(ctx context.Context) error {
		var err error
		segments, err = getAdjustFactors(ctx, exCode)
		return err
	})
	ff.Optional("history.Get ratio", &refE, func(ctx context.Context) error {
		var err error
		reference, err = getHistory(ctx, quoteReq(exCode, begin, end, eastmoney.QuoteFQTRatio))
		return err
	})
	ff.Wait()
	if barsErr != nil {
		return nil, fmt.Errorf("查询不复权日线失败: %w", barsErr)
	}
	if divErr != nil {
		return nil, fmt.Errorf("查询东方财富港股分红派息失败: %w", divErr)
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
	actions, warnings, inSpecie := HKActions(dividends, begin, end)
	data.Warnings = append(data.Warnings, warnings...)
	if factErr != nil {
		data.Warnings = append(data.Warnings, fmt.Sprintf("新浪港股复权因子取不到，没有核对除权比例，送股和拆合股不会计入: %v", factErr))
	} else {
		splits, warnings := CheckHKActions(data.Bars, actions, segments, inSpecie)
		actions = append(actions, splits...)
		sort.SliceStable(actions, func(i, j int) bool { return actions[i].ExDate < actions[j].ExDate })
		data.Warnings = append(data.Warnings, warnings...)
	}
	data.Actions = actions
	appendCommonWarningsAndRef(data, end, reference, refE)
	return data, nil
}
