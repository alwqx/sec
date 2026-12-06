package macrodata

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func init() {
	testCalendars["blsCPI"] = testCalendar{calendar: blsCPICalendar, notPublished: map[string]bool{"202510": true}} // 2025 年 10 月 CPI 因联邦政府停摆未发布
	testCalendars["blsCES"] = testCalendar{calendar: blsCESCalendar}
	testCalendars["blsCPS"] = testCalendar{calendar: blsCPSCalendar, notPublished: map[string]bool{"202510": true}} // 2025 年 10 月住户调查未采集
}

func TestBLSCalendarRules(t *testing.T) {
	nsa, sa := "not-seasonally-adjusted", "seasonally-adjusted"
	requireCalendarRule(t, "US", Series{Indicator: "cpi", SeasonalAdjustment: nsa}, blsCPICalendar, revisionNone)
	requireCalendarRule(t, "US", Series{Indicator: "core-cpi", SeasonalAdjustment: nsa}, blsCPICalendar, revisionNone)
	requireCalendarRule(t, "US", Series{Indicator: "cpi", SeasonalAdjustment: sa}, blsCPICalendar, revisionLatest)
	requireCalendarRule(t, "US", Series{Indicator: "core-cpi", SeasonalAdjustment: sa}, blsCPICalendar, revisionLatest)
	for _, ind := range []string{"payrolls", "earnings", "weekly-hours"} {
		requireCalendarRule(t, "US", Series{Indicator: ind, Measure: "level"}, blsCESCalendar, revisionLatest)
	}
	for _, ind := range []string{"unemployment", "participation"} {
		requireCalendarRule(t, "US", Series{Indicator: ind}, blsCPSCalendar, revisionLatest)
	}
	for n, measure := range []string{"monthly_change_first_release", "monthly_change_second_release", "monthly_change_third_release"} {
		rule, ok := seriesCalendarRule("US", Series{Indicator: "payrolls", Measure: measure})
		require.True(t, ok)
		require.Equal(t, revisionNth, rule.revision)
		require.Equal(t, n+1, rule.nth)
	}
}

// 2025 年美国联邦政府停摆：9 月 CPI 推迟，10 月 CPI 与 10 月住户调查未发布，10 月非农与 11 月一并首次发布。
func TestBLSCalendarShutdownShifts(t *testing.T) {
	cpi := calendarRule{calendar: blsCPICalendar, revision: revisionNone}
	requireCalendarDate(t, cpi, "202509", nil, "2025-10-24")
	requireCalendarUnknown(t, cpi, "202510", nil, "未收录该期")
	requireCalendarDate(t, cpi, "202511", nil, "2025-12-18")
	requireCalendarUnknown(t, calendarRule{calendar: blsCPSCalendar, revision: revisionLatest}, "202510", asOf("2025-12-20"), "未收录该期")
	ces := calendarRule{calendar: blsCESCalendar, revision: revisionLatest}
	requireCalendarDate(t, ces, "202510", asOf("2025-12-20"), "2025-12-16")
	requireCalendarDate(t, ces, "202511", asOf("2025-12-20"), "2025-12-16")
}

// 已修订与未修订期次的边界：未季调 CPI 逐期有日期；季调指数只有取数时尚无后续发布的最新一期有日期。
func TestBLSCalendarRevisionBoundary(t *testing.T) {
	nsa := calendarRule{calendar: blsCPICalendar, revision: revisionNone}
	sa := calendarRule{calendar: blsCPICalendar, revision: revisionLatest}
	requireCalendarDate(t, nsa, "202601", asOf("2026-12-01"), "2026-02-13")
	requireCalendarUnknown(t, sa, "202601", asOf("2026-12-01"), "数值可能已修订")
	requireCalendarDate(t, sa, "202610", asOf("2026-11-20"), "2026-11-10")
	requireCalendarDate(t, sa, "202610", asOf("2026-11-10"), "2026-11-10")
	// 11 月 CPI 已排定于 2026-12-10（未来日程作为边界）：其后 10 月季调值可能已修订。
	requireCalendarUnknown(t, sa, "202610", asOf("2026-12-11"), "数值可能已修订")
	requireCalendarUnknown(t, sa, "202610", nil, "缺少取数时间")
	requireCalendarUnknown(t, nsa, "202610", asOf("2026-11-01"), "晚于取数日期")
	// 超出已公布日程（至 2027-12）时无法判断其间有无新发布。
	requireCalendarUnknown(t, sa, "202610", asOf("2028-02-01"), "数值可能已修订")
}

// 非农发布档案：首次、第二次、第三次公布值分别取对应发布日（2025 年停摆期间改期）。
func TestBLSCalendarPayrollReleaseArchive(t *testing.T) {
	nth := func(n int) calendarRule { return calendarRule{calendar: blsCESCalendar, revision: revisionNth, nth: n} }
	requireCalendarDate(t, nth(1), "202509", nil, "2025-11-20")
	requireCalendarDate(t, nth(2), "202509", nil, "2025-12-16")
	requireCalendarDate(t, nth(3), "202509", nil, "2026-01-09")
	requireCalendarDate(t, nth(1), "202510", nil, "2025-12-16")
	requireCalendarDate(t, nth(2), "202510", nil, "2026-01-09")
	requireCalendarUnknown(t, nth(3), "202611", nil, "未能核实")
}

func TestBLSCalendarEndToEnd(t *testing.T) {
	newYork, err := time.LoadLocation("America/New_York")
	require.NoError(t, err)
	d := newPublicationDataset(t, "US", "202609", "202610", "monthly",
		Series{ID: "us.cpi.nsa.index", Indicator: "cpi", SeasonalAdjustment: "not-seasonally-adjusted"},
		Series{ID: "us.cpi.sa.index", Indicator: "cpi", SeasonalAdjustment: "seasonally-adjusted"})
	d.fetchedAt = time.Date(2026, 11, 20, 3, 0, 0, 0, time.UTC)
	d.Observations = []Observation{
		{SeriesID: "us.cpi.nsa.index", Period: "202609", Value: num(320)},
		{SeriesID: "us.cpi.sa.index", Period: "202609", Value: num(320)},
		{SeriesID: "us.cpi.sa.index", Period: "202610", Value: num(321)},
	}
	d.ResolvePublication()
	nsa, saOld, saNew := d.Observations[0], d.Observations[1], d.Observations[2]
	require.Equal(t, "2026-10-14", *nsa.PublishedDate)
	require.Equal(t, PublishedReported, nsa.PublishedDateStatus)
	require.Equal(t, AvailableReleaseTime, nsa.AvailableAtBasis)
	require.True(t, nsa.AvailableAt.Equal(time.Date(2026, 10, 14, 8, 30, 0, 0, newYork)))
	require.Equal(t, PublishedUnknown, saOld.PublishedDateStatus)
	require.Nil(t, saOld.AvailableAt)
	require.Equal(t, "2026-11-10", *saNew.PublishedDate)
	require.Contains(t, d.Series[0].PublicationBasis, "公布后不修订")
	require.Contains(t, d.Series[1].PublicationBasis, "最新一期")
}

// 重复解析与反序列化后的再解析结果一致：日历日期不会退化为无说明的来源日期。
func TestBLSCalendarPublicationIdempotent(t *testing.T) {
	fetched := time.Date(2026, 11, 20, 3, 0, 0, 0, time.UTC)
	d := newPublicationDataset(t, "US", "202609", "202610", "monthly",
		Series{ID: "us.cpi.sa.index", Indicator: "cpi", SeasonalAdjustment: "seasonally-adjusted"},
		Series{ID: "us.payrolls.monthly_change_second_release", Indicator: "payrolls", Measure: "monthly_change_second_release"})
	d.Observations = []Observation{
		{SeriesID: "us.cpi.sa.index", Period: "202609", Value: num(320), FetchedAt: &fetched},
		{SeriesID: "us.cpi.sa.index", Period: "202610", Value: num(321), FetchedAt: &fetched},
		{SeriesID: "us.payrolls.monthly_change_second_release", Period: "202609", Value: num(100)},
	}
	d.ResolvePublication()
	first := append([]Observation(nil), d.Observations...)
	d.ResolvePublication()
	require.Equal(t, first, d.Observations)

	raw, err := json.Marshal(d)
	require.NoError(t, err)
	var back Dataset
	require.NoError(t, json.Unmarshal(raw, &back))
	back.ResolvePublication()
	again, err := json.Marshal(back)
	require.NoError(t, err)
	require.JSONEq(t, string(raw), string(again))
	require.Equal(t, "2026-11-06", *back.Observations[2].PublishedDate, "9 月非农第二次公布值随 10 月就业报告发布")
}
