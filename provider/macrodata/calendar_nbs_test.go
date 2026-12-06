package macrodata

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func init() {
	for name, c := range map[string]*releaseCalendar{
		"nbsCPI": nbsCPICalendar, "nbsPPI": nbsPPICalendar, "nbsPMI": nbsPMICalendar, "nbsActivity": nbsActivityCalendar,
		"nbsGDP": nbsGDPCalendar, "nbsHousehold": nbsHouseholdCalendar, "nbsEnterprise": nbsEnterpriseCalendar,
	} {
		testCalendars[name] = testCalendar{calendar: c}
	}
}

func TestNBSCalendarRules(t *testing.T) {
	for _, c := range []struct {
		indicator string
		calendar  *releaseCalendar
		revision  string
	}{
		{"cpi", nbsCPICalendar, revisionNone},
		{"core-cpi", nbsCPICalendar, revisionNone},
		{"ppi", nbsPPICalendar, revisionNone},
		{"pmi", nbsPMICalendar, revisionNone},
		{"nonmanufacturing-pmi", nbsPMICalendar, revisionNone},
		{"unemployment.urban-surveyed", nbsActivityCalendar, revisionNone},
		{"industrial", nbsActivityCalendar, revisionLatest},
		{"retail", nbsActivityCalendar, revisionLatest},
		{"investment.total", nbsActivityCalendar, revisionLatest},
		{"property.investment", nbsActivityCalendar, revisionLatest},
		{"enterprise.profit", nbsEnterpriseCalendar, revisionLatest},
		{"household", nbsHouseholdCalendar, revisionLatest},
		{"gdp", nbsGDPCalendar, revisionLatest},
	} {
		requireCalendarRule(t, "CN", Series{Indicator: c.indicator}, c.calendar, c.revision)
	}
	// 分年龄组失业率不随国民经济运行情况发布（曾在发布会后数日单独发布）；GDP 不变价当季值、累计值的入库时间不确定。
	for _, s := range []Series{
		{Indicator: "unemployment.age-16-24"}, {Indicator: "unemployment.age-25-29"},
		{Indicator: "unemployment.age-30-59"}, {Indicator: "unemployment.age-25-59"},
		{Indicator: "gdp", Measure: "level"}, {Indicator: "gdp", Measure: "ytd_level"},
	} {
		_, ok := seriesCalendarRule("CN", s)
		require.False(t, ok, "%s %s 不应挂国民经济运行情况日历", s.Indicator, s.Measure)
	}
	requireCalendarRule(t, "CN", Series{Indicator: "gdp", Measure: "ytd_yoy_percent"}, nbsGDPCalendar, revisionLatest)
}

// 回归：2024 年 8 月 16—24 岁失业率在 2024-09-20 才单独发布，不能套用 2024-09-14 的国民经济运行情况发布日。
func TestNBSCalendarAgeGroupUnemploymentStaysUnknown(t *testing.T) {
	d := newPublicationDataset(t, "CN", "202408", "202408", "monthly",
		Series{ID: "cn.unemployment.urban-surveyed.national-surveyed.rate", Indicator: "unemployment.urban-surveyed"},
		Series{ID: "cn.unemployment.age-16-24.excluding-students-since-202312.rate", Indicator: "unemployment.age-16-24"})
	d.Observations = []Observation{
		{SeriesID: "cn.unemployment.urban-surveyed.national-surveyed.rate", Period: "202408", Value: num(5.3)},
		{SeriesID: "cn.unemployment.age-16-24.excluding-students-since-202312.rate", Period: "202408", Value: num(18.8)},
	}
	d.ResolvePublication()
	require.Equal(t, "2024-09-14", *d.Observations[0].PublishedDate)
	youth := d.Observations[1]
	require.Equal(t, PublishedUnknown, youth.PublishedDateStatus)
	require.Nil(t, youth.PublishedDate)
	require.Nil(t, youth.AvailableAt)
	require.Equal(t, reasonNBSDatabase, *youth.PublishedDateNote)
	require.Equal(t, basisNBSDatabase, d.Series[1].PublicationBasis)
}

// 节假日改期以实际发布日为准；新闻稿日期与发布日程表不一致又无稿件页面时间的期次不采用。
func TestNBSCalendarHolidayShifts(t *testing.T) {
	unrevised := func(c *releaseCalendar) calendarRule { return calendarRule{calendar: c, revision: revisionNone} }
	// 春节：2026 年 2 月 PMI 于 3 月 4 日发布（不在 2 月末）。
	requireCalendarDate(t, unrevised(nbsPMICalendar), "202602", nil, "2026-03-04")
	// 国庆：2026 年 9 月 CPI、PPI 于 10 月 14 日发布。
	requireCalendarDate(t, unrevised(nbsCPICalendar), "202609", nil, "2026-10-14")
	requireCalendarDate(t, unrevised(nbsPPICalendar), "202609", nil, "2026-10-14")
	// 周末照常发布：2024 年 8 月国民经济运行数据于 9 月 14 日（星期六）发布。
	requireCalendarDate(t, unrevised(nbsActivityCalendar), "202408", nil, "2024-09-14")
	// 2023 年上半年数据的新闻稿网址日期为 7 月 15 日，稿件页面与发布日程表均为 7 月 17 日。
	requireCalendarDate(t, unrevised(nbsActivityCalendar), "202306", nil, "2023-07-17")
	requireCalendarUnknown(t, unrevised(nbsCPICalendar), "202402", nil, "未能核实")
	requireCalendarUnknown(t, unrevised(nbsPMICalendar), "202304", nil, "未能核实")
	requireCalendarUnknown(t, unrevised(nbsCPICalendar), "202201", nil, "未收录该期")
}

// 中国 1—2 月合并发布：3 月一次发布 1 月、2 月（调查失业率两个月都有数值；累计值只在 2 月）。
func TestNBSCalendarJanFebCombined(t *testing.T) {
	d := newPublicationDataset(t, "CN", "202601", "202603", "monthly",
		Series{ID: "cn.unemployment.urban.rate", Indicator: "unemployment.urban-surveyed"},
		Series{ID: "cn.industrial.yoy_percent", Indicator: "industrial"},
		Series{ID: "cn.retail.ytd_level", Indicator: "retail"},
		Series{ID: "cn.enterprise.profit.ytd_level", Indicator: "enterprise.profit"})
	fetched := asOf("2026-03-31")
	d.Observations = []Observation{
		{SeriesID: "cn.unemployment.urban.rate", Period: "202601", Value: num(5.2)},
		{SeriesID: "cn.unemployment.urban.rate", Period: "202602", Value: num(5.4)},
		{SeriesID: "cn.industrial.yoy_percent", Period: "202601"},
		{SeriesID: "cn.industrial.yoy_percent", Period: "202602", Value: num(6.0), FetchedAt: fetched},
		{SeriesID: "cn.retail.ytd_level", Period: "202602", Value: num(1), FetchedAt: fetched},
		{SeriesID: "cn.enterprise.profit.ytd_level", Period: "202602", Value: num(1), FetchedAt: fetched},
	}
	d.ResolvePublication()
	got := map[string]string{}
	for _, o := range d.Observations {
		if o.PublishedDate != nil {
			got[o.SeriesID+"@"+o.Period] = *o.PublishedDate
		}
	}
	require.Equal(t, "2026-03-16", got["cn.unemployment.urban.rate@202601"], "1 月失业率随 1—2 月合并发布")
	require.Equal(t, "2026-03-16", got["cn.unemployment.urban.rate@202602"])
	require.Equal(t, PublishedNotApplicable, d.Observations[2].PublishedDateStatus, "1 月无数值，不虚构 1 月公布日")
	require.Equal(t, "2026-03-16", got["cn.industrial.yoy_percent@202602"])
	require.Equal(t, "2026-03-16", got["cn.retail.ytd_level@202602"])
	require.Equal(t, "2026-03-27", got["cn.enterprise.profit.ytd_level@202602"])
	for _, o := range d.Observations {
		if o.Value != nil {
			require.Equal(t, PublishedReported, o.PublishedDateStatus, o.SeriesID)
			require.NotNil(t, o.PublishedDateNote, o.SeriesID)
		}
	}
}

// 季度数据：GDP 取季后国民经济运行情况新闻发布会当日；只有最新一季有日期。
func TestNBSCalendarQuarterly(t *testing.T) {
	gdp := calendarRule{calendar: nbsGDPCalendar, revision: revisionLatest}
	// 次日的初步核算结果稿（2026-10-20）不作为公布日。
	requireCalendarDate(t, gdp, "2026Q3", asOf("2026-11-01"), "2026-10-19")
	requireCalendarUnknown(t, gdp, "2026Q2", asOf("2026-11-01"), "数值可能已修订")
	// GDP 最终核实公告作为修订发布：公告日取数无法判断版本，其后到下季发布前也不确定是否涉及最新一季，保守为未知。
	requireCalendarUnknown(t, gdp, "2025Q3", asOf("2025-12-28"), "未能核实")
	// 2024-12-27 依据第五次全国经济普查修订 2023 年 GDP 的公告同样按修订发布处理。
	requireCalendarDate(t, gdp, "2024Q3", asOf("2024-12-20"), "2024-10-18")
	requireCalendarUnknown(t, gdp, "2024Q3", asOf("2024-12-28"), "未能核实")
	// 当年最终核实公告（通常 12 月下旬）的日期未知：日程截止日之后最新一季为未知。
	requireCalendarDate(t, gdp, "2026Q3", asOf("2026-12-20"), "2026-10-19")
	requireCalendarUnknown(t, gdp, "2026Q3", asOf("2026-12-21"), "晚于")
	household := calendarRule{calendar: nbsHouseholdCalendar, revision: revisionLatest}
	requireCalendarDate(t, household, "2026Q3", asOf("2026-11-01"), "2026-10-19")
	// GDP 修订公告与居民收支无关：2024-12-27 之后、下一季发布前，居民收支 2024Q3 仍取 2024-10-18。
	requireCalendarDate(t, household, "2024Q3", asOf("2025-01-10"), "2024-10-18")
	requireCalendarUnknown(t, household, "2023Q4", asOf("2024-02-01"), "未能核实")
}

// 已修订与未修订期次的边界：价格指数逐期有日期；会修订的生产、投资只有最新一期有日期。
func TestNBSCalendarRevisionBoundary(t *testing.T) {
	fetched := time.Date(2026, 11, 20, 2, 0, 0, 0, time.UTC)
	d := newPublicationDataset(t, "CN", "202609", "202610", "monthly",
		Series{ID: "cn.ppi.yoy_percent", Indicator: "ppi"},
		Series{ID: "cn.industrial.yoy_percent", Indicator: "industrial"})
	d.fetchedAt = fetched
	d.Observations = []Observation{
		{SeriesID: "cn.ppi.yoy_percent", Period: "202609", Value: num(5.0)},
		{SeriesID: "cn.industrial.yoy_percent", Period: "202609", Value: num(5.5)},
		{SeriesID: "cn.industrial.yoy_percent", Period: "202610", Value: num(4.8)},
	}
	d.ResolvePublication()
	require.Equal(t, "2026-10-14", *d.Observations[0].PublishedDate)
	require.Equal(t, PublishedUnknown, d.Observations[1].PublishedDateStatus)
	require.Contains(t, *d.Observations[1].PublishedDateNote, "2026-11-16")
	require.Equal(t, "2026-11-16", *d.Observations[2].PublishedDate)
	require.Contains(t, d.Series[0].PublicationBasis, "公布后不修订")
	require.Contains(t, d.Series[1].PublicationBasis, "最新一期")
}

func TestNBSCalendarEndToEnd(t *testing.T) {
	cst := time.FixedZone("CST", 8*3600)
	published := time.Date(2026, 11, 16, 2, 0, 0, 0, time.UTC)
	d := newPublicationDataset(t, "CN", "202610", "202610", "monthly",
		Series{ID: "cn.cpi.yoy_percent", Indicator: "cpi"},
		Series{ID: "cn.investment.total.ytd_level", Indicator: "investment.total"},
		Series{ID: "cn.pmi.manufacturing", Indicator: "pmi"})
	d.Observations = []Observation{
		{SeriesID: "cn.cpi.yoy_percent", Period: "202610", Value: num(0.7)},
		{SeriesID: "cn.investment.total.ytd_level", Period: "202610", Value: num(1), PublishedAt: &published},
		{SeriesID: "cn.pmi.manufacturing", Period: "202610", Value: num(49.8)},
	}
	d.ResolvePublication()
	cpi, inv, pmi := d.Observations[0], d.Observations[1], d.Observations[2]
	require.Equal(t, "2026-11-09", *cpi.PublishedDate)
	require.Equal(t, AvailableReleaseTime, cpi.AvailableAtBasis)
	require.True(t, cpi.AvailableAt.Equal(time.Date(2026, 11, 9, 9, 30, 0, 0, cst)))
	require.Equal(t, AvailablePublishedAt, inv.AvailableAtBasis, "来源给出发布时刻时以来源为准")
	require.Nil(t, inv.PublishedDateNote)
	require.Equal(t, "2026-10-31", *pmi.PublishedDate)
	require.Equal(t, AvailableEndOfDay, pmi.AvailableAtBasis, "日程表没有对应时刻时按当日结束计")
}
