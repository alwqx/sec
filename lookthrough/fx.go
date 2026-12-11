package lookthrough

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/alwqx/sec/provider/forex"
)

// RateTable 是同一来源、同一观测日的美元汇率：每 1 美元兑换的人民币和港元。缺失时为 nil。
type RateTable struct {
	Source          string   `json:"source"`
	PriceType       string   `json:"price_type"`
	Date            string   `json:"date"`
	ObservationTime string   `json:"observation_time,omitempty"`
	Timezone        string   `json:"timezone,omitempty"`
	USDCNY          *float64 `json:"usd_cny"`
	USDHKD          *float64 `json:"usd_hkd"`
}

// FXRate 是一次折算所用的汇率：1 单位 From 兑换 Rate 单位 To。
type FXRate struct {
	From    string  `json:"from"`
	To      string  `json:"to"`
	Rate    float64 `json:"rate"`
	Formula string  `json:"formula"`
}

// Total 是按同源汇率折算到一个币种后的组合总计。
type Total struct {
	Currency string     `json:"currency"`
	Rates    []FXRate   `json:"rates"`
	FX       *RateTable `json:"fx"` // 持仓都已是目标币种、不需要换算时为 nil
	Bucket   Bucket     `json:"bucket"`
	Note     string     `json:"note"`
}

// ValidCurrency 校验折算币种。
func ValidCurrency(c string) (string, error) {
	c = strings.ToUpper(strings.TrimSpace(c))
	if !slices.Contains(Currencies, c) {
		return "", fmt.Errorf("折算币种须为 %s 之一", strings.Join(Currencies, "、"))
	}
	return c, nil
}

// neededPairs 返回把 currencies 折成 target 需要的美元汇率（USD/CNY、USD/HKD）。
func neededPairs(currencies []string, target string) []string {
	need := map[string]bool{}
	for _, c := range currencies {
		if c == target {
			continue
		}
		for _, x := range []string{c, target} {
			switch x {
			case CNY:
				need["USD/CNY"] = true
			case HKD:
				need["USD/HKD"] = true
			}
		}
	}
	out := []string{}
	for _, pair := range forex.FREDPairs {
		if need[pair] {
			out = append(out, pair)
		}
	}
	return out
}

// RatesFromResult 从同一个汇率结果中取 pairs 都有数值的最近一个观测日，不同日期的数值不拼接。
func RatesFromResult(res *forex.Result, pairs []string) (*RateTable, error) {
	if res == nil {
		return nil, errors.New("没有汇率数据")
	}
	byDate := map[string]map[string]float64{}
	for _, obs := range res.Observations {
		if obs.Value == nil || *obs.Value <= 0 {
			continue
		}
		if byDate[obs.Date] == nil {
			byDate[obs.Date] = map[string]float64{}
		}
		byDate[obs.Date][obs.Pair] = *obs.Value
	}
	best := ""
	for date, values := range byDate {
		complete := true
		for _, pair := range pairs {
			if _, ok := values[pair]; !ok {
				complete = false
			}
		}
		if complete && date > best {
			best = date
		}
	}
	if best == "" {
		return nil, fmt.Errorf("没有同一天都有数值的 %s", strings.Join(pairs, "、"))
	}
	t := &RateTable{Source: res.Provider, PriceType: res.PriceType, Date: best, ObservationTime: res.ObservationTime, Timezone: res.Timezone}
	if v, ok := byDate[best]["USD/CNY"]; ok {
		t.USDCNY = ptr(v)
	}
	if v, ok := byDate[best]["USD/HKD"]; ok {
		t.USDHKD = ptr(v)
	}
	return t, nil
}

// usdPer 返回 1 美元兑换的 c 币种数量和对应的货币对。
func (t *RateTable) usdPer(c string) (float64, string, error) {
	switch c {
	case USD:
		return 1, "", nil
	case CNY:
		if t.USDCNY != nil {
			return *t.USDCNY, "USD/CNY", nil
		}
	case HKD:
		if t.USDHKD != nil {
			return *t.USDHKD, "USD/HKD", nil
		}
	}
	return 0, "", fmt.Errorf("缺少 USD/%s 汇率", c)
}

// Rate 返回 1 单位 from 兑换的 to 数量，以美元为中间货币。t 为 nil 时只能换算同币种。
func (t *RateTable) Rate(from, to string) (FXRate, error) {
	if from == to {
		return FXRate{From: from, To: to, Rate: 1, Formula: "同币种"}, nil
	}
	if t == nil {
		return FXRate{}, fmt.Errorf("缺少 %s/%s 汇率", from, to)
	}
	fromPer, fromPair, err := t.usdPer(from)
	if err != nil {
		return FXRate{}, err
	}
	toPer, toPair, err := t.usdPer(to)
	if err != nil {
		return FXRate{}, err
	}
	formula := ""
	switch {
	case fromPair == "":
		formula = toPair
	case toPair == "":
		formula = "1 ÷ " + fromPair
	default:
		formula = toPair + " ÷ " + fromPair
	}
	return FXRate{From: from, To: to, Rate: toPer / fromPer, Formula: formula}, nil
}

// Convert 把各币种小计按同一观测日的汇率折成 target 并相加，比率按折算后的合计和覆盖市值重新计算。
// 持仓都已是 target 时不需要汇率，t 可以为 nil。
func Convert(r *Report, target string, t *RateTable) (*Total, error) {
	total := &Total{Currency: target, Rates: []FXRate{}, Bucket: Bucket{Currency: target}}
	for _, b := range r.Buckets {
		rate, err := t.Rate(b.Currency, target)
		if err != nil {
			return nil, err
		}
		if b.Currency != target {
			total.Rates = append(total.Rates, rate)
		}
		total.Bucket.merge(b, rate.Rate)
	}
	total.Bucket.finish()
	if len(total.Rates) == 0 {
		total.Note = fmt.Sprintf("持仓均为 %s，无需汇率折算。", target)
		return total, nil
	}
	if t == nil {
		return nil, fmt.Errorf("缺少汇率")
	}
	fx := *t
	total.FX = &fx
	total.Note = fmt.Sprintf("按 %s %s（%s）同一观测日的汇率折算，只用于汇总，不代表实际可兑换价格；持仓市值和盈余用同一汇率，比率不受汇率影响。", t.Source, t.Date, t.PriceType)
	return total, nil
}

// merge 把另一币种的小计按 rate 折算后累加。
func (b *Bucket) merge(o Bucket, rate float64) {
	b.Holdings += o.Holdings
	b.NoPrice += o.NoPrice
	b.MarketValue += o.MarketValue * rate
	b.ProfitCovered += o.ProfitCovered * rate
	b.DividendCovered += o.DividendCovered * rate
	b.OwnerCovered += o.OwnerCovered * rate
	b.OwnerAvgCovered += o.OwnerAvgCovered * rate
	for _, pair := range []struct{ dst, src **float64 }{
		{&b.LookProfit, &o.LookProfit}, {&b.LookDividend, &o.LookDividend}, {&b.LookRetained, &o.LookRetained},
		{&b.LookOwner, &o.LookOwner}, {&b.LookOwnerAvg, &o.LookOwnerAvg},
	} {
		if *pair.src != nil {
			addTo(pair.dst, **pair.src*rate)
		}
	}
}
