// Package quality 汇总一家公司近 10 年的生意质量：ROE 与杠杆、利润率稳定性、利润的现金含量、资本需求与偿债、
// 以及“留存 1 元是否创造 1 元市值”的检验。它回答“这门生意好不好、能好多久”，和 valuation（贵不贵）分开。
//
// 所有数值都由年报确定性计算，只给事实和规则说明，不打分，不给买卖建议。无法计算的指标为 nil，并在 Note 里说明原因。
// 设计见 docs/quality.md。
package quality

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/alwqx/sec/provider/edgar"
	"github.com/alwqx/sec/types"
)

const (
	// panelYears 是面板统计的年数。
	panelYears = 10
	// roeThreshold 是统计 ROE 高于多少的年数，单位 %。
	roeThreshold = 15.0
	// minRetentionYears 是留存检验最少需要的年数，太短时市值波动远大于留存收益，比值没有意义。
	minRetentionYears = 3
	// Disclaimer 是质量面板的免责声明。
	Disclaimer = "质量指标由年报数据按固定规则机械计算，只陈述事实，不构成投资建议。"
)

var (
	// ErrNoData 表示没有可用的年报，通常是指数、基金或刚上市的公司。
	ErrNoData = errors.New("暂无年报数据（质量面板支持沪深北 A 股和美国本土上市美股，不含指数和基金）")
	// ErrUnsupported 表示暂不支持的市场或公司，比如港股和美股外国公司。
	ErrUnsupported = errors.New("质量面板暂只支持沪深北 A 股和美国本土上市美股")
)

// Year 是一个财年。金额单位是 Currency 的元，比率单位是 %，倍数没有单位。缺失或不适用时为 nil。
type Year struct {
	Year string `json:"year"` // 财年，A 股是年份，美股是 SEC 的财年
	End  string `json:"end"`  // 财年截止日

	Revenue         *float64 `json:"revenue"`
	NetProfit       *float64 `json:"net_profit"`        // 净利润，A 股含少数股东损益；美股只有归母净利润
	ParentNetProfit *float64 `json:"parent_net_profit"` // 归母净利润
	DeductNetProfit *float64 `json:"deduct_net_profit"` // 扣非归母净利润，只有 A 股

	ROE         *float64 `json:"roe"`          // A 股是年报披露的加权平均 ROE；美股是归母净利润 ÷ 平均归母股东权益
	ROESource   string   `json:"roe_source"`   // reported（年报披露）或 computed（计算）
	ROA         *float64 `json:"roa"`          // 归母净利润 ÷ 期末总资产
	TotalAssets *float64 `json:"total_assets"` // 期末总资产
	TotalEquity *float64 `json:"total_equity"` // 期末股东权益合计（含少数股东权益）
	// ParentEquity 是期末归母股东权益。
	ParentEquity     *float64 `json:"parent_equity"`
	DebtRatio        *float64 `json:"debt_ratio"`        // 资产负债率
	EquityMultiplier *float64 `json:"equity_multiplier"` // 权益乘数 = 总资产 ÷ 股东权益合计

	GrossMargin     *float64 `json:"gross_margin"`      // 毛利率，金融企业为 nil
	NetMargin       *float64 `json:"net_margin"`        // 净利率 = 净利润 ÷ 营业收入
	CostIncomeRatio *float64 `json:"cost_income_ratio"` // 成本收入比，只有 A 股金融企业

	OperatingCash *float64 `json:"operating_cash"` // 经营活动现金流净额
	CashToProfit  *float64 `json:"cash_to_profit"` // 经营现金流 ÷ 净利润，净利润不为正时为 nil
	DeductRatio   *float64 `json:"deduct_ratio"`   // 扣非归母净利润 ÷ 归母净利润，归母净利润不为正时为 nil

	Capex         *float64 `json:"capex"`           // 资本支出：A 股是购建固定资产、无形资产和其他长期资产支付的现金，美股是购置不动产、厂房和设备
	CapexToProfit *float64 `json:"capex_to_profit"` // 资本支出 ÷ 归母净利润
	InterestDebt  *float64 `json:"interest_debt"`   // 有息负债，口径见 Result.Notes
	DebtToProfit  *float64 `json:"debt_to_profit"`  // 有息负债 ÷ 归母净利润（倍）

	Dividends *float64 `json:"dividends"` // 现金分红总额：A 股按这一财年的分红方案，美股是财年内支付的普通股股息
	Retained  *float64 `json:"retained"`  // 留存收益 = 归母净利润 − 现金分红

	MarketCap     *float64 `json:"market_cap"`      // 财年末附近的总市值
	MarketCapDate string   `json:"market_cap_date"` // 市值所用收盘价的日期

	Shares      *float64 `json:"shares"`       // 总股数（未调整）：A 股是财年末股本 ÷ 每股面值，美股是 10-K 封面流通股数
	SharesDate  string   `json:"shares_date"`  // 股数的统计日
	ShareFactor *float64 `json:"share_factor"` // 统计日之后拆股、送转的累计倍数：Shares × ShareFactor 与当前（已知的最近一次拆股、送转之后）的股数同一口径
	// Buyback 是归属这一财年的回购金额：美股是现金流量表的回购普通股支出，A 股是按完成日归属这一财年的回购方案金额之和。
	Buyback *float64 `json:"buyback"`
	// BuybackPrice 是回购均价 = 回购金额 ÷ 回购股数，按回购当时的股本口径（未按之后的拆股、送转调整）。
	BuybackPrice *float64 `json:"buyback_price"`
}

// Summary 是一项指标的多年汇总。Mean、Min、Max、StdDev 是逐年数值的统计，Cumulative 是多年累计比值（分子之和 ÷ 分母之和），
// 只有累计类指标才有。Rule 是事实性的规则说明，比如“10 年中 9 年 ROE > 15%”；不适用或无法计算时 Note 说明原因。
type Summary struct {
	Key        string   `json:"key"`
	Name       string   `json:"name"`
	Unit       string   `json:"unit"` // %、倍
	Samples    int      `json:"samples"`
	Mean       *float64 `json:"mean"`
	Min        *float64 `json:"min"`
	MinYear    string   `json:"min_year,omitempty"`
	Max        *float64 `json:"max"`
	StdDev     *float64 `json:"std_dev"` // 总体标准差
	Latest     *float64 `json:"latest"`
	LatestYear string   `json:"latest_year,omitempty"`
	Cumulative *float64 `json:"cumulative"`
	Above      *int     `json:"above,omitempty"`     // 高于 Threshold 的年数，只有 ROE
	Threshold  *float64 `json:"threshold,omitempty"` // 单位同 Unit
	Rule       string   `json:"rule"`
	Note       string   `json:"note,omitempty"`
}

// Retention 是“留存 1 元是否创造 1 元市值”的检验（巴菲特 1984 年致股东信、伯克希尔股东手册）和增量 ROE。
type Retention struct {
	Applicable bool   `json:"applicable"`
	FromYear   string `json:"from_year"` // 累计留存收益的起止财年
	ToYear     string `json:"to_year"`
	Years      int    `json:"years"`
	// StartDate、EndDate 是起止市值所用收盘价的日期：起点是 FromYear 上一财年末，终点是 ToYear 财年末。
	StartDate       string   `json:"start_date"`
	EndDate         string   `json:"end_date"`
	StartMarketCap  *float64 `json:"start_market_cap"`
	EndMarketCap    *float64 `json:"end_market_cap"`
	MarketCapChange *float64 `json:"market_cap_change"`
	Retained        *float64 `json:"retained"`   // FromYear–ToYear 累计留存收益
	PerDollar       *float64 `json:"per_dollar"` // 市值增量 ÷ 累计留存收益：每留存 1 元对应的市值增加
	// 增量 ROE =（ToYear 归母净利润 − 基期归母净利润）÷ 基期到 ToYear 前一年的累计留存收益，单位 %。
	BaseYear            string   `json:"base_year"`
	BaseProfit          *float64 `json:"base_profit"`
	LatestProfit        *float64 `json:"latest_profit"`
	IncrementalRetained *float64 `json:"incremental_retained"`
	IncrementalROE      *float64 `json:"incremental_roe"`
	Rule                string   `json:"rule"`
	Note                string   `json:"note,omitempty"`
}

// Result 是一家公司的质量面板。Years 按财年升序，最多 10 年。
type Result struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	Industry    string `json:"industry"`
	Market      string `json:"market"`   // cn 或 us
	Currency    string `json:"currency"` // CNY 或 USD
	CompanyType string `json:"company_type"`
	Financial   bool   `json:"financial"` // 银行、证券、保险等金融企业：不计毛利率、现金含量、资本支出和有息负债
	Source      string `json:"source"`

	FromYear string   `json:"from_year"`
	ToYear   string   `json:"to_year"`
	Expected int      `json:"expected"` // 期望的年数（10）
	Short    bool     `json:"short"`    // 年报少于 Expected 年，样本不足
	Missing  []string `json:"missing"`  // FromYear 到 ToYear 之间缺失的财年

	Years      []Year      `json:"years"`
	Summaries  []Summary   `json:"summaries"`
	Retention  Retention   `json:"retention"`
	Shares     ShareChange `json:"shares"`
	Peers      *Peers      `json:"peers,omitempty"`
	PeersNote  string      `json:"peers_note,omitempty"`
	Notes      []string    `json:"notes"`
	Disclaimer string      `json:"disclaimer"`
}

// Input 是 Compute 的输入：各财年的原始数值（Year 中派生的比率可以留空，由 Compute 计算），以及公司信息。
// Years 可以多一年：最早的一年只作为留存检验的基期，不进入面板。
type Input struct {
	Code, Name, Industry, Market, Currency, CompanyType, Source string
	Financial                                                   bool
	Years                                                       []Year
	Notes                                                       []string
	// 股本与回购：ShareEvents 是拆股、合股、送转，Programs 是 A 股回购方案，ShareNotes 是这一节的口径说明。
	ShareEvents []ShareEvent
	Programs    []BuybackProgram
	ShareNotes  []string
}

func ptr(v float64) *float64 { return &v }

// div 返回 a ÷ b × scale，b 不为正或缺失时为 nil。
func div(a, b *float64, scale float64) *float64 {
	if a == nil || b == nil || *b <= 0 {
		return nil
	}
	return ptr(*a / *b * scale)
}

// derive 计算逐年派生的比率。
func derive(y *Year, financial bool) {
	y.ROA = div(y.ParentNetProfit, y.TotalAssets, 100)
	y.EquityMultiplier = div(y.TotalAssets, y.TotalEquity, 1)
	if y.DebtRatio == nil && y.TotalAssets != nil && y.TotalEquity != nil {
		y.DebtRatio = div(ptr(*y.TotalAssets-*y.TotalEquity), y.TotalAssets, 100)
	}
	y.DeductRatio = div(y.DeductNetProfit, y.ParentNetProfit, 1)
	if y.ParentNetProfit != nil && y.Dividends != nil {
		y.Retained = ptr(*y.ParentNetProfit - *y.Dividends)
	}
	if financial {
		// 金融企业的经营现金流含存贷款、客户资金的变动，资本支出和借款也是经营的一部分，这些比率没有可比性。
		y.GrossMargin, y.CashToProfit, y.CapexToProfit, y.DebtToProfit = nil, nil, nil, nil
		return
	}
	y.CashToProfit = div(y.OperatingCash, y.NetProfit, 1)
	y.CapexToProfit = div(y.Capex, y.ParentNetProfit, 1)
	y.DebtToProfit = div(y.InterestDebt, y.ParentNetProfit, 1)
}

// Compute 计算质量面板。in.Years 的顺序不限。
func Compute(in Input) *Result {
	years := append([]Year(nil), in.Years...)
	sort.Slice(years, func(i, j int) bool { return years[i].End < years[j].End })
	for i := range years {
		derive(&years[i], in.Financial)
	}
	var base *Year
	panel := years
	if len(years) > panelYears {
		base = &years[len(years)-panelYears-1]
		panel = years[len(years)-panelYears:]
	}
	r := &Result{
		Code: in.Code, Name: in.Name, Industry: in.Industry, Market: in.Market, Currency: in.Currency, CompanyType: in.CompanyType,
		Financial: in.Financial, Source: in.Source, Expected: panelYears, Years: panel, Missing: []string{}, Summaries: []Summary{},
		Notes: append([]string{}, in.Notes...), Disclaimer: Disclaimer,
	}
	if len(panel) == 0 {
		r.Short = true
		r.Retention = Retention{Note: "没有年报数据"}
		r.Shares = ShareChange{Years: []ShareYear{}, Diluted: []string{}, Shrunk: []string{}, Events: []ShareEvent{}, Programs: []BuybackProgram{}, Notes: []string{}, Note: "没有年报数据"}
		return r
	}
	r.FromYear, r.ToYear = panel[0].Year, panel[len(panel)-1].Year
	r.Missing = missingYears(panel)
	r.Short = len(panel) < panelYears
	if r.Short {
		r.Notes = append(r.Notes, fmt.Sprintf("只有 %d 年年报（%s–%s），少于 %d 年，样本不足，统计结果参考价值有限", len(panel), r.FromYear, r.ToYear, panelYears))
	}
	if len(r.Missing) > 0 {
		r.Notes = append(r.Notes, fmt.Sprintf("缺少 %s 年的年报数据，统计只用有数据的年份", strings.Join(r.Missing, "、")))
	}
	r.Summaries = summaries(panel, in.Financial)
	r.Retention = retention(base, panel)
	r.Shares = shareChange(panel, in)
	return r
}

// yearNumber 把财年转成数字，失败时返回 0。
func yearNumber(year string) int {
	n, _ := strconv.Atoi(year)
	return n
}

// missingYears 返回财年序列中间缺失的年份。
func missingYears(years []Year) []string {
	missing := []string{}
	for i := 1; i < len(years); i++ {
		a, b := yearNumber(years[i-1].Year), yearNumber(years[i].Year)
		if a == 0 || b == 0 {
			continue
		}
		for y := a + 1; y < b; y++ {
			missing = append(missing, strconv.Itoa(y))
		}
	}
	return missing
}

// field 取出一年的某个指标。
type field func(*Year) *float64

// stats 统计逐年数值。
func stats(years []Year, get field) (s Summary) {
	values := []float64{}
	for i := range years {
		v := get(&years[i])
		if v == nil {
			continue
		}
		values = append(values, *v)
		if s.Min == nil || *v < *s.Min {
			s.Min, s.MinYear = ptr(*v), years[i].Year
		}
		if s.Max == nil || *v > *s.Max {
			s.Max = ptr(*v)
		}
	}
	s.Samples = len(values)
	if last := &years[len(years)-1]; get(last) != nil {
		s.Latest, s.LatestYear = ptr(*get(last)), last.Year
	}
	if len(values) == 0 {
		return s
	}
	sum := 0.0
	for _, v := range values {
		sum += v
	}
	mean := sum / float64(len(values))
	variance := 0.0
	for _, v := range values {
		variance += (v - mean) * (v - mean)
	}
	s.Mean, s.StdDev = ptr(mean), ptr(math.Sqrt(variance/float64(len(values))))
	return s
}

// cumulative 返回分子之和 ÷ 分母之和，只计两者都有的年份；累计分母不为正时为 nil。
func cumulative(years []Year, num, den field) (*float64, int) {
	a, b, n := 0.0, 0.0, 0
	for i := range years {
		x, y := num(&years[i]), den(&years[i])
		if x == nil || y == nil {
			continue
		}
		a, b, n = a+*x, b+*y, n+1
	}
	if n == 0 || b <= 0 {
		return nil, n
	}
	return ptr(a / b), n
}

func span(years []Year) string {
	return fmt.Sprintf("%s–%s", years[0].Year, years[len(years)-1].Year)
}

// describe 生成均值、最低、标准差的说明。
func describe(s Summary, unit string) string {
	if s.Samples == 0 {
		return ""
	}
	spread := "标准差 %.1f"
	if unit == "%" {
		spread += " 个百分点"
	}
	return fmt.Sprintf("均值 %.1f%s，最低 %.1f%s（%s），最高 %.1f%s，"+spread, *s.Mean, unit, *s.Min, unit, s.MinYear, *s.Max, unit, *s.StdDev)
}

func summaries(years []Year, financial bool) []Summary {
	n := len(years)
	out := []Summary{}

	roe := stats(years, func(y *Year) *float64 { return y.ROE })
	roe.Key, roe.Name, roe.Unit = "roe", "ROE", "%"
	if roe.Samples == 0 {
		roe.Note = "没有可用的 ROE"
	} else {
		above := 0
		for i := range years {
			if v := years[i].ROE; v != nil && *v > roeThreshold {
				above++
			}
		}
		roe.Above, roe.Threshold = &above, ptr(roeThreshold)
		roe.Rule = fmt.Sprintf("%s 共 %d 个财年中 %d 年 ROE > %g%%（%d 年有数据）；%s", span(years), n, above, roeThreshold, roe.Samples, describe(roe, "%"))
	}
	out = append(out, roe)

	roa := stats(years, func(y *Year) *float64 { return y.ROA })
	roa.Key, roa.Name, roa.Unit = "roa", "ROA（归母净利润 ÷ 总资产）", "%"
	roa.Rule = describe(roa, "%")
	out = append(out, roa)

	em := stats(years, func(y *Year) *float64 { return y.EquityMultiplier })
	em.Key, em.Name, em.Unit = "equity_multiplier", "权益乘数（总资产 ÷ 股东权益）", "倍"
	if em.Samples > 0 {
		em.Rule = describe(em, "") + "；ROE ≈ ROA × 权益乘数 × 归母占比，权益乘数越高，ROE 中来自杠杆的部分越多"
	}
	out = append(out, em)

	debt := stats(years, func(y *Year) *float64 { return y.DebtRatio })
	debt.Key, debt.Name, debt.Unit = "debt_ratio", "资产负债率", "%"
	debt.Rule = describe(debt, "%")
	out = append(out, debt)

	if financial {
		out = append(out, Summary{Key: "gross_margin", Name: "毛利率", Unit: "%", Note: "金融企业没有营业成本，不计毛利率"})
		cir := stats(years, func(y *Year) *float64 { return y.CostIncomeRatio })
		cir.Key, cir.Name, cir.Unit = "cost_income_ratio", "成本收入比（业务及管理费 ÷ 营业收入）", "%"
		cir.Rule = describe(cir, "%")
		if cir.Samples == 0 {
			cir.Note = "没有业务及管理费数据（美股金融企业不披露这一科目）"
		}
		out = append(out, cir)
	} else {
		gm := stats(years, func(y *Year) *float64 { return y.GrossMargin })
		gm.Key, gm.Name, gm.Unit = "gross_margin", "毛利率", "%"
		gm.Rule = describe(gm, "%")
		if gm.Samples == 0 {
			gm.Note = "没有营业成本或毛利数据"
		}
		out = append(out, gm)
	}

	nm := stats(years, func(y *Year) *float64 { return y.NetMargin })
	nm.Key, nm.Name, nm.Unit = "net_margin", "净利率", "%"
	nm.Rule = describe(nm, "%")
	out = append(out, nm)

	out = append(out, cumulativeSummary(years, financial, "cash_to_profit", "经营现金流 ÷ 净利润", func(y *Year) *float64 { return y.CashToProfit },
		func(y *Year) *float64 { return y.OperatingCash }, func(y *Year) *float64 { return y.NetProfit }, "经营现金流之和 ÷ 净利润之和"))

	deduct := cumulativeSummary(years, false, "deduct_ratio", "扣非净利润 ÷ 归母净利润", func(y *Year) *float64 { return y.DeductRatio },
		func(y *Year) *float64 { return y.DeductNetProfit }, func(y *Year) *float64 { return y.ParentNetProfit }, "扣非归母净利润之和 ÷ 归母净利润之和")
	if deduct.Samples == 0 && deduct.Cumulative == nil {
		deduct.Note = "只有 A 股披露扣除非经常性损益后的净利润"
	}
	out = append(out, deduct)

	out = append(out, cumulativeSummary(years, financial, "capex_to_profit", "资本支出 ÷ 归母净利润", func(y *Year) *float64 { return y.CapexToProfit },
		func(y *Year) *float64 { return y.Capex }, func(y *Year) *float64 { return y.ParentNetProfit }, "资本支出之和 ÷ 归母净利润之和"))

	dtp := stats(years, func(y *Year) *float64 { return y.DebtToProfit })
	dtp.Key, dtp.Name, dtp.Unit = "debt_to_profit", "有息负债 ÷ 归母净利润", "倍"
	switch {
	case financial:
		dtp.Note = "金融企业的借款是经营的一部分，不计有息负债倍数"
	case dtp.Latest != nil:
		dtp.Rule = fmt.Sprintf("%s 年有息负债是归母净利润的 %.2f 倍（按当年利润约 %.1f 年还清）；%s", dtp.LatestYear, *dtp.Latest, *dtp.Latest, describe(dtp, ""))
	case dtp.Samples > 0:
		dtp.Rule = describe(dtp, "")
		dtp.Note = "最近一年有息负债或归母净利润缺失，或归母净利润不为正"
	default:
		dtp.Note = "有息负债缺失，或各年归母净利润都不为正"
	}
	out = append(out, dtp)
	return out
}

// cumulativeSummary 汇总累计类指标：逐年数值的统计，加上多年累计比值。
func cumulativeSummary(years []Year, financial bool, key, name string, get, num, den field, rule string) Summary {
	s := Summary{Key: key, Name: name, Unit: "倍"}
	if financial {
		s.Note = "金融企业的经营现金流含存贷款和客户资金变动，资本支出口径也不同，不计这一指标"
		return s
	}
	s = stats(years, get)
	s.Key, s.Name, s.Unit = key, name, "倍"
	value, n := cumulative(years, num, den)
	s.Cumulative = value
	switch {
	case value != nil:
		s.Rule = fmt.Sprintf("%s 中 %d 年%s = %.2f", span(years), n, rule, *value)
		if s.Samples > 0 {
			s.Rule += "；逐年" + describe(s, "")
		}
	case n > 0:
		s.Note = "累计分母（净利润）不为正，累计比值没有意义"
	}
	return s
}

// retention 计算留存检验和增量 ROE。base 是面板之前的一年，没有时用面板第一年作为基期，累计留存从第二年开始。
func retention(base *Year, panel []Year) Retention {
	window := panel
	if base == nil {
		base, window = &panel[0], panel[1:]
	}
	// 上市前的年份没有市值：基期顺延到第一个有市值的年份，比如 2018 年上市的公司从 2018 年末算起。
	shifted := ""
	for base.MarketCap == nil && len(window) > 0 && window[len(window)-1].MarketCap != nil {
		if shifted == "" {
			shifted = base.Year
		}
		base, window = &window[0], window[1:]
	}
	// 最近一年的分红还没有决议时留存收益为 nil：检验截至上一年，不让最近一年拖累整段。
	trimmed := ""
	if n := len(window); n > 0 && window[n-1].Retained == nil && window[n-1].ParentNetProfit != nil && window[n-1].Dividends == nil {
		trimmed, window = window[n-1].Year, window[:n-1]
	}
	r := Retention{Rule: "每留存 1 元对应的市值增加 =（期末市值 − 期初市值）÷ 期间累计留存收益；留存收益 = 归母净利润 − 现金分红；" +
		"增量 ROE =（最近一年归母净利润 − 基期归母净利润）÷ 基期到最近一年前一年的累计留存收益"}
	if len(window) < minRetentionYears {
		r.Note = fmt.Sprintf("有市值的年报不足 %d 年，不做留存检验", minRetentionYears+1)
		return r
	}
	all := append([]Year{*base}, window...)
	if missing := missingYears(all); len(missing) > 0 {
		r.Note = fmt.Sprintf("缺少 %s 年的年报，累计留存收益不完整，不做留存检验", strings.Join(missing, "、"))
		return r
	}
	last := &window[len(window)-1]
	r.FromYear, r.ToYear, r.Years, r.BaseYear = window[0].Year, last.Year, len(window), base.Year
	r.StartDate, r.EndDate = base.MarketCapDate, last.MarketCapDate
	r.StartMarketCap, r.EndMarketCap = base.MarketCap, last.MarketCap
	r.BaseProfit, r.LatestProfit = base.ParentNetProfit, last.ParentNetProfit

	notes := []string{}
	if shifted != "" {
		notes = append(notes, fmt.Sprintf("基期 %s 年末没有市值（未上市或缺少行情），顺延到第一个有市值的 %s 年末", shifted, base.Year))
	}
	if trimmed != "" {
		notes = append(notes, fmt.Sprintf("%s 财年的现金分红暂缺，检验截至 %s 年", trimmed, last.Year))
	}
	retained, missing := 0.0, []string{}
	for _, y := range window {
		if y.Retained == nil {
			missing = append(missing, y.Year)
			continue
		}
		retained += *y.Retained
	}
	if len(missing) > 0 {
		notes = append(notes, fmt.Sprintf("%s 年的归母净利润或现金分红缺失，无法计算累计留存收益", strings.Join(missing, "、")))
	} else {
		r.Retained = ptr(retained)
	}
	if r.StartMarketCap != nil && r.EndMarketCap != nil {
		r.MarketCapChange = ptr(*r.EndMarketCap - *r.StartMarketCap)
	} else {
		notes = append(notes, fmt.Sprintf("%s 年末或 %s 年末的市值缺失", base.Year, last.Year))
	}
	switch {
	case r.Retained != nil && *r.Retained <= 0:
		notes = append(notes, "期间累计留存收益不为正（亏损或分红超过利润），无法按每留存 1 元检验")
	case r.Retained != nil && r.MarketCapChange != nil:
		r.PerDollar = ptr(*r.MarketCapChange / *r.Retained)
		r.Applicable = true
	}

	// 增量 ROE 用基期到最近一年前一年的留存：最近一年的留存还来不及产生利润。
	incremental, ok := 0.0, true
	for _, y := range all[:len(all)-1] {
		if y.Retained == nil {
			ok = false
			break
		}
		incremental += *y.Retained
	}
	switch {
	case !ok:
		notes = append(notes, "基期到最近一年前一年的留存收益不完整，不计算增量 ROE")
	case r.BaseProfit == nil || r.LatestProfit == nil:
		notes = append(notes, "基期或最近一年的归母净利润缺失，不计算增量 ROE")
	case incremental <= 0:
		r.IncrementalRetained = ptr(incremental)
		notes = append(notes, "基期到最近一年前一年的累计留存收益不为正，不计算增量 ROE")
	default:
		r.IncrementalRetained = ptr(incremental)
		r.IncrementalROE = ptr((*r.LatestProfit - *r.BaseProfit) / incremental * 100)
	}
	notes = append(notes, "市值增量同时包含增发、配股、可转债转股带来的新资本和估值变化，并非全部来自留存收益")
	r.Note = strings.Join(notes, "；")
	return r
}

// USClient 提供访问 SEC 的客户端和 XBRL 缓存，只在查询美股时调用。loadFacts 为 nil 时直接下载。
type USClient func(ctx context.Context) (client *edgar.Client, loadFacts func(context.Context, int) (*edgar.Facts, error), err error)

// Analyze 按代码分派：$ 开头是美股，HK 开头是港股（暂不支持），其余按沪深北 A 股处理。
func Analyze(ctx context.Context, exCode string, us USClient) (*Result, error) {
	exCode = strings.ToUpper(strings.TrimSpace(exCode))
	switch {
	case strings.HasPrefix(exCode, "$"):
		client, loadFacts, err := us(ctx)
		if err != nil {
			return nil, err
		}
		return AnalyzeUS(ctx, client, exCode, loadFacts)
	case types.IsHCode(exCode):
		return nil, fmt.Errorf("港股暂不支持：%w", ErrUnsupported)
	}
	return AnalyzeA(ctx, exCode)
}
