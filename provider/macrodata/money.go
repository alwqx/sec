// Package macrodata 将已采集的数据适配为统一的宏观序列契约。
package macrodata

import (
	"fmt"
	"github.com/alwqx/sec/provider/fred"
	"github.com/alwqx/sec/provider/pbc"
)

// CNMoney 区分2025年前后的M1序列，不由余额重新计算官方同比。
func CNMoney(items []pbc.MoneySupplyObservation, begin, end string) (*Dataset, error) {
	if items == nil {
		items = []pbc.MoneySupplyObservation{}
	}
	d, err := newDataset("CN", begin, end, items)
	if err != nil {
		return nil, err
	}
	seen, periods := map[string]bool{}, map[string]bool{}
	for _, item := range items {
		if periods[item.Period] {
			return nil, fmt.Errorf("货币观测月份重复: %s", item.Period)
		}
		periods[item.Period] = true
		definition := "original"
		if item.Period >= "202501" {
			definition = "revised-2025"
		}
		if item.M1Definition != definition {
			return nil, fmt.Errorf("M1统计口径与月份不一致: %s", item.Period)
		}
		for _, spec := range []struct {
			indicator, measure, unit, definition string
			value                                *float64
		}{
			{"m1", "level", "CNY_100_million", definition, item.M1Balance},
			{"m1", "yoy_percent", "percent", definition, item.M1YoY},
			{"m2", "level", "CNY_100_million", "pbc-m2", item.M2Balance},
			{"m2", "yoy_percent", "percent", "pbc-m2", item.M2YoY},
		} {
			id := "cn." + spec.indicator + "." + spec.definition + "." + spec.measure
			if !seen[id] {
				s := attrPBCReport.apply(Series{ID: id, Indicator: spec.indicator, Measure: spec.measure, Unit: spec.unit, Frequency: "monthly", PeriodBasis: "month-end", SeasonalAdjustment: "not-seasonally-adjusted", PriceBasis: "nominal", ValueOrigin: "official", Definition: spec.definition})
				if spec.indicator == "m1" {
					if spec.definition == "original" {
						s.stalenessExempt = true
					}
					s.Breaks = []SeriesBreak{
						{Period: "202501", Kind: "definition_revision", Comparable: false, Summary: "人民银行自2025年1月起修订M1统计口径（纳入个人活期存款、非银行支付机构客户备付金），新旧口径分列序列且余额不可直接跨期相除"},
					}
				}
				d.Series = append(d.Series, s)
				seen[id] = true
			}
			reason := "source_value_missing"
			if item.Source == "" {
				reason = "report_not_found"
			}
			breakNote := ""
			if spec.indicator == "m1" && item.Period == "202501" {
				breakNote = "2025年1月启用新M1口径（含个人活期存款及非银行支付机构客户备付金），官方同比按可比口径发布"
			}
			if err := d.append(Observation{SeriesID: id, Period: item.Period, Value: spec.value, Source: text(item.Source), FetchedAt: timestamp(item.FetchedAt), PublishedDate: text(item.PublishedDate), DataVersion: "current_visible_revision", BreakNote: breakNote, Note: item.Note}, reason); err != nil {
				return nil, err
			}
		}
	}
	return d.finalize(), nil
}

// USMoney 保留FRED严格基期和原始字符串，计算增速与官方水平分别标记。
func USMoney(result *fred.MoneyResult) (*Dataset, error) {
	if result == nil {
		return nil, fmt.Errorf("美国M2结果不能为空")
	}
	d, err := newDataset("US", result.Begin, result.End, result)
	if err != nil {
		return nil, err
	}
	d.fetchedAt = result.FetchedAt
	usM2Breaks := []SeriesBreak{
		{Period: "202005", Kind: "component_reclassification", Comparable: true, Summary: "美联储修订Regulation D取消储蓄存款转账次数限制，自2020年5月起将储蓄存款由非M1之M2分项重分类并入M1；M2总量口径连续未发生断层"},
		{Period: "202607", Kind: "methodology_change", Comparable: true, Summary: "H.6统计自2026年7月起调整IRA与Keogh退休账户扣减估算频率并追溯修订历史序列"},
	}
	for _, measure := range []string{"level", "yoy_percent", "mom_percent"} {
		s := attrUSMoney.apply(Series{ID: "us.m2." + measure, Indicator: "m2", Measure: measure, Unit: "USD_billion", Frequency: result.Frequency, PeriodBasis: result.PeriodBasis, SeasonalAdjustment: "not-seasonally-adjusted", PriceBasis: "nominal", ValueOrigin: "official", Definition: result.SeriesID, Annualized: result.LevelAnnualized, Breaks: usM2Breaks})
		if result.SeasonallyAdjusted {
			s.SeasonalAdjustment = "seasonally-adjusted"
		}
		if measure != "level" {
			s.Unit, s.ValueOrigin, s.Annualized, s.Formula = "percent", "derived", result.GrowthAnnualized, text("(current_level / base_level - 1) * 100")
		}
		d.Series = append(d.Series, s)
	}
	periods := map[string]bool{}
	for _, item := range result.Observations {
		if periods[item.Period] {
			return nil, fmt.Errorf("货币观测月份重复: %s", item.Period)
		}
		periods[item.Period] = true
		breakNote := ""
		if item.Period == "202005" {
			breakNote = "2020年5月起储蓄存款因Regulation D修订由非M1之M2分项并入M1；M2总量口径保持连续"
		}
		for _, spec := range []struct {
			measure string
			value   *float64
			base    *fred.MoneyValue
		}{
			{"level", item.Level, nil}, {"yoy_percent", item.YoY, &item.YoYBase}, {"mom_percent", item.MoM, &item.MoMBase},
		} {
			o := Observation{SeriesID: "us.m2." + spec.measure, Period: item.Period, Value: spec.value, Source: text(result.Source), FetchedAt: timestamp(result.FetchedAt), PublishedAt: result.PublishedAt, RevisionID: result.RevisionID, DataVersion: "current_visible_revision", BreakNote: breakNote, Note: item.Note}
			reason := "source_value_missing"
			if spec.base == nil {
				o.RawValue = text(item.RawValue)
			} else {
				o.Base = &Base{Period: spec.base.Period, Value: spec.base.Level, RawValue: text(spec.base.RawValue)}
				reason = "calculation_unavailable"
				if item.Level == nil {
					reason = "current_value_missing"
				} else if spec.base.Level == nil {
					reason = "baseline_missing"
				} else if *spec.base.Level == 0 {
					reason = "zero_baseline"
				}
			}
			if err := d.appendDiagnostic(o, reason); err != nil {
				return nil, err
			}
		}
	}
	return d.finalize(), nil
}
