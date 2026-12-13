package macrodata

import (
	"fmt"

	"github.com/alwqx/sec/keqiang"
)

// keqiangMethodology 在每条序列上标明权重是市场惯例（不是官方定义）及合成值 inputs 的分项顺序。
const keqiangMethodology = keqiang.WeightsNote + "。铁路货运量、用电量取官方单月同比；中长期贷款同比由余额计算；合成值 inputs 依次为中长期贷款、用电量、铁路货运量同比。任一分项缺失时合成值为空，不插值、不用累计同比替代。"

// Keqiang 导出克强指数合成视图：三项分项同比与加权合成值四条序列，合成值的三个输入保留在 inputs。
func Keqiang(result *keqiang.Result) (*Dataset, error) {
	if result == nil {
		return nil, fmt.Errorf("克强指数结果不能为空")
	}
	if result.Region != "CN" || result.Frequency != "monthly" || result.WeightsBasis != "market_convention" ||
		result.Weights != (keqiang.Weights{Loans: keqiang.WeightLoans, Power: keqiang.WeightPower, Rail: keqiang.WeightRail}) {
		return nil, fmt.Errorf("克强指数口径不符合统一导出契约")
	}
	if err := keqiang.ValidateProxy(result.PowerProxy); err != nil {
		return nil, err
	}
	d, err := newDataset("CN", result.Begin, result.End, result)
	if err != nil {
		return nil, err
	}
	powerKey, powerAttr, powerDefinition := "electricity-consumption", attrNEA, "全社会用电量（全口径）单月同比，国家能源局月度发布稿"
	if result.PowerProxy == keqiang.PowerGeneration {
		powerKey, powerAttr, powerDefinition = "power-generation", attrNBSData, "规模以上工业发电量单月同比（全社会用电量的替代指标），国家统计局"
	}
	publishers := publisherPBC + "、" + publisherNEA + "、" + publisherNBS
	copyright := copyrightPBC + " 用电量：" + copyrightNEA + " 铁路货运量：" + copyrightNBS
	if result.PowerProxy == keqiang.PowerGeneration {
		publishers = publisherPBC + "、" + publisherNBS
		copyright = copyrightPBC + " 发电量与铁路货运量：" + copyrightNBS
	}
	attrIndex := attribution{publisher: publishers, sourceURL: attrPBCStats.sourceURL, copyright: copyright}
	prefix := "cn.keqiang."
	ids := struct{ loans, power, rail, index string }{prefix + "medium_long_term_loans_yoy_percent", prefix + powerKey + "_yoy_percent", prefix + "rail_freight_yoy_percent", prefix + "index_percent"}
	common := Series{Unit: "percent", Frequency: "monthly", PeriodBasis: "month", SeasonalAdjustment: "not-seasonally-adjusted", PriceBasis: "not_applicable", Methodology: keqiangMethodology}
	series := func(attr attribution, id, indicator, measure, origin, definition string, formula *string) Series {
		s := common
		s.ID, s.Indicator, s.Measure, s.ValueOrigin, s.Definition, s.Formula = id, indicator, measure, origin, definition, formula
		return attr.apply(s)
	}
	d.Series = append(d.Series,
		series(attrPBCStats, ids.loans, "keqiang.medium-long-term-loans", "yoy_percent", "derived", "住户中长期贷款 + 企（事）业单位中长期贷款余额同比（由余额计算，不是人民银行公布的同比）", text("(balance / balance_same_month_last_year - 1) * 100")),
		series(powerAttr, ids.power, "keqiang."+powerKey, "yoy_percent", "official", powerDefinition, nil),
		series(attrNBSData, ids.rail, "keqiang.rail-freight", "yoy_percent", "official", "全国铁路货运量单月同比，国家统计局（数据由国铁集团提供）", nil),
		series(attrIndex, ids.index, "keqiang", "weighted_yoy_percent", "derived", "克强指数（市场惯例权重：中长期贷款 40%、用电量 25%、铁路货运量 35%）", text(keqiang.Formula)),
	)
	seen := map[string]bool{}
	for _, item := range result.Observations {
		if seen[item.Period] {
			return nil, fmt.Errorf("克强指数所属期重复: %s", item.Period)
		}
		seen[item.Period] = true
		point := func(id string, p keqiang.Point) Observation {
			o := Observation{SeriesID: id, Period: item.Period, PeriodBegin: item.Period, PeriodEnd: item.Period, Value: p.YoY, Source: text(p.Source), FetchedAt: p.FetchedAt, PublishedAt: p.PublishedAt, DataVersion: "current_visible_revision"}
			if p.YoY == nil {
				o.Note = p.Note
			}
			return o
		}
		loans := point(ids.loans, item.Loans.Point)
		loans.Base = &Base{Period: item.Loans.PreviousPeriod, Value: item.Loans.PreviousBalance}
		loans.Inputs = []Base{{Period: item.Period, Value: item.Loans.Balance}}
		reason := "calculation_unavailable"
		switch {
		case item.Loans.Balance == nil:
			reason = "current_value_missing"
		case item.Loans.PreviousBalance == nil:
			reason = "baseline_missing"
		}
		if err := d.append(loans, reason); err != nil {
			return nil, err
		}
		if err := d.append(point(ids.power, item.Power), "source_value_missing"); err != nil {
			return nil, err
		}
		if err := d.append(point(ids.rail, item.Rail), "source_value_missing"); err != nil {
			return nil, err
		}
		index := Observation{SeriesID: ids.index, Period: item.Period, PeriodBegin: item.Period, PeriodEnd: item.Period, Value: item.Index, DataVersion: "current_visible_revision", Note: item.Note,
			Inputs: []Base{{SeriesID: ids.loans, Period: item.Period, Value: item.Loans.YoY}, {SeriesID: ids.power, Period: item.Period, Value: item.Power.YoY}, {SeriesID: ids.rail, Period: item.Period, Value: item.Rail.YoY}}}
		if err := d.append(index, "calculation_unavailable"); err != nil {
			return nil, err
		}
	}
	return d.finalize(), nil
}
