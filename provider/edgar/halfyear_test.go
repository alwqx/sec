package edgar

import (
	"os"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// fixture 读取 testdata 里真实 companyfacts 的节选（只留 2021 年底以后的数值和几个科目）。
func fixture(t *testing.T, name string) *Facts {
	t.Helper()
	body, err := os.ReadFile("testdata/" + name + "_companyfacts.json")
	require.NoError(t, err)
	f, err := parseFacts(1, body)
	require.NoError(t, err)
	return f
}

// 汇丰：6-K 中报里有上半年三张表的关键行（银行用净利息收入），下半年用全年减上半年。
func TestBuildHalfYearBank(t *testing.T) {
	f := fixture(t, "hsbc")
	require.Equal(t, IFRS, f.Standard)
	require.True(t, f.HasHalfYear())

	income := f.BuildHalfYear(Income, 4)
	require.True(t, income.HalfYear)
	require.False(t, income.Quarterly)
	require.Len(t, income.Periods, 4)
	h2, h1 := income.Periods[0], income.Periods[1]
	require.Equal(t, "2025-12-31", h2.End)
	require.Equal(t, 2025, h2.FiscalYear)
	require.Equal(t, "H2", h2.FiscalPeriod)
	require.Equal(t, "2025-07-01", h2.Start)
	require.Equal(t, 17.973e9, value(t, h2, "net_interest_income"), "全年 34.794 - 上半年 16.821")
	require.Contains(t, h2.Derived, "net_interest_income")
	require.Equal(t, "2026-02-26", h2.Filed["net_interest_income"], "推算值在年报披露后才可见")
	require.NotContains(t, h2.Values, "eps_basic", "每股收益不能相减")

	require.Equal(t, "2025-06-30", h1.End)
	require.Equal(t, "H1", h1.FiscalPeriod)
	require.Equal(t, "2025-01-01", h1.Start)
	require.Equal(t, 11.51e9, value(t, h1, "net_income"), "2023 年起申报归属于普通股股东的口径")
	require.Equal(t, 0.65, value(t, h1, "eps_basic"))
	require.Empty(t, h1.Derived)
	require.Equal(t, "2025-07-30", h1.Filed["net_income"])

	balance := f.BuildHalfYear(Balance, 2)
	require.Equal(t, 3.233034e12, value(t, balance.Periods[0], "total_assets"), "H2 是年末数")
	require.Equal(t, 3.214371e12, value(t, balance.Periods[1], "total_assets"))
	require.Empty(t, balance.Periods[0].Start)

	cash := f.BuildHalfYear(CashFlow, 0)
	require.Len(t, cash.Periods, 8, "FY2022—FY2025 各两期")
	require.Equal(t, 16.584e9, value(t, cash.Periods[0], "operating_cash_flow"))

	// 2023 年改用 IFRS 17：2022 年上半年在 2023 年中报、全年在 2024 年报都重述过，下半年用两者最新的数，和上半年一列同一口径。
	all := f.BuildHalfYear(Income, 0)
	h22, h12 := all.Periods[6], all.Periods[7]
	require.Equal(t, "FY2022H2", label(h22))
	require.Equal(t, 13.385e9, value(t, h12, "net_interest_income"), "上半年一列是重述后的 IFRS 17 口径")
	require.InDelta(t, 30.377e9-13.385e9, value(t, h22, "net_interest_income"), 1, "不是 IFRS 4 口径的 326.10 - 144.51")
	require.Equal(t, "2024-02-22", h22.Filed["net_interest_income"], "重述后的全年数在 2024 年报才披露")
	require.InDelta(t, -23.25e9, value(t, cash.Periods[6], "operating_cash_flow"), 1e6)

	require.Empty(t, f.Build(Income, true, 0).Periods, "季度报表不变")
}

// 联合利华 2025 年剥离冰淇淋业务：2025 年报的全年营业收入只含持续经营业务，2024 年比较数也改了；2025 年中报的上半年数
// 还含冰淇淋业务，口径不同，2025 年下半年营业收入不推算。2024 年用当年年报第一次披露的全年数减上半年数，
// 不用后来重述的持续经营口径。归母净利润含终止经营，没有重述，照常推算。
func TestBuildHalfYearRestatedBasis(t *testing.T) {
	f := fixture(t, "unilever")
	income := f.BuildHalfYear(Income, 4)
	require.Equal(t, "FY2025H2", label(income.Periods[0]))
	require.NotContains(t, income.Periods[0].Values, "revenue")
	require.Equal(t, 5.957e9, value(t, income.Periods[0], "net_income"))
	require.Equal(t, 30.127e9, value(t, income.Periods[1], "revenue"))
	require.Equal(t, "FY2024H2", label(income.Periods[2]))
	require.InDelta(t, 29.644e9, value(t, income.Periods[2], "revenue"), 1, "60.761 - 31.117，不是重述后的持续经营口径")
	require.Equal(t, "2025-03-13", income.Periods[2].Filed["revenue"])
}

func label(p Period) string { return "FY" + strconv.Itoa(p.FiscalYear) + p.FiscalPeriod }

// SAP 没有 6-K XBRL，只有 20-F 年报：没有半年度报表。
func TestBuildHalfYearWithoutInterimXBRL(t *testing.T) {
	f := fixture(t, "sap")
	require.Equal(t, IFRS, f.Standard)
	require.False(t, f.HasHalfYear())
	report := f.BuildHalfYear(Income, 0)
	require.True(t, report.HalfYear)
	require.Empty(t, report.Periods)
	require.NotEmpty(t, f.Build(Income, false, 0).Periods)
}

// US GAAP 公司有 10-Q 季报，不整理半年度报表。
func TestBuildHalfYearUSGAAP(t *testing.T) {
	f, err := parseFacts(1, []byte(testFacts))
	require.NoError(t, err)
	require.False(t, f.HasHalfYear())
	require.Empty(t, f.BuildHalfYear(Income, 0).Periods)
}

// 6-K 里零星的半年数（只有营业收入，没有资产负债表、现金流量表）不算一期；公司直接申报的下半年数优先于推算。
func TestBuildHalfYearCompleteness(t *testing.T) {
	f, err := parseFacts(1, []byte(`{"facts":{"ifrs-full":{
"Revenue":{"units":{"EUR":[
 {"start":"2024-01-01","end":"2024-12-31","val":100,"form":"20-F","filed":"2025-03-01","accn":"y24"},
 {"start":"2024-01-01","end":"2024-06-30","val":45,"form":"6-K","filed":"2024-07-30","accn":"h24"},
 {"start":"2024-07-01","end":"2024-12-31","val":56,"form":"6-K","filed":"2025-02-20","accn":"r24"},
 {"start":"2025-01-01","end":"2025-12-31","val":120,"form":"20-F","filed":"2026-03-01","accn":"y25"},
 {"start":"2025-01-01","end":"2025-06-30","val":50,"form":"6-K","filed":"2025-07-30","accn":"h25"}]}},
"ProfitLossAttributableToOwnersOfParent":{"units":{"EUR":[
 {"start":"2024-01-01","end":"2024-12-31","val":10,"form":"20-F","filed":"2025-03-01","accn":"y24"},
 {"start":"2024-01-01","end":"2024-06-30","val":4,"form":"6-K","filed":"2024-07-30","accn":"h24"},
 {"start":"2025-01-01","end":"2025-12-31","val":12,"form":"20-F","filed":"2026-03-01","accn":"y25"},
 {"start":"2025-01-01","end":"2025-06-30","val":5,"form":"6-K","filed":"2025-07-30","accn":"h25"}]}},
"Assets":{"units":{"EUR":[
 {"end":"2024-06-30","val":500,"form":"6-K","filed":"2024-07-30","accn":"h24"},
 {"end":"2024-12-31","val":520,"form":"20-F","filed":"2025-03-01","accn":"y24"},
 {"end":"2025-12-31","val":540,"form":"20-F","filed":"2026-03-01","accn":"y25"}]}},
"CashFlowsFromUsedInOperatingActivities":{"units":{"EUR":[
 {"start":"2024-01-01","end":"2024-06-30","val":7,"form":"6-K","filed":"2024-07-30","accn":"h24"},
 {"start":"2024-01-01","end":"2024-12-31","val":15,"form":"20-F","filed":"2025-03-01","accn":"y24"},
 {"start":"2025-01-01","end":"2025-12-31","val":18,"form":"20-F","filed":"2026-03-01","accn":"y25"}]}}}}}`))
	require.NoError(t, err)
	income := f.BuildHalfYear(Income, 0)
	require.Len(t, income.Periods, 2, "2025 年上半年缺资产负债表和现金流量表，不算一期")
	require.Equal(t, "FY2024H2", label(income.Periods[0]))
	require.Equal(t, 56.0, value(t, income.Periods[0], "revenue"), "直接申报的下半年数")
	require.NotContains(t, income.Periods[0].Derived, "revenue")
	require.Equal(t, 6.0, value(t, income.Periods[0], "net_income"), "10 - 4")
	require.Contains(t, income.Periods[0].Derived, "net_income")
	require.Equal(t, "FY2024H1", label(income.Periods[1]))
}
