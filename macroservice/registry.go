package macroservice

import (
	"context"
	"fmt"

	"github.com/alwqx/sec/keqiang"
	"github.com/alwqx/sec/provider/bls"
	"github.com/alwqx/sec/provider/fiscaldata"
	"github.com/alwqx/sec/provider/fred"
	"github.com/alwqx/sec/provider/macrodata"
	"github.com/alwqx/sec/provider/mof"
	"github.com/alwqx/sec/provider/mofcom"
	"github.com/alwqx/sec/provider/nbs"
	"github.com/alwqx/sec/provider/nea"
	"github.com/alwqx/sec/provider/pbc"
)

// datasetOf 把类型化函数适配为 Dataset 的分发函数。
func datasetOf[T any](fetch func(context.Context, Query) (*Result[T], error)) datasetFunc {
	return func(ctx context.Context, query Query) (*macrodata.Dataset, error) {
		result, err := fetch(ctx, query)
		if err != nil {
			return nil, err
		}
		return result.Dataset()
	}
}

// option 返回选项取值，未指定时使用命令 flag 的默认值。
func (q Query) option(name, fallback string) string {
	if value := q.Options[name]; value != "" {
		return value
	}
	return fallback
}

// switchOption 读取开关选项：未提供或空值为 false，"true" 为 true，其他取值报参数错误。
func (q Query) switchOption(name string) (bool, error) {
	switch value := q.Options[name]; value {
	case "":
		return false, nil
	case "true":
		return true, nil
	default:
		return false, invalid(fmt.Errorf("选项 %s 的取值 %q 无效", name, value))
	}
}

// indicator 登记一个按命令名区分的指标（如 cpi、core-cpi 共用 CNPrices）。
func indicator[T any](command string, fetch func(context.Context, IndicatorQuery) (*Result[T], error)) entry {
	return entry{fetch: datasetOf(func(ctx context.Context, q Query) (*Result[T], error) {
		return fetch(ctx, IndicatorQuery{Common: q.Common, Indicator: command})
	})}
}

// common 登记一个只有通用查询参数的指标。
func common[T any](fetch func(context.Context, Common) (*Result[T], error)) entry {
	return entry{fetch: datasetOf(func(ctx context.Context, q Query) (*Result[T], error) { return fetch(ctx, q.Common) })}
}

// component 登记一个带 --component 选项的指标。
func component[T any](fallback string, fetch func(context.Context, ComponentQuery) (*Result[T], error)) entry {
	return entry{options: []string{"component"}, fetch: datasetOf(func(ctx context.Context, q Query) (*Result[T], error) {
		return fetch(ctx, ComponentQuery{Common: q.Common, Component: q.option("component", fallback)})
	})}
}

// registry 登记全部宏观指标：键与 catalog.go 的指标清单一致，options 与清单中的选项 flag 一致；开关选项取值为 "true"，用 switchOption 校验。
var registry = map[key]entry{
	{"cn", "gdp"}:                  common(CNGDP),
	{"cn", "industrial"}:           common(CNIndustrial),
	{"cn", "pmi"}:                  indicator("pmi", CNPMI),
	{"cn", "nonmanufacturing-pmi"}: indicator("nonmanufacturing-pmi", CNPMI),
	{"cn", "rail-freight"}:         indicator("rail-freight", CNVolume),
	{"cn", "power-generation"}:     indicator("power-generation", CNVolume),
	{"cn", "electricity-consumption"}: {options: []string{"sectors"}, fetch: datasetOf(func(ctx context.Context, q Query) (*Result[*nea.ElectricityResult], error) {
		sectors, err := q.switchOption("sectors")
		if err != nil {
			return nil, err
		}
		return CNElectricity(ctx, ElectricityQuery{Common: q.Common, Sectors: sectors})
	})},
	{"cn", "keqiang"}: {options: []string{"power-proxy"}, fetch: datasetOf(func(ctx context.Context, q Query) (*Result[*keqiang.Result], error) {
		return CNKeqiang(ctx, KeqiangQuery{Common: q.Common, PowerProxy: q.option("power-proxy", keqiang.PowerConsumption)})
	})},
	{"cn", "cpi"}:      indicator("cpi", CNPrices),
	{"cn", "core-cpi"}: indicator("core-cpi", CNPrices),
	{"cn", "ppi"}:      indicator("ppi", CNPrices),
	{"cn", "unemployment"}: {options: []string{"age-groups"}, fetch: datasetOf(func(ctx context.Context, q Query) (*Result[[]nbs.UnemploymentObservation], error) {
		ageGroups, err := q.switchOption("age-groups")
		if err != nil {
			return nil, err
		}
		return CNUnemployment(ctx, UnemploymentQuery{Common: q.Common, AgeGroups: ageGroups})
	})},
	{"cn", "retail"}:    common(CNRetail),
	{"cn", "household"}: common(CNHousehold),
	{"cn", "investment"}: {options: []string{"sector"}, fetch: datasetOf(func(ctx context.Context, q Query) (*Result[*nbs.InvestmentResult], error) {
		return CNInvestment(ctx, InvestmentQuery{Common: q.Common, Sector: q.option("sector", "total")})
	})},
	{"cn", "property"}: {options: []string{"component"}, fetch: datasetOf(func(ctx context.Context, q Query) (*Result[*nbs.PropertyResult], error) {
		return CNProperty(ctx, PropertyQuery{Common: q.Common, Component: q.option("component", "all")})
	})},
	{"cn", "enterprise"}: {options: []string{"metric"}, fetch: datasetOf(func(ctx context.Context, q Query) (*Result[*nbs.EnterpriseResult], error) {
		return CNEnterprise(ctx, EnterpriseQuery{Common: q.Common, Metric: q.option("metric", "all")})
	})},
	{"cn", "money"}:     common(CNMoney),
	{"cn", "financing"}: common(CNFinancing),
	{"cn", "loans"}:     common(CNLoans),
	{"cn", "deposits"}:  common(CNDeposits),
	{"cn", "lpr"}: {fetch: datasetOf(func(ctx context.Context, q Query) (*Result[[]pbc.LPRObservation], error) {
		return CNLPR(ctx, CNLPRQuery{Common: q.Common})
	})},
	{"cn", "reverse-repo"}:         common(CNReverseRepo),
	{"cn", "reverse-repo-history"}: common(CNReverseRepoHistory),
	{"cn", "rrr"}:                  common(CNRRR),
	{"cn", "treasury"}:             common(CNTreasury),
	{"cn", "fiscal"}: {options: []string{"budget"}, fetch: datasetOf(func(ctx context.Context, q Query) (*Result[*mof.FiscalResult], error) {
		return CNFiscal(ctx, FiscalQuery{Common: q.Common, Budget: q.option("budget", "all")})
	})},
	{"cn", "trade"}: {options: []string{"partners-currency"}, fetch: datasetOf(func(ctx context.Context, q Query) (*Result[*mofcom.TradeResult], error) {
		return CNTrade(ctx, TradeQuery{Common: q.Common, PartnersCurrency: q.option("partners-currency", "usd")})
	})},
	{"cn", "services-trade"}: common(CNServicesTrade),
	{"cn", "market-cap-gdp"}: common(CNMarketCapGDP),

	{"us", "gdp"}: {fetch: datasetOf(func(ctx context.Context, q Query) (*Result[*fred.GDPResult], error) {
		return USGDP(ctx, USGDPQuery{Common: q.Common})
	})},
	{"us", "industrial-production"}: production("industrial-production"),
	{"us", "capacity-utilization"}:  production("capacity-utilization"),
	{"us", "cpi"}:                   indicator("cpi", USCPI),
	{"us", "core-cpi"}:              indicator("core-cpi", USCPI),
	{"us", "pce"}:                   indicator("pce", USPCE),
	{"us", "core-pce"}:              indicator("core-pce", USPCE),
	{"us", "payrolls"}: {fetch: datasetOf(func(ctx context.Context, q Query) (*Result[*bls.PayrollResult], error) {
		return USPayrolls(ctx, PayrollsQuery{Common: q.Common})
	})},
	{"us", "unemployment"}:     indicator("unemployment", USLaborForce),
	{"us", "participation"}:    indicator("participation", USLaborForce),
	{"us", "earnings"}:         indicator("earnings", USEarningsHours),
	{"us", "weekly-hours"}:     indicator("weekly-hours", USEarningsHours),
	{"us", "initial-claims"}:   indicator("initial-claims", USClaims),
	{"us", "continued-claims"}: indicator("continued-claims", USClaims),
	{"us", "real-pce"}:         component("total", USRealPCE),
	{"us", "real-income"}:      common(USRealIncome),
	{"us", "equipment-investment"}: {options: []string{"price-basis"}, fetch: datasetOf(func(ctx context.Context, q Query) (*Result[*fred.InvestmentResult], error) {
		return USEquipmentInvestment(ctx, PriceBasisQuery{Common: q.Common, PriceBasis: q.option("price-basis", "real")})
	})},
	{"us", "housing-starts"}:       component("housing-starts", USHousingStarts),
	{"us", "housing"}:              component("all", USHousing),
	{"us", "house-price"}:          common(USHousePrice),
	{"us", "corporate-profits"}:    indicator("corporate-profits", USEnterprise),
	{"us", "business-inventories"}: indicator("business-inventories", USEnterprise),
	{"us", "new-orders"}:           indicator("new-orders", USEnterprise),
	{"us", "money"}:                common(USMoney),
	{"us", "bank-credit"}:          indicator("bank-credit", USCredit),
	{"us", "lending-standards"}:    indicator("lending-standards", USCredit),
	{"us", "debt-service"}:         indicator("debt-service", USCredit),
	{"us", "target-rate"}:          common(USTargetRate),
	{"us", "effr"}:                 common(USEFFR),
	{"us", "treasury"}:             common(USTreasury),
	{"us", "fiscal"}:               common(USFiscal),
	{"us", "debt"}:                 common(USDebt),
	{"us", "debt-cash"}:            common(USDebtCash),
	{"us", "auctions"}: {options: []string{"date-basis"}, fetch: datasetOf(func(ctx context.Context, q Query) (*Result[*fiscaldata.AuctionsResult], error) {
		return USAuctions(ctx, AuctionsQuery{Common: q.Common, DateBasis: q.option("date-basis", "issue")})
	})},
	{"us", "trade"}:          component("total", USTrade),
	{"us", "real-trade"}:     component("total", USRealTrade),
	{"us", "market-cap-gdp"}: common(USMarketCapGDP),
}

func production(command string) entry {
	return entry{options: []string{"sector"}, fetch: datasetOf(func(ctx context.Context, q Query) (*Result[*fred.ProductionResult], error) {
		return USProduction(ctx, USProductionQuery{Common: q.Common, Indicator: command, Sector: q.option("sector", "total")})
	})}
}
