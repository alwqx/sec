package macrodata

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func init() {
	testCalendars["censusNRC"] = testCalendar{calendar: censusNRCCalendar}
	testCalendars["censusNRS"] = testCalendar{calendar: censusNRSCalendar}
	testCalendars["censusTrade"] = testCalendar{calendar: censusTradeCalendar}
}

func TestCensusCalendarRules(t *testing.T) {
	for _, ind := range []string{"exports", "imports", "trade-balance"} {
		requireCalendarRule(t, "US", Series{Indicator: ind}, censusTradeCalendar, revisionLatest)
	}
	requireCalendarRule(t, "US", Series{Indicator: "housing-starts"}, censusNRCCalendar, revisionLatest)
	requireCalendarRule(t, "US", Series{Indicator: "new-sales"}, censusNRSCalendar, revisionLatest)
}

// 2025 年停摆后改期：新屋开工 9 月、10 月数据于 2026-01-09 一并发布。
func TestCensusCalendarShutdownShifts(t *testing.T) {
	nrc := calendarRule{calendar: censusNRCCalendar, revision: revisionLatest}
	requireCalendarDate(t, nrc, "202510", asOf("2026-01-20"), "2026-01-09")
	requireCalendarDate(t, nrc, "202509", asOf("2026-01-20"), "2026-01-09") // 同日首次发布，其后尚无新发布
	requireCalendarUnknown(t, nrc, "202509", asOf("2026-02-20"), "数值可能已修订")
	trade := calendarRule{calendar: censusTradeCalendar, revision: revisionLatest}
	requireCalendarDate(t, trade, "202508", asOf("2025-11-25"), "2025-11-19")
}

func TestCensusCalendarEndToEnd(t *testing.T) {
	newYork, err := time.LoadLocation("America/New_York")
	require.NoError(t, err)
	d := newPublicationDataset(t, "US", "202609", "202610", "monthly",
		Series{ID: "us.investment.housing-starts.level", Indicator: "housing-starts"},
		Series{ID: "us.new-sales.level", Indicator: "new-sales"},
		Series{ID: "us.m2.level", Indicator: "m2"})
	d.fetchedAt = time.Date(2026, 11, 30, 3, 0, 0, 0, time.UTC)
	d.Observations = []Observation{
		{SeriesID: "us.investment.housing-starts.level", Period: "202609", Value: num(1300)},
		{SeriesID: "us.investment.housing-starts.level", Period: "202610", Value: num(1310)},
		{SeriesID: "us.new-sales.level", Period: "202610", Value: num(700)},
		{SeriesID: "us.m2.level", Period: "202610", Value: num(22000)},
	}
	d.ResolvePublication()
	require.Equal(t, PublishedUnknown, d.Observations[0].PublishedDateStatus)
	require.Equal(t, "2026-11-18", *d.Observations[1].PublishedDate)
	require.True(t, d.Observations[1].AvailableAt.Equal(time.Date(2026, 11, 18, 8, 30, 0, 0, newYork)))
	require.Equal(t, "2026-11-25", *d.Observations[2].PublishedDate)
	require.True(t, d.Observations[2].AvailableAt.Equal(time.Date(2026, 11, 25, 10, 0, 0, 0, newYork)))
	require.Equal(t, PublishedUnknown, d.Observations[3].PublishedDateStatus, "未接入日历的 FRED 序列保持未知")
	require.Equal(t, reasonFRED, *d.Observations[3].PublishedDateNote)
	require.Equal(t, basisFRED, d.Series[2].PublicationBasis)
}

// 回归：建筑许可在 NRC 之后另有修订发布（2026 年 10 月许可 11-18 首次发布 1,295 千套，11-25 修订为 1,297），
// 不能把 NRC 发布日当作当前值的公布日。
func TestCensusBuildingPermitsStayUnknown(t *testing.T) {
	d := newPublicationDataset(t, "US", "202610", "202610", "monthly", Series{ID: "us.investment.building-permits.level", Indicator: "building-permits"})
	d.fetchedAt = time.Date(2026, 11, 30, 3, 0, 0, 0, time.UTC)
	d.Observations = []Observation{{SeriesID: "us.investment.building-permits.level", Period: "202610", Value: num(1297)}}
	d.ResolvePublication()
	require.Equal(t, PublishedUnknown, d.Observations[0].PublishedDateStatus)
	require.Equal(t, reasonFRED, *d.Observations[0].PublishedDateNote)
}
