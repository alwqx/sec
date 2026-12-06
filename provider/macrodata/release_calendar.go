package macrodata

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// 官方发布日历（release calendar）：来源只返回数值、不返回逐期公布日期的序列，
// 按发布机构的发布档案或新闻稿取实际发布日期，见 docs/macro-standard.md「观测公布日」。
//
// 日历只记录已核实的实际发布日；已公布的未来日程只用于判断「取数之后、日程截止日之前没有新的发布」，
// 不会作为任何观测的公布日。节假日、政府停摆等原因的改期以实际发布日为准，直接体现在条目中。

// 修订口径（calendarRule.revision）：决定日历日期能否套用到当前可见数值。
const (
	// revisionNone 表示序列公布后不修订（如 CPI 未季调指数、国家统计局价格和调查类指标），收录期内每期取首次发布日。
	revisionNone = "unrevised"
	// revisionLatest 表示序列会修订：只有取数时同一发布之后尚无新发布的最新一期，当前值才是该次发布的数值。
	revisionLatest = "latest"
	// revisionNth 表示发布档案中的第 N 次公布值（如非农首次、第二次、第三次公布值），取该期第 N 次发布的日期。
	revisionNth = "nth"
)

// releaseEntry 是发布日历中的一次发布。periods 是本次首次公布（或按期重新公布）的所属期；
// through 非空表示独立的修订发布（如年度修订），重新公布截至该所属期的全部数值。
// unverified 表示日期未能核实（已公布的未来日程，或不同官方来源记载不一致时取较早的日期）：
// 只用来判断其间有发布，不作为任何观测的公布日。
type releaseEntry struct {
	date       string
	clock      string
	periods    []string
	through    string
	unverified bool
}

func (e releaseEntry) covers(period string) bool {
	if e.through != "" {
		return period <= e.through
	}
	for _, p := range e.periods {
		if p == period {
			return true
		}
	}
	return false
}

// releaseCalendar 是一个发布机构某类发布的实际发布日期表。
// scheduledThrough 是日程完整覆盖到的日期（含已公布的未来日程），晚于它的取数无法判断其间是否有新发布。
type releaseCalendar struct {
	name             string
	source           string
	zone             string
	clock            string
	scheduledThrough string
	entries          []releaseEntry
}

// newReleaseCalendar 解析日历数据，每行一次发布：`YYYY-MM-DD [HH:MM] 所属期[,所属期...]`，
// 或 `YYYY-MM-DD [HH:MM] ~截至所属期` 表示修订发布；日期后加 `?` 表示未核实（见 releaseEntry.unverified）。
// 格式错误或日期乱序时 panic（由单测覆盖）。
func newReleaseCalendar(c releaseCalendar, data string) *releaseCalendar {
	for n, line := range strings.Split(data, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		entry := releaseEntry{date: strings.TrimSuffix(fields[0], "?"), unverified: strings.HasSuffix(fields[0], "?")}
		if _, err := time.Parse("2006-01-02", entry.date); err != nil || len(fields) < 2 || len(fields) > 3 {
			panic(fmt.Sprintf("%s 第 %d 行格式错误: %q", c.name, n+1, line))
		}
		if len(fields) == 3 {
			if _, err := time.Parse("15:04", fields[1]); err != nil {
				panic(fmt.Sprintf("%s 第 %d 行发布时刻错误: %q", c.name, n+1, line))
			}
			entry.clock = fields[1]
		}
		periods := fields[len(fields)-1]
		if strings.HasPrefix(periods, "~") {
			entry.through = strings.TrimPrefix(periods, "~")
			if calendarPeriodFrequency(entry.through) == "" {
				panic(fmt.Sprintf("%s 第 %d 行所属期错误: %q", c.name, n+1, line))
			}
		} else {
			for _, p := range strings.Split(periods, ",") {
				if calendarPeriodFrequency(p) == "" {
					panic(fmt.Sprintf("%s 第 %d 行所属期错误: %q", c.name, n+1, line))
				}
				entry.periods = append(entry.periods, p)
			}
		}
		if len(c.entries) > 0 && entry.date < c.entries[len(c.entries)-1].date {
			panic(fmt.Sprintf("%s 第 %d 行日期乱序: %q", c.name, n+1, line))
		}
		c.entries = append(c.entries, entry)
	}
	if len(c.entries) == 0 || c.scheduledThrough < c.entries[len(c.entries)-1].date {
		panic(fmt.Sprintf("%s 日程截止日必须不早于最后一次发布", c.name))
	}
	return &c
}

func calendarPeriodFrequency(period string) string {
	if validatePeriod(period, "monthly") == nil {
		return "monthly"
	}
	if validatePeriod(period, "quarterly") == nil {
		return "quarterly"
	}
	return ""
}

// calendarRule 把序列关联到发布日历，并声明其修订口径。
type calendarRule struct {
	calendar *releaseCalendar
	revision string
	nth      int
}

func (r calendarRule) enabled() bool { return r.calendar != nil }

// basis 是写入 Series.PublicationBasis 的规则说明。
func (r calendarRule) basis(sourceFirst bool) string {
	c := r.calendar
	b := fmt.Sprintf("取「%s」的实际发布日期（%s；收录 %s 起的发布）", c.name, c.source, c.entries[0].date)
	switch r.revision {
	case revisionNone:
		b += "；该序列公布后不修订，收录期内逐期取首次发布日"
	case revisionLatest:
		b += "；该序列会修订，只有取数时该次发布之后尚无新发布的最新一期取发布日，其余期次数值可能已修订，标记为未知"
	case revisionNth:
		b += fmt.Sprintf("；发布档案中的第 %d 次公布值取该期第 %d 次发布的日期", r.nth, r.nth)
	}
	if sourceFirst {
		b += "；来源给出公布日期的期次以来源为准"
	}
	return b + "；日历未收录或无法判断时为未知，不估算"
}

// calendarResult 是一次日历查询的结果：ok 时 date/clock/note 有效，否则 reason 说明为何不能确定公布日。
type calendarResult struct {
	ok     bool
	date   string
	clock  string
	note   string
	reason string
}

func (r calendarRule) resolve(period string, asOf *time.Time) calendarResult {
	c := r.calendar
	var hits []int
	for i, e := range c.entries {
		if e.through == "" && e.covers(period) {
			hits = append(hits, i)
		}
	}
	if len(hits) == 0 {
		return calendarResult{reason: fmt.Sprintf("「%s」发布日历未收录该期的发布（收录 %s 至 %s）；不估算", c.name, c.entries[0].date, c.scheduledThrough)}
	}
	asOfDate := ""
	if asOf != nil && !asOf.IsZero() {
		asOfDate = asOf.In(zone(c.zone)).Format("2006-01-02")
	}
	unverified := func(e releaseEntry) calendarResult {
		return calendarResult{reason: fmt.Sprintf("「%s」该期发布日期未能核实（尚未发布的日程，或官方来源记载不一致，最早可能为 %s）；不采用", c.name, e.date)}
	}
	inconsistent := func(date string) calendarResult {
		return calendarResult{reason: fmt.Sprintf("「%s」发布日历记载该期于 %s 发布，晚于取数日期 %s，日历与数据不一致；不采用", c.name, date, asOfDate)}
	}
	switch r.revision {
	case revisionNone:
		e := c.entries[hits[0]]
		if e.unverified {
			return unverified(e)
		}
		if asOfDate != "" && e.date > asOfDate {
			return inconsistent(e.date)
		}
		return c.result(e, fmt.Sprintf("「%s」于 %s 发布该期（%s）；该序列公布后不修订", c.name, e.date, c.source))
	case revisionNth:
		index, seen := hits[0], 1
		for seen < r.nth {
			index++
			for index < len(c.entries) && c.entries[index].through != "" {
				index++
			}
			if index >= len(c.entries) {
				return calendarResult{reason: fmt.Sprintf("「%s」发布日历未收录该期第 %d 次公布（收录至 %s）", c.name, r.nth, c.scheduledThrough)}
			}
			seen++
		}
		e := c.entries[index]
		if e.unverified {
			return unverified(e)
		}
		if asOfDate != "" && e.date > asOfDate {
			return inconsistent(e.date)
		}
		return c.result(e, fmt.Sprintf("「%s」于 %s 发布该期第 %d 次公布值（%s）", c.name, e.date, r.nth, c.source))
	case revisionLatest:
		if asOfDate == "" {
			return calendarResult{reason: "缺少取数时间，无法判断该期数值在取数时是否已被后续发布修订"}
		}
		latest := -1
		for i, e := range c.entries {
			if e.date > asOfDate {
				break
			}
			if e.covers(period) {
				latest = i
			}
		}
		if latest < 0 {
			return inconsistent(c.entries[hits[0]].date)
		}
		e := c.entries[latest]
		if e.unverified {
			return unverified(e)
		}
		if e.date == asOfDate && latest != hits[0] {
			return calendarResult{reason: fmt.Sprintf("取数当日（%s）「%s」重新公布了该期数值，无法判断取到的是修订前还是修订后的数值", asOfDate, c.name)}
		}
		next := sort.Search(len(c.entries), func(i int) bool { return c.entries[i].date > e.date })
		if next < len(c.entries) && c.entries[next].date <= asOfDate {
			return calendarResult{reason: fmt.Sprintf("该期于 %s 发布，取数（%s）前已有 %s 的「%s」，数值可能已修订；不把较早的公布日套用到当前值", e.date, asOfDate, c.entries[next].date, c.name)}
		}
		if next == len(c.entries) && asOfDate > c.scheduledThrough {
			return calendarResult{reason: fmt.Sprintf("取数日期 %s 晚于「%s」发布日程的收录范围（至 %s），无法判断其间是否有修订发布", asOfDate, c.name, c.scheduledThrough)}
		}
		return c.result(e, fmt.Sprintf("「%s」于 %s 发布该期（%s）；取数时（%s）尚无后续发布，当前值即该次公布值", c.name, e.date, c.source, asOfDate))
	}
	return calendarResult{reason: "未知的修订口径"}
}

func (c *releaseCalendar) result(e releaseEntry, note string) calendarResult {
	clock := e.clock
	if clock == "" {
		clock = c.clock
	}
	return calendarResult{ok: true, date: e.date, clock: clock, note: note}
}
