package quality

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

// general 生成一家一般企业的一年：净利润 profit 亿、分红 dividend 亿、年末市值 cap 亿（0 表示没有市值）。
func general(year int, roe, profit, dividend, cap float64) Year {
	y := Year{Year: fmt.Sprint(year), End: fmt.Sprintf("%d-12-31", year), ROE: ptr(roe), ROESource: "reported",
		Revenue: ptr(profit * 4), NetProfit: ptr(profit), ParentNetProfit: ptr(profit), DeductNetProfit: ptr(profit * 0.9),
		TotalAssets: ptr(profit * 10), TotalEquity: ptr(profit * 5), ParentEquity: ptr(profit * 5), GrossMargin: ptr(40), NetMargin: ptr(25),
		OperatingCash: ptr(profit * 1.2), Capex: ptr(profit * 0.3), InterestDebt: ptr(profit * 2), Dividends: ptr(dividend)}
	if cap > 0 {
		y.MarketCap, y.MarketCapDate = ptr(cap), fmt.Sprintf("%d-12-31", year)
	}
	return y
}

func summary(t *testing.T, r *Result, key string) Summary {
	for _, s := range r.Summaries {
		if s.Key == key {
			return s
		}
	}
	t.Fatalf("没有指标 %s", key)
	return Summary{}
}

func TestComputeTenYearsWithBase(t *testing.T) {
	years := []Year{}
	for i := 0; i <= 10; i++ {
		roe := 20.0
		if i == 3 {
			roe = 12
		}
		years = append(years, general(2015+i, roe, 10+float64(i), 4, 100+float64(i)*10))
	}
	r := Compute(Input{Code: "SH600000", Market: "cn", Currency: "CNY", Years: years})
	require.False(t, r.Short)
	require.Len(t, r.Years, 10)
	require.Equal(t, "2016", r.FromYear)
	require.Equal(t, "2025", r.ToYear)
	require.Empty(t, r.Missing)

	roe := summary(t, r, "roe")
	require.Equal(t, 10, roe.Samples)
	require.Equal(t, 9, *roe.Above) // 2018 年 12%，基期 2015 年不计入
	require.Contains(t, roe.Rule, "共 10 个财年中")

	y := r.Years[0]
	require.InDelta(t, 10, *y.ROA, 1e-9)
	require.InDelta(t, 2, *y.EquityMultiplier, 1e-9)
	require.InDelta(t, 50, *y.DebtRatio, 1e-9)
	require.InDelta(t, 1.2, *y.CashToProfit, 1e-9)
	require.InDelta(t, 0.9, *y.DeductRatio, 1e-9)
	require.InDelta(t, 0.3, *y.CapexToProfit, 1e-9)
	require.InDelta(t, 2, *y.DebtToProfit, 1e-9)
	require.InDelta(t, 7, *y.Retained, 1e-9)

	cash := summary(t, r, "cash_to_profit")
	require.InDelta(t, 1.2, *cash.Cumulative, 1e-9)

	ret := r.Retention
	require.True(t, ret.Applicable)
	require.Equal(t, "2015", ret.BaseYear)
	require.Equal(t, "2016", ret.FromYear)
	require.Equal(t, 10, ret.Years)
	require.InDelta(t, 100, *ret.MarketCapChange, 1e-9)
	// 2016–2025 年净利润 11…20，每年分红 4：留存 = 155 − 40 = 115。
	require.InDelta(t, 115, *ret.Retained, 1e-9)
	require.InDelta(t, 100.0/115, *ret.PerDollar, 1e-9)
	// 增量 ROE：（20 − 10）÷ 2015–2024 年留存（10…19 共 145 − 40 = 105）。
	require.InDelta(t, 10.0/105*100, *ret.IncrementalROE, 1e-9)
}

func TestComputeROEAboveThreshold(t *testing.T) {
	years := []Year{}
	for i := 0; i < 10; i++ {
		roe := 20.0
		if i == 3 {
			roe = 12
		}
		years = append(years, general(2016+i, roe, 10, 4, 100))
	}
	r := Compute(Input{Years: years})
	roe := summary(t, r, "roe")
	require.Equal(t, 9, *roe.Above)
	require.InDelta(t, 12, *roe.Min, 1e-9)
	require.Equal(t, "2019", roe.MinYear)
	require.Contains(t, roe.Rule, "共 10 个财年中 9 年 ROE > 15%")
}

func TestComputeShortHistory(t *testing.T) {
	years := []Year{general(2023, 20, 10, 2, 100), general(2024, 20, 11, 2, 120), general(2025, 20, 12, 2, 130)}
	r := Compute(Input{Years: years})
	require.True(t, r.Short)
	require.Len(t, r.Years, 3)
	require.Contains(t, r.Notes[0], "样本不足")
	// 只有 3 年：基期是 2023，累计留存只有 2 年，不够 3 年。
	require.False(t, r.Retention.Applicable)
	require.Contains(t, r.Retention.Note, "不足")
}

func TestComputeListedRecently(t *testing.T) {
	years := []Year{}
	for i := 0; i < 10; i++ {
		cap := 0.0
		if i >= 3 {
			cap = 100 + float64(i)*10
		}
		years = append(years, general(2016+i, 20, 10, 4, cap))
	}
	r := Compute(Input{Years: years})
	ret := r.Retention
	require.True(t, ret.Applicable)
	require.Equal(t, "2019", ret.BaseYear)
	require.Equal(t, "2020", ret.FromYear)
	require.Equal(t, 6, ret.Years)
	require.Contains(t, ret.Note, "顺延到第一个有市值的 2019 年末")
}

func TestComputeLossYears(t *testing.T) {
	years := []Year{}
	for i := 0; i < 10; i++ {
		profit := 10.0
		if i == 4 || i == 5 {
			profit = -30
		}
		y := general(2016+i, 20, profit, 0, 100)
		y.ROE = ptr(profit * 2)
		y.Revenue, y.TotalAssets, y.TotalEquity, y.ParentEquity = ptr(40), ptr(100), ptr(50), ptr(50)
		y.OperatingCash, y.Capex, y.InterestDebt, y.DeductNetProfit = ptr(profit*1.2), ptr(3), ptr(20), ptr(profit*0.9)
		years = append(years, y)
	}
	r := Compute(Input{Years: years})
	loss := r.Years[4]
	require.Nil(t, loss.CashToProfit, "净利润为负时不计算现金含量")
	require.Nil(t, loss.CapexToProfit)
	require.Nil(t, loss.DebtToProfit)
	require.Nil(t, loss.DeductRatio)
	require.NotNil(t, loss.ROA)
	require.InDelta(t, -30, *loss.Retained, 1e-9)

	roe := summary(t, r, "roe")
	require.Equal(t, 8, *roe.Above)
	require.InDelta(t, -60, *roe.Min, 1e-9)

	// 累计净利润 = 8 × 10 − 60 = 20 > 0，累计比值仍可计算；逐年统计只计盈利年份。
	cash := summary(t, r, "cash_to_profit")
	require.InDelta(t, 1.2, *cash.Cumulative, 1e-9)
	require.Equal(t, 8, cash.Samples)

	// 累计亏损时累计比值为 nil，并说明原因。
	for i := range years {
		years[i].NetProfit, years[i].ParentNetProfit = ptr(-1), ptr(-1)
	}
	r = Compute(Input{Years: years})
	cash = summary(t, r, "cash_to_profit")
	require.Nil(t, cash.Cumulative)
	require.Contains(t, cash.Note, "不为正")
	require.False(t, r.Retention.Applicable)
	require.Contains(t, r.Retention.Note, "累计留存收益不为正")
	require.Nil(t, r.Retention.IncrementalROE)
}

func TestComputeFinancial(t *testing.T) {
	years := []Year{}
	for i := 0; i < 10; i++ {
		y := general(2016+i, 16, 10, 3, 100)
		y.GrossMargin = nil
		y.CostIncomeRatio = ptr(30 + float64(i))
		y.TotalAssets, y.TotalEquity = ptr(1200), ptr(100)
		years = append(years, y)
	}
	r := Compute(Input{Years: years, Financial: true, CompanyType: "bank"})
	require.True(t, r.Financial)
	y := r.Years[0]
	require.Nil(t, y.CashToProfit)
	require.Nil(t, y.CapexToProfit)
	require.Nil(t, y.DebtToProfit)
	require.InDelta(t, 12, *y.EquityMultiplier, 1e-9)
	require.Contains(t, summary(t, r, "gross_margin").Note, "金融企业")
	require.InDelta(t, 34.5, *summary(t, r, "cost_income_ratio").Mean, 1e-9)
	require.Nil(t, summary(t, r, "cash_to_profit").Cumulative)
	require.Contains(t, summary(t, r, "debt_to_profit").Note, "金融企业")
}

func TestComputeMissingYears(t *testing.T) {
	years := []Year{}
	for i := 0; i < 10; i++ {
		if i == 5 {
			continue
		}
		years = append(years, general(2016+i, 20, 10, 4, 100))
	}
	r := Compute(Input{Years: years})
	require.Equal(t, []string{"2021"}, r.Missing)
	require.True(t, r.Short)
	require.Equal(t, 9, summary(t, r, "roe").Samples)
	require.False(t, r.Retention.Applicable)
	require.Contains(t, r.Retention.Note, "缺少 2021 年")

	// 一年的分红缺失：留存检验不可用，但不影响其他指标。
	years = []Year{}
	for i := 0; i < 10; i++ {
		y := general(2016+i, 20, 10, 4, 100+float64(i))
		if i == 2 {
			y.Dividends = nil
		}
		years = append(years, y)
	}
	r = Compute(Input{Years: years})
	require.Nil(t, r.Years[2].Retained)
	require.Nil(t, r.Retention.Retained)
	require.False(t, r.Retention.Applicable)
	require.Contains(t, r.Retention.Note, "2018 年的归母净利润或现金分红缺失")
	require.Nil(t, r.Retention.IncrementalROE)
}

func TestComputeEmpty(t *testing.T) {
	r := Compute(Input{})
	require.True(t, r.Short)
	require.Empty(t, r.Years)
	require.False(t, r.Retention.Applicable)
}

// 最近一年分红暂缺时，留存检验截至上一年，而不是整段不可用。
func TestComputeRetentionTrimsPendingLatestYear(t *testing.T) {
	years := []Year{}
	for i := 0; i < 10; i++ {
		years = append(years, general(2016+i, 20, 10, 4, 100+float64(i)*10))
	}
	years[9].Dividends = nil
	r := Compute(Input{Years: years})
	ret := r.Retention
	require.True(t, ret.Applicable)
	require.Equal(t, "2017", ret.FromYear)
	require.Equal(t, "2024", ret.ToYear)
	require.Equal(t, 8, ret.Years)
	require.InDelta(t, 80, *ret.MarketCapChange, 1e-9)
	require.InDelta(t, 48, *ret.Retained, 1e-9)
	require.Contains(t, ret.Note, "2025 财年的现金分红暂缺，检验截至 2024 年")
}
