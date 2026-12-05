package macrodata

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func init() {
	testCalendars["beaGDP"] = testCalendar{calendar: beaGDPCalendar, reestimated: true}
	testCalendars["beaProfits"] = testCalendar{calendar: beaProfitsCalendar, reestimated: true}
	testCalendars["beaPIO"] = testCalendar{calendar: beaPIOCalendar}
}

func TestBEACalendarRules(t *testing.T) {
	for _, ind := range []string{"gdp", "equipment-investment", "real-exports", "real-imports", "real-net-exports"} {
		requireCalendarRule(t, "US", Series{Indicator: ind}, beaGDPCalendar, revisionLatest)
	}
	requireCalendarRule(t, "US", Series{Indicator: "corporate-profits"}, beaProfitsCalendar, revisionLatest)
	for _, ind := range []string{"pce", "core-pce", "real-pce", "real-income"} {
		requireCalendarRule(t, "US", Series{Indicator: ind}, beaPIOCalendar, revisionLatest)
	}
}

// 季度数据：当前值是最近一次估计，取该次发布日；企业利润第四季度只随第三次估计发布。
func TestBEACalendarQuarterly(t *testing.T) {
	gdp := calendarRule{calendar: beaGDPCalendar, revision: revisionLatest}
	requireCalendarDate(t, gdp, "2026Q3", asOf("2026-11-01"), "2026-10-29") // 预估
	requireCalendarDate(t, gdp, "2026Q3", asOf("2026-12-01"), "2026-11-25") // 第二次估计
	// 第三次估计已排定于 2026-12-23：其后当前值可能是第三次估计，第二次估计的日期不再适用。
	requireCalendarUnknown(t, gdp, "2026Q3", asOf("2026-12-24"), "未能核实")
	requireCalendarUnknown(t, gdp, "2026Q2", asOf("2026-12-01"), "数值可能已修订")
	// 2025 年第三季度预估因停摆取消，12 月 23 日的初步估计是首次发布，2026 年 1 月 22 日为更新估计。
	requireCalendarDate(t, gdp, "2025Q3", asOf("2026-01-02"), "2025-12-23")
	requireCalendarDate(t, gdp, "2025Q3", asOf("2026-02-01"), "2026-01-22")
	profits := calendarRule{calendar: beaProfitsCalendar, revision: revisionLatest}
	requireCalendarDate(t, profits, "2025Q4", asOf("2026-04-20"), "2026-04-09")
	requireCalendarUnknown(t, profits, "2025Q4", asOf("2026-03-20"), "晚于取数日期")
}

// 月度 PCE：2025 年 10 月、11 月数据合并于 2026-01-22 发布（美东 10:00）。
func TestBEACalendarPersonalIncomeOutlays(t *testing.T) {
	newYork, err := time.LoadLocation("America/New_York")
	require.NoError(t, err)
	pio := calendarRule{calendar: beaPIOCalendar, revision: revisionLatest}
	got := requireCalendarDate(t, pio, "202511", asOf("2026-02-01"), "2026-01-22")
	require.Equal(t, "10:00", got.clock)
	requireCalendarDate(t, pio, "202510", asOf("2026-02-01"), "2026-01-22")
	requireCalendarUnknown(t, pio, "202510", asOf("2026-03-01"), "数值可能已修订")

	d := newPublicationDataset(t, "US", "202610", "202610", "monthly", Series{ID: "us.real-pce.total", Indicator: "real-pce"})
	d.fetchedAt = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	d.Observations = []Observation{{SeriesID: "us.real-pce.total", Period: "202610", Value: num(17000)}}
	d.ResolvePublication()
	o := d.Observations[0]
	require.Equal(t, "2026-11-25", *o.PublishedDate)
	require.True(t, o.AvailableAt.Equal(time.Date(2026, 11, 25, 8, 30, 0, 0, newYork)))
}
