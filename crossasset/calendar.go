// Package crossasset 把宏观、汇率、股票、黄金和利率数据对齐到同一条时间轴上。
//
// 对齐按「可得时刻」而不是日期：每个市场的一天有一个观测时刻（股票收盘、纽约 12:00 定盘、上海金交所日盘收盘、
// 美债收益率曲线发布），宏观观测按公布时刻（macrodata 的 available_at）判断在哪个交易日收盘前已经公开。
// 跨时区时比较的是绝对时刻，例如美东 8:30 公布的数据在北京时间晚上，晚于当日 A 股收盘，从下一 A 股交易日起生效。
// 本包只做确定性计算，不联网；数据由 cmd 层取得后传入。设计见 docs/cross-asset.md。
package crossasset

import (
	"fmt"
	"sort"
	"strings"
	"time"
	// 对齐依赖 America/New_York、Asia/Hong_Kong 的夏令时规则；Windows 等系统可能没有时区库，内嵌一份。
	_ "time/tzdata"
)

// 交易日历覆盖方式（Market.Coverage）。
const (
	// CoverageRule 表示假日按公开规则逐年计算（美国市场），任何年份都适用。
	CoverageRule = "rule"
	// CoverageTable 表示假日取自交易所公布的休市安排表（A 股、港股、上海金交所）。
	CoverageTable = "table"
	// CoverageWeekday 表示该年份不在休市安排表内，只按周末判断；节假日可能被误当成交易日。
	CoverageWeekday = "weekday_fallback"
)

// Market 是一个市场（或定盘）的时区、交易日历和每日观测时刻。
// ObservationTime 是当天数值确定并可用的当地时刻：股票为收盘，定盘价为定盘时刻，收益率曲线为发布时刻。
type Market struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Zone            string `json:"zone"`
	OpenTime        string `json:"open_time"`
	ObservationTime string `json:"observation_time"`
	Basis           string `json:"basis"`
	location        *time.Location
	holidays        func(year int) (map[string]bool, string)
}

var (
	shanghai = mustZone("Asia/Shanghai")
	hongKong = mustZone("Asia/Hong_Kong")
	newYork  = mustZone("America/New_York")
)

func mustZone(name string) *time.Location {
	location, err := time.LoadLocation(name)
	if err != nil {
		panic(fmt.Sprintf("加载时区 %s 失败：%v", name, err))
	}
	return location
}

// 市场 ID。
const (
	MarketCN       = "cn"
	MarketSGE      = "sge"
	MarketHK       = "hk"
	MarketUS       = "us"
	MarketUSFXNoon = "us-fx-noon"
	MarketUSBond   = "us-bond"
)

var markets = map[string]Market{
	MarketCN: {ID: MarketCN, Name: "A 股（沪深交易所）", Zone: "Asia/Shanghai", OpenTime: "09:30", ObservationTime: "15:00",
		Basis: "取收盘价，北京时间 15:00 收盘；交易日按沪深交易所休市安排", location: shanghai, holidays: cnHolidays},
	MarketSGE: {ID: MarketSGE, Name: "上海黄金交易所", Zone: "Asia/Shanghai", OpenTime: "09:00", ObservationTime: "15:30",
		Basis: "取日行情收盘价，按日盘北京时间 15:30 收盘计（日行情含前一晚夜盘）；交易日与沪深交易所休市安排相同", location: shanghai, holidays: cnHolidays},
	MarketHK: {ID: MarketHK, Name: "港股（香港交易所）", Zone: "Asia/Hong_Kong", OpenTime: "09:30", ObservationTime: "16:10",
		Basis: "取收盘价，按收市竞价结束香港时间 16:10 计；交易日按香港交易所假期，不含台风、暴雨等临时休市", location: hongKong, holidays: hkHolidays},
	MarketUS: {ID: MarketUS, Name: "美股（纽约证券交易所）", Zone: "America/New_York", OpenTime: "09:30", ObservationTime: "16:00",
		Basis: "取收盘价，美东 16:00 收盘；交易日按纽交所假日规则计算，提前收市日仍按 16:00 计", location: newYork, holidays: nyseHolidays},
	MarketUSFXNoon: {ID: MarketUSFXNoon, Name: "纽约 12:00 汇率（美联储 H.10）", Zone: "America/New_York", OpenTime: "00:00", ObservationTime: "12:00",
		Basis: "美联储 H.10 纽约 12:00 买入价，经 FRED 分发；按美东 12:00 定盘计，日历为美联储（联邦）假日", location: newYork, holidays: federalHolidays},
	MarketUSBond: {ID: MarketUSBond, Name: "美国国债收益率曲线", Zone: "America/New_York", OpenTime: "08:00", ObservationTime: "18:00",
		Basis: "美国财政部每日平价收益率曲线，收盘后发布，保守按美东 18:00 可得；日历按联邦假日加耶稣受难日近似债券市场休市（受难日偶有只提前收市的年份）", location: newYork, holidays: bondHolidays},
}

// FindMarket 按 ID 查找市场。
func FindMarket(id string) (Market, error) {
	market, ok := markets[id]
	if !ok {
		ids := make([]string, 0, len(markets))
		for key := range markets {
			ids = append(ids, key)
		}
		sort.Strings(ids)
		return Market{}, fmt.Errorf("未知市场 %s，可选：%s", id, strings.Join(ids, "、"))
	}
	return market, nil
}

// Location 返回市场时区。
func (m Market) Location() *time.Location { return m.location }

// Day 把 YYYY-MM-DD 解析为该市场当地的零点。
func (m Market) Day(date string) (time.Time, error) {
	return time.ParseInLocation(time.DateOnly, date, m.location)
}

func (m Market) at(day time.Time, hhmm string) time.Time {
	clock, _ := time.Parse("15:04", hhmm)
	return time.Date(day.Year(), day.Month(), day.Day(), clock.Hour(), clock.Minute(), 0, 0, m.location)
}

// ObservedAt 是该市场某日数值确定的绝对时刻。
func (m Market) ObservedAt(day time.Time) time.Time { return m.at(day, m.ObservationTime) }

// OpensAt 是该市场某日开盘的绝对时刻。
func (m Market) OpensAt(day time.Time) time.Time { return m.at(day, m.OpenTime) }

// IsTradingDay 判断当地日期是否为交易日，并返回该年份日历的覆盖方式。
func (m Market) IsTradingDay(day time.Time) (bool, string) {
	day = day.In(m.location)
	holidays, coverage := m.holidays(day.Year())
	if day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
		return false, coverage
	}
	return !holidays[day.Format(time.DateOnly)], coverage
}

// Coverage 返回某一年的日历覆盖方式。
func (m Market) Coverage(year int) string {
	_, coverage := m.holidays(year)
	return coverage
}

// NextTradingDay 返回严格晚于 day 的第一个交易日。
func (m Market) NextTradingDay(day time.Time) time.Time {
	day = day.In(m.location)
	for i := 1; i <= 30; i++ {
		next := time.Date(day.Year(), day.Month(), day.Day()+i, 0, 0, 0, 0, m.location)
		if open, _ := m.IsTradingDay(next); open {
			return next
		}
	}
	// 休市安排表不会出现连续 30 天休市；走到这里说明表有误，退回下一天，不无限循环。
	return time.Date(day.Year(), day.Month(), day.Day()+1, 0, 0, 0, 0, m.location)
}

// 会话（相对目标市场某日的开盘与观测时刻）。
const (
	SessionPreOpen       = "pre_open"
	SessionIntraday      = "intraday"
	SessionAfterClose    = "after_close"
	SessionNonTradingDay = "non_trading_day"
)

// Effective 给出在 at 时刻公开的信息相对该市场的会话，以及第一个能在观测时刻（收盘或定盘）前使用它的交易日。
// 公开时刻严格早于当日观测时刻才算当日可用；等于收盘时刻视为来不及使用，从下一交易日生效。
func (m Market) Effective(at time.Time) (session string, effective time.Time) {
	local := at.In(m.location)
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, m.location)
	if open, _ := m.IsTradingDay(day); !open {
		return SessionNonTradingDay, m.NextTradingDay(day)
	}
	switch {
	case !at.Before(m.ObservedAt(day)):
		return SessionAfterClose, m.NextTradingDay(day)
	case at.Before(m.OpensAt(day)):
		return SessionPreOpen, day
	default:
		return SessionIntraday, day
	}
}

func dates(values ...string) map[string]bool {
	out := make(map[string]bool, len(values))
	for _, value := range values {
		out[value] = true
	}
	return out
}

// cnHolidayTable 是沪深交易所公布的工作日休市日期（周末本就休市，调休上班的周末也不开市）。
// 依据国务院办公厅节假日安排和上交所、深交所年度休市通知；新年度安排公布后在此补充。
var cnHolidayTable = map[int]map[string]bool{
	2024: dates("2024-01-01", "2024-02-09", "2024-02-12", "2024-02-13", "2024-02-14", "2024-02-15", "2024-02-16",
		"2024-04-04", "2024-04-05", "2024-05-01", "2024-05-02", "2024-05-03", "2024-06-10", "2024-09-16", "2024-09-17",
		"2024-10-01", "2024-10-02", "2024-10-03", "2024-10-04", "2024-10-07"),
	2025: dates("2025-01-01", "2025-01-28", "2025-01-29", "2025-01-30", "2025-01-31", "2025-02-03", "2025-02-04",
		"2025-04-04", "2025-05-01", "2025-05-02", "2025-05-05", "2025-06-02",
		"2025-10-01", "2025-10-02", "2025-10-03", "2025-10-06", "2025-10-07", "2025-10-08"),
	2026: dates("2026-01-01", "2026-01-02", "2026-02-16", "2026-02-17", "2026-02-18", "2026-02-19", "2026-02-20", "2026-02-23",
		"2026-04-06", "2026-05-01", "2026-05-04", "2026-05-05", "2026-06-19", "2026-09-25",
		"2026-10-01", "2026-10-02", "2026-10-05", "2026-10-06", "2026-10-07"),
}

// hkHolidayTable 是香港交易所全日休市的工作日（香港公众假期；周日假期顺延到下一工作日，周六假期不补）。
var hkHolidayTable = map[int]map[string]bool{
	2024: dates("2024-01-01", "2024-02-12", "2024-02-13", "2024-03-29", "2024-04-01", "2024-04-04", "2024-05-01", "2024-05-15",
		"2024-06-10", "2024-07-01", "2024-09-18", "2024-10-01", "2024-10-11", "2024-12-25", "2024-12-26"),
	2025: dates("2025-01-01", "2025-01-29", "2025-01-30", "2025-01-31", "2025-04-04", "2025-04-18", "2025-04-21", "2025-05-01",
		"2025-05-05", "2025-07-01", "2025-10-01", "2025-10-07", "2025-10-29", "2025-12-25", "2025-12-26"),
	2026: dates("2026-01-01", "2026-02-17", "2026-02-18", "2026-02-19", "2026-04-03", "2026-04-06", "2026-04-07", "2026-05-01",
		"2026-05-25", "2026-06-19", "2026-07-01", "2026-10-01", "2026-10-19", "2026-12-25"),
}

func tableHolidays(table map[int]map[string]bool) func(int) (map[string]bool, string) {
	return func(year int) (map[string]bool, string) {
		if holidays, ok := table[year]; ok {
			return holidays, CoverageTable
		}
		return nil, CoverageWeekday
	}
}

var (
	cnHolidays = tableHolidays(cnHolidayTable)
	hkHolidays = tableHolidays(hkHolidayTable)
)

// TableYears 返回休市安排表覆盖的年份，用于文档和提示。
func TableYears(marketID string) []int {
	var table map[int]map[string]bool
	switch marketID {
	case MarketCN, MarketSGE:
		table = cnHolidayTable
	case MarketHK:
		table = hkHolidayTable
	}
	years := make([]int, 0, len(table))
	for year := range table {
		years = append(years, year)
	}
	sort.Ints(years)
	return years
}

func nthWeekday(year int, month time.Month, weekday time.Weekday, n int) time.Time {
	day := time.Date(year, month, 1, 0, 0, 0, 0, time.UTC)
	for day.Weekday() != weekday {
		day = day.AddDate(0, 0, 1)
	}
	return day.AddDate(0, 0, 7*(n-1))
}

func lastWeekday(year int, month time.Month, weekday time.Weekday) time.Time {
	day := time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC)
	for day.Weekday() != weekday {
		day = day.AddDate(0, 0, -1)
	}
	return day
}

// easter 用匿名公历算法计算复活节。
func easter(year int) time.Time {
	a, b, c := year%19, year/100, year%100
	d, e := b/4, b%4
	f := (b + 8) / 25
	g := (b - f + 1) / 3
	h := (19*a + b - d - g + 15) % 30
	i, k := c/4, c%4
	l := (32 + 2*e + 2*i - h - k) % 7
	m := (a + 11*h + 22*l) / 451
	month := (h + l - 7*m + 114) / 31
	day := (h+l-7*m+114)%31 + 1
	return time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
}

// observed 按「周六提前到周五、周日顺延到周一」处理固定日期假日；saturdayToFriday 为 false 时周六假日不补休。
func observed(day time.Time, saturdayToFriday bool) (time.Time, bool) {
	switch day.Weekday() {
	case time.Saturday:
		return day.AddDate(0, 0, -1), saturdayToFriday
	case time.Sunday:
		return day.AddDate(0, 0, 1), true
	}
	return day, true
}

func addObserved(out map[string]bool, day time.Time, saturdayToFriday bool) {
	if d, ok := observed(day, saturdayToFriday); ok {
		out[d.Format(time.DateOnly)] = true
	}
}

// nyseSpecialClosures 是纽交所因国丧、灾害等临时全日休市的日期。
var nyseSpecialClosures = dates("2012-10-29", "2012-10-30", "2018-12-05", "2025-01-09")

// nyseHolidays 按纽交所规则计算：元旦落在周六时不在前一周五补休（年末最后一个交易日照常），其余固定日期假日周六提前、周日顺延。
func nyseHolidays(year int) (map[string]bool, string) {
	out := map[string]bool{}
	addObserved(out, time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC), false)
	out[nthWeekday(year, time.January, time.Monday, 3).Format(time.DateOnly)] = true
	out[nthWeekday(year, time.February, time.Monday, 3).Format(time.DateOnly)] = true
	out[easter(year).AddDate(0, 0, -2).Format(time.DateOnly)] = true
	out[lastWeekday(year, time.May, time.Monday).Format(time.DateOnly)] = true
	if year >= 2022 {
		addObserved(out, time.Date(year, 6, 19, 0, 0, 0, 0, time.UTC), true)
	}
	addObserved(out, time.Date(year, 7, 4, 0, 0, 0, 0, time.UTC), true)
	out[nthWeekday(year, time.September, time.Monday, 1).Format(time.DateOnly)] = true
	out[nthWeekday(year, time.November, time.Thursday, 4).Format(time.DateOnly)] = true
	addObserved(out, time.Date(year, 12, 25, 0, 0, 0, 0, time.UTC), true)
	for day := range nyseSpecialClosures {
		if strings.HasPrefix(day, fmt.Sprint(year)) {
			out[day] = true
		}
	}
	return out, CoverageRule
}

// federalHolidays 按美联储假日计算：落在周日的顺延到周一；落在周六的不补休（美联储前一周五照常营业）。
func federalHolidays(year int) (map[string]bool, string) {
	out := map[string]bool{}
	for _, fixed := range []time.Time{
		time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(year, 7, 4, 0, 0, 0, 0, time.UTC),
		time.Date(year, 11, 11, 0, 0, 0, 0, time.UTC),
		time.Date(year, 12, 25, 0, 0, 0, 0, time.UTC),
	} {
		addObserved(out, fixed, false)
	}
	if year >= 2022 {
		addObserved(out, time.Date(year, 6, 19, 0, 0, 0, 0, time.UTC), false)
	}
	for _, day := range []time.Time{
		nthWeekday(year, time.January, time.Monday, 3),
		nthWeekday(year, time.February, time.Monday, 3),
		lastWeekday(year, time.May, time.Monday),
		nthWeekday(year, time.September, time.Monday, 1),
		nthWeekday(year, time.October, time.Monday, 2),
		nthWeekday(year, time.November, time.Thursday, 4),
	} {
		out[day.Format(time.DateOnly)] = true
	}
	return out, CoverageRule
}

// bondHolidays 用联邦假日加耶稣受难日近似美国债券市场（SIFMA 建议）休市日。
func bondHolidays(year int) (map[string]bool, string) {
	out, coverage := federalHolidays(year)
	out[easter(year).AddDate(0, 0, -2).Format(time.DateOnly)] = true
	return out, coverage
}
