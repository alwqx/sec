package macrodata

import "strings"

// seriesCalendarRule 为来源没有逐期公布日期的序列选择发布日历与修订口径。
// 只覆盖日期可靠的发布：不修订的序列逐期取首次发布日；会修订的序列只给取数时尚未被后续发布修订的最新一期。
// 未列出的序列（如经 FRED 分发的美联储 H.6/H.8、NAR、FHFA、DOL 等）保持未知。
// 只有确认在所挂日历的发布中首次公布、且其后没有未收录的单独修订发布的子序列才能挂日历。
func seriesCalendarRule(region string, s Series) (calendarRule, bool) {
	full := strings.ToLower(strings.TrimSpace(s.Indicator))
	ind := full
	if dot := strings.IndexByte(ind, '.'); dot > 0 {
		ind = ind[:dot]
	}
	latest := func(c *releaseCalendar) (calendarRule, bool) {
		return calendarRule{calendar: c, revision: revisionLatest}, true
	}
	unrevised := func(c *releaseCalendar) (calendarRule, bool) {
		return calendarRule{calendar: c, revision: revisionNone}, true
	}
	switch strings.ToLower(strings.TrimSpace(region)) {
	case "cn":
		switch ind {
		// 价格指数、采购经理调查与城镇调查失业率公布后不修订。
		case "cpi", "core-cpi":
			return unrevised(nbsCPICalendar)
		case "ppi":
			return unrevised(nbsPPICalendar)
		case "pmi", "nonmanufacturing-pmi":
			return unrevised(nbsPMICalendar)
		case "unemployment":
			// 只有全国城镇调查失业率随国民经济运行情况发布；分年龄组失业率曾在发布会后数日单独发布，保持未知。
			if full == "unemployment.urban-surveyed" {
				return unrevised(nbsActivityCalendar)
			}
		// 生产、消费、投资、房地产、利润、收支和 GDP 会随后续发布、年报或核实修订，只给最新一期。
		case "industrial", "retail", "investment", "property":
			return latest(nbsActivityCalendar)
		case "enterprise":
			return latest(nbsEnterpriseCalendar)
		case "household":
			return latest(nbsHouseholdCalendar)
		case "gdp":
			// 发布会公布的是增速（不变价）与现价绝对额；数据库的不变价当季值、累计值入库时间不确定，保持未知。
			if s.Measure != "level" && s.Measure != "ytd_level" {
				return latest(nbsGDPCalendar)
			}
		}
	case "us":
		switch ind {
		case "cpi", "core-cpi":
			// CPI 未季调指数公布后不修订；季调指数每年 2 月修订近 5 年，只给最新一期。
			if s.SeasonalAdjustment == "not-seasonally-adjusted" {
				return unrevised(blsCPICalendar)
			}
			return latest(blsCPICalendar)
		case "payrolls", "earnings", "weekly-hours":
			switch s.Measure {
			case "monthly_change_first_release":
				return calendarRule{calendar: blsCESCalendar, revision: revisionNth, nth: 1}, true
			case "monthly_change_second_release":
				return calendarRule{calendar: blsCESCalendar, revision: revisionNth, nth: 2}, true
			case "monthly_change_third_release":
				return calendarRule{calendar: blsCESCalendar, revision: revisionNth, nth: 3}, true
			}
			return latest(blsCESCalendar)
		case "unemployment", "participation":
			return latest(blsCPSCalendar)
		case "gdp", "equipment-investment", "real-exports", "real-imports", "real-net-exports":
			return latest(beaGDPCalendar)
		case "corporate-profits":
			return latest(beaProfitsCalendar)
		case "pce", "core-pce", "real-pce", "real-income":
			return latest(beaPIOCalendar)
		case "exports", "imports", "trade-balance":
			return latest(censusTradeCalendar)
		case "housing-starts":
			// 建筑许可另有未收录的修订发布（Revised Building Permits），不挂 NRC 日历。
			return latest(censusNRCCalendar)
		case "new-sales":
			return latest(censusNRSCalendar)
		case "industrial-production", "capacity-utilization":
			return latest(fedG17Calendar)
		}
	}
	return calendarRule{}, false
}
