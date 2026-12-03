package macrodata

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/alwqx/sec/provider/nbs"
)

func cnPriceBaseNote(indicator string) string {
	if indicator == "ppi" {
		return "国家统计局每五年（逢1、逢6年份1月，如2016-01、2021-01、2026-01）开展基期轮换并更新代表产品与权数；2011年1月起调查范围调整为年主营业务收入2000万元及以上工业企业；相对指数不可跨基期连乘构造长期定基指数"
	}
	return "国家统计局每五年（逢1、逢6年份1月，如2016-01、2021-01、2026-01）开展基期轮换并更新分类权数与代表规格品；月度同比/环比相对指数不可跨基期连乘构造长期定基指数"
}

func cnPriceBreaks(indicator string) []SeriesBreak {
	breaks := []SeriesBreak{
		{Period: "every_5_years_january", Kind: "base_period_rotation", Comparable: false, Summary: "逢1、逢6年份1月五年基期与权数轮换，跨轮换期不可连乘构造长期定基指数"},
	}
	rotations := []string{"200101", "200601", "201101", "201601", "202101", "202601"}
	if indicator == "core-cpi" {
		rotations = []string{"202101", "202601"}
	}
	for _, p := range rotations {
		breaks = append(breaks, SeriesBreak{
			Period:     p,
			Kind:       "base_period_rotation",
			Comparable: false,
			Summary:    p[:4] + "年1月五年基期与权数轮换起点",
		})
		if indicator == "ppi" && p == "201101" {
			breaks = append(breaks, SeriesBreak{
				Period:     "201101",
				Kind:       "survey_scope_change",
				Comparable: false,
				Summary:    "2011年1月起工业生产者价格调查范围调整为年主营业务收入2000万元及以上工业企业",
			})
		}
	}
	return breaks
}

func isCNFiveYearRotationMonth(period string) bool {
	if len(period) != 6 || period[4:] != "01" {
		return false
	}
	year, err := strconv.Atoi(period[:4])
	return err == nil && year >= 2001 && year%5 == 1
}

// CNPrices 分开官方相对指数和“指数减100”的涨跌幅；相对指数不是固定基期指数，目录缺少核心CPI时保留缺口。
func CNPrices(items []nbs.Observation, indicator, begin, end string) (*Dataset, error) {
	name := map[string]string{"cpi": "居民消费价格指数", "core-cpi": "不包括食品和能源居民消费价格指数", "ppi": "工业生产者出厂价格指数"}[indicator]
	if name == "" {
		return nil, fmt.Errorf("未知价格指标: %s", indicator)
	}
	if items == nil {
		items = []nbs.Observation{}
	}
	d, err := newDataset("CN", begin, end, items)
	if err != nil {
		return nil, err
	}
	coverage := "全国月度相对指数，未季调；不是固定基期指数，不能连乘代替长期累计涨幅"
	baseNote := cnPriceBaseNote(indicator)
	breaks := cnPriceBreaks(indicator)
	prevCatalogByBasis := map[string]string{}
	for _, item := range items {
		prefix := map[string]string{"上年同月=100": "yoy", "上月=100": "mom"}[item.Basis]
		definition := name + "(" + item.Basis + ")"
		if prefix == "" || item.Indicator != indicator || item.Region != "CN" || strings.Join(strings.Fields(item.SeriesName), "") != definition || item.Source == "" || item.FetchedAt.IsZero() {
			return nil, fmt.Errorf("价格指数统计口径不符合统一导出契约: %s %s", item.Period, item.Basis)
		}
		// 相对指数不可能小于等于0，这样的值说明接口异常，不当作官方值导出。
		if item.Index != nil && *item.Index <= 0 {
			return nil, fmt.Errorf("价格指数数值无效: %s %s %g", item.Period, item.Basis, *item.Index)
		}
		if (item.Change == nil) != (item.Index == nil) || (item.Index != nil && math.Abs(*item.Change-(*item.Index-100)) > 1e-6) {
			return nil, fmt.Errorf("价格涨跌幅与官方指数不一致: %s %s", item.Period, item.Basis)
		}
		indexReason, changeReason := "source_value_missing", "current_value_missing"
		if item.SeriesID == "" {
			if indicator != "core-cpi" || item.Index != nil || item.Note == "" {
				return nil, fmt.Errorf("价格指数缺少来源序列: %s %s", item.Period, item.Basis)
			}
			indexReason, changeReason = "source_series_unavailable", "source_series_unavailable"
		}
		breakParts := []string{}
		if isCNFiveYearRotationMonth(item.Period) {
			breakParts = append(breakParts, "五年基期轮换首月（更新分类权数与代表规格品，跨基期不可连乘）")
		}
		if prev := prevCatalogByBasis[item.Basis]; prev != "" && item.CatalogID != "" && prev != item.CatalogID {
			breakParts = append(breakParts, "国家统计局价格分类目录分段切换")
		}
		if item.CatalogID != "" {
			prevCatalogByBasis[item.Basis] = item.CatalogID
		}
		breakNote := strings.Join(breakParts, "；")
		base := attrNBSData.apply(Series{Indicator: indicator, Frequency: "monthly", PeriodBasis: "month", SeasonalAdjustment: "not-seasonally-adjusted", PriceBasis: "price-index", ValueOrigin: "official", Definition: definition, Coverage: coverage, BasePeriodNote: baseNote, Breaks: breaks})
		observation := func() Observation {
			return Observation{Period: item.Period, SourceSeriesID: item.SeriesID, Source: text(item.Source), FetchedAt: timestamp(item.FetchedAt), DataVersion: "current_visible_revision", BreakNote: breakNote, Note: item.Note}
		}
		index := base
		index.ID, index.Measure, index.Unit, index.IndexBase = "cn."+indicator+"."+prefix+"_index", prefix+"_index", "index", item.Basis
		o := observation()
		o.Value = item.Index
		if err := d.appendNBSReason(index, o, false, "", indexReason); err != nil {
			return nil, err
		}
		change := base
		change.ID, change.Measure, change.Unit, change.ValueOrigin, change.Formula = "cn."+indicator+"."+prefix+"_percent", prefix+"_percent", "percent", "derived", text("official_index - 100")
		o = observation()
		o.Value, o.Inputs = item.Change, []Base{{Period: item.Period, Value: item.Index}}
		if err := d.appendNBSReason(change, o, false, "", changeReason); err != nil {
			return nil, err
		}
	}
	return d.finalize(), nil
}
