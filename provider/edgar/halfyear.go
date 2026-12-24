package edgar

import (
	"math"
	"time"
)

// 半年度报表：提交 20-F 的外国私人发行人不交 10-Q，部分 IFRS 公司（汇丰、联合利华、BP、力拓等）在 6-K 里提交中期报告的
// XBRL，主要是上半年（H1，约 26 周）的数值，加上下半年起点的资产负债表。各公司 6-K 的完整度差别很大：台积电只有 2020、
// 2021 年有中报 XBRL，诺和诺德 6-K 里只有全年数，SAP 没有 6-K XBRL；零星的对比数不能单独成一期，否则报表是一列列空值。
// 所以一个上半年只有三张表的关键行都有值时才算一期（见 completeHalf），下半年（H2）的期间数用全年减上半年推算，
// 公司直接申报了下半年数（汇丰）时用申报数。

// isHalf 判断期间长度是否是半年：约 26 周，和 fiscalQuarter 的第二季度累计范围一致。
func isHalf(d int) bool { return d >= 170 && d <= 195 }

// halfKeys 是判断上半年完整的关键行：利润表要有营业收入或净利息收入（银行），还要有归母净利润；
// 资产负债表要有总资产；现金流量表要有经营活动现金流。
var halfKeys = []struct {
	statement Statement
	keys      []string // 有其中任一行即可
}{
	{Income, []string{"revenue", "net_interest_income"}},
	{Income, []string{"net_income"}},
	{Balance, []string{"total_assets"}},
	{CashFlow, []string{"operating_cash_flow"}},
}

// halfYearEnds 返回各上半年的截止日，从旧到新：利润表或现金流量表有从财年第一天起约 26 周的期间数，
// 截止日在财年之内（不晚于财年截止日前约 20 周，排除把全年数误当成半年）。
func (f *Facts) halfYearEnds(yearEnds []string) []string {
	seen := map[string]bool{}
	starts := map[string]string{}
	for _, statement := range []Statement{Income, CashFlow} {
		for _, item := range f.primaryLines(statement) {
			for _, concept := range item.Concepts {
				for _, v := range f.concepts[concept][item.Unit] {
					if v.Start == "" || !isHalf(days(v.Start, v.End)) {
						continue
					}
					start, ok := starts[v.End]
					if !ok {
						start = f.fiscalStart(v.End, yearEnds)
						starts[v.End] = start
					}
					if nearStart(v.Start, start) {
						seen[v.End] = true
					}
				}
			}
		}
	}
	return sortedKeys(seen)
}

// halfValue 返回一行在上半年（截止日 end，财年第一天 fyStart）的值：期间数用从财年第一天起的半年数，资产负债表用截止日的时点数。
func (f *Facts) halfValue(statement Statement, item LineItem, end, fyStart string) (fact, bool) {
	if statement == Balance {
		return f.pick(item, end, func(v fact) bool { return v.Start == "" })
	}
	return f.pick(item, end, func(v fact) bool { return v.Start != "" && nearStart(v.Start, fyStart) && isHalf(days(v.Start, v.End)) })
}

// completeHalf 判断上半年三张表的关键行（halfKeys）是否都有值。
func (f *Facts) completeHalf(end, fyStart string) bool {
	for _, need := range halfKeys {
		found := false
		for _, item := range f.lines(need.statement) {
			if !containsKey(need.keys, item.Key) {
				continue
			}
			if _, ok := f.halfValue(need.statement, item, end, fyStart); ok {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func containsKey(keys []string, key string) bool {
	for _, k := range keys {
		if k == key {
			return true
		}
	}
	return false
}

// secondHalf 返回一行下半年（上半年截止日 h1End 的次日到财年截止日 yearEnd）的期间数：有直接申报的下半年数时用它；
// 否则在同一个科目内用全年数减上半年数（每股收益、股数不能相减，留空）。第三个返回值表示是否推算，第四个是用到的数值中最晚的申报日。
//
// 相减的两个数要是同一口径，按全年数、上半年数后来有没有被重述（最新申报的数和第一次披露的相差超过 revenueTolerance）分两种：
//   - 两者都被重述过：都换到了新口径，都用最新申报的数，和上半年一列显示的数一致。汇丰 2023 年改用 IFRS 17，2023 年中报重述了
//     2022 年上半年、2024 年报重述了 2022 年全年，2022 年下半年净利息收入 = 303.77 - 133.85 亿美元，而不是 IFRS 4 口径的
//     326.10 - 144.51，否则下半年和旁边上半年一列的口径不同。
//   - 否则：全年数用这一年年报第一次披露的数（后来的年报可能只重述了全年，比如联合利华 2025 年剥离冰淇淋业务后把 2024 年改成
//     持续经营口径，6-K 里的上半年数没有改），上半年数用这份年报申报之前最后一次披露的数；上半年数第一次披露就晚于年报时
//     （联合利华 2022 年上半年数只出现在 2023 年中报的比较数里），用第一次披露的数。年报本身改了口径（重述了上年的比较数）
//     而上半年的 6-K 没有改（没有重述上年同期）时，两者口径不同，不推算，留空：联合利华 2025 年报的全年营业收入只含持续经营
//     业务，2025 年中报的上半年数还含冰淇淋业务。汇丰 2023 年年报和中报都重述了上年数，照常推算。
func (f *Facts) secondHalf(item LineItem, h1End, yearEnd, fyStart string) (float64, bool, bool, string) {
	next, _ := time.Parse(time.DateOnly, h1End)
	h2Start := next.AddDate(0, 0, 1).Format(time.DateOnly)
	if v, ok := f.pick(item, yearEnd, func(v fact) bool { return nearStart(v.Start, h2Start) && isHalf(days(v.Start, v.End)) }); ok {
		return v.Val, false, true, v.Filed
	}
	if item.Unit != f.Currency {
		return 0, false, false, ""
	}
	yearly := func(v fact) bool { return v.Start != "" && isYear(days(v.Start, v.End)) }
	halfly := func(v fact) bool { return v.Start != "" && isHalf(days(v.Start, v.End)) }
	for _, concept := range item.Concepts {
		values := f.concepts[concept][item.Unit]
		year, ok := firstReported(values, yearEnd, func(v fact) bool { return yearly(v) && nearStart(v.Start, fyStart) })
		if !ok {
			continue
		}
		original, ok := firstReported(values, h1End, func(v fact) bool { return halfly(v) && nearStart(v.Start, fyStart) })
		if !ok {
			continue
		}
		yearLatest, _ := lastReported(values, yearEnd, func(v fact) bool { return yearly(v) && nearStart(v.Start, fyStart) })
		halfLatest, _ := lastReported(values, h1End, func(v fact) bool { return halfly(v) && nearStart(v.Start, fyStart) })
		if restated(year, yearLatest) && restated(original, halfLatest) {
			yearFiled := disclosed(values, yearLatest, func(v fact) bool { return yearly(v) && nearStart(v.Start, fyStart) })
			halfFiled := disclosed(values, halfLatest, func(v fact) bool { return halfly(v) && nearStart(v.Start, fyStart) })
			return yearLatest.Val - halfLatest.Val, true, true, max(yearFiled, halfFiled)
		}
		// 年报申报前最后一次披露的上半年数；第一次披露就晚于年报时用第一次披露的。
		first := original
		for _, v := range values {
			if v.End == h1End && halfly(v) && nearStart(v.Start, fyStart) && v.Filed <= year.Filed && v.Filed > first.Filed {
				first = v
			}
		}
		if restatesPrior(values, year, yearly) && !restatesPrior(values, original, halfly) {
			continue
		}
		return year.Val - first.Val, true, true, max(year.Filed, first.Filed)
	}
	return 0, false, false, ""
}

// firstReported 返回截止日为 end、满足 match 的数值中第一次披露的（申报日最早，同一天取 accn 较小的）。
func firstReported(values []fact, end string, match func(fact) bool) (fact, bool) {
	var first fact
	found := false
	for _, v := range values {
		if v.End != end || v.Filed == "" || !match(v) {
			continue
		}
		if !found || v.Filed < first.Filed || (v.Filed == first.Filed && v.Accn < first.Accn) {
			first, found = v, true
		}
	}
	return first, found
}

// lastReported 返回截止日为 end、满足 match 的数值中最新申报的（申报日最晚，同一天取 accn 较大的）。
func lastReported(values []fact, end string, match func(fact) bool) (fact, bool) {
	var last fact
	found := false
	for _, v := range values {
		if v.End != end || v.Filed == "" || !match(v) {
			continue
		}
		if !found || v.Filed > last.Filed || (v.Filed == last.Filed && v.Accn > last.Accn) {
			last, found = v, true
		}
	}
	return last, found
}

// disclosed 返回 latest 这个数第一次披露的日期：后来的申报重复列出同一个数（作为比较数）时，不推迟它可见的日期。
func disclosed(values []fact, latest fact, match func(fact) bool) string {
	filed := latest.Filed
	for _, v := range values {
		if v.End == latest.End && match(v) && v.Filed != "" && v.Filed < filed && !restated(latest, v) {
			filed = v.Filed
		}
	}
	return filed
}

// restated 判断一个期间第一次披露的数 first 后来是否被重述：最新申报的数 latest 和它相差超过 revenueTolerance。
func restated(first, latest fact) bool {
	return math.Abs(latest.Val-first.Val) > revenueTolerance*math.Abs(first.Val)
}

// restatesPrior 判断 filing 所在的申报是否重述了上年同期：这份申报里一年前、长度相同（match）的比较数，
// 和更早申报第一次披露的数相差超过 revenueTolerance，说明这份申报换了口径。
func restatesPrior(values []fact, filing fact, match func(fact) bool) bool {
	for _, v := range values {
		if v.Accn != filing.Accn || !match(v) {
			continue
		}
		if d := days(v.End, filing.End); d < 350 || d > 380 {
			continue
		}
		earlier, ok := firstReported(values, v.End, func(e fact) bool { return match(e) && nearStart(e.Start, v.Start) && e.Filed < filing.Filed })
		if ok && math.Abs(v.Val-earlier.Val) > revenueTolerance*math.Abs(earlier.Val) {
			return true
		}
	}
	return false
}

// HasHalfYear 判断公司是否有完整的半年度报表（见 BuildHalfYear）。
func (f *Facts) HasHalfYear() bool {
	yearEnds := f.fiscalYearEnds()
	for _, end := range f.halfYearEnds(yearEnds) {
		if f.completeHalf(end, f.fiscalStart(end, yearEnds)) {
			return true
		}
	}
	return false
}

// BuildHalfYear 生成半年度报表，报告期从新到旧，最多 limit 期（0 表示全部）。只整理按 IFRS 申报的公司：US GAAP 公司有 10-Q 季报，
// 用季度报表。上半年（H1）用 6-K 中期报告里从财年第一天起约 26 周的数值，三张表的关键行（halfKeys）都有值才算一期；
// 下半年（H2）只在同一财年的上半年完整、而且有年报时列出：期间数用直接申报的下半年数，没有时用全年减上半年推算（标在 Derived），
// 资产负债表是年末数。没有完整中报的公司（比如 SAP、诺和诺德）返回没有报告期的报表。
func (f *Facts) BuildHalfYear(statement Statement, limit int) *Report {
	lines := f.lines(statement)
	report := &Report{Statement: statement, HalfYear: true, Standard: f.Standard, Currency: f.Currency, CurrencyName: CurrencyName(f.Currency), Lines: lines, Periods: []Period{}}
	if f.Standard != IFRS {
		return report
	}
	yearEnds := f.fiscalYearEnds()
	type half struct{ end, fyStart, yearEnd string }
	var halves []half // 从旧到新，H1 的 yearEnd 为空
	for _, end := range f.halfYearEnds(yearEnds) {
		fyStart := f.fiscalStart(end, yearEnds)
		if fyStart == "" || !f.completeHalf(end, fyStart) {
			continue
		}
		halves = append(halves, half{end: end, fyStart: fyStart})
		for _, yearEnd := range yearEnds {
			if yearEnd > end && fiscalQuarter(fyStart, yearEnd) == 4 {
				halves = append(halves, half{end: end, fyStart: fyStart, yearEnd: yearEnd})
				break
			}
		}
	}
	for i := len(halves) - 1; i >= 0; i-- {
		h := halves[i]
		end, label := h.end, "H1"
		if h.yearEnd != "" {
			end, label = h.yearEnd, "H2"
		}
		period := Period{End: end, FiscalPeriod: label, Values: map[string]*float64{}, Filed: map[string]string{}, Reported: map[string]string{}}
		period.FiscalYear, _ = fiscalLabel(end, yearEnds)
		if statement != Balance {
			period.Start = h.fyStart
			if label == "H2" {
				next, _ := time.Parse(time.DateOnly, h.end)
				period.Start = next.AddDate(0, 0, 1).Format(time.DateOnly)
			}
		}
		picked := map[string]string{}
		for _, item := range lines {
			if item.Derived {
				continue
			}
			if label == "H1" || statement == Balance {
				if v, ok := f.halfValue(statement, item, end, h.fyStart); ok {
					period.set(item.Key, v, picked)
				}
				continue
			}
			if value, derived, ok, filed := f.secondHalf(item, h.end, h.yearEnd, h.fyStart); ok {
				period.Values[item.Key] = &value
				period.Filed[item.Key] = filed
				if derived {
					period.Derived = append(period.Derived, item.Key)
				}
			}
		}
		if statement == CashFlow {
			ocf, capex := period.Values["operating_cash_flow"], period.Values["capex"]
			if ocf != nil && capex != nil {
				value := *ocf - *capex
				period.Values["free_cash_flow"] = &value
				period.Derived = append(period.Derived, "free_cash_flow")
			}
		}
		if statement == Balance {
			// 半年报目前只整理 IFRS 公司，IFRS 没有 DebtCurrent；仍和年度、季度报表走同一条规则，避免以后两条路径不一致。
			dropDebtOverlap(&period, picked)
		}
		if !hasPrimary(lines, period.Values) {
			continue
		}
		report.Periods = append(report.Periods, period)
		if limit > 0 && len(report.Periods) >= limit {
			break
		}
	}
	return report
}
