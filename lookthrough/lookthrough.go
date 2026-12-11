// Package lookthrough 计算自选持仓的看透盈余（Look-Through Earnings，巴菲特 1990、1991 年致股东信）：
// 把用户填了持仓股数的自选证券当作“按比例拥有的一家企业”，按所有权比例汇总底层盈余，并拆成现金分红和留存再投资。
//
// 所有权比例 = 持仓股数 ÷ 当前总股本，乘以公司层面的盈余，不用“股数 × 历史每股收益”，拆股、送转不会造成误差。
// 金额都是公司层面、税前口径；股数是用户维护的当前快照，sec 不记录交易流水、成本，也不自动除权调仓。
package lookthrough

import (
	"fmt"
	"sort"
	"strings"

	"github.com/alwqx/sec/types"
	"github.com/alwqx/sec/valuation"
	"github.com/alwqx/sec/watchlist"
)

// 盈余口径。
const (
	PeriodAnnual = "annual" // 最近一个年报，能拆分分红与留存
	PeriodTTM    = "ttm"    // 最近四个季度
)

// 币种。
const (
	CNY = "CNY"
	USD = "USD"
	HKD = "HKD"
)

// Currencies 是支持的汇总币种，也是分币种小计的顺序。
var Currencies = []string{CNY, USD, HKD}

// Disclaimer 是看透盈余的免责声明。
const Disclaimer = "看透盈余按持仓股数和最新已披露财报机械计算，是公司层面税前口径的事实汇总，不构成投资建议。"

// Input 是一只持仓的计算输入。Basics 为 nil 时不计算盈余，原因见 Reason；Price 是行情兜底价格，用于计算未覆盖持仓的市值。
type Input struct {
	Item      watchlist.Item
	Basics    *valuation.Basics
	Reason    string
	Price     *float64
	PriceDate string
}

// Row 是一只持仓的看透盈余明细。公司层面金额和应占金额都是 Currency 原币；无法计算为 nil，原因见 Notes。
type Row struct {
	ExCode       string   `json:"ex_code"`
	Name         string   `json:"name"`
	SecurityType string   `json:"security_type"`
	Currency     string   `json:"currency"`
	Shares       float64  `json:"shares"` // 用户填写的持仓股数
	Price        *float64 `json:"price"`
	TradeDate    string   `json:"trade_date,omitempty"`
	MarketValue  *float64 `json:"market_value"` // 持仓市值 = 持仓股数 × 价格
	TotalShares  *float64 `json:"total_shares"` // 公司当前总股本
	Ownership    *float64 `json:"ownership"`    // 所有权比例 = 持仓股数 ÷ 当前总股本（小数，不是 %）

	Period     string   `json:"period"`
	FiscalYear string   `json:"fiscal_year,omitempty"`
	ReportEnd  string   `json:"report_end,omitempty"`
	NetProfit  *float64 `json:"net_profit"`  // 公司归母净利润
	LookProfit *float64 `json:"look_profit"` // 应占归母净利润 = 所有权比例 × 归母净利润

	DividendPerShare *float64 `json:"dividend_per_share"` // 同一财年税前每股现金分红，按当前股本口径
	DividendPending  bool     `json:"dividend_pending,omitempty"`
	LookDividend     *float64 `json:"look_dividend"` // 应占分红 = 持仓股数 × 每股分红
	LookRetained     *float64 `json:"look_retained"` // 应占留存 = 应占净利润 − 应占分红，可为负

	OwnerYear       string   `json:"owner_year,omitempty"`
	OwnerEarnings   *float64 `json:"owner_earnings"`    // 公司最近财年所有者收益
	LookOwner       *float64 `json:"look_owner"`        // 应占所有者收益
	OwnerAverage    *float64 `json:"owner_average"`     // 公司近 3 年所有者收益均值
	OwnerAverageFor string   `json:"owner_average_for"` // 均值覆盖的财年，如 2023–2025
	LookOwnerAvg    *float64 `json:"look_owner_average"`

	Source string   `json:"source,omitempty"` // 公司层面数据的来源
	Notes  []string `json:"notes"`
}

// Bucket 是一个币种的汇总。各合计只计入有对应数据的持仓，覆盖市值与之对应；比率只用对应的覆盖市值作分母。
type Bucket struct {
	Currency    string  `json:"currency"`
	Holdings    int     `json:"holdings"`
	MarketValue float64 `json:"market_value"` // 全部有价格的持仓市值
	NoPrice     int     `json:"no_price"`     // 没有价格、未计入市值的持仓数

	ProfitCovered  float64  `json:"profit_covered_market_value"`
	ProfitCoverage *float64 `json:"profit_coverage"` // 有净利润数据的持仓市值占比，单位 %
	LookProfit     *float64 `json:"look_profit"`
	PE             *float64 `json:"pe"`             // 覆盖市值 ÷ 应占净利润；应占净利润不为正时为 nil
	EarningsYield  *float64 `json:"earnings_yield"` // 应占净利润 ÷ 覆盖市值，单位 %

	DividendCovered float64  `json:"dividend_covered_market_value"`
	LookDividend    *float64 `json:"look_dividend"`
	LookRetained    *float64 `json:"look_retained"`
	PayoutRatio     *float64 `json:"payout_ratio"` // 应占分红 ÷ 同口径应占净利润，单位 %；净利润不为正时为 nil

	OwnerCovered  float64  `json:"owner_covered_market_value"`
	OwnerCoverage *float64 `json:"owner_coverage"`
	LookOwner     *float64 `json:"look_owner"`
	OwnerYield    *float64 `json:"owner_yield"`

	OwnerAvgCovered float64  `json:"owner_average_covered_market_value"`
	LookOwnerAvg    *float64 `json:"look_owner_average"`
	OwnerAvgYield   *float64 `json:"owner_average_yield"`
}

// Report 是看透盈余结果。Total 只在指定折算币种时有值。
type Report struct {
	Period      string    `json:"period"`
	Tag         string    `json:"tag,omitempty"`
	Rows        []Row     `json:"rows"`
	Buckets     []Bucket  `json:"buckets"`
	Total       *Total    `json:"total"`
	FiscalYears []YearMix `json:"fiscal_years"` // 已覆盖持仓的报告期分布
	Notes       []string  `json:"notes"`
	Disclaimer  string    `json:"disclaimer"`
}

// YearMix 是一个报告期的持仓数。
type YearMix struct {
	Label string `json:"label"`
	Count int    `json:"count"`
}

// Compute 计算各持仓明细和分币种汇总。inputs 只应包含已填持仓股数的自选证券，period 为 annual 或 ttm。
func Compute(inputs []Input, period string) *Report {
	if period == "" {
		period = PeriodAnnual
	}
	r := &Report{Period: period, Rows: []Row{}, Buckets: []Bucket{}, FiscalYears: []YearMix{}, Disclaimer: Disclaimer}
	for _, in := range inputs {
		r.Rows = append(r.Rows, computeRow(in, period))
	}
	r.Buckets = summarize(r.Rows)
	r.FiscalYears = fiscalMix(r.Rows, period)
	r.Notes = reportNotes(r)
	return r
}

// CurrencyOf 返回证券报价币种：A 股和场外基金 CNY，港股 HKD，美股 USD；
// 沪市 B 股（SH900）USD，深市 B 股（SZ200）HKD，港股人民币柜台（HK8xxxx）CNY。
func CurrencyOf(item watchlist.Item) string {
	switch {
	case strings.HasPrefix(item.ExCode, "SH900"):
		return USD
	case strings.HasPrefix(item.ExCode, "SZ200"):
		return HKD
	case IsHKRMBCounter(item.ExCode):
		return CNY
	}
	switch item.Exchange {
	case types.ExChangeHKex:
		return HKD
	case types.ExChangeNyse, types.ExChangeNasdaq:
		return USD
	}
	return CNY
}

// IsBShare 判断是否沪深 B 股：股价是美元或港元，利润是人民币，总股本还包含 A 股，不能直接按比例汇总。
func IsBShare(exCode string) bool {
	return strings.HasPrefix(exCode, "SH900") || strings.HasPrefix(exCode, "SZ200")
}

// IsHKRMBCounter 判断是否港股人民币柜台（如 HK80700），报价是人民币，财报按港币柜台查询。
func IsHKRMBCounter(exCode string) bool {
	return len(exCode) == 7 && strings.HasPrefix(exCode, "HK8")
}

func computeRow(in Input, period string) Row {
	item := in.Item
	row := Row{ExCode: item.ExCode, Name: item.Name, SecurityType: string(item.SecurityType), Currency: CurrencyOf(item), Period: period, Notes: []string{}}
	if item.Shares != nil {
		row.Shares = *item.Shares
	}
	b := in.Basics
	if b != nil && b.Currency != "" {
		row.Currency = b.Currency
	}
	switch {
	case b != nil && b.Price > 0:
		row.Price, row.TradeDate = ptr(b.Price), b.TradeDate
	case in.Price != nil && *in.Price > 0:
		row.Price, row.TradeDate = ptr(*in.Price), in.PriceDate
	}
	if row.Price != nil {
		row.MarketValue = ptr(row.Shares * *row.Price)
	}
	if b == nil {
		reason := in.Reason
		if reason == "" {
			reason = "没有财报数据"
		}
		row.Notes = append(row.Notes, reason)
		if row.Price == nil {
			row.Notes = append(row.Notes, "没有价格，未计入持仓市值")
		}
		return row
	}
	// 有财报但没有价格的持仓不计入分币种汇总，否则盈余和覆盖市值对不上。
	if row.Price == nil {
		row.Notes = append(row.Notes, "没有价格，未计入持仓市值和分币种汇总")
	}
	if b.Name != "" {
		row.Name = b.Name
	}
	row.Source = b.Source
	if b.SharesNote != "" {
		row.Notes = append(row.Notes, "股本："+strings.TrimSpace(b.SharesNote))
	}
	if b.Shares <= 0 {
		row.Notes = append(row.Notes, "当前总股本不可用，无法计算所有权比例")
		return row
	}
	p := row.Shares / b.Shares
	row.TotalShares, row.Ownership = ptr(b.Shares), ptr(p)
	if p > 1 {
		row.Notes = append(row.Notes, "持仓股数超过当前总股本，请检查股数")
	}

	profit, note := b.Annual, b.AnnualNote
	if period == PeriodTTM {
		profit, note = b.TTM, b.TTMNote
	}
	if profit != nil {
		row.FiscalYear, row.ReportEnd = profit.FiscalYear, profit.ReportEnd
		row.NetProfit, row.LookProfit = ptr(profit.Profit), ptr(p*profit.Profit)
		if note != "" {
			row.Notes = append(row.Notes, note)
		}
	} else {
		if note == "" {
			note = "归母净利润不可用"
		}
		row.Notes = append(row.Notes, note)
	}

	// 分红按财年披露，只在年报口径下与同一财年的净利润配对拆分。
	if period == PeriodAnnual && row.LookProfit != nil {
		switch d := b.Dividend; {
		case d == nil:
			reason := b.DividendNote
			if reason == "" {
				reason = "现金分红不可用"
			}
			row.Notes = append(row.Notes, reason+"，不拆分分红与留存")
		case d.FiscalYear != row.FiscalYear:
			row.Notes = append(row.Notes, fmt.Sprintf("分红财年（%s）与净利润财年（%s）不一致，不拆分分红与留存", d.FiscalYear, row.FiscalYear))
		default:
			row.DividendPerShare, row.DividendPending = ptr(d.PerShare), d.Pending
			row.LookDividend = ptr(row.Shares * d.PerShare)
			row.LookRetained = ptr(*row.LookProfit - *row.LookDividend)
			if d.Note != "" {
				row.Notes = append(row.Notes, "分红："+d.Note)
			}
		}
	}

	ownerRow(&row, b, p)
	return row
}

// ownerRow 填写最近财年和近 3 年均值的应占所有者收益。
func ownerRow(row *Row, b *valuation.Basics, p float64) {
	if len(b.OwnerYears) == 0 {
		note := b.OwnerNote
		if note == "" {
			note = "没有年报现金流量表"
		}
		row.Notes = append(row.Notes, "所有者收益："+note)
		return
	}
	latest := b.OwnerYears[0]
	row.OwnerYear = latest.Year
	if latest.Owner != nil {
		row.OwnerEarnings, row.LookOwner = ptr(*latest.Owner), ptr(p**latest.Owner)
	} else {
		reason := latest.Note
		if reason == "" {
			reason = "缺少科目"
		}
		row.Notes = append(row.Notes, fmt.Sprintf("所有者收益：%s 年报%s", latest.Year, reason))
	}
	const years = 3
	if len(b.OwnerYears) < years {
		row.Notes = append(row.Notes, fmt.Sprintf("所有者收益只有 %d 个财年，不计算 3 年均值", len(b.OwnerYears)))
		return
	}
	sum := 0.0
	for _, y := range b.OwnerYears[:years] {
		if y.Owner == nil {
			row.Notes = append(row.Notes, fmt.Sprintf("所有者收益：%s 年报缺少科目，不计算 3 年均值", y.Year))
			return
		}
		sum += *y.Owner
	}
	row.OwnerAverage = ptr(sum / years)
	row.OwnerAverageFor = b.OwnerYears[years-1].Year + "–" + latest.Year
	row.LookOwnerAvg = ptr(p * *row.OwnerAverage)
}

func summarize(rows []Row) []Bucket {
	byCurrency := map[string]*Bucket{}
	order := []string{}
	for _, row := range rows {
		b, ok := byCurrency[row.Currency]
		if !ok {
			b = &Bucket{Currency: row.Currency}
			byCurrency[row.Currency] = b
			order = append(order, row.Currency)
		}
		b.add(row)
	}
	sort.SliceStable(order, func(i, j int) bool { return currencyRank(order[i]) < currencyRank(order[j]) })
	out := make([]Bucket, 0, len(order))
	for _, c := range order {
		b := byCurrency[c]
		b.finish()
		out = append(out, *b)
	}
	return out
}

func currencyRank(c string) int {
	for i, v := range Currencies {
		if v == c {
			return i
		}
	}
	return len(Currencies)
}

func addTo(sum **float64, v float64) {
	if *sum == nil {
		*sum = ptr(0)
	}
	**sum += v
}

func (b *Bucket) add(row Row) {
	b.Holdings++
	if row.MarketValue == nil {
		b.NoPrice++
		return
	}
	mv := *row.MarketValue
	b.MarketValue += mv
	if row.LookProfit != nil {
		b.ProfitCovered += mv
		addTo(&b.LookProfit, *row.LookProfit)
	}
	if row.LookDividend != nil && row.LookRetained != nil {
		b.DividendCovered += mv
		addTo(&b.LookDividend, *row.LookDividend)
		addTo(&b.LookRetained, *row.LookRetained)
	}
	if row.LookOwner != nil {
		b.OwnerCovered += mv
		addTo(&b.LookOwner, *row.LookOwner)
	}
	if row.LookOwnerAvg != nil {
		b.OwnerAvgCovered += mv
		addTo(&b.LookOwnerAvg, *row.LookOwnerAvg)
	}
}

// finish 计算覆盖率和比率。
func (b *Bucket) finish() {
	b.ProfitCoverage, b.OwnerCoverage = ratio(b.ProfitCovered, b.MarketValue), ratio(b.OwnerCovered, b.MarketValue)
	b.PE, b.EarningsYield = nil, nil
	if b.LookProfit != nil && b.ProfitCovered > 0 {
		b.EarningsYield = ptr(*b.LookProfit / b.ProfitCovered * 100)
		if *b.LookProfit > 0 {
			b.PE = ptr(b.ProfitCovered / *b.LookProfit)
		}
	}
	b.PayoutRatio = nil
	if b.LookDividend != nil && b.LookRetained != nil {
		if profit := *b.LookDividend + *b.LookRetained; profit > 0 {
			b.PayoutRatio = ptr(*b.LookDividend / profit * 100)
		}
	}
	b.OwnerYield, b.OwnerAvgYield = yield(b.LookOwner, b.OwnerCovered), yield(b.LookOwnerAvg, b.OwnerAvgCovered)
}

func ratio(part, whole float64) *float64 {
	if whole <= 0 {
		return nil
	}
	return ptr(part / whole * 100)
}

func yield(value *float64, covered float64) *float64 {
	if value == nil || covered <= 0 {
		return nil
	}
	return ptr(*value / covered * 100)
}

// fiscalMix 统计已覆盖持仓的报告期分布：年报按财年，TTM 按截止日。
func fiscalMix(rows []Row, period string) []YearMix {
	counts := map[string]int{}
	for _, row := range rows {
		if row.LookProfit == nil || row.MarketValue == nil {
			continue
		}
		label := row.FiscalYear + " 年报"
		if period == PeriodTTM {
			label = "TTM 截至 " + row.ReportEnd
			if row.ReportEnd == "" {
				label = "TTM 截止日未知"
			}
		}
		counts[label]++
	}
	out := make([]YearMix, 0, len(counts))
	for label, count := range counts {
		out = append(out, YearMix{Label: label, Count: count})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Label > out[j].Label })
	return out
}

func reportNotes(r *Report) []string {
	notes := []string{
		"所有权比例 = 持仓股数 ÷ 当前总股本，再乘以公司层面的盈余，不用“股数 × 历史每股收益”，拆股、送转不会造成误差；美股多类股票的总股本按所查这类股票折算。",
		"持仓股数是用户维护的当前快照：sec 不记录交易流水和成本，发生拆股、送转或加减仓后需要用 sec watch position 手动更新。",
		"金额是公司层面税前口径：分红未扣个人红利税，留存未考虑资本利得税；亏损和负留存按负数计入，不截断为 0。",
		"组合 PE、收益率只用对应的已覆盖持仓市值作分母；未覆盖的持仓（基金、外国公司 ADS、缺少数据的证券）不计入盈余，也不计入分母。",
	}
	if r.Period == PeriodTTM {
		notes = append(notes, "TTM 口径不拆分分红与留存：现金分红按财年披露，与最近四个季度的利润期间不一致；所有者收益始终按年报。")
	} else {
		notes = append(notes, "年报口径的分红与留存按同一财年配对；A 股含已公告未除息的方案，美股为现金流量表中该财年实际支付的股息，港股为该财年已除净和已宣派的分红。")
	}
	noPrice := 0
	for _, b := range r.Buckets {
		noPrice += b.NoPrice
	}
	if noPrice > 0 {
		notes = append(notes, fmt.Sprintf("%d 只持仓没有价格，不计入持仓市值和分币种汇总（含其应占盈余），见逐只说明。", noPrice))
	}
	if len(r.FiscalYears) > 1 {
		parts := make([]string, 0, len(r.FiscalYears))
		for _, m := range r.FiscalYears {
			parts = append(parts, fmt.Sprintf("%s %d 只", m.Label, m.Count))
		}
		notes = append(notes, "各持仓使用各自最新已披露的报告，组合汇总跨越不同期间："+strings.Join(parts, "、")+"。")
	}
	if len(r.Buckets) > 1 {
		notes = append(notes, multiCurrencyNote)
	}
	return notes
}

// multiCurrencyNote 在没有指定折算币种时提示。
const multiCurrencyNote = "不同币种分别小计，不直接相加；需要总计时用 --currency 按同源汇率折算。"

func ptr(v float64) *float64 { return &v }
