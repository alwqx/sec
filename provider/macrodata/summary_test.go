package macrodata

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func f(v float64) *float64 { return &v }
func b(v bool) *bool       { return &v }

type obs struct {
	period string
	value  *float64
	event  string
	prelim *bool
}

func summaryDataset(region, begin, end string, s Series, items ...obs) *Dataset {
	d := &Dataset{Region: region, Begin: begin, End: end, Series: []Series{s}}
	for _, item := range items {
		d.Observations = append(d.Observations, Observation{SeriesID: s.ID, Period: item.period, Value: item.value, EventID: item.event, Preliminary: item.prelim})
	}
	return d
}

func onlySummary(t *testing.T, d *Dataset) SeriesSummary {
	t.Helper()
	got := d.Summarize()
	require.Len(t, got, 1)
	return got[0]
}

func TestSummaryMonthlyLevel(t *testing.T) {
	s := Series{ID: "us.payrolls.level", Indicator: "payrolls", Measure: "level", Unit: "jobs_thousand", Frequency: "monthly"}
	d := summaryDataset("US", "202501", "202506", s,
		obs{"202502", f(100), "", nil}, obs{"202503", f(110), "", nil}, obs{"202504", f(120), "", nil},
		obs{"202505", f(125), "", nil}, obs{"202506", f(132), "", b(true)})
	got := onlySummary(t, d)
	require.Equal(t, ChangeLevel, got.ChangeKind)
	require.Equal(t, "3_months", got.Window)
	require.Equal(t, "202506", got.Latest.Period)
	require.Equal(t, "202505", got.Previous.Base.Period)
	require.InDelta(t, 7, *got.Previous.Change, 1e-9)
	require.InDelta(t, 5.6, *got.Previous.Percent, 1e-9)
	require.Equal(t, "jobs_thousand", got.Previous.ChangeUnit)
	require.True(t, got.Previous.DerivedFromPreliminary, "最新期为初步值")
	require.True(t, *got.Latest.Preliminary)
	require.Equal(t, "202503", got.Recent.Base.Period)
	require.InDelta(t, 22, *got.Recent.Change, 1e-9)
	require.InDelta(t, 20, *got.Recent.Percent, 1e-9)
	require.Nil(t, got.Recent.BasisPoints)
}

func TestSummaryRatePercentagePoints(t *testing.T) {
	s := Series{ID: "cn.cpi.yoy", Indicator: "cpi", Measure: "yoy_percent", Unit: "percent", Frequency: "monthly"}
	d := summaryDataset("CN", "202501", "202504", s,
		obs{"202501", f(0.5), "", nil}, obs{"202502", f(-0.7), "", nil}, obs{"202503", f(-0.1), "", nil}, obs{"202504", f(-0.1), "", nil})
	got := onlySummary(t, d)
	require.Equal(t, ChangeRate, got.ChangeKind)
	require.Equal(t, "percentage_points", got.Previous.ChangeUnit)
	require.Equal(t, 0.0, *got.Previous.Change)
	require.Nil(t, got.Previous.Percent, "百分比类不计算涨跌幅")
	require.InDelta(t, -0.6, *got.Recent.Change, 1e-9)
	require.InDelta(t, -60, *got.Recent.BasisPoints, 1e-9)
}

func TestSummaryIndexPoints(t *testing.T) {
	s := Series{ID: "cn.pmi.manufacturing", Indicator: "pmi.manufacturing", Measure: "diffusion_index", Unit: "index", Frequency: "monthly"}
	d := summaryDataset("CN", "202501", "202502", s, obs{"202501", f(49.1), "", nil}, obs{"202502", f(50.2), "", nil})
	got := onlySummary(t, d)
	require.Equal(t, ChangeIndexPoints, got.ChangeKind)
	require.InDelta(t, 1.1, *got.Previous.Change, 1e-9)
	require.Equal(t, "index_points", got.Previous.ChangeUnit)
	require.Nil(t, got.Previous.Percent)
	require.Equal(t, ReasonWindowNotCovered, got.Recent.Reason)
}

func TestSummaryMissingIsNotZero(t *testing.T) {
	s := Series{ID: "us.x", Measure: "level", Unit: "USD_billion", Frequency: "monthly"}
	d := summaryDataset("US", "202501", "202504", s,
		obs{"202501", nil, "", nil}, obs{"202503", f(10), "", nil}, obs{"202504", nil, "", nil})
	got := onlySummary(t, d)
	// 最新一期缺失时，最新值取最近有值的一期，不把缺失当零。
	require.Equal(t, "202503", got.Latest.Period)
	require.Equal(t, ReasonBaselineMissing, got.Previous.Reason, "202502 没有观测")
	require.Nil(t, got.Previous.Change)
	require.Equal(t, "202502", got.Previous.Base.Period)
	require.Equal(t, ReasonWindowNotCovered, got.Recent.Reason, "202412 早于查询开始")

	d = summaryDataset("US", "202501", "202504", s, obs{"202501", nil, "", nil}, obs{"202504", f(10), "", nil})
	got = onlySummary(t, d)
	require.Equal(t, ReasonBaselineMissing, got.Recent.Reason)
	require.Nil(t, got.Recent.Base.Value)

	d = summaryDataset("US", "202501", "202504", s, obs{"202501", nil, "", nil})
	got = onlySummary(t, d)
	require.Nil(t, got.Latest)
	require.Equal(t, ReasonNoObservation, got.Previous.Reason)
	require.Equal(t, ReasonNoObservation, got.Recent.Reason)
}

func TestSummaryNonPositiveBase(t *testing.T) {
	s := Series{ID: "us.trade-balance", Measure: "level", Unit: "USD_million", Frequency: "monthly"}
	d := summaryDataset("US", "202501", "202502", s, obs{"202501", f(-100), "", nil}, obs{"202502", f(-80), "", nil})
	got := onlySummary(t, d)
	require.InDelta(t, 20, *got.Previous.Change, 1e-9)
	require.Nil(t, got.Previous.Percent)
	require.Equal(t, "基期非正，不计算涨跌幅", got.Previous.Note)
}

func TestSummaryCNJanFebMerged(t *testing.T) {
	// cn:retail 声明 1 月不单独发布：2 月代表 1—2 月合并期。
	s := Series{ID: "cn.retail.yoy_percent", Indicator: "retail", Measure: "yoy_percent", Unit: "percent", Frequency: "monthly"}
	d := summaryDataset("CN", "202410", "202504", s,
		obs{"202410", f(4.8), "", nil}, obs{"202411", f(3.0), "", nil}, obs{"202412", f(3.7), "", nil},
		obs{"202501", nil, "", nil}, obs{"202502", f(4.0), "", nil}, obs{"202503", f(5.9), "", nil}, obs{"202504", f(5.1), "", nil})
	got := onlySummary(t, d)
	require.Equal(t, "202503", got.Previous.Base.Period)
	// 近三期：04、03、02（1—2月），基期是 2024 年 12 月，不虚构 1 月。
	require.Equal(t, "202412", got.Recent.Base.Period)
	require.InDelta(t, 1.4, *got.Recent.Change, 1e-9)
	require.Contains(t, got.Recent.Note, "1—2月合并期")

	// 最新期就是合并期时，前值是上年 12 月。
	d = summaryDataset("CN", "202410", "202502", s,
		obs{"202410", f(4.8), "", nil}, obs{"202411", f(3.0), "", nil}, obs{"202412", f(3.7), "", nil}, obs{"202502", f(4.0), "", nil})
	got = onlySummary(t, d)
	require.Equal(t, "202502", got.Latest.Period)
	require.Equal(t, "202412", got.Previous.Base.Period)
	require.InDelta(t, 0.3, *got.Previous.Change, 1e-9)
	require.Equal(t, "202410", got.Recent.Base.Period)
	require.Contains(t, got.Notes, "最新期为1—2月合并发布，按一期计，不拆分1月")

	// CPI 按月发布 1 月，不适用合并期。
	cpi := Series{ID: "cn.cpi.yoy", Indicator: "cpi", Measure: "yoy_percent", Unit: "percent", Frequency: "monthly"}
	d = summaryDataset("CN", "202412", "202502", cpi, obs{"202412", f(0.1), "", nil}, obs{"202501", f(0.5), "", nil}, obs{"202502", f(-0.7), "", nil})
	got = onlySummary(t, d)
	require.Equal(t, "202501", got.Previous.Base.Period)
	require.Empty(t, got.Notes)

	// 声明合并的序列若当年 1 月实际有值，按单月处理。
	d = summaryDataset("CN", "202412", "202502", s, obs{"202412", f(3.7), "", nil}, obs{"202501", f(4.1), "", nil}, obs{"202502", f(4.0), "", nil})
	got = onlySummary(t, d)
	require.Equal(t, "202501", got.Previous.Base.Period)
}

func TestSummaryCumulativeNotSubtracted(t *testing.T) {
	for _, basis := range []string{"year-to-date", "fiscal-year-to-date"} {
		s := Series{ID: "cn.investment.total.ytd_level", Indicator: "investment.total", Measure: "ytd_level", Unit: "亿元", Frequency: "monthly", PeriodBasis: basis}
		d := summaryDataset("CN", "202501", "202506", s,
			obs{"202502", f(5), "", nil}, obs{"202503", f(10), "", nil}, obs{"202504", f(15), "", nil}, obs{"202505", f(20), "", nil}, obs{"202506", f(25), "", nil})
		got := onlySummary(t, d)
		require.Equal(t, "202506", got.Latest.Period)
		require.Equal(t, ReasonCumulativeBasis, got.Previous.Reason, basis)
		require.Nil(t, got.Previous.Change)
		require.Equal(t, "202505", got.Previous.Base.Period, "前值仍然给出")
		require.Equal(t, ReasonCumulativeBasis, got.Recent.Reason)
		require.Nil(t, got.Recent.Change)
	}
}

func TestSummaryBreaks(t *testing.T) {
	s := Series{ID: "cn.m1.level", Indicator: "m1", Measure: "level", Unit: "CNY_100_million", Frequency: "monthly",
		Breaks: []SeriesBreak{{Period: "202501", Kind: "definition_revision", Comparable: false, Summary: "M1口径修订"}, {Period: "202503", Kind: "rebase", Comparable: true, Summary: "可比"}}}
	d := summaryDataset("CN", "202410", "202503", s,
		obs{"202410", f(1), "", nil}, obs{"202411", f(2), "", nil}, obs{"202412", f(3), "", nil}, obs{"202501", f(4), "", nil}, obs{"202502", f(5), "", nil}, obs{"202503", f(6), "", nil})
	got := onlySummary(t, d)
	require.NotNil(t, got.Previous.Change, "202502→202503 不跨不可比断点，可比断点不拦截")
	require.Equal(t, ReasonMethodologyBreak, got.Recent.Reason, "202412→202503 跨 202501 断点")
	require.Contains(t, got.Recent.ReasonText, "M1口径修订")
	require.Nil(t, got.Recent.Change)

	// 最新期恰好是断点期时跨越断点；基期是断点期时不跨越。
	d.Observations, d.End = d.Observations[:4], "202501"
	got = onlySummary(t, d)
	require.Equal(t, ReasonMethodologyBreak, got.Previous.Reason, "202412→202501 跨断点")
	d.Observations, d.End = append(d.Observations, Observation{SeriesID: s.ID, Period: "202502", Value: f(5)}), "202502"
	got = onlySummary(t, d)
	require.NotNil(t, got.Previous.Change, "202501→202502 不跨断点")

	// 日度断点；月度格式的断点按当月 1 日定位。
	daily := Series{ID: "us.effr.rate", Indicator: "effr", Unit: "percent", Frequency: "daily", Breaks: []SeriesBreak{{Period: "201603", Comparable: false, Summary: "方法切换"}}}
	d = summaryDataset("US", "20151101", "20160302", daily, obs{"20151201", f(0.1), "", nil}, obs{"20160229", f(0.3), "", nil}, obs{"20160301", f(0.4), "", nil})
	got = onlySummary(t, d)
	require.Equal(t, ReasonMethodologyBreak, got.Previous.Reason)

	// 未标所属期的不可比说明无法定位，只作提示。
	unlocated := Series{ID: "us.bank-credit", Unit: "USD_billion", Frequency: "monthly", Breaks: []SeriesBreak{{Kind: "panel", Comparable: false, Summary: "不做断点调整"}}}
	d = summaryDataset("US", "202501", "202502", unlocated, obs{"202501", f(1), "", nil}, obs{"202502", f(2), "", nil})
	got = onlySummary(t, d)
	require.NotNil(t, got.Previous.Change)
	require.Contains(t, got.Notes, "存在未标明所属期的不可比口径说明：不做断点调整")

	// 周期性说明已逐期列出同类断点时不重复提示；CPI 跨 2026 年 1 月基期轮换不计算。
	cpi := Series{ID: "cn.cpi.yoy_percent", Indicator: "cpi", Unit: "percent", Frequency: "monthly", Breaks: cnPriceBreaks("cpi")}
	d = summaryDataset("CN", "202511", "202603", cpi, obs{"202511", f(0.7), "", nil}, obs{"202512", f(0.8), "", nil}, obs{"202601", f(0.2), "", nil}, obs{"202602", f(1.3), "", nil}, obs{"202603", f(1.0), "", nil})
	got = onlySummary(t, d)
	require.Empty(t, got.Notes)
	require.NotNil(t, got.Previous.Change)
	require.Equal(t, ReasonMethodologyBreak, got.Recent.Reason)
	require.Contains(t, got.Recent.ReasonText, "2026年1月五年基期与权数轮换起点")
}

func TestSummaryQuarterly(t *testing.T) {
	s := Series{ID: "us.gdp.qoq_annualized_percent", Indicator: "gdp", Measure: "qoq_annualized_percent", Unit: "percent", Frequency: "quarterly"}
	d := summaryDataset("US", "2024Q3", "2025Q2", s, obs{"2024Q4", f(2.4), "", nil}, obs{"2025Q1", f(-0.5), "", nil}, obs{"2025Q2", f(3.8), "", b(true)})
	got := onlySummary(t, d)
	require.Equal(t, "1_quarter", got.Window)
	require.Equal(t, "2025Q1", got.Previous.Base.Period)
	require.InDelta(t, 4.3, *got.Previous.Change, 1e-9)
	require.Equal(t, got.Previous, got.Recent, "季度近期窗口即上一季")
	require.True(t, got.Recent.DerivedFromPreliminary)

	// 跨年
	d = summaryDataset("US", "2024Q3", "2025Q1", s, obs{"2024Q4", f(2.4), "", nil}, obs{"2025Q1", f(-0.5), "", nil})
	require.Equal(t, "2024Q4", onlySummary(t, d).Previous.Base.Period)
}

func TestSummaryWeekly(t *testing.T) {
	s := Series{ID: "us.initial-claims.level", Indicator: "initial-claims", Measure: "level", Unit: "claims", Frequency: "weekly"}
	items := []obs{}
	for i, day := range []string{"20250104", "20250111", "20250118", "20250125", "20250201", "20250208", "20250215", "20250222", "20250301", "20250308", "20250315", "20250322", "20250329", "20250405"} {
		items = append(items, obs{day, f(float64(200 + i)), "", nil})
	}
	d := summaryDataset("US", "20250101", "20250405", s, items...)
	got := onlySummary(t, d)
	require.Equal(t, "13_weeks", got.Window)
	require.Equal(t, "20250329", got.Previous.Base.Period)
	require.Equal(t, "20250104", got.Recent.Base.Period)
	require.InDelta(t, 13, *got.Recent.Change, 1e-9)
}

func TestSummaryDaily(t *testing.T) {
	s := Series{ID: "cn.treasury.10y", Indicator: "treasury.10y", Measure: "yield", Unit: "%", Frequency: "daily"}
	// 3 个月前的 20250405 是周六，往前取最近交易日 20250403；最新前一日缺失（休市）时跳过。
	d := summaryDataset("CN", "20250401", "20250707", s,
		obs{"20250402", f(1.80), "", nil}, obs{"20250403", f(1.75), "", nil}, obs{"20250703", f(1.64), "", nil}, obs{"20250704", nil, "", nil}, obs{"20250705", f(1.65), "", nil})
	got := onlySummary(t, d)
	require.Equal(t, "20250705", got.Latest.Period)
	require.Equal(t, "20250703", got.Previous.Base.Period)
	require.InDelta(t, 1, *got.Previous.BasisPoints, 1e-9)
	require.Equal(t, "20250403", got.Recent.Base.Period)
	require.InDelta(t, -10, *got.Recent.BasisPoints, 1e-9)

	// 查询区间只有一个月：近三月基期不在区间内。
	d = summaryDataset("CN", "20250601", "20250707", s, obs{"20250703", f(1.64), "", nil}, obs{"20250705", f(1.65), "", nil})
	got = onlySummary(t, d)
	require.Equal(t, ReasonWindowNotCovered, got.Recent.Reason)
	require.Equal(t, "20250405", got.Recent.Base.Period)

	// 区间覆盖但基期附近超过容忍天数没有观测。
	d = summaryDataset("CN", "20250101", "20250707", s, obs{"20250301", f(1.9), "", nil}, obs{"20250705", f(1.65), "", nil})
	require.Equal(t, ReasonBaselineNotFound, onlySummary(t, d).Recent.Reason)
}

func TestSummaryEvents(t *testing.T) {
	s := Series{ID: "us.treasury-auctions.high_yield", Indicator: "treasury-auctions", Measure: "high_yield", Unit: "percent", Frequency: "event"}
	d := summaryDataset("US", "20250101", "20250331", s,
		obs{"20250110", f(4.6), "a", nil}, obs{"20250115", f(4.3), "b", nil}, obs{"20250210", f(4.5), "c", nil})
	d.Events = []Event{{ID: "a", SecurityType: "Note", Term: "10-Year"}, {ID: "b", SecurityType: "Bill", Term: "4-Week"}, {ID: "c", SecurityType: "Note", Term: "10-Year"}}
	got := onlySummary(t, d)
	require.Equal(t, "last_two_events", got.Window)
	require.Equal(t, "20250110", got.Previous.Base.Period, "跳过不同期限的拍卖")
	require.InDelta(t, -10, *got.Previous.BasisPoints, 1e-9)
	require.Equal(t, got.Previous, got.Recent)

	d.Observations = d.Observations[1:]
	require.Equal(t, ReasonNoPreviousEvent, onlySummary(t, d).Previous.Reason)

	// 同一日多条有值事件：无法确定唯一最新值。
	rrr := Series{ID: "cn.rrr.change", Indicator: "rrr", Measure: "adjustment_change", Unit: "percentage_points", Frequency: "event"}
	d = summaryDataset("CN", "20240101", "20251231", rrr, obs{"20250515", f(-0.5), "x", nil}, obs{"20250515", f(-0.25), "y", nil})
	got = onlySummary(t, d)
	require.Equal(t, ReasonAmbiguousPeriod, got.Previous.Reason)
	require.Nil(t, got.Latest)
}

func TestSummaryJSONOptional(t *testing.T) {
	s := Series{ID: "x", Unit: "percent", Frequency: "monthly"}
	d := summaryDataset("US", "202501", "202502", s, obs{"202502", f(1), "", nil})
	raw, err := json.Marshal(d)
	require.NoError(t, err)
	require.NotContains(t, string(raw), `"summary"`, "未请求摘要时不输出")
	raw, err = json.Marshal(d.WithSummary())
	require.NoError(t, err)
	require.Contains(t, string(raw), `"summary":[{"series_id":"x"`)
}

func TestSummaryMonthToDateNotSubtracted(t *testing.T) {
	s := Series{ID: "us.debt.marketable.issues.month_to_date", Indicator: "debt", Measure: "month_to_date", Unit: "USD_million", Frequency: "daily", PeriodBasis: "month-to-date"}
	d := summaryDataset("US", "20261001", "20261102", s, obs{"20261030", f(2500000), "", nil}, obs{"20261102", f(90000), "", nil})
	got := onlySummary(t, d)
	require.Equal(t, ReasonCumulativeBasis, got.Previous.Reason)
	require.Nil(t, got.Previous.Change)
	require.Nil(t, got.Previous.Percent)
	require.Contains(t, got.Previous.ReasonText, "月初累计")
	require.Equal(t, ReasonCumulativeBasis, got.Recent.Reason)
}

func TestSummaryEventAmbiguousBase(t *testing.T) {
	s := Series{ID: "cn.reverse-repo-history.rate", Indicator: "reverse-repo-history", Measure: "awarded_rate", Unit: "percent", Frequency: "event"}
	d := summaryDataset("CN", "20240101", "20240131", s, obs{"20240101", f(3.0), "e1", nil}, obs{"20240101", f(3.5), "e2", nil}, obs{"20240105", f(3.2), "e3", nil})
	got := onlySummary(t, d)
	require.Equal(t, "20240105", got.Latest.Period)
	require.Equal(t, ReasonAmbiguousPeriod, got.Previous.Reason, "基期日有两条同类有值记录")
	require.Nil(t, got.Previous.Change)
	require.Equal(t, "20240101", got.Previous.Base.Period)
}

func TestSummaryEventAdjustmentNotDifferenced(t *testing.T) {
	for _, measure := range []string{"upper_change", "adjustment_change", "change_lower"} {
		s := Series{ID: "us.target-rate." + measure, Indicator: "target-rate", Measure: measure, Unit: "basis_points", Frequency: "event"}
		d := summaryDataset("US", "20250101", "20251231", s, obs{"20250917", f(-25), "", nil}, obs{"20251029", f(-25), "", nil}, obs{"20251210", f(-50), "", nil})
		got := onlySummary(t, d)
		require.Equal(t, "20251210", got.Latest.Period)
		require.Equal(t, "20251029", got.Previous.Base.Period, "前值仍然给出")
		require.Equal(t, ReasonChangeSeries, got.Previous.Reason, measure)
		require.Nil(t, got.Previous.Change)
		require.Equal(t, ReasonChangeSeries, got.Recent.Reason)
	}
	// 事件型水平值（目标区间上下限）照常计算。
	s := Series{ID: "us.target-rate.upper_bound", Indicator: "target-rate", Measure: "upper_bound", Unit: "percent", Frequency: "event"}
	d := summaryDataset("US", "20250101", "20251231", s, obs{"20251029", f(4.0), "", nil}, obs{"20251210", f(3.75), "", nil})
	require.InDelta(t, -25, *onlySummary(t, d).Previous.BasisPoints, 1e-9)
}

func TestSummaryPercentSkippedForChangesAndSignFlips(t *testing.T) {
	s := Series{ID: "us.payrolls.monthly_change", Indicator: "payrolls", Measure: "monthly_change", Unit: "jobs_thousand", Frequency: "monthly"}
	d := summaryDataset("US", "202501", "202502", s, obs{"202501", f(20), "", nil}, obs{"202502", f(-40), "", nil})
	got := onlySummary(t, d)
	require.InDelta(t, -60, *got.Previous.Change, 1e-9, "月度变化量本身仍可比较差值")
	require.Nil(t, got.Previous.Percent)
	require.Equal(t, "变化量或差额序列，不计算涨跌幅", got.Previous.Note)

	s = Series{ID: "us.fiscal.surplus_or_deficit", Measure: "surplus_or_deficit", Unit: "USD_million", Frequency: "monthly"}
	d = summaryDataset("US", "202501", "202502", s, obs{"202501", f(100), "", nil}, obs{"202502", f(50), "", nil})
	require.Nil(t, onlySummary(t, d).Previous.Percent)

	s = Series{ID: "cn.loans.new", Measure: "level", Unit: "CNY_100_million", Frequency: "monthly"}
	d = summaryDataset("CN", "202501", "202502", s, obs{"202501", f(100), "", nil}, obs{"202502", f(-20), "", nil})
	got = onlySummary(t, d)
	require.Nil(t, got.Previous.Percent)
	require.Equal(t, "最新值为负，不计算涨跌幅", got.Previous.Note)
}
