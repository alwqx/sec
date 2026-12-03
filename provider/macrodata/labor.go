package macrodata

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/alwqx/sec/provider/bls"
)

type laborPoint struct {
	period, id, raw string
	value           *float64
	fetchedAt       time.Time
	preliminary     *bool
	breakNote       string
}

type laborMeasure struct {
	measure, unit, formula string
	value                  *float64
	base                   *laborPoint
	ratio                  bool
	breakNote              string
}

func cpsFootnoteBreak(footnotes []bls.Footnote) (string, bool) {
	parts := make([]string, 0, len(footnotes))
	popControl := false
	for _, fn := range footnotes {
		text := strings.TrimSpace(fn.Text)
		if text == "" {
			continue
		}
		parts = append(parts, text)
		lower := strings.ToLower(text)
		if strings.Contains(lower, "population control") || strings.Contains(lower, "revised population") {
			popControl = true
		}
	}
	return strings.Join(parts, "; "), popControl
}

// Payrolls 保留CES岗位水平和严格相邻月差额，单位不转换为人数；本机观测版本只放在original。
func Payrolls(result *bls.PayrollResult) (*Dataset, error) {
	if result == nil {
		return nil, fmt.Errorf("非农就业结果不能为空")
	}
	if result.SeriesID != "CES0000000001" || result.Survey == "" || result.Frequency != "monthly" || result.Unit != "千个岗位" || !result.SeasonallyAdjusted {
		return nil, fmt.Errorf("非农就业统计口径不符合统一导出契约")
	}
	d, err := newDataset("US", result.Begin, result.End, result)
	if err != nil {
		return nil, err
	}
	if len(result.Batches) > 0 {
		d.fetchedAt = result.Batches[len(result.Batches)-1].FetchedAt
	}
	s := attrBLSCES.apply(Series{ID: "us.payrolls", Indicator: "payrolls", Frequency: "monthly", PeriodBasis: "month", SeasonalAdjustment: "seasonally-adjusted", PriceBasis: "not_applicable", Definition: result.SeriesID, Coverage: "美国总非农工资岗位，所有雇员；按岗位计数，不是去重就业人数", Survey: result.Survey})
	point := func(v bls.PayrollValue) laborPoint {
		p := cesPoint(v.Period, result.SeriesID, v.RawValue, v.Employment, v.FetchedAt, v.Preliminary)
		if p.fetchedAt.IsZero() {
			p.fetchedAt = payrollBatchFetchedAt(result.Batches, v.Period)
		}
		return p
	}
	seen := map[string]bool{}
	for _, o := range result.Observations {
		if seen[o.Period] {
			return nil, fmt.Errorf("非农就业月份重复: %s", o.Period)
		}
		seen[o.Period] = true
		if o.Change != nil && (o.Employment == nil || o.Previous.Employment == nil) {
			return nil, fmt.Errorf("非农新增缺少当月或上月水平: %s", o.Period)
		}
		previous := point(o.Previous)
		specs := []laborMeasure{{"level", "jobs_thousand", "", o.Employment, nil, false, ""}, {"monthly_change", "jobs_thousand", "current_level - base_level", o.Change, &previous, false, ""}}
		if err := appendLaborRow(d, s, point(o.PayrollValue), specs, result.Source, result.PublishedAt, o.Note); err != nil {
			return nil, err
		}
		if result.ReleasesRequested {
			if err := appendPayrollReleases(d, result, o); err != nil {
				return nil, err
			}
		}
	}
	return d.finalize(), nil
}

// appendPayrollReleases 输出官方首次、第二次、第三次新增公布值，每次公布一条序列，用data_version区分版本。
// 档案的most_recent可能落后于BLS当前值，只保留在original，不进入统一序列。
func appendPayrollReleases(d *Dataset, result *bls.PayrollResult, o bls.PayrollObservation) error {
	if result.ReleasesFetchedAt == nil || result.ReleasesSource == "" {
		return fmt.Errorf("非农公布值档案缺少来源或抓取时间")
	}
	releases := bls.PayrollReleases{}
	if o.OfficialReleases != nil {
		releases = *o.OfficialReleases
	}
	for _, spec := range []struct {
		name  string
		value *float64
		raw   string
	}{{"first_release", releases.First, releases.RawFirst}, {"second_release", releases.Second, releases.RawSecond}, {"third_release", releases.Third, releases.RawThird}} {
		s := attrBLSCESReleases.apply(Series{ID: "us.payrolls.monthly_change_" + spec.name, Indicator: "payrolls", Measure: "monthly_change_" + spec.name, Unit: "jobs_thousand", Frequency: "monthly", PeriodBasis: "month", SeasonalAdjustment: "seasonally-adjusted", PriceBasis: "not_applicable", ValueOrigin: "official", Definition: result.SeriesID, Coverage: "BLS该月非农新增在对应次公布中的值；按岗位计数，不是去重就业人数", Survey: result.Survey})
		found := false
		for _, existing := range d.Series {
			if existing.ID == s.ID {
				found = true
				break
			}
		}
		if !found {
			d.Series = append(d.Series, s)
		}
		raw := spec.raw
		if raw == "#N/A" {
			raw = ""
		}
		obs := Observation{SeriesID: s.ID, Period: o.Period, Value: spec.value, SourceSeriesID: result.SeriesID, RawValue: text(raw), Source: text(result.ReleasesSource), FetchedAt: result.ReleasesFetchedAt, DataVersion: spec.name}
		reason := "release_not_in_archive"
		if spec.value == nil {
			obs.Note = "公布值档案未收录：尚未公布，或停摆期受影响的公布被档案标为缺失"
		}
		if err := d.appendDiagnostic(obs, reason); err != nil {
			return err
		}
	}
	return nil
}

// LaborForce 保留CPS官方比率及分子分母，变化为严格基期百分点差。
func LaborForce(result *bls.LaborForceResult) (*Dataset, error) {
	if result == nil {
		return nil, fmt.Errorf("劳动力比率结果不能为空")
	}
	id := map[string]string{"unemployment": "LNS14000000", "participation": "LNS11300000"}[result.Indicator]
	if id == "" || result.SeriesID != id || result.Frequency != "monthly" || !result.SeasonallyAdjusted || result.Unit != "%" || result.ChangeUnit != "百分点" || result.Survey == "" || result.Population == "" || result.Numerator == "" || result.Denominator == "" {
		return nil, fmt.Errorf("劳动力比率统计口径不符合统一导出契约")
	}
	d, err := newDataset("US", result.Begin, result.End, result)
	if err != nil {
		return nil, err
	}
	if len(result.Batches) > 0 {
		d.fetchedAt = result.Batches[len(result.Batches)-1].FetchedAt
	}
	popBreaks := map[string]string{}
	for _, o := range result.Observations {
		for _, v := range []bls.LaborForceValue{o.LaborForceValue, o.MoMBase, o.YoYBase} {
			if text, isPop := cpsFootnoteBreak(v.Footnotes); isPop && v.Period != "" {
				popBreaks[v.Period] = text
			}
		}
	}
	seriesBreaks := []SeriesBreak{
		{Period: "annual_january", Kind: "population_control_adjustment", Comparable: false, Summary: "CPS住户调查通常于每年1月引入最新人口普查控制数且不追溯重算历史年份，跨调整边界比较时需关注BLS人口控制脚注"},
	}
	popPeriods := make([]string, 0, len(popBreaks))
	for p := range popBreaks {
		popPeriods = append(popPeriods, p)
	}
	sort.Strings(popPeriods)
	for _, p := range popPeriods {
		seriesBreaks = append(seriesBreaks, SeriesBreak{
			Period:     p,
			Kind:       "population_control_adjustment",
			Comparable: false,
			Summary:    popBreaks[p],
		})
	}
	crossBreakNote := func(basePeriod, currentPeriod string) string {
		for _, p := range popPeriods {
			if basePeriod != "" && basePeriod < p && p <= currentPeriod {
				return fmt.Sprintf("跨越 %s CPS人口控制数调整（%s），基期与当期人口控制基准不同", p, popBreaks[p])
			}
		}
		return ""
	}
	s := attrBLSCPS.apply(Series{ID: "us." + result.Indicator, Indicator: result.Indicator, Frequency: "monthly", PeriodBasis: "month", SeasonalAdjustment: "seasonally-adjusted", PriceBasis: "not_applicable", Definition: id, Coverage: result.Population, Survey: result.Survey, Numerator: result.Numerator, Denominator: result.Denominator, Breaks: seriesBreaks})
	point := func(v bls.LaborForceValue) laborPoint {
		fnText, _ := cpsFootnoteBreak(v.Footnotes)
		return laborPoint{period: v.Period, id: v.SeriesID, raw: v.RawValue, value: v.Rate, fetchedAt: v.FetchedAt, breakNote: fnText}
	}
	seen := map[string]bool{}
	for _, o := range result.Observations {
		if seen[o.Period] {
			return nil, fmt.Errorf("劳动力比率月份重复: %s", o.Period)
		}
		seen[o.Period] = true
		curr := point(o.LaborForceValue)
		yoy, mom := point(o.YoYBase), point(o.MoMBase)
		specs := []laborMeasure{
			{"rate", "percent", "", o.Rate, nil, false, curr.breakNote},
			{"yoy_percentage_points", "percentage_points", "current_level - base_level", o.YoYChange, &yoy, false, crossBreakNote(yoy.period, curr.period)},
			{"mom_percentage_points", "percentage_points", "current_level - base_level", o.MoMChange, &mom, false, crossBreakNote(mom.period, curr.period)},
		}
		if err := appendLaborRow(d, s, curr, specs, result.Source, result.PublishedAt, o.Note); err != nil {
			return nil, err
		}
	}
	return d.finalize(), nil
}

// EarningsHours 保留CES私人非农全部雇员范围，不把平均时薪或工时当作收入总量。
func EarningsHours(result *bls.EarningsHoursResult) (*Dataset, error) {
	if result == nil {
		return nil, fmt.Errorf("时薪工时结果不能为空")
	}
	id, unit, price := "CES0500000003", "USD_per_hour", "nominal"
	if result.Indicator == "weekly-hours" {
		id, unit, price = "CES0500000002", "hours_per_week", "not_applicable"
	} else if result.Indicator != "earnings" {
		return nil, fmt.Errorf("未知时薪工时指标: %s", result.Indicator)
	}
	if result.SeriesID != id || result.Frequency != "monthly" || !result.SeasonallyAdjusted || result.Population == "" || (result.Indicator == "earnings" && result.PriceBasis != "current-dollars") {
		return nil, fmt.Errorf("时薪工时统计口径不符合统一导出契约")
	}
	d, err := newDataset("US", result.Begin, result.End, result)
	if err != nil {
		return nil, err
	}
	if len(result.Batches) > 0 {
		d.fetchedAt = result.Batches[len(result.Batches)-1].FetchedAt
	}
	s := attrBLSCES.apply(Series{ID: "us." + result.Indicator, Indicator: result.Indicator, Frequency: "monthly", PeriodBasis: "month", SeasonalAdjustment: "seasonally-adjusted", PriceBasis: price, Definition: id, Coverage: result.Population, Survey: "CES establishment survey"})
	point := func(v bls.EarningsHoursValue) laborPoint {
		return cesPoint(v.Period, v.SeriesID, v.RawValue, v.Value, v.FetchedAt, v.Preliminary)
	}
	seen := map[string]bool{}
	for _, o := range result.Observations {
		if seen[o.Period] {
			return nil, fmt.Errorf("时薪工时月份重复: %s", o.Period)
		}
		seen[o.Period] = true
		yoy, mom := point(o.YoYBase), point(o.MoMBase)
		specs := []laborMeasure{{"level", unit, "", o.Value, nil, false, ""}, {"monthly_change", unit, "current_level - base_level", o.Change, &mom, false, ""}, {"yoy_percent", "percent", "(current_level / base_level - 1) * 100", o.YoY, &yoy, true, ""}, {"mom_percent", "percent", "(current_level / base_level - 1) * 100", o.MoM, &mom, true, ""}}
		if err := appendLaborRow(d, s, point(o.EarningsHoursValue), specs, result.Source, result.PublishedAt, o.Note); err != nil {
			return nil, err
		}
	}
	return d.finalize(), nil
}

// cesPoint 只在返回了原点时设置初步标记，未知状态不写成false。
func cesPoint(period, id, raw string, value *float64, fetchedAt time.Time, preliminary bool) laborPoint {
	p := laborPoint{period: period, id: id, raw: raw, value: value, fetchedAt: fetchedAt}
	if value != nil || raw != "" || !fetchedAt.IsZero() {
		p.preliminary = &preliminary
	}
	return p
}

// payrollBatchFetchedAt 返回展示该月的批次抓取时间；重叠年由较早批次展示，因此取首个匹配。
func payrollBatchFetchedAt(batches []bls.CPIBatch, period string) time.Time {
	year, err := strconv.Atoi(period[:min(4, len(period))])
	if err != nil {
		return time.Time{}
	}
	for _, batch := range batches {
		if year >= batch.StartYear && year <= batch.EndYear {
			return batch.FetchedAt
		}
	}
	return time.Time{}
}

// derivedFromPreliminary 返回计算值是否由初步估计（当期或基期）得出；
// 计算值缺失或输入缺少初步状态元数据时返回 nil。
func derivedFromPreliminary(value *float64, current, base *bool) *bool {
	if value == nil {
		return nil
	}
	if (current != nil && *current) || (base != nil && *base) {
		v := true
		return &v
	}
	if current != nil && base != nil {
		v := false
		return &v
	}
	return nil
}

// appendLaborRow 使用当前点的实际抓取时间；基期值来自provider同批结果，不跨批重建。
func appendLaborRow(d *Dataset, prefix Series, current laborPoint, specs []laborMeasure, source string, publishedAt *time.Time, note string) error {
	if err := validatePeriod(current.period, "monthly"); err != nil {
		return err
	}
	if current.id != prefix.Definition {
		return fmt.Errorf("劳动力当期来源序列不匹配")
	}
	month, _ := time.Parse("200601", current.period)
	for _, spec := range specs {
		s := prefix
		s.ID += "." + spec.measure
		s.Measure, s.Unit, s.ValueOrigin = spec.measure, spec.unit, "official"
		o := Observation{SeriesID: s.ID, Period: current.period, Value: spec.value, SourceSeriesID: current.id, Source: text(source), FetchedAt: timestamp(current.fetchedAt), PublishedAt: publishedAt, DataVersion: "current_visible_revision", BreakNote: spec.breakNote, Note: note}
		reason := "source_value_missing"
		if spec.base == nil {
			o.RawValue, o.Preliminary = text(current.raw), current.preliminary
		} else {
			s.ValueOrigin, s.Formula = "derived", text(spec.formula)
			expected := month.AddDate(0, -1, 0).Format("200601")
			if spec.measure == "yoy_percent" || spec.measure == "yoy_percentage_points" {
				expected = month.AddDate(-1, 0, 0).Format("200601")
			}
			if spec.base.period != expected || spec.base.id != current.id {
				return fmt.Errorf("劳动力计算基期或来源序列不匹配")
			}
			o.Base = &Base{Period: spec.base.period, Value: spec.base.value, RawValue: text(spec.base.raw), Preliminary: spec.base.preliminary}
			o.DerivedFromPreliminary = derivedFromPreliminary(spec.value, current.preliminary, spec.base.preliminary)
			reason = "calculation_unavailable"
			if current.value == nil {
				reason = "current_value_missing"
			} else if spec.base.value == nil {
				reason = "baseline_missing"
			} else if spec.ratio && *spec.base.value == 0 {
				reason = "zero_baseline"
			}
		}
		found := false
		for _, existing := range d.Series {
			if existing.ID == s.ID {
				found = true
				break
			}
		}
		if !found {
			d.Series = append(d.Series, s)
		}
		if err := d.appendDiagnostic(o, reason); err != nil {
			return err
		}
	}
	return nil
}
