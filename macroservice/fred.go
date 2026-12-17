package macroservice

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/alwqx/sec/marketcapgdp"
	"github.com/alwqx/sec/provider/fred"
	"github.com/alwqx/sec/provider/macrodata"
)

// 经 FRED 转接的美国指标。月度指标默认截至 UTC 上个月，Begin、End 为 YYYYMM；季度指标默认截至 UTC 上一个已结束季度，
// Begin、End 为 YYYYQn；周度、日度指标为 YYYYMMDD。

// ComponentQuery 是带分项选项（--component）的查询。
type ComponentQuery struct {
	Common
	Component string
}

// fredMonthly 是月度 FRED 指标的通用流程：补全默认窗口、校验请求、取数并适配统一数据集。
func fredMonthly[T any](ctx context.Context, query Common, earliest string, validate func(begin, end string) error,
	fetch func(*fred.Client, context.Context, string, string) (T, error), adapt func(T) (*macrodata.Dataset, error)) (*Result[T], error) {
	return monthly(ctx, query, earliest, validate, Common.fredClient, fetch, adapt)
}

// fredQuarterly 是季度 FRED 指标的通用流程；validate 同时用于补全窗口时校验截至季度。
func fredQuarterly[T any](ctx context.Context, query Common, earliest string, validate func(begin, end string) error,
	fetch func(*fred.Client, context.Context, string, string) (T, error), adapt func(T) (*macrodata.Dataset, error)) (*Result[T], error) {
	begin, end, err := quarters(query.Begin, query.End, query.now().UTC(), earliest, validate)
	if err != nil {
		return nil, invalid(err)
	}
	return fetchRange(ctx, query, begin, end, validate, Common.fredClient, fetch, adapt)
}

func fredFetch[T any](ctx context.Context, query Common, begin, end string, validate func(begin, end string) error,
	fetch func(*fred.Client, context.Context, string, string) (T, error), adapt func(T) (*macrodata.Dataset, error)) (*Result[T], error) {
	return fetchRange(ctx, query, begin, end, validate, Common.fredClient, fetch, adapt)
}

// USPCE 查询 PCE（Indicator 为 pce）或核心 PCE（core-pce）价格指数。
func USPCE(ctx context.Context, query IndicatorQuery) (*Result[*fred.PCEResult], error) {
	request := func(begin, end string) *fred.PCERequest {
		return &fred.PCERequest{Indicator: query.Indicator, Begin: begin, End: end}
	}
	return fredMonthly(ctx, query.Common, "195901", func(begin, end string) error { return request(begin, end).Validate() },
		func(c *fred.Client, ctx context.Context, begin, end string) (*fred.PCEResult, error) {
			return c.PCE(ctx, request(begin, end))
		},
		macrodata.PCE)
}

// USRealPCE 查询实际个人消费支出；Component 为 total、goods、durable-goods、nondurable-goods 或 services。
func USRealPCE(ctx context.Context, query ComponentQuery) (*Result[*fred.RealPCEResult], error) {
	request := func(begin, end string) *fred.RealPCERequest {
		return &fred.RealPCERequest{Component: query.Component, Begin: begin, End: end}
	}
	return fredMonthly(ctx, query.Common, "200701", func(begin, end string) error { return request(begin, end).Validate() },
		func(c *fred.Client, ctx context.Context, begin, end string) (*fred.RealPCEResult, error) {
			return c.RealPCE(ctx, request(begin, end))
		},
		macrodata.RealPCE)
}

// USRealIncome 查询实际可支配个人收入。
func USRealIncome(ctx context.Context, query Common) (*Result[*fred.RealIncomeResult], error) {
	request := func(begin, end string) *fred.RealIncomeRequest {
		return &fred.RealIncomeRequest{Begin: begin, End: end}
	}
	return fredMonthly(ctx, query, "195901", func(begin, end string) error { return request(begin, end).Validate() },
		func(c *fred.Client, ctx context.Context, begin, end string) (*fred.RealIncomeResult, error) {
			return c.RealIncome(ctx, request(begin, end))
		},
		macrodata.RealIncome)
}

// USMoney 查询 M2 名义货币余额。
func USMoney(ctx context.Context, query Common) (*Result[*fred.MoneyResult], error) {
	request := func(begin, end string) *fred.MoneyRequest { return &fred.MoneyRequest{Begin: begin, End: end} }
	return fredMonthly(ctx, query, "195901", func(begin, end string) error { return request(begin, end).Validate() },
		func(c *fred.Client, ctx context.Context, begin, end string) (*fred.MoneyResult, error) {
			return c.Money(ctx, request(begin, end))
		},
		macrodata.USMoney)
}

// USFiscal 查询联邦月度财政收入、支出与赤字。
func USFiscal(ctx context.Context, query Common) (*Result[*fred.FiscalResult], error) {
	request := func(begin, end string) *fred.FiscalRequest { return &fred.FiscalRequest{Begin: begin, End: end} }
	return fredMonthly(ctx, query, "198010", func(begin, end string) error { return request(begin, end).Validate() },
		func(c *fred.Client, ctx context.Context, begin, end string) (*fred.FiscalResult, error) {
			return c.Fiscal(ctx, request(begin, end))
		},
		macrodata.Fiscal)
}

// USTrade 查询月度名义进出口（Component 为 total、goods 或 services）。
func USTrade(ctx context.Context, query ComponentQuery) (*Result[*fred.TradeResult], error) {
	request := func(begin, end string) *fred.TradeRequest {
		return &fred.TradeRequest{Begin: begin, End: end, Component: query.Component}
	}
	return fredMonthly(ctx, query.Common, "199201", func(begin, end string) error { return request(begin, end).Validate() },
		func(c *fred.Client, ctx context.Context, begin, end string) (*fred.TradeResult, error) {
			return c.Trade(ctx, request(begin, end))
		},
		macrodata.Trade)
}

// USRealTrade 查询季度实际进出口（Component 为 total、goods 或 services）。
func USRealTrade(ctx context.Context, query ComponentQuery) (*Result[*fred.TradeResult], error) {
	begin, end, err := quarters(query.Begin, query.End, query.now().UTC(), "1947Q1", func(begin, end string) error {
		return (&fred.RealTradeRequest{Begin: begin, End: end}).Validate()
	})
	if err != nil {
		return nil, invalid(err)
	}
	request := func(begin, end string) *fred.RealTradeRequest {
		return &fred.RealTradeRequest{Begin: begin, End: end, Component: query.Component}
	}
	return fredFetch(ctx, query.Common, begin, end, func(begin, end string) error { return request(begin, end).Validate() },
		func(c *fred.Client, ctx context.Context, begin, end string) (*fred.TradeResult, error) {
			return c.RealTrade(ctx, request(begin, end))
		},
		macrodata.Trade)
}

// USHousingStarts 查询住宅开工（Component 为 housing-starts）或建筑许可（building-permits）。
func USHousingStarts(ctx context.Context, query ComponentQuery) (*Result[*fred.InvestmentResult], error) {
	earliest := "195901"
	if query.Component == "building-permits" {
		earliest = "196001"
	}
	request := func(begin, end string) *fred.HousingInvestmentRequest {
		return &fred.HousingInvestmentRequest{Begin: begin, End: end, Component: query.Component}
	}
	return fredMonthly(ctx, query.Common, earliest, func(begin, end string) error { return request(begin, end).Validate() },
		func(c *fred.Client, ctx context.Context, begin, end string) (*fred.InvestmentResult, error) {
			return c.HousingInvestment(ctx, request(begin, end))
		},
		macrodata.Investment)
}

// PriceBasisQuery 是设备投资查询；PriceBasis 为 real 或 nominal。
type PriceBasisQuery struct {
	Common
	PriceBasis string
}

// USEquipmentInvestment 查询私人非住宅设备投资（季度）。
func USEquipmentInvestment(ctx context.Context, query PriceBasisQuery) (*Result[*fred.InvestmentResult], error) {
	earliest := "2007Q1"
	if query.PriceBasis == "nominal" {
		earliest = "1947Q1"
	}
	request := func(begin, end string) *fred.EquipmentInvestmentRequest {
		return &fred.EquipmentInvestmentRequest{Begin: begin, End: end, PriceBasis: query.PriceBasis}
	}
	return fredQuarterly(ctx, query.Common, earliest, func(begin, end string) error { return request(begin, end).Validate() },
		func(c *fred.Client, ctx context.Context, begin, end string) (*fred.InvestmentResult, error) {
			return c.EquipmentInvestment(ctx, request(begin, end))
		},
		macrodata.Investment)
}

// USHousing 查询新房与成屋销售（Component 为 all、new-sales 或 existing-sales）。
func USHousing(ctx context.Context, query ComponentQuery) (*Result[*fred.HousingResult], error) {
	request := func(begin, end string) *fred.HousingRequest {
		return &fred.HousingRequest{Begin: begin, End: end, Component: query.Component}
	}
	return fredMonthly(ctx, query.Common, "196301", func(begin, end string) error { return request(begin, end).Validate() },
		func(c *fred.Client, ctx context.Context, begin, end string) (*fred.HousingResult, error) {
			return c.HousingSales(ctx, request(begin, end))
		},
		macrodata.Housing)
}

// USHousePrice 查询 FHFA 全交易房价指数（季度）。
func USHousePrice(ctx context.Context, query Common) (*Result[*fred.HousingResult], error) {
	request := func(begin, end string) *fred.HousePriceRequest {
		return &fred.HousePriceRequest{Begin: begin, End: end}
	}
	return fredQuarterly(ctx, query, "1975Q1", func(begin, end string) error { return request(begin, end).Validate() },
		func(c *fred.Client, ctx context.Context, begin, end string) (*fred.HousingResult, error) {
			return c.HousePrice(ctx, request(begin, end))
		},
		macrodata.Housing)
}

// USEnterprise 查询企业税前利润（Indicator 为 corporate-profits，季度）、商业库存（business-inventories）或制造业新订单（new-orders）。
func USEnterprise(ctx context.Context, query IndicatorQuery) (*Result[*fred.EnterpriseResult], error) {
	metric, ok := map[string]string{"corporate-profits": "profit", "business-inventories": "inventory", "new-orders": "new-orders"}[query.Indicator]
	if !ok {
		return nil, invalid(fmt.Errorf("不支持的企业指标 %q", query.Indicator))
	}
	request := func(begin, end string) *fred.EnterpriseRequest {
		return &fred.EnterpriseRequest{Begin: begin, End: end, Metric: metric}
	}
	validate := func(begin, end string) error { return request(begin, end).Validate() }
	fetch := func(c *fred.Client, ctx context.Context, begin, end string) (*fred.EnterpriseResult, error) {
		return c.Enterprise(ctx, request(begin, end))
	}
	switch metric {
	case "profit":
		return fredQuarterly(ctx, query.Common, "1947Q1", validate, fetch, macrodata.Enterprise)
	case "inventory":
		return fredMonthly(ctx, query.Common, "199201", validate, fetch, macrodata.Enterprise)
	}
	return fredMonthly(ctx, query.Common, "199202", validate, fetch, macrodata.Enterprise)
}

// USCredit 查询商业银行信贷（Indicator 为 bank-credit，月度）、贷款标准（lending-standards，季度）或家庭偿债比率（debt-service，季度）。
func USCredit(ctx context.Context, query IndicatorQuery) (*Result[*fred.CreditResult], error) {
	metric, ok := map[string]string{"bank-credit": "bank", "lending-standards": "standards", "debt-service": "debt-service"}[query.Indicator]
	if !ok {
		return nil, invalid(fmt.Errorf("不支持的信贷指标 %q", query.Indicator))
	}
	request := func(begin, end string) *fred.CreditRequest {
		return &fred.CreditRequest{Begin: begin, End: end, Metric: metric}
	}
	validate := func(begin, end string) error { return request(begin, end).Validate() }
	fetch := func(c *fred.Client, ctx context.Context, begin, end string) (*fred.CreditResult, error) {
		return c.Credit(ctx, request(begin, end))
	}
	switch metric {
	case "bank":
		return fredMonthly(ctx, query.Common, "194701", validate, fetch, macrodata.Credit)
	case "standards":
		return fredQuarterly(ctx, query.Common, "1990Q2", validate, fetch, macrodata.Credit)
	}
	return fredQuarterly(ctx, query.Common, "2005Q1", validate, fetch, macrodata.Credit)
}

// usWeeks 补全周度默认窗口：截至 UTC 今天，开始为截至日期前最近12个周六（不早于19670107）。
func usWeeks(begin, end string, now time.Time) (string, string, error) {
	if end == "" {
		end = now.UTC().Format("20060102")
	}
	if begin == "" {
		date, err := time.Parse("20060102", end)
		if err != nil || len(end) != 8 {
			return "", "", fmt.Errorf("无效截至日期 %q，请使用YYYYMMDD", end)
		}
		days := (int(date.Weekday()) - int(time.Saturday) + 7) % 7
		begin = date.AddDate(0, 0, -days-11*7).Format("20060102")
		if begin < "19670107" {
			begin = "19670107"
		}
	}
	return begin, end, nil
}

// USClaims 查询初请（Indicator 为 initial-claims）或续请（continued-claims）失业金；Begin、End 为 YYYYMMDD。
func USClaims(ctx context.Context, query IndicatorQuery) (*Result[*fred.ClaimsResult], error) {
	begin, end, err := usWeeks(query.Begin, query.End, query.now())
	if err != nil {
		return nil, invalid(err)
	}
	return fredFetch(ctx, query.Common, begin, end,
		func(begin, end string) error {
			return (&fred.ClaimsRequest{Indicator: query.Indicator, Begin: begin, End: end}).Validate()
		},
		func(c *fred.Client, ctx context.Context, begin, end string) (*fred.ClaimsResult, error) {
			return c.Claims(ctx, &fred.ClaimsRequest{Indicator: query.Indicator, Begin: begin, End: end})
		},
		macrodata.Claims)
}

// marketCapGDPQuarters 补全默认窗口：截至 UTC 上一个已结束季度，开始为截至季度前7个季度（不早于 fred.EquityGDPEarliest），并校验区间。
func marketCapGDPQuarters(begin, end string, now time.Time) (string, string, error) {
	lastPeriod := lastQuarter(now.UTC())
	if end == "" {
		end = lastPeriod
	}
	if !quarterPattern.MatchString(end) {
		return "", "", fmt.Errorf("无效季度 %q，请使用YYYYQ1至YYYYQ4", end)
	}
	if begin == "" {
		year, _ := strconv.Atoi(end[:4])
		q := year*4 + int(end[5]-'1') - 7
		begin = fmt.Sprintf("%04dQ%d", q/4, q%4+1)
		if begin < fred.EquityGDPEarliest {
			begin = fred.EquityGDPEarliest
		}
	}
	switch {
	case !quarterPattern.MatchString(begin):
		return "", "", fmt.Errorf("无效季度 %q，请使用YYYYQ1至YYYYQ4", begin)
	case begin > end:
		return "", "", fmt.Errorf("开始季度不能晚于截至季度")
	case begin < fred.EquityGDPEarliest:
		return "", "", fmt.Errorf("最早可查询 %s（名义GDP自1947Q1起，需满四个季度）", fred.EquityGDPEarliest)
	case end > lastPeriod:
		return "", "", fmt.Errorf("截至季度 %s 尚未结束，最晚可查询 %s", end, lastPeriod)
	}
	return begin, end, nil
}

// USMarketCapGDP 计算非金融企业股票市值 / 名义GDP（季度）。
func USMarketCapGDP(ctx context.Context, query Common) (*Result[*marketcapgdp.Result], error) {
	begin, end, err := marketCapGDPQuarters(query.Begin, query.End, query.now())
	if err != nil {
		return nil, invalid(err)
	}
	client, err := query.fredClient()
	if err != nil {
		return nil, err
	}
	data, err := client.EquityGDP(ctx)
	if err != nil {
		return nil, err
	}
	result, err := marketcapgdp.US(data, begin, end)
	if err != nil {
		return nil, err
	}
	return NewResult(result, func() (*macrodata.Dataset, error) { return macrodata.MarketCapGDP(result) }), nil
}
