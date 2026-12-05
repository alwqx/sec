package macrodata

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func init() {
	testCalendars["fedG17"] = testCalendar{calendar: fedG17Calendar}
}

func TestFedG17CalendarRules(t *testing.T) {
	for _, ind := range []string{"industrial-production", "capacity-utilization"} {
		requireCalendarRule(t, "US", Series{Indicator: ind}, fedG17Calendar, revisionLatest)
	}
}

// 2025 年停摆：9 月数据推迟至 12 月 3 日，10 月、11 月合并于 12 月 23 日发布。
func TestFedG17CalendarShutdownShifts(t *testing.T) {
	g17 := calendarRule{calendar: fedG17Calendar, revision: revisionLatest}
	requireCalendarDate(t, g17, "202509", asOf("2025-12-10"), "2025-12-03")
	requireCalendarDate(t, g17, "202510", asOf("2026-01-05"), "2025-12-23")
	requireCalendarDate(t, g17, "202511", asOf("2026-01-05"), "2025-12-23")
	// 2025-11-24 的年度修订早于 9 月数据发布，只重新公布到 8 月。
	requireCalendarDate(t, g17, "202508", asOf("2025-11-30"), "2025-11-24")
}

// 单独发布的年度修订重新公布全部历史期次。
func TestFedG17CalendarAnnualRevision(t *testing.T) {
	newYork, err := time.LoadLocation("America/New_York")
	require.NoError(t, err)
	g17 := calendarRule{calendar: fedG17Calendar, revision: revisionLatest}
	got := requireCalendarDate(t, g17, "202610", asOf("2026-11-20"), "2026-11-17")
	require.Equal(t, "09:15", got.clock)
	requireCalendarUnknown(t, g17, "202610", asOf("2026-11-24"), "无法判断取到的是修订前还是修订后")
	revised := requireCalendarDate(t, g17, "202610", asOf("2026-11-30"), "2026-11-24")
	require.Equal(t, "12:00", revised.clock)
	// 年度修订之后尚无新发布时，较早期次的当前值也是年度修订公布的数值。
	requireCalendarDate(t, g17, "202609", asOf("2026-11-30"), "2026-11-24")
	requireCalendarUnknown(t, g17, "202609", asOf("2026-11-20"), "数值可能已修订")

	d := newPublicationDataset(t, "US", "202610", "202610", "monthly", Series{ID: "us.industrial-production.index", Indicator: "industrial-production"})
	d.fetchedAt = time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	d.Observations = []Observation{{SeriesID: "us.industrial-production.index", Period: "202610", Value: num(104)}}
	d.ResolvePublication()
	require.Equal(t, "2026-11-24", *d.Observations[0].PublishedDate)
	require.True(t, d.Observations[0].AvailableAt.Equal(time.Date(2026, 11, 24, 12, 0, 0, 0, newYork)))
}
