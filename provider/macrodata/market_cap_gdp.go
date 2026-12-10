package macrodata

import (
	"fmt"
	"strings"

	"github.com/alwqx/sec/marketcapgdp"
)

const (
	publisherSSESZSE = "上海证券交易所、深圳证券交易所"
	copyrightSSESZSE = "上海证券交易所、深圳证券交易所官网市场统计，知识产权归各交易所；仅供非商业浏览与下载，未经书面许可不得以出售牟利为目的复制、转载或散发。sec 只在用户本机获取，不再分发。"
)

var (
	attrCNMarketCap    = attribution{publisher: publisherSSESZSE, sourceURL: "https://www.sse.com.cn/market/stockdata/overview/monthly/", copyright: copyrightSSESZSE}
	attrCNMarketCapGDP = attribution{publisher: publisherSSESZSE + "、" + publisherNBS, sourceURL: "https://www.szse.cn/market/overview/index.html", copyright: copyrightSSESZSE + " GDP：" + copyrightNBS}
	attrUSZ1Equity     = attribution{publisher: publisherFedBoard, distributor: distributorFRED, sourceURL: "https://www.federalreserve.gov/releases/z1/", copyright: copyrightPublicDomain}
	attrUSNominalGDP   = attribution{publisher: publisherBEA, distributor: distributorFRED, sourceURL: "https://www.bea.gov/data/gdp/gross-domestic-product", copyright: copyrightPublicDomain}
	attrUSEquityGDP    = attribution{publisher: publisherFedBoard + "、" + publisherBEA, distributor: distributorFRED, sourceURL: "https://fred.stlouisfed.org/series/NCBEILQ027S", copyright: copyrightPublicDomain}
)

// cnConventionNote 提示中国分母窗口和公布日都按惯例推定：下游按公布日对齐时不能当作官方公布日，也不能当作 point-in-time 数据。
const cnConventionNote = "分母窗口和公布日按惯例推定（季度 GDP 视为季后首月 25 日可得），不是官方逐期公布日；GDP 为当前修订值，不可用于严格的 point-in-time 回测"

// MarketCapGDP 把总市值/GDP 计算结果转换为统一导出：总市值、四季 GDP 分母与比值三条序列，
// 分母的四个季度保留在比值和分母观测的 inputs 中，窗口首尾写在 note。
func MarketCapGDP(result *marketcapgdp.Result) (*Dataset, error) {
	if result == nil {
		return nil, fmt.Errorf("总市值/GDP 结果不能为空")
	}
	var region, prefix, capUnit, gdpUnit, capBasis, capOrigin, capDefinition, gdpMeasure, gdpFormula, frequency string
	var capAttr, gdpAttr, ratioAttr attribution
	gdpAnnualized := false
	switch result.Region {
	case "CN":
		region, prefix, frequency = "CN", "cn.market-cap-gdp.", "monthly"
		capUnit, gdpUnit, capBasis, capOrigin = "CNY_100_million", "CNY_100_million", "month-end", "derived"
		capDefinition = "上交所「股票」市价总值 + 深交所「股票」总市值（月末最后一个交易日）"
		gdpMeasure, gdpFormula = "trailing_four_quarter_sum", "sum(quarterly_nominal_gdp, last 4 published quarters)"
		capAttr, gdpAttr, ratioAttr = attrCNMarketCap, attrNBSData, attrCNMarketCapGDP
	case "US":
		region, prefix, frequency = "US", "us.market-cap-gdp.", "quarterly"
		capUnit, gdpUnit, capBasis, capOrigin = "USD_billion", "USD_billion", "quarter-end", "official"
		capDefinition = "NCBEILQ027S"
		gdpMeasure, gdpFormula, gdpAnnualized = "trailing_four_quarter_average", "mean(GDP SAAR, last 4 quarters)", true
		capAttr, gdpAttr, ratioAttr = attrUSZ1Equity, attrUSNominalGDP, attrUSEquityGDP
	default:
		return nil, fmt.Errorf("不支持的地区: %s", result.Region)
	}
	if result.Frequency != frequency {
		return nil, fmt.Errorf("总市值/GDP 频率不符合统一导出契约")
	}
	d, err := newDatasetFrequency(region, result.Begin, result.End, frequency, result)
	if err != nil {
		return nil, err
	}
	for _, source := range result.Sources {
		if source.FetchedAt.After(d.fetchedAt) {
			d.fetchedAt = source.FetchedAt
		}
	}
	gdpSA := "not-seasonally-adjusted"
	if region == "US" {
		gdpSA = "seasonally-adjusted"
	}
	d.Series = append(d.Series,
		capAttr.apply(Series{ID: prefix + "market_cap", Indicator: "market-cap-gdp", Measure: "level", Unit: capUnit, Frequency: frequency, PeriodBasis: capBasis, SeasonalAdjustment: "not-seasonally-adjusted", PriceBasis: "nominal", ValueOrigin: capOrigin, Definition: capDefinition, Coverage: result.Numerator, Formula: formulaFor(capOrigin, "sse_stock_market_value + szse_stock_market_value")}),
		gdpAttr.apply(Series{ID: prefix + "gdp_ttm", Indicator: "market-cap-gdp", Measure: gdpMeasure, Unit: gdpUnit, Frequency: frequency, PeriodBasis: "trailing-four-quarters", SeasonalAdjustment: gdpSA, PriceBasis: "nominal", Annualized: gdpAnnualized, ValueOrigin: "derived", Definition: result.Denominator, Formula: text(gdpFormula)}),
		ratioAttr.apply(Series{ID: prefix + "ratio_percent", Indicator: "market-cap-gdp", Measure: "ratio_percent", Unit: "percent", Frequency: frequency, PeriodBasis: capBasis, SeasonalAdjustment: "not_applicable", PriceBasis: "not_applicable", ValueOrigin: "derived", Definition: "股票总市值 / 名义 GDP", Numerator: result.Numerator, Denominator: result.Denominator, Coverage: result.Alignment, Formula: text("market_cap / gdp_ttm * 100")}),
	)
	seen := map[string]bool{}
	for _, item := range result.Observations {
		if seen[item.Period] {
			return nil, fmt.Errorf("总市值/GDP 所属期重复: %s", item.Period)
		}
		seen[item.Period] = true
		inputs := make([]Base, 0, len(item.GDP.Quarters))
		for _, q := range item.GDP.Quarters {
			inputs = append(inputs, Base{Period: q.Period, Value: q.Value})
		}
		var asOf *string
		if region == "CN" && item.MarketCap.Date != "" {
			asOf = text(item.MarketCap.Date)
		}
		window := fmt.Sprintf("分母窗口 %s—%s", item.GDP.Begin, item.GDP.End)
		if region == "CN" {
			window += "；" + cnConventionNote
		}
		base := Observation{Period: item.Period, AsOfDate: asOf, FetchedAt: timestamp(d.fetchedAt), DataVersion: "current_visible_revision"}

		capObs := base
		capObs.SeriesID, capObs.Value = prefix+"market_cap", item.MarketCap.Value
		if item.MarketCap.Value == nil {
			capObs.Note = item.MarketCap.Note
		}
		if err := d.append(capObs, "source_value_missing"); err != nil {
			return nil, err
		}

		gdpObs := base
		gdpObs.SeriesID, gdpObs.Value, gdpObs.Inputs, gdpObs.Note = prefix+"gdp_ttm", item.GDP.Value, inputs, window
		if err := d.append(gdpObs, "calculation_unavailable"); err != nil {
			return nil, err
		}

		ratioObs := base
		ratioObs.SeriesID, ratioObs.Value, ratioObs.Inputs = prefix+"ratio_percent", item.Ratio, append([]Base{{Period: item.MarketCap.Date, Value: item.MarketCap.Value}}, inputs...)
		ratioObs.Note = strings.Join(nonEmptyStrings(window, item.Note), "；")
		reason := "calculation_unavailable"
		switch item.MissingReason {
		case marketcapgdp.MissingMarketCap:
			reason = "current_value_missing"
		case marketcapgdp.MissingGDP:
			reason = "baseline_missing"
		}
		if err := d.append(ratioObs, reason); err != nil {
			return nil, err
		}
	}
	return d.finalize(), nil
}

func formulaFor(origin, formula string) *string {
	if origin == "derived" {
		return text(formula)
	}
	return nil
}

func nonEmptyStrings(values ...string) []string {
	out := []string{}
	for _, v := range values {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}
