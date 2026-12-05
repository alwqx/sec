package macrodata

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// testCalendar 是一致性检查的登记项：notPublished 列出已知未发布的月度所属期，reestimated 表示同一所属期有多次估计。
type testCalendar struct {
	calendar     *releaseCalendar
	notPublished map[string]bool
	reestimated  bool
}

// testCalendars 由各发布机构的日历测试文件在 init 中登记。
var testCalendars = map[string]testCalendar{}

// 日历只记录不晚于整理日期的已核实发布；其后的日程一律是未核实边界。
const calendarCompiledDate = "2026-12-05"

func TestReleaseCalendarsAreConsistent(t *testing.T) {
	for name, tc := range testCalendars {
		c := tc.calendar
		require.NotEmpty(t, c.name, name)
		require.NotEmpty(t, c.source, name)
		require.NotEmpty(t, c.zone, name)
		first := map[string]int{}
		for i, e := range c.entries {
			if e.date > calendarCompiledDate {
				require.True(t, e.unverified, "%s %s 晚于整理日期的日程必须标记未核实", name, e.date)
			}
			if e.through != "" {
				continue
			}
			for _, p := range e.periods {
				if _, dup := first[p]; dup {
					require.True(t, tc.reestimated, "%s 所属期 %s 重复首次发布", name, p)
					continue
				}
				first[p] = i
			}
		}
		var monthly []string
		for p := range first {
			if calendarPeriodFrequency(p) == "monthly" {
				monthly = append(monthly, p)
			}
		}
		if len(monthly) == 0 {
			continue
		}
		minP, maxP := monthly[0], monthly[0]
		for _, p := range monthly {
			minP, maxP = min(minP, p), max(maxP, p)
		}
		// 月度日历每个所属期都应有首次发布。
		for p := minP; p <= maxP; p = nextMonth(p) {
			_, ok := first[p]
			require.True(t, ok || tc.notPublished[p], "%s 缺少所属期 %s 的发布", name, p)
		}
	}
}

func nextMonth(period string) string {
	t, _ := time.Parse("200601", period)
	return t.AddDate(0, 1, 0).Format("200601")
}

func TestNewReleaseCalendarRejectsBadData(t *testing.T) {
	base := releaseCalendar{name: "测试", scheduledThrough: "2026-12-31"}
	for _, data := range []string{
		"2026-13-01 202601",                    // 日期无效
		"2026-01-10 25:00 202512",              // 时刻无效
		"2026-01-10 2025-12",                   // 所属期无效
		"2026-02-10 202601\n2026-01-10 202512", // 日期乱序
		"2026-01-10 ~bad",                      // 修订截至期无效
	} {
		require.Panics(t, func() { newReleaseCalendar(base, data) }, data)
	}
	require.Panics(t, func() {
		newReleaseCalendar(releaseCalendar{name: "测试", scheduledThrough: "2026-01-01"}, "2026-01-10 202512")
	}, "日程截止日早于最后一次发布")
	c := newReleaseCalendar(base, "# 注释\n2026-01-10 08:30 202512\n2026-02-10? 202601\n2026-03-01 12:00 ~202601")
	require.Len(t, c.entries, 3)
	require.Equal(t, "08:30", c.entries[0].clock)
	require.True(t, c.entries[1].unverified)
	require.Equal(t, "202601", c.entries[2].through)
}

func asOf(date string) *time.Time {
	t, err := time.Parse("2006-01-02 15:04", date+" 12:00")
	if err != nil {
		panic(err)
	}
	t = t.UTC()
	return &t
}

func requireCalendarDate(t *testing.T, rule calendarRule, period string, at *time.Time, want string) calendarResult {
	t.Helper()
	got := rule.resolve(period, at)
	require.True(t, got.ok, "%s %s: %s", rule.calendar.name, period, got.reason)
	require.Equal(t, want, got.date, "%s %s", rule.calendar.name, period)
	require.NotEmpty(t, got.note)
	return got
}

func requireCalendarUnknown(t *testing.T, rule calendarRule, period string, at *time.Time, reason string) {
	t.Helper()
	got := rule.resolve(period, at)
	require.False(t, got.ok, "%s %s 不应给出公布日，得到 %s", rule.calendar.name, period, got.date)
	require.Contains(t, got.reason, reason)
}

// 用合成日历覆盖三种修订口径的边界。
func TestCalendarRevisionModes(t *testing.T) {
	c := newReleaseCalendar(releaseCalendar{name: "测试发布", source: "测试来源", zone: "America/New_York", clock: "08:30", scheduledThrough: "2026-06-30"}, `
2026-01-09 202512
2026-02-06 202601
2026-02-20 12:00 ~202601
2026-03-06 202602,202603
2026-04-03? 202604
2026-04-20 2026Q1
`)
	none := calendarRule{calendar: c, revision: revisionNone}
	latest := calendarRule{calendar: c, revision: revisionLatest}
	nth := func(n int) calendarRule { return calendarRule{calendar: c, revision: revisionNth, nth: n} }

	// 不修订：与取数时间无关，逐期取首次发布日；同一次发布的多个所属期同日。
	got := requireCalendarDate(t, none, "202512", asOf("2026-06-01"), "2026-01-09")
	require.Equal(t, "08:30", got.clock, "条目没有时刻时取日历默认时刻")
	requireCalendarDate(t, none, "202602", nil, "2026-03-06")
	requireCalendarDate(t, none, "202603", nil, "2026-03-06")
	requireCalendarDate(t, none, "2026Q1", nil, "2026-04-20")
	requireCalendarUnknown(t, none, "202511", nil, "未收录该期")
	requireCalendarUnknown(t, none, "202604", nil, "未能核实")
	requireCalendarUnknown(t, none, "202603", asOf("2026-03-01"), "晚于取数日期")

	// 只给最新一期：首次发布当日可确定；修订发布重新公布后取修订发布日；取数前已有新发布则未知。
	requireCalendarDate(t, latest, "202601", asOf("2026-02-06"), "2026-02-06")
	requireCalendarDate(t, latest, "202601", asOf("2026-02-10"), "2026-02-06")
	requireCalendarUnknown(t, latest, "202601", asOf("2026-02-20"), "无法判断取到的是修订前还是修订后")
	revised := requireCalendarDate(t, latest, "202512", asOf("2026-02-25"), "2026-02-20")
	require.Equal(t, "12:00", revised.clock)
	requireCalendarUnknown(t, latest, "202512", asOf("2026-02-10"), "数值可能已修订")
	// 未核实的未来日程也作为边界：其后上一期可能已修订，该期本身不作为公布日。
	requireCalendarUnknown(t, latest, "202603", asOf("2026-04-10"), "数值可能已修订")
	requireCalendarUnknown(t, latest, "202604", asOf("2026-04-10"), "未能核实")
	requireCalendarDate(t, latest, "2026Q1", asOf("2026-06-30"), "2026-04-20")
	requireCalendarUnknown(t, latest, "2026Q1", asOf("2026-07-01"), "晚于")
	requireCalendarUnknown(t, latest, "202601", nil, "缺少取数时间")
	// 取数时间按发布机构所在时区换算日期：UTC 2026-02-06 03:00 仍是美东 2 月 5 日，早于首次发布。
	early := time.Date(2026, 2, 6, 3, 0, 0, 0, time.UTC)
	requireCalendarUnknown(t, latest, "202601", &early, "晚于取数日期")

	// 第 N 次公布：从首次发布起数常规发布，修订发布不计。
	requireCalendarDate(t, nth(1), "202512", nil, "2026-01-09")
	requireCalendarDate(t, nth(2), "202512", nil, "2026-02-06")
	requireCalendarDate(t, nth(3), "202512", nil, "2026-03-06")
	requireCalendarUnknown(t, nth(3), "202601", nil, "未能核实")
	requireCalendarUnknown(t, nth(2), "202603", nil, "未能核实")
}

// 日历规则说明写明口径与日期出处。
func TestCalendarRuleBasis(t *testing.T) {
	c := newReleaseCalendar(releaseCalendar{name: "测试发布", source: "测试来源", scheduledThrough: "2026-12-31"}, "2026-01-09 202512")
	require.Contains(t, calendarRule{calendar: c, revision: revisionNone}.basis(false), "公布后不修订")
	require.Contains(t, calendarRule{calendar: c, revision: revisionLatest}.basis(false), "最新一期")
	require.Contains(t, calendarRule{calendar: c, revision: revisionNth, nth: 2}.basis(false), "第 2 次公布值")
	basis := calendarRule{calendar: c, revision: revisionNone}.basis(true)
	require.Contains(t, basis, "测试来源")
	require.Contains(t, basis, "来源给出公布日期的期次以来源为准")
}

// 未接入发布日历的序列保持未知；有来源日期的指标不走发布日历。
func TestCalendarRulesSkipUncoveredSeries(t *testing.T) {
	for _, ind := range []string{"m2", "bank-credit", "lending-standards", "debt-service", "existing-sales", "house-price", "initial-claims", "continued-claims", "business-inventories", "new-orders", "fiscal", "building-permits"} {
		_, ok := seriesCalendarRule("US", Series{Indicator: ind})
		require.False(t, ok, "%s 未接入发布日历", ind)
	}
	for _, ind := range []string{"m2", "loans", "fiscal", "trade"} {
		_, ok := seriesCalendarRule("CN", Series{Indicator: ind})
		require.False(t, ok, "%s 有来源日期，不走发布日历", ind)
	}
}

func requireCalendarRule(t *testing.T, region string, s Series, calendar *releaseCalendar, revision string) {
	t.Helper()
	rule, ok := seriesCalendarRule(region, s)
	require.True(t, ok, "%s %s", region, s.Indicator)
	require.Same(t, calendar, rule.calendar, "%s %s", region, s.Indicator)
	require.Equal(t, revision, rule.revision, "%s %s", region, s.Indicator)
}
