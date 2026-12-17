package macroservice

import (
	"context"
	"fmt"

	"github.com/alwqx/sec/provider/macrodata"
	"github.com/alwqx/sec/provider/nbs"
)

// 国家统计局（NBS）指标。月度指标的默认窗口按本地时区截至上个月（与迁移前命令一致），Begin、End 为 YYYYMM；
// 季度指标按北京时间截至上一个已结束季度，Begin、End 为 YYYYQn。

// IndicatorQuery 是同一服务函数覆盖多个指标时的查询，Indicator 是命令名（如 cpi、core-cpi）。
type IndicatorQuery struct {
	Common
	Indicator string
}

// CNPrices 查询 CPI、核心 CPI 或 PPI（Indicator 为 cpi、core-cpi、ppi）。
func CNPrices(ctx context.Context, query IndicatorQuery) (*Result[[]nbs.Observation], error) {
	begin, end, err := cnMonths(query.Begin, query.End, query.now())
	if err != nil {
		return nil, invalid(err)
	}
	req := nbs.PriceRequest{Indicator: query.Indicator, Begin: begin, End: end}
	if err := req.Validate(); err != nil {
		return nil, invalid(err)
	}
	client, err := query.nbsClient()
	if err != nil {
		return nil, err
	}
	items, err := client.Prices(ctx, req)
	if err != nil {
		return nil, err
	}
	// --json 输出 [] 而不是 null；统一数据集仍按 provider 原值适配。
	return NewResult(nonNil(items), func() (*macrodata.Dataset, error) { return macrodata.CNPrices(items, query.Indicator, begin, end) }), nil
}

// CNPMI 查询制造业（Indicator 为 pmi）或非制造业（nonmanufacturing-pmi）采购经理指数及分项。
func CNPMI(ctx context.Context, query IndicatorQuery) (*Result[[]nbs.PMIObservation], error) {
	survey := map[string]string{"pmi": "manufacturing", "nonmanufacturing-pmi": "nonmanufacturing"}[query.Indicator]
	if survey == "" {
		return nil, invalid(fmt.Errorf("不支持的PMI指标 %q", query.Indicator))
	}
	begin, end, err := cnMonths(query.Begin, query.End, query.now())
	if err != nil {
		return nil, invalid(err)
	}
	req := nbs.PMIRequest{Begin: begin, End: end}
	if err := req.Validate(); err != nil {
		return nil, invalid(err)
	}
	client, err := query.nbsClient()
	if err != nil {
		return nil, err
	}
	fetch := client.ManufacturingPMI
	if survey == "nonmanufacturing" {
		fetch = client.NonManufacturingPMI
	}
	items, err := fetch(ctx, req)
	if err != nil {
		return nil, err
	}
	// --json 输出 [] 而不是 null；统一数据集仍按 provider 原值适配。
	return NewResult(nonNil(items), func() (*macrodata.Dataset, error) { return macrodata.PMI(items, survey, begin, end) }), nil
}

// CNIndustrial 查询规模以上工业增加值单月同比、累计同比和季调环比。
func CNIndustrial(ctx context.Context, query Common) (*Result[[]nbs.IndustrialObservation], error) {
	begin, end, err := cnMonths(query.Begin, query.End, query.now())
	if err != nil {
		return nil, invalid(err)
	}
	req := nbs.IndustrialRequest{Begin: begin, End: end}
	if err := req.Validate(); err != nil {
		return nil, invalid(err)
	}
	client, err := query.nbsClient()
	if err != nil {
		return nil, err
	}
	items, err := client.IndustrialProduction(ctx, req)
	if err != nil {
		return nil, err
	}
	// --json 输出 [] 而不是 null；统一数据集仍按 provider 原值适配。
	return NewResult(nonNil(items), func() (*macrodata.Dataset, error) { return macrodata.Industrial(items, begin, end) }), nil
}

// CNVolume 查询铁路货运量（Indicator 为 rail-freight）或发电量（power-generation）。
func CNVolume(ctx context.Context, query IndicatorQuery) (*Result[[]nbs.VolumeObservation], error) {
	if query.Indicator != "rail-freight" && query.Indicator != "power-generation" {
		return nil, invalid(fmt.Errorf("不支持的实物量指标 %q", query.Indicator))
	}
	begin, end, err := cnMonths(query.Begin, query.End, query.now())
	if err != nil {
		return nil, invalid(err)
	}
	req := nbs.VolumeRequest{Begin: begin, End: end}
	if err := req.Validate(); err != nil {
		return nil, invalid(err)
	}
	client, err := query.nbsClient()
	if err != nil {
		return nil, err
	}
	fetch := client.RailFreight
	if query.Indicator == "power-generation" {
		fetch = client.PowerGeneration
	}
	items, err := fetch(ctx, req)
	if err != nil {
		return nil, err
	}
	// --json 输出 [] 而不是 null；统一数据集仍按 provider 原值适配。
	return NewResult(nonNil(items), func() (*macrodata.Dataset, error) { return macrodata.Volume(items, query.Indicator, begin, end) }), nil
}

// CNRetail 查询社会消费品零售总额。
func CNRetail(ctx context.Context, query Common) (*Result[[]nbs.RetailObservation], error) {
	begin, end, err := cnMonths(query.Begin, query.End, query.now())
	if err != nil {
		return nil, invalid(err)
	}
	req := nbs.RetailRequest{Begin: begin, End: end}
	if err := req.Validate(); err != nil {
		return nil, invalid(err)
	}
	client, err := query.nbsClient()
	if err != nil {
		return nil, err
	}
	items, err := client.RetailSales(ctx, req)
	if err != nil {
		return nil, err
	}
	// --json 输出 [] 而不是 null；统一数据集仍按 provider 原值适配。
	return NewResult(nonNil(items), func() (*macrodata.Dataset, error) { return macrodata.Retail(items, begin, end) }), nil
}

// UnemploymentQuery 是城镇调查失业率查询；AgeGroups 同时查询年龄分组。
type UnemploymentQuery struct {
	Common
	AgeGroups bool
}

// CNUnemployment 查询全国城镇调查失业率及可选年龄分组。
func CNUnemployment(ctx context.Context, query UnemploymentQuery) (*Result[[]nbs.UnemploymentObservation], error) {
	begin, end, err := cnMonths(query.Begin, query.End, query.now())
	if err != nil {
		return nil, invalid(err)
	}
	req := nbs.UnemploymentRequest{Begin: begin, End: end, AgeGroups: query.AgeGroups}
	if err := req.Validate(); err != nil {
		return nil, invalid(err)
	}
	client, err := query.nbsClient()
	if err != nil {
		return nil, err
	}
	items, err := client.Unemployment(ctx, req)
	if err != nil {
		return nil, err
	}
	// --json 输出 [] 而不是 null；统一数据集仍按 provider 原值适配。
	return NewResult(nonNil(items), func() (*macrodata.Dataset, error) { return macrodata.Unemployment(items, begin, end) }), nil
}

func validateCNGDP(begin, end string) error {
	return (&nbs.GDPRequest{Begin: begin, End: end}).Validate()
}

// cnGDPQuarters 补全默认窗口：截至北京时间上一个已结束季度，开始为截至季度前7个季度（不早于1992Q1）。
func cnGDPQuarters(query Common) (string, string, error) {
	return quarters(query.Begin, query.End, query.now().In(beijing), "1992Q1", validateCNGDP)
}

// CNGDP 查询实际GDP季度同比、季调环比及不变价金额。
func CNGDP(ctx context.Context, query Common) (*Result[*nbs.GDPResult], error) {
	begin, end, err := cnGDPQuarters(query)
	if err != nil {
		return nil, invalid(err)
	}
	client, err := query.nbsClient()
	if err != nil {
		return nil, err
	}
	result, err := client.GDP(ctx, &nbs.GDPRequest{Begin: begin, End: end})
	if err != nil {
		return nil, err
	}
	return NewResult(result, func() (*macrodata.Dataset, error) { return macrodata.CNGDP(result) }), nil
}

// householdQuarters 与 GDP 的默认窗口相同，未指定开始季度时不早于2013Q1。
func householdQuarters(query Common) (string, string, error) {
	begin, end, err := cnGDPQuarters(query)
	if err != nil {
		return "", "", err
	}
	if query.Begin == "" && begin < "2013Q1" {
		begin = "2013Q1"
	}
	return begin, end, (&nbs.HouseholdRequest{Begin: begin, End: end}).Validate()
}

// CNHousehold 查询全国居民人均累计收入、消费支出及实际同比。
func CNHousehold(ctx context.Context, query Common) (*Result[*nbs.HouseholdResult], error) {
	begin, end, err := householdQuarters(query)
	if err != nil {
		return nil, invalid(err)
	}
	client, err := query.nbsClient()
	if err != nil {
		return nil, err
	}
	result, err := client.Household(ctx, &nbs.HouseholdRequest{Begin: begin, End: end})
	if err != nil {
		return nil, err
	}
	return NewResult(result, func() (*macrodata.Dataset, error) { return macrodata.Household(result) }), nil
}

// InvestmentQuery 是固定资产投资查询；Sector 为 total、manufacturing、infrastructure 或 real-estate。
type InvestmentQuery struct {
	Common
	Sector string
}

// CNInvestment 查询固定资产投资累计数据。未指定开始月份时不早于该分项可查询的起点。
func CNInvestment(ctx context.Context, query InvestmentQuery) (*Result[*nbs.InvestmentResult], error) {
	begin, end, err := cnMonths(query.Begin, query.End, query.now())
	if err != nil {
		return nil, invalid(err)
	}
	if query.Begin == "" {
		minBegin := "202509"
		if query.Sector == "real-estate" {
			minBegin = "202510"
		}
		if begin < minBegin && minBegin <= end {
			begin = minBegin
		}
	}
	req := &nbs.InvestmentRequest{Begin: begin, End: end, Sector: query.Sector}
	if err := req.Validate(); err != nil {
		return nil, invalid(err)
	}
	client, err := query.nbsClient()
	if err != nil {
		return nil, err
	}
	result, err := client.Investment(ctx, req)
	if err != nil {
		return nil, err
	}
	return NewResult(result, func() (*macrodata.Dataset, error) { return macrodata.CNInvestment(result, begin, end) }), nil
}

// PropertyQuery 是房地产查询；Component 为 all、sales-area、sales-value 或 starts-area。
type PropertyQuery struct {
	Common
	Component string
}

// CNProperty 查询新建商品房销售面积、销售额和房屋新开工面积的累计值与累计同比。
func CNProperty(ctx context.Context, query PropertyQuery) (*Result[*nbs.PropertyResult], error) {
	begin, end, err := cnMonths(query.Begin, query.End, query.now())
	if err != nil {
		return nil, invalid(err)
	}
	req := &nbs.PropertyRequest{Begin: begin, End: end, Component: query.Component}
	if err := req.Validate(); err != nil {
		return nil, invalid(err)
	}
	client, err := query.nbsClient()
	if err != nil {
		return nil, err
	}
	result, err := client.Property(ctx, req)
	if err != nil {
		return nil, err
	}
	return NewResult(result, func() (*macrodata.Dataset, error) { return macrodata.Property(result, begin, end) }), nil
}

// EnterpriseQuery 是工业企业经营查询；Metric 为 all、profit、inventory、finished-goods 或 receivables。
type EnterpriseQuery struct {
	Common
	Metric string
}

// CNEnterprise 查询工业企业累计利润、月末存货、产成品存货及应收账款。
func CNEnterprise(ctx context.Context, query EnterpriseQuery) (*Result[*nbs.EnterpriseResult], error) {
	begin, end, err := cnMonths(query.Begin, query.End, query.now())
	if err != nil {
		return nil, invalid(err)
	}
	if query.Begin == "" && begin < nbs.EnterpriseEarliestMonth {
		begin = nbs.EnterpriseEarliestMonth
	}
	req := &nbs.EnterpriseRequest{Begin: begin, End: end, Metric: query.Metric}
	if err := req.Validate(); err != nil {
		return nil, invalid(err)
	}
	client, err := query.nbsClient()
	if err != nil {
		return nil, err
	}
	result, err := client.Enterprise(ctx, req)
	if err != nil {
		return nil, err
	}
	return NewResult(result, func() (*macrodata.Dataset, error) { return macrodata.CNEnterprise(result, begin, end) }), nil
}
