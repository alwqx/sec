package macrodata

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/alwqx/sec/keqiang"
	"github.com/alwqx/sec/provider/bls"
	"github.com/alwqx/sec/provider/bond"
	"github.com/alwqx/sec/provider/chinabond"
	"github.com/alwqx/sec/provider/fred"
	"github.com/alwqx/sec/provider/nbs"
	"github.com/alwqx/sec/provider/nea"
	"github.com/alwqx/sec/provider/pbc"
	"github.com/stretchr/testify/require"
)

// stripOriginalAndDecode 模拟 desktop/macro.go 删除 original 后的前端反序列化结果。
func stripOriginalAndDecode(t *testing.T, d *Dataset) *Dataset {
	t.Helper()
	raw, err := json.Marshal(d)
	require.NoError(t, err)
	var obj map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &obj))
	delete(obj, "original")
	stripped, err := json.Marshal(obj)
	require.NoError(t, err)
	var out Dataset
	require.NoError(t, json.Unmarshal(stripped, &out))
	require.Empty(t, out.Original)
	return &out
}

func TestAllMacroIndicatorsCarrySeriesAttributionWithoutOriginal(t *testing.T) {
	type indicatorCase struct {
		key             string
		region          string
		build           func(t *testing.T) *Dataset
		wantPublisher   string
		wantDistributor string
		wantCopyright   string
		mixedSeries     bool // 同一数据集内含不同分发渠道、发布机构或说明页
	}

	coreCPISample := func() *bls.CPIResult {
		r := cpiSample()
		r.Indicator = "core-cpi"
		r.Series[0].ID = "CUUR0000SA0L1E"
		r.Series[1].ID = "CUSR0000SA0L1E"
		r.Observations[0].NSA.SeriesID = "CUUR0000SA0L1E"
		r.Observations[0].YoYBase.SeriesID = "CUUR0000SA0L1E"
		r.Observations[0].SA.SeriesID = "CUSR0000SA0L1E"
		r.Observations[0].MoMBase.SeriesID = "CUSR0000SA0L1E"
		return r
	}
	continuedClaimsSample := func() *fred.ClaimsResult {
		r := claimsSample()
		r.Indicator, r.SeriesID = "continued-claims", "CCSA"
		return r
	}
	corePCESample := func() *fred.PCEResult {
		r := pceSample()
		r.Indicator, r.SeriesID = "core-pce", "PCEPILFE"
		return r
	}
	participationSample := func() *bls.LaborForceResult {
		r := laborForceSample()
		r.Indicator, r.SeriesID = "participation", "LNS11300000"
		r.Observations[0].SeriesID = "LNS11300000"
		r.Observations[0].YoYBase.SeriesID = "LNS11300000"
		r.Observations[0].MoMBase.SeriesID = "LNS11300000"
		return r
	}
	weeklyHoursSample := func() *bls.EarningsHoursResult {
		r := earningsSample()
		r.Indicator, r.SeriesID, r.PriceBasis = "weekly-hours", "CES0500000002", "not_applicable"
		r.Observations[0].SeriesID = "CES0500000002"
		r.Observations[0].YoYBase.SeriesID = "CES0500000002"
		r.Observations[0].MoMBase.SeriesID = "CES0500000002"
		return r
	}
	enterpriseMetricSample := func(metric, seriesID, frequency, measurement, period, prev, yoy string) *Dataset {
		r := enterpriseSample()
		r.Metric, r.SeriesID, r.Frequency, r.Measurement = metric, seriesID, frequency, measurement
		r.LevelAnnualized, r.TaxBasis = false, ""
		r.Begin, r.End = period, period
		r.Observations[0].Period = period
		r.Observations[0].PreviousBase.Period = prev
		r.Observations[0].YoYBase.Period = yoy
		d, err := Enterprise(r)
		require.NoError(t, err)
		return d
	}

	cases := []indicatorCase{
		// 26 个中国宏观指标（与 cmd/macro/catalog.go 一一对应，总市值/GDP 在列表末尾）
		{"cn.gdp", "CN", func(t *testing.T) *Dataset { d, err := CNGDP(cnGDPSample()); require.NoError(t, err); return d }, publisherNBS, "", copyrightNBS, false},
		{"cn.industrial", "CN", func(t *testing.T) *Dataset {
			d, err := Industrial([]nbs.IndustrialObservation{industrialItem("202609")}, "202609", "202609")
			require.NoError(t, err)
			return d
		}, publisherNBS, "", copyrightNBS, true},
		{"cn.pmi", "CN", func(t *testing.T) *Dataset {
			d, err := PMI([]nbs.PMIObservation{pmiItem("manufacturing", "headline", value(50.2))}, "manufacturing", "202609", "202609")
			require.NoError(t, err)
			return d
		}, publisherNBS, "", copyrightNBS, false},
		{"cn.nonmanufacturing-pmi", "CN", func(t *testing.T) *Dataset {
			d, err := PMI([]nbs.PMIObservation{pmiItem("nonmanufacturing", "business-activity", value(50.8))}, "nonmanufacturing", "202609", "202609")
			require.NoError(t, err)
			return d
		}, publisherNBS, "", copyrightNBS, false},
		{"cn.cpi", "CN", func(t *testing.T) *Dataset {
			d, err := CNPrices([]nbs.Observation{priceItem("cpi", "居民消费价格指数", "202609", "上年同月=100", "id1", 100.4)}, "cpi", "202609", "202609")
			require.NoError(t, err)
			return d
		}, publisherNBS, "", copyrightNBS, false},
		{"cn.core-cpi", "CN", func(t *testing.T) *Dataset {
			d, err := CNPrices([]nbs.Observation{priceItem("core-cpi", "不包括食品和能源居民消费价格指数", "202609", "上年同月=100", "id2", 100.6)}, "core-cpi", "202609", "202609")
			require.NoError(t, err)
			return d
		}, publisherNBS, "", copyrightNBS, false},
		{"cn.ppi", "CN", func(t *testing.T) *Dataset {
			d, err := CNPrices([]nbs.Observation{priceItem("ppi", "工业生产者出厂价格指数", "202609", "上年同月=100", "id3", 98.2)}, "ppi", "202609", "202609")
			require.NoError(t, err)
			return d
		}, publisherNBS, "", copyrightNBS, false},
		{"cn.unemployment", "CN", func(t *testing.T) *Dataset {
			d, err := Unemployment([]nbs.UnemploymentObservation{unemploymentItem("headline", "urban-surveyed", "not-applicable", "202609", value(5.1))}, "202609", "202609")
			require.NoError(t, err)
			return d
		}, publisherNBS, "", copyrightNBS, false},
		{"cn.retail", "CN", func(t *testing.T) *Dataset {
			d, err := Retail([]nbs.RetailObservation{retailSample("202609")}, "202609", "202609")
			require.NoError(t, err)
			return d
		}, publisherNBS, "", copyrightNBS, false},
		{"cn.rail-freight", "CN", func(t *testing.T) *Dataset {
			d, err := Volume([]nbs.VolumeObservation{volumeSample("rail-freight", "202609")}, "rail-freight", "202609", "202609")
			require.NoError(t, err)
			return d
		}, publisherNBS, "", copyrightNBS, false},
		{"cn.power-generation", "CN", func(t *testing.T) *Dataset {
			d, err := Volume([]nbs.VolumeObservation{volumeSample("power-generation", "202609")}, "power-generation", "202609", "202609")
			require.NoError(t, err)
			return d
		}, publisherNBS, "", copyrightNBS, false},
		{"cn.electricity-consumption", "CN", func(t *testing.T) *Dataset {
			r := neaSampleResult(false)
			r.Begin, r.End = "202610", "202610"
			r.Observations = []nea.ElectricityObservation{r.Observations[2]}
			d, err := ElectricityConsumption(r)
			require.NoError(t, err)
			return d
		}, publisherNEA, "", copyrightNEA, false},
		{"cn.keqiang", "CN", func(t *testing.T) *Dataset {
			d, err := Keqiang(keqiangSample(t, keqiang.PowerConsumption))
			require.NoError(t, err)
			return d
		}, "", "", "", true},
		{"cn.household", "CN", func(t *testing.T) *Dataset {
			d, err := Household(householdSample("2026Q3"))
			require.NoError(t, err)
			return d
		}, publisherNBS, "", copyrightNBS, false},
		{"cn.investment", "CN", func(t *testing.T) *Dataset {
			d, err := CNInvestment(&nbs.InvestmentResult{Sector: "total", Observations: []nbs.InvestmentObservation{investmentItem("total", "", "202609", value(350000), value(3.4))}}, "202609", "202609")
			require.NoError(t, err)
			return d
		}, publisherNBS, "", copyrightNBS, false},
		{"cn.property", "CN", func(t *testing.T) *Dataset {
			d, err := Property(&nbs.PropertyResult{Observations: []nbs.PropertyObservation{propertySample("202609", "sales-area", "since-200509")}}, "202609", "202609")
			require.NoError(t, err)
			return d
		}, publisherNBS, "", copyrightNBS, false},
		{"cn.enterprise", "CN", func(t *testing.T) *Dataset {
			d, err := CNEnterprise(cnEnterpriseSample(), "202601", "202609")
			require.NoError(t, err)
			return d
		}, publisherNBS, "", copyrightNBS, false},
		{"cn.money", "CN", func(t *testing.T) *Dataset {
			d, err := CNMoney([]pbc.MoneySupplyObservation{{Region: "CN", Period: "202501", M1Definition: "revised-2025", M1Balance: value(100), M2Balance: value(300), Source: "https://www.pbc.gov.cn/a.html", FetchedAt: rateFetched}}, "202501", "202501")
			require.NoError(t, err)
			return d
		}, publisherPBC, "", copyrightPBC, false},
		{"cn.financing", "CN", func(t *testing.T) *Dataset {
			d, err := Financing([]pbc.FinancingObservation{financingItem()}, "202609", "202609")
			require.NoError(t, err)
			return d
		}, publisherPBC, "", copyrightPBC, false},
		{"cn.loans", "CN", func(t *testing.T) *Dataset {
			d, err := Loans([]pbc.LoanObservation{loanItem()}, "202609", "202609")
			require.NoError(t, err)
			return d
		}, publisherPBC, "", copyrightPBC, true},
		{"cn.deposits", "CN", func(t *testing.T) *Dataset {
			d, err := Deposits(depositSample())
			require.NoError(t, err)
			return d
		}, publisherPBC, "", copyrightPBC, true},
		{"cn.lpr", "CN", func(t *testing.T) *Dataset {
			d, err := LPR([]pbc.LPRObservation{lprWithPrior(lprItem("202505", "20250520", value(3.0), value(3.5), value(-10), value(-10), "changed"), "20250421", 3.1, 3.6)}, "202505", "202505")
			require.NoError(t, err)
			return d
		}, publisherNIFC, publisherPBC, copyrightLPR, false},
		{"cn.reverse-repo", "CN", func(t *testing.T) *Dataset {
			prev := reverseRepoEvent("20240927", 1.7, 1.5, -20)
			d, err := ReverseRepo(&pbc.ReverseRepoResult{Indicator: "pbc-7-day-reverse-repo-policy-rate", TenorDays: 7, Unit: "%", Begin: "20250101", End: "20251231", PreviousEvent: &prev, Events: []pbc.ReverseRepoEvent{reverseRepoEvent("20250508", 1.5, 1.4, -10)}})
			require.NoError(t, err)
			return d
		}, publisherPBC, "", copyrightPBC, false},
		{"cn.reverse-repo-history", "CN", func(t *testing.T) *Dataset {
			d, err := ReverseRepoHistory(&pbc.ReverseRepoHistoryResult{Indicator: "7-day-reverse-repo-awarded-rate-history", Unit: "%", Currency: "CNY", DateBasis: "publication-date", Begin: "20160101", End: "20161231", Events: []pbc.ReverseRepoHistoryEvent{{PublicationDate: "2016-06-13", PublishedAt: "2016-06-13 10:30", Term: "7天", AwardedRateRaw: "2.25%", RatePercent: 2.25, Publisher: publisherPBCOMO, Host: distributorChinaMoney, SourceURL: "https://www.chinamoney.com.cn/a"}}})
			require.NoError(t, err)
			return d
		}, publisherPBCOMO, distributorChinaMoney, copyrightOMOChinaMoney, false},
		{"cn.rrr", "CN", func(t *testing.T) *Dataset {
			d, err := RRR(&pbc.RRRResult{Indicator: "rmb-reserve-requirement-ratio-adjustments", Currency: "CNY", Unit: "百分点", Begin: "20200101", End: "20201231", Events: []pbc.RRREvent{rrrEvent("中小银行", false, -1, -0.5)}})
			require.NoError(t, err)
			return d
		}, publisherPBC, "", copyrightPBC, false},
		{"cn.treasury", "CN", func(t *testing.T) *Dataset {
			d, err := CNTreasury(&chinabond.GetChinaBondResp{Flag: "0", HeList: []*chinabond.ChinaBondItem{{Date: "2026-10-20", TenYear: "2.10"}}}, "https://yield.chinabond.com.cn/cbweb-czb-web/czb/historyQuery", rateFetched, "20261019", "20261020")
			require.NoError(t, err)
			return d
		}, publisherChinaBond, "", copyrightChinaBond, false},
		{"cn.fiscal", "CN", func(t *testing.T) *Dataset {
			d, err := CNFiscal(cnFiscalSample())
			require.NoError(t, err)
			return d
		}, publisherMOF, "", copyrightMOF, false},
		{"cn.trade", "CN", func(t *testing.T) *Dataset {
			d, err := CNTrade(cnTradeSample())
			require.NoError(t, err)
			return d
		}, publisherCustoms, "", copyrightCustomsViaMOFCOM, true},
		{"cn.services-trade", "CN", func(t *testing.T) *Dataset {
			d, err := CNServices(cnServicesSample())
			require.NoError(t, err)
			return d
		}, publisherMOFCOM, "", copyrightMOFCOM, false},

		// 37 个美国宏观指标（与 cmd/macro/catalog.go 一一对应，总市值/GDP 在列表末尾）
		{"us.gdp", "US", func(t *testing.T) *Dataset { d, err := USGDP(gdpSample()); require.NoError(t, err); return d }, publisherBEA, distributorFRED, copyrightPublicDomain, false},
		{"us.industrial-production", "US", func(t *testing.T) *Dataset {
			d, err := Production(productionSample(false))
			require.NoError(t, err)
			return d
		}, publisherFedBoard, distributorFRED, copyrightPublicDomain, false},
		{"us.capacity-utilization", "US", func(t *testing.T) *Dataset {
			d, err := Production(productionSample(true))
			require.NoError(t, err)
			return d
		}, publisherFedBoard, distributorFRED, copyrightPublicDomain, false},
		{"us.cpi", "US", func(t *testing.T) *Dataset { d, err := CPI(cpiSample()); require.NoError(t, err); return d }, publisherBLS, "", copyrightBLS, false},
		{"us.core-cpi", "US", func(t *testing.T) *Dataset { d, err := CPI(coreCPISample()); require.NoError(t, err); return d }, publisherBLS, "", copyrightBLS, false},
		{"us.pce", "US", func(t *testing.T) *Dataset { d, err := PCE(pceSample()); require.NoError(t, err); return d }, publisherBEA, distributorFRED, copyrightPublicDomain, false},
		{"us.core-pce", "US", func(t *testing.T) *Dataset { d, err := PCE(corePCESample()); require.NoError(t, err); return d }, publisherBEA, distributorFRED, copyrightPublicDomain, false},
		{"us.payrolls", "US", func(t *testing.T) *Dataset { d, err := Payrolls(payrollSample()); require.NoError(t, err); return d }, publisherBLS, "", copyrightBLS, false},
		{"us.unemployment", "US", func(t *testing.T) *Dataset {
			d, err := LaborForce(laborForceSample())
			require.NoError(t, err)
			return d
		}, publisherBLS, "", copyrightBLS, false},
		{"us.participation", "US", func(t *testing.T) *Dataset {
			d, err := LaborForce(participationSample())
			require.NoError(t, err)
			return d
		}, publisherBLS, "", copyrightBLS, false},
		{"us.earnings", "US", func(t *testing.T) *Dataset {
			d, err := EarningsHours(earningsSample())
			require.NoError(t, err)
			return d
		}, publisherBLS, "", copyrightBLS, false},
		{"us.weekly-hours", "US", func(t *testing.T) *Dataset {
			d, err := EarningsHours(weeklyHoursSample())
			require.NoError(t, err)
			return d
		}, publisherBLS, "", copyrightBLS, false},
		{"us.initial-claims", "US", func(t *testing.T) *Dataset { d, err := Claims(claimsSample()); require.NoError(t, err); return d }, publisherDOLETA, distributorFRED, copyrightPublicDomain, false},
		{"us.continued-claims", "US", func(t *testing.T) *Dataset {
			d, err := Claims(continuedClaimsSample())
			require.NoError(t, err)
			return d
		}, publisherDOLETA, distributorFRED, copyrightPublicDomain, false},
		{"us.real-pce", "US", func(t *testing.T) *Dataset { d, err := RealPCE(realPCESample()); require.NoError(t, err); return d }, publisherBEA, distributorFRED, copyrightPublicDomain, false},
		{"us.real-income", "US", func(t *testing.T) *Dataset { d, err := RealIncome(incomeSample()); require.NoError(t, err); return d }, publisherBEA, distributorFRED, copyrightPublicDomain, false},
		{"us.equipment-investment", "US", func(t *testing.T) *Dataset {
			d, err := Investment(investmentSample("real"))
			require.NoError(t, err)
			return d
		}, publisherBEA, distributorFRED, copyrightPublicDomain, false},
		{"us.housing-starts", "US", func(t *testing.T) *Dataset {
			d, err := Investment(investmentSample("housing-starts"))
			require.NoError(t, err)
			return d
		}, publisherCensusHUD, distributorFRED, copyrightPublicDomain, false},
		{"us.housing", "US", func(t *testing.T) *Dataset {
			d, err := Housing(housingSample("all"))
			require.NoError(t, err)
			return d
		}, "", distributorFRED, "", true},
		{"us.house-price", "US", func(t *testing.T) *Dataset {
			d, err := Housing(housingSample("house-price"))
			require.NoError(t, err)
			return d
		}, publisherFHFA, distributorFRED, copyrightPublicDomain, false},
		{"us.corporate-profits", "US", func(t *testing.T) *Dataset {
			d, err := Enterprise(enterpriseSample())
			require.NoError(t, err)
			return d
		}, publisherBEA, distributorFRED, copyrightPublicDomain, false},
		{"us.business-inventories", "US", func(t *testing.T) *Dataset {
			return enterpriseMetricSample("inventory", "BUSINV", "monthly", "month_end_stock", "202601", "202512", "202501")
		}, publisherCensus, distributorFRED, copyrightPublicDomain, false},
		{"us.new-orders", "US", func(t *testing.T) *Dataset {
			return enterpriseMetricSample("new-orders", "AMTMNO", "monthly", "monthly_flow", "202601", "202512", "202501")
		}, publisherCensus, distributorFRED, copyrightPublicDomain, false},
		{"us.money", "US", func(t *testing.T) *Dataset { d, err := USMoney(usSample()); require.NoError(t, err); return d }, publisherFedBoard, distributorFRED, copyrightPublicDomain, false},
		{"us.bank-credit", "US", func(t *testing.T) *Dataset { d, err := Credit(creditSample("bank")); require.NoError(t, err); return d }, publisherFedBoard, distributorFRED, copyrightPublicDomain, false},
		{"us.lending-standards", "US", func(t *testing.T) *Dataset {
			d, err := Credit(creditSample("standards"))
			require.NoError(t, err)
			return d
		}, publisherFedBoard, distributorFRED, copyrightPublicDomain, false},
		{"us.debt-service", "US", func(t *testing.T) *Dataset {
			d, err := Credit(creditSample("debt-service"))
			require.NoError(t, err)
			return d
		}, publisherFedBoard, distributorFRED, copyrightPublicDomain, false},
		{"us.target-rate", "US", func(t *testing.T) *Dataset {
			d, err := TargetRate(targetRateSample())
			require.NoError(t, err)
			return d
		}, publisherFedBoard, "", copyrightPublicDomain, false},
		{"us.effr", "US", func(t *testing.T) *Dataset { d, err := EFFR(effrSample()); require.NoError(t, err); return d }, publisherNYFed, "", copyrightNYFed, false},
		{"us.treasury", "US", func(t *testing.T) *Dataset {
			d, err := USTreasury(&bond.QueryBondResp{Data: []*bond.BondYieldItem{{Date: "2026-01-02", BC10Year: 4.25}}}, rateFetched, "20260101", "20260131")
			require.NoError(t, err)
			return d
		}, publisherUSTreasury, "", copyrightPublicDomain, false},
		{"us.fiscal", "US", func(t *testing.T) *Dataset { d, err := Fiscal(fiscalSample()); require.NoError(t, err); return d }, publisherTreasuryBFS, distributorFRED, copyrightPublicDomain, false},
		{"us.debt", "US", func(t *testing.T) *Dataset { d, err := Debt(debtSample()); require.NoError(t, err); return d }, publisherTreasuryBFS, "", copyrightPublicDomain, false},
		{"us.debt-cash", "US", func(t *testing.T) *Dataset { d, err := DebtCash(cashSample()); require.NoError(t, err); return d }, publisherTreasuryBFS, "", copyrightPublicDomain, false},
		{"us.auctions", "US", func(t *testing.T) *Dataset { d, err := Auctions(auctionSample()); require.NoError(t, err); return d }, publisherTreasuryBFS, "", copyrightPublicDomain, false},
		{"us.trade", "US", func(t *testing.T) *Dataset {
			d, err := Trade(tradeSample(false, "total"))
			require.NoError(t, err)
			return d
		}, publisherCensusBEA, distributorFRED, copyrightPublicDomain, false},
		{"us.real-trade", "US", func(t *testing.T) *Dataset {
			d, err := Trade(tradeSample(true, "total"))
			require.NoError(t, err)
			return d
		}, publisherBEA, distributorFRED, copyrightPublicDomain, false},
		// 总市值/GDP：分子、分母和比值分别署名交易所、统计机构和两者。
		{"cn.market-cap-gdp", "CN", func(t *testing.T) *Dataset {
			d, err := MarketCapGDP(cnMarketCapGDPSample(t))
			require.NoError(t, err)
			return d
		}, "", "", "", true},
		{"us.market-cap-gdp", "US", func(t *testing.T) *Dataset {
			d, err := MarketCapGDP(usMarketCapGDPSample(t))
			require.NoError(t, err)
			return d
		}, "", distributorFRED, copyrightPublicDomain, true},
	}

	require.Len(t, cases, 67, "必须完整覆盖全部 67 个宏观指标（30 CN + 37 US）")
	cnCount, usCount := 0, 0
	seenKeys := map[string]bool{}
	for _, tc := range cases {
		require.False(t, seenKeys[tc.key], "重复指标用例: %s", tc.key)
		seenKeys[tc.key] = true
		if tc.region == "CN" {
			cnCount++
		} else if tc.region == "US" {
			usCount++
		}
		t.Run(tc.key, func(t *testing.T) {
			d := stripOriginalAndDecode(t, tc.build(t))
			require.Equal(t, tc.region, d.Region)
			require.NotEmpty(t, d.Series)
			firstURL := d.Series[0].SourceURL
			for _, s := range d.Series {
				require.NotEmpty(t, s.Publisher, "%s 序列 %s 缺少 publisher", tc.key, s.ID)
				require.True(t, strings.HasPrefix(s.SourceURL, "https://"), "%s 序列 %s source_url 必须为 https 链接: %q", tc.key, s.ID, s.SourceURL)
				require.NotEmpty(t, s.Copyright, "%s 序列 %s 缺少 copyright", tc.key, s.ID)
				if tc.wantPublisher != "" {
					require.Equal(t, tc.wantPublisher, s.Publisher, "%s (%s)", tc.key, s.ID)
				}
				if !tc.mixedSeries {
					require.Equal(t, tc.wantDistributor, s.Distributor, "%s (%s)", tc.key, s.ID)
					require.Equal(t, tc.wantCopyright, s.Copyright, "%s (%s)", tc.key, s.ID)
					require.Equal(t, firstURL, s.SourceURL, "%s (%s)", tc.key, s.ID)
				}
			}
		})
	}
	require.Equal(t, 30, cnCount)
	require.Equal(t, 37, usCount)
}

func TestAttributionSeparatesMixedSeriesAndRejectsDrift(t *testing.T) {
	// 1. 美国住宅销售同时包含新房（Census/HUD 公有领域）与成屋（NAR 专有版权）。
	housing := stripOriginalAndDecode(t, func() *Dataset {
		d, err := Housing(housingSample("all"))
		require.NoError(t, err)
		return d
	}())
	byHousing := seriesByID(housing)
	require.Equal(t, publisherCensusHUD, byHousing["us.housing.new-sales.level"].Publisher)
	require.Equal(t, distributorFRED, byHousing["us.housing.new-sales.level"].Distributor)
	require.Equal(t, copyrightPublicDomain, byHousing["us.housing.new-sales.level"].Copyright)
	require.Equal(t, publisherNAR, byHousing["us.housing.existing-sales.level"].Publisher)
	require.Equal(t, distributorFRED, byHousing["us.housing.existing-sales.level"].Distributor)
	require.Equal(t, copyrightNAR, byHousing["us.housing.existing-sales.level"].Copyright)
	require.Equal(t, copyrightNAR, byHousing["us.housing.existing-sales.yoy_percent"].Copyright, "衍生增速序列同样保留 NAR 版权声明")

	badHousing := housingSample("existing-sales")
	badHousing.Series[0].Copyright = "Public Domain"
	_, err := Housing(badHousing)
	require.Error(t, err, "上游版权声明漂移时必须拒绝静默覆盖")

	// 2. 中国货物贸易区分海关总署（Publisher）与商务部两个托管平台（Distributor）。
	trade := stripOriginalAndDecode(t, func() *Dataset {
		d, err := CNTrade(cnTradeSample())
		require.NoError(t, err)
		return d
	}())
	byTrade := seriesByID(trade)
	require.Equal(t, publisherCustoms, byTrade["cn.goods-trade.cny.total.level"].Publisher)
	require.Equal(t, distributorMOFCOMCIPA, byTrade["cn.goods-trade.cny.total.level"].Distributor)
	require.Equal(t, publisherCustoms, byTrade["cn.goods-trade.usd.total.level"].Publisher)
	require.Equal(t, distributorMOFCOMData, byTrade["cn.goods-trade.usd.total.level"].Distributor)

	// 3. 工业增加值区分发布库与月度发布稿说明页；贷款区分信贷收支表与金融统计报告说明页。
	industrial, err := Industrial([]nbs.IndustrialObservation{industrialItem("202609")}, "202609", "202609")
	require.NoError(t, err)
	byInd := seriesByID(stripOriginalAndDecode(t, industrial))
	require.Equal(t, "https://data.stats.gov.cn/", byInd["cn.industrial.yoy_percent"].SourceURL)
	require.Equal(t, "https://www.stats.gov.cn/sj/zxfb/", byInd["cn.industrial.mom_percent"].SourceURL)

	loans, err := Loans([]pbc.LoanObservation{loanItem()}, "202609", "202609")
	require.NoError(t, err)
	byLoans := seriesByID(stripOriginalAndDecode(t, loans))
	require.Contains(t, byLoans["cn.loans.total.since-202301.level"].SourceURL, "116319")
	require.Contains(t, byLoans["cn.loans.total.since-202301.yoy_percent"].SourceURL, "116225")

	// 4. 逆回购历史校验央行公开市场业务操作室与中国货币网托管归属。
	badOMO := &pbc.ReverseRepoHistoryResult{
		Indicator: "7-day-reverse-repo-awarded-rate-history", Unit: "%", Currency: "CNY", DateBasis: "publication-date",
		Begin: "20160101", End: "20161231",
		Events: []pbc.ReverseRepoHistoryEvent{{PublicationDate: "2016-06-13", PublishedAt: "2016-06-13 10:30", Term: "7天", AwardedRateRaw: "2.25%", RatePercent: 2.25, Publisher: "其他机构", Host: distributorChinaMoney, SourceURL: "https://www.chinamoney.com.cn/a"}},
	}
	_, err = ReverseRepoHistory(badOMO)
	require.Error(t, err)
}
