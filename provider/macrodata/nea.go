package macrodata

import (
	"fmt"

	"github.com/alwqx/sec/provider/nea"
)

var neaSectorSpecs = []struct {
	key, name string
}{
	{"primary", "第一产业"},
	{"secondary", "第二产业"},
	{"tertiary", "第三产业"},
	{"residential", "城乡居民生活"},
}

// ElectricityConsumption 导出国家能源局全社会用电量统一宏观序列；
// 保留单月与年初累计两种所属期，不拆分 1—2 月合并值或全年累计值，不插值补齐缺失月份。
func ElectricityConsumption(result *nea.ElectricityResult) (*Dataset, error) {
	if result == nil {
		return nil, fmt.Errorf("全社会用电量结果不能为空")
	}
	if result.Frequency != "monthly" || result.Measurement != "electricity-consumption" || result.Unit != "亿千瓦时" || result.GrowthUnit != "%" || result.PriceBasis != "not_applicable" || result.SeasonallyAdjusted || result.Annualized {
		return nil, fmt.Errorf("全社会用电量统计口径不符合统一导出契约")
	}
	d, err := newDataset("CN", result.Begin, result.End, result)
	if err != nil {
		return nil, err
	}
	const baseCoverage = "全社会用电量（全口径），来自国家能源局月度发布稿；区别于国家统计局规模以上工业发电量"
	for _, item := range result.Observations {
		released := item.Status != "missing-release"
		if released && (item.Source == "" || item.FetchedAt == nil) {
			return nil, fmt.Errorf("全社会用电量发布稿缺少来源或抓取时间: %s", item.Period)
		}
		if !released && (item.Source != "" || item.Value != nil || item.YoY != nil || item.YTDValue != nil || item.YTDGrowth != nil) {
			return nil, fmt.Errorf("未发布月份不应有全社会用电量来源或数值: %s", item.Period)
		}
		reason := "source_value_missing"
		if !released {
			reason = "report_not_found"
		}
		makeObs := func(val *float64, note string) Observation {
			o := Observation{
				Period:        item.Period,
				Value:         val,
				Source:        text(item.Source),
				PublishedDate: text(item.PublishedDate),
				PublishedAt:   item.PublishedAt,
				DataVersion:   "current_visible_revision",
				Note:          note,
			}
			if item.FetchedAt != nil {
				o.FetchedAt = timestamp(*item.FetchedAt)
			}
			return o
		}

		for _, spec := range []struct {
			measure, unit string
			value         *float64
			cumulative    bool
		}{
			{"level", "kWh_100_million", item.Value, false},
			{"yoy_percent", "percent", item.YoY, false},
			{"ytd_level", "kWh_100_million", item.YTDValue, true},
			{"ytd_yoy_percent", "percent", item.YTDGrowth, true},
		} {
			s := attrNEA.apply(Series{
				ID:                 "cn.electricity-consumption." + spec.measure,
				Indicator:          "electricity-consumption",
				Measure:            spec.measure,
				Unit:               spec.unit,
				Frequency:          "monthly",
				PeriodBasis:        "month",
				SeasonalAdjustment: "not-seasonally-adjusted",
				PriceBasis:         "not_applicable",
				ValueOrigin:        "official",
				Definition:         "all-society-total",
				Coverage:           baseCoverage,
			})
			note := ""
			if spec.value == nil {
				note = item.Note
			}
			if err := d.appendNBSReason(s, makeObs(spec.value, note), spec.cumulative, item.YTDPeriod, reason); err != nil {
				return nil, err
			}
		}

		if result.Sectors {
			monthlyMap := indexSectors(item.MonthlySectors)
			ytdMap := indexSectors(item.YTDSectors)
			for _, sec := range neaSectorSpecs {
				mMetric := monthlyMap[sec.key]
				yMetric := ytdMap[sec.key]
				for _, spec := range []struct {
					measure, unit string
					value         *float64
					cumulative    bool
				}{
					{"level", "kWh_100_million", mMetric.Value, false},
					{"yoy_percent", "percent", mMetric.YoY, false},
					{"ytd_level", "kWh_100_million", yMetric.Value, true},
					{"ytd_yoy_percent", "percent", yMetric.YoY, true},
				} {
					s := attrNEA.apply(Series{
						ID:                 "cn.electricity-consumption." + sec.key + "." + spec.measure,
						Indicator:          "electricity-consumption." + sec.key,
						Measure:            spec.measure,
						Unit:               spec.unit,
						Frequency:          "monthly",
						PeriodBasis:        "month",
						SeasonalAdjustment: "not-seasonally-adjusted",
						PriceBasis:         "not_applicable",
						ValueOrigin:        "official",
						Definition:         sec.name + "用电量",
						Coverage:           "国家能源局全社会用电量分项：" + sec.name,
					})
					note := ""
					if spec.value == nil {
						note = item.Note
					}
					if err := d.appendNBSReason(s, makeObs(spec.value, note), spec.cumulative, item.YTDPeriod, reason); err != nil {
						return nil, err
					}
				}
			}
		}
	}
	return d.finalize(), nil
}

func indexSectors(items []nea.SectorMetric) map[string]nea.SectorMetric {
	out := make(map[string]nea.SectorMetric, len(items))
	for _, item := range items {
		out[item.Key] = item
	}
	return out
}
