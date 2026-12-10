package valuation

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/alwqx/sec/provider/bond"
	"github.com/alwqx/sec/provider/chinabond"
	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/edgar"
	"github.com/alwqx/sec/provider/sina"
	"github.com/stretchr/testify/require"
)

// cashYear 构造一个财年的科目，单位是亿。
func cashYear(year string, profit, da, capex, ocf *float64) CashFlowYear {
	scale := func(v *float64) *float64 {
		if v == nil {
			return nil
		}
		return num(*v * 1e8)
	}
	return CashFlowYear{Year: year, NetProfit: scale(profit), DA: scale(da), Capex: scale(capex), OCF: scale(ocf)}
}

// dcfResult 是收盘价 50、总股本 1 亿、TTM 归母净利润 5 亿的结果。
func dcfResult() *Result {
	return &Result{Price: 50, Shares: 1e8, ProfitTTM: num(5e8)}
}

func manualParams(base string) DCFParams {
	params := DefaultDCFParams()
	params.Base, params.Growth = base, num(0)
	return params
}

func TestDCFBases(t *testing.T) {
	years := []CashFlowYear{
		// 资本支出低于折旧摊销：维持性资本支出取实际资本支出。
		cashYear("2025", num(5), num(2), num(1), num(6)),
		// 资本支出高于折旧摊销：维持性资本支出取折旧摊销，所有者收益等于净利润。
		cashYear("2024", num(4), num(1), num(3), num(5)),
		cashYear("2023", num(3), num(1), num(1), num(2)),
	}
	in := DCFInputs{CashFlows: years}

	owner := computeDCF(dcfResult(), manualParams(BaseOwner), in)
	require.True(t, owner.Applicable, owner.Note)
	require.Equal(t, BaseOwner, owner.Params.Base)
	require.Contains(t, owner.BaseLabel, "所有者收益")
	require.Len(t, owner.BaseYears, 3)
	require.InDelta(t, 1e8, *owner.BaseYears[0].Maintenance, 1e-6)
	require.InDelta(t, 6e8, *owner.BaseYears[0].Owner, 1e-6)
	require.InDelta(t, 1e8, *owner.BaseYears[1].Maintenance, 1e-6)
	require.InDelta(t, 4e8, *owner.BaseYears[1].Owner, 1e-6)
	require.InDelta(t, 3e8, *owner.BaseYears[2].Owner, 1e-6)
	require.InDelta(t, 6e8, *owner.BaseLatest, 1e-6)
	require.InDelta(t, 13e8/3, *owner.BaseAverage, 1e-6)
	require.InDelta(t, 13e8/3, *owner.BaseCash, 1e-6, "3 年平均作为现金基数")
	require.Equal(t, "2023–2025 年报 3 年平均", owner.BasePeriod)

	fcf := computeDCF(dcfResult(), manualParams(BaseFCF), in)
	require.True(t, fcf.Applicable, fcf.Note)
	require.InDelta(t, 5e8, *fcf.BaseYears[0].FCF, 1e-6)
	require.InDelta(t, 2e8, *fcf.BaseYears[1].FCF, 1e-6)
	require.InDelta(t, 1e8, *fcf.BaseYears[2].FCF, 1e-6)
	require.InDelta(t, 8e8/3, *fcf.BaseCash, 1e-6)

	profit := computeDCF(dcfResult(), manualParams(BaseProfit), in)
	require.True(t, profit.Applicable)
	require.InDelta(t, 3.5e8, *profit.BaseCash, 1e-6, "旧口径：TTM 归母净利润 × 70%")
	require.Equal(t, "最近四个季度（TTM）", profit.BasePeriod)
	require.Empty(t, profit.BaseYears)

	// 零增长时每股价值 = 现金流按 5 年年金加永续期折现。
	growthPV, terminalPV := discount(*owner.BaseCash, 0, 3, 8)
	require.InDelta(t, (growthPV+terminalPV)/1e8, *owner.PerShare, 1e-9)
}

func TestDCFBaseShortHistory(t *testing.T) {
	in := DCFInputs{CashFlows: []CashFlowYear{cashYear("2025", num(5), num(2), num(1), num(6))}}
	dcf := computeDCF(dcfResult(), manualParams(BaseOwner), in)
	require.True(t, dcf.Applicable)
	require.Nil(t, dcf.BaseAverage)
	require.InDelta(t, 6e8, *dcf.BaseCash, 1e-6)
	require.Contains(t, dcf.BasePeriod, "年报不足 3 年")

	// 3 年中有一年缺科目时不取平均，用最近一年。
	in.CashFlows = append(in.CashFlows, cashYear("2024", num(4), nil, num(1), num(5)), cashYear("2023", num(3), num(1), num(1), num(2)))
	dcf = computeDCF(dcfResult(), manualParams(BaseOwner), in)
	require.True(t, dcf.Applicable)
	require.Nil(t, dcf.BaseAverage)
	require.InDelta(t, 6e8, *dcf.BaseCash, 1e-6)
	require.Contains(t, dcf.BasePeriod, "有缺失")
	require.Equal(t, "缺少折旧摊销", dcf.BaseYears[1].Note)
}

func TestDCFBaseNegative(t *testing.T) {
	in := DCFInputs{CashFlows: []CashFlowYear{
		cashYear("2025", num(1), num(1), num(9), num(-1)),
		cashYear("2024", num(1), num(1), num(9), num(-2)),
		cashYear("2023", num(1), num(1), num(9), num(-3)),
	}}
	dcf := computeDCF(dcfResult(), manualParams(BaseFCF), in)
	require.False(t, dcf.Applicable)
	require.Contains(t, dcf.Note, "自由现金流")
	require.Contains(t, dcf.Note, "不大于 0")
	require.Nil(t, dcf.PerShare)
	require.Nil(t, dcf.BaseCash)
	require.Nil(t, dcf.ImpliedGrowth)
	require.Len(t, dcf.BaseYears, 3, "不适用时也列出原始科目")

	// 所有者收益口径下同样的数据为正。
	require.True(t, computeDCF(dcfResult(), manualParams(BaseOwner), in).Applicable)

	loss := &Result{Price: 50, Shares: 1e8, ProfitTTM: num(-1)}
	dcf = computeDCF(loss, manualParams(BaseProfit), DCFInputs{})
	require.False(t, dcf.Applicable)
	require.Contains(t, dcf.Note, "亏损")
}

func TestDCFBaseMissingItems(t *testing.T) {
	noDA := DCFInputs{CashFlows: []CashFlowYear{cashYear("2025", num(5), nil, num(1), num(6))}}
	dcf := computeDCF(dcfResult(), manualParams(BaseOwner), noDA)
	require.False(t, dcf.Applicable)
	require.Contains(t, dcf.Note, "2025 年报缺少折旧摊销")
	// 自由现金流不需要折旧摊销。
	require.True(t, computeDCF(dcfResult(), manualParams(BaseFCF), noDA).Applicable)

	noCapex := DCFInputs{CashFlows: []CashFlowYear{cashYear("2025", num(5), num(2), nil, num(6))}}
	for _, base := range []string{BaseOwner, BaseFCF} {
		dcf = computeDCF(dcfResult(), manualParams(base), noCapex)
		require.False(t, dcf.Applicable, base)
		require.Contains(t, dcf.Note, "缺少资本支出", base)
	}

	dcf = computeDCF(dcfResult(), manualParams(BaseOwner), DCFInputs{CashFlowsNote: "年报现金流量表获取失败"})
	require.False(t, dcf.Applicable)
	require.Contains(t, dcf.Note, "年报现金流量表获取失败")
	require.Contains(t, dcf.Note, "--dcf-base profit")
}

func TestDCFTreasury(t *testing.T) {
	params := manualParams(BaseProfit)
	params.WACCMode, params.TerminalGrowth = WACCTreasury, 2
	yield := &TreasuryYield{Rate: 4.2, Date: "2026-12-08", Source: "美国财政部国债收益率曲线"}
	dcf := computeDCF(dcfResult(), params, DCFInputs{Treasury: yield})
	require.True(t, dcf.Applicable)
	require.Equal(t, 4.2, dcf.Params.WACC)
	require.Equal(t, yield, dcf.Treasury)
	require.Equal(t, "美国财政部国债收益率曲线 10 年期国债收益率（2026-12-08）", dcf.WACCSource)
	growthPV, terminalPV := discount(3.5e8, 0, 2, 4.2)
	require.InDelta(t, (growthPV+terminalPV)/1e8, *dcf.PerShare, 1e-9)

	// 国债收益率缺失时回退为固定折现率并说明。
	dcf = computeDCF(dcfResult(), params, DCFInputs{TreasuryNote: "10 年期国债收益率获取失败"})
	require.True(t, dcf.Applicable)
	require.Equal(t, 8.0, dcf.Params.WACC)
	require.Nil(t, dcf.Treasury)
	require.Equal(t, "10 年期国债收益率获取失败，回退为固定 8%", dcf.WACCSource)

	// 国债收益率低于默认永续增长率 + 1 个百分点且未显式指定永续增长率时，自动下调至不高于国债收益率 − 1 个百分点。
	autoParams := manualParams(BaseProfit)
	autoParams.WACCMode = WACCTreasury
	dcf = computeDCF(dcfResult(), autoParams, DCFInputs{Treasury: &TreasuryYield{Rate: 1.54, Date: "2026-12-08", Source: "中债国债收益率曲线"}})
	require.True(t, dcf.Applicable, dcf.Note)
	require.Equal(t, 1.54, dcf.Params.WACC)
	require.Equal(t, 0.5, dcf.Params.TerminalGrowth)
	require.Contains(t, dcf.TerminalGrowthSource, "自动下调")
	growthPV, terminalPV = discount(3.5e8, 0, 0.5, 1.54)
	require.InDelta(t, (growthPV+terminalPV)/1e8, *dcf.PerShare, 1e-9)

	// 恰好 1 位小数的国债收益率（如 1.8% 和 1.0%）向下取整到 0.1% 不丢精度。
	dcf = computeDCF(dcfResult(), autoParams, DCFInputs{Treasury: &TreasuryYield{Rate: 1.8, Date: "2026-12-08", Source: "中债国债收益率曲线"}})
	require.True(t, dcf.Applicable, dcf.Note)
	require.Equal(t, 0.8, dcf.Params.TerminalGrowth)
	dcf = computeDCF(dcfResult(), autoParams, DCFInputs{Treasury: &TreasuryYield{Rate: 1.0, Date: "2026-12-08", Source: "中债国债收益率曲线"}})
	require.True(t, dcf.Applicable, dcf.Note)
	require.Equal(t, 0.0, dcf.Params.TerminalGrowth)

	// 国债收益率低于 1% 时不适用。
	dcf = computeDCF(dcfResult(), autoParams, DCFInputs{Treasury: &TreasuryYield{Rate: 0.8, Date: "2026-12-08", Source: "中债国债收益率曲线"}})
	require.False(t, dcf.Applicable)
	require.Contains(t, dcf.Note, "低于 1%")

	// 显式指定永续增长率且国债收益率不比它高 1 个百分点时不适用。
	params.TerminalGrowth, params.TerminalGrowthExplicit = 3, true
	dcf = computeDCF(dcfResult(), params, DCFInputs{Treasury: &TreasuryYield{Rate: 1.8, Date: "2026-12-08", Source: "中债国债收益率曲线"}})
	require.False(t, dcf.Applicable)
	require.Contains(t, dcf.Note, "1.80%")
	require.Contains(t, dcf.Note, "--terminal-growth")
	require.Equal(t, 1.8, dcf.Params.WACC)

	// 手动修改了非默认的永续增长率时也不自动下调。
	nonDefault := manualParams(BaseProfit)
	nonDefault.WACCMode, nonDefault.TerminalGrowth = WACCTreasury, 2
	dcf = computeDCF(dcfResult(), nonDefault, DCFInputs{Treasury: &TreasuryYield{Rate: 1.8, Date: "2026-12-08", Source: "中债国债收益率曲线"}})
	require.False(t, dcf.Applicable)
	require.Contains(t, dcf.Note, "1.80%")

	fixed := computeDCF(dcfResult(), manualParams(BaseProfit), DCFInputs{Treasury: yield})
	require.Equal(t, 8.0, fixed.Params.WACC, "固定折现率时不用国债收益率")
	require.Equal(t, "固定 8%", fixed.WACCSource)
	require.Nil(t, fixed.Treasury)
}

func TestImpliedGrowth(t *testing.T) {
	for _, price := range []float64{20, 50, 120} {
		r := dcfResult()
		r.Price = price
		dcf := computeDCF(r, manualParams(BaseProfit), DCFInputs{})
		require.NotNil(t, dcf.ImpliedGrowth, dcf.ImpliedGrowthNote)
		// 代回 DCF 后每股价值等于收盘价。
		growthPV, terminalPV := discount(*dcf.BaseCash, *dcf.ImpliedGrowth, 3, 8)
		require.InDelta(t, price, (growthPV+terminalPV)/r.Shares, 1e-6)
	}

	r := dcfResult()
	r.Price = 0.01
	dcf := computeDCF(r, manualParams(BaseProfit), DCFInputs{})
	require.Nil(t, dcf.ImpliedGrowth)
	require.Contains(t, dcf.ImpliedGrowthNote, "仍高于收盘价")

	r.Price = 1e6
	dcf = computeDCF(r, manualParams(BaseProfit), DCFInputs{})
	require.Nil(t, dcf.ImpliedGrowth)
	require.Contains(t, dcf.ImpliedGrowthNote, "仍低于收盘价")

	r.Price = 0
	dcf = computeDCF(r, manualParams(BaseProfit), DCFInputs{})
	require.True(t, dcf.Applicable)
	require.Nil(t, dcf.ImpliedGrowth)
	require.Contains(t, dcf.ImpliedGrowthNote, "没有收盘价")
}

func TestValidateBaseAndTreasury(t *testing.T) {
	for _, base := range DCFBases {
		params := DefaultDCFParams()
		params.Base = base
		require.NoError(t, params.Validate())
	}
	params := DefaultDCFParams()
	params.Base = ""
	require.NoError(t, params.Validate(), "空口径按 owner")
	require.Equal(t, BaseOwner, params.CashBase())
	params.WACCMode = WACCTreasury
	require.NoError(t, params.Validate())
	params.TerminalGrowth = 7.5
	require.ErrorContains(t, params.Validate(), "回退的折现率")
}

func TestAShareCashFlows(t *testing.T) {
	income := map[string]map[string]any{
		"2025-12-31": {"PARENT_NETPROFIT": 862e8},
		"2024-12-31": {"PARENT_NETPROFIT": 747e8},
	}
	cash := map[string]map[string]any{
		"2025-12-31": {"NETCASH_OPERATE": 924e8, "CONSTRUCT_LONG_ASSET": 46e8, "FA_IR_DEPR": 17e8, "OILGAS_BIOLOGY_DEPR": 17e8, "IA_AMORTIZE": 2e8, "LPE_AMORTIZE": 0.2e8, "USERIGHT_ASSET_AMORTIZE": 1e8},
		// 固定资产折旧只在 OILGAS_BIOLOGY_DEPR 中；没有摊销科目。
		"2024-12-31": {"NETCASH_OPERATE": 666e8, "CONSTRUCT_LONG_ASSET": 26e8, "OILGAS_BIOLOGY_DEPR": 16e8},
		"2023-12-31": {"NETCASH_OPERATE": 1e8},
	}
	years := aShareCashFlows([]string{"2023-12-31", "2025-12-31", "2024-12-31"}, income, cash)
	require.Len(t, years, 3)
	require.Equal(t, []string{"2025", "2024", "2023"}, []string{years[0].Year, years[1].Year, years[2].Year})
	require.InDelta(t, 19.2e8, *years[0].DA, 1e-3, "不含使用权资产折旧")
	require.InDelta(t, 46e8, *years[0].Capex, 1e-3)
	require.InDelta(t, 924e8, *years[0].OCF, 1e-3)
	require.InDelta(t, 862e8, *years[0].NetProfit, 1e-3)
	require.InDelta(t, 16e8, *years[1].DA, 1e-3)
	require.Nil(t, years[2].DA)
	require.Nil(t, years[2].Capex)
	require.Nil(t, years[2].NetProfit)
}

func TestLatestTreasury(t *testing.T) {
	cn, err := latestChinaBond10Y([]*chinabond.ChinaBondItem{
		nil,
		{Date: "2026-12-09", TenYear: "NaN"},
		{Date: "2026-12-08", TenYear: "Inf"},
		{Date: "2026-12-07", TenYear: ""},
		{Date: "2026-12-05", TenYear: "1.83"},
		{Date: "2026-12-04", TenYear: "1.85"},
	})
	require.NoError(t, err)
	require.Equal(t, TreasuryYield{Rate: 1.83, Date: "2026-12-05", Source: "中债国债收益率曲线"}, *cn)
	_, err = latestChinaBond10Y(nil)
	require.Error(t, err)

	us, err := latestUS10Y([]*bond.BondYieldItem{
		{Date: "2026-12-04", BC10Year: 4.1, MissingTenors: map[string]bool{}},
		{Date: "2026-12-05", BC10Year: 4.2, MissingTenors: map[string]bool{}},
		{Date: "2026-12-07", BC10Year: math.NaN(), MissingTenors: map[string]bool{}},
		{Date: "2026-12-08", MissingTenors: map[string]bool{"10y": true}},
	})
	require.NoError(t, err)
	require.Equal(t, TreasuryYield{Rate: 4.2, Date: "2026-12-05", Source: "美国财政部国债收益率曲线"}, *us)
	_, err = latestUS10Y([]*bond.BondYieldItem{{Date: "2026-12-08", MissingTenors: map[string]bool{"10y": true}}})
	require.Error(t, err)
}

func TestUSCashFlows(t *testing.T) {
	income := []edgar.Period{
		{End: "2025-09-27", FiscalYear: 2025, Values: map[string]*float64{"net_income": num(112)}},
		{End: "2024-09-28", FiscalYear: 2024, Values: map[string]*float64{"net_income": num(94)}},
		{End: "2023-09-30", FiscalYear: 2023, Values: map[string]*float64{"net_income": num(97)}},
		{End: "2022-09-24", FiscalYear: 2022, Values: map[string]*float64{"net_income": num(100)}},
	}
	cash := map[string]edgar.Period{
		"2025-09-27": {Values: map[string]*float64{"depreciation": num(11), "capex": num(13), "operating_cash_flow": num(111)}},
		"2024-09-28": {Values: map[string]*float64{"capex": num(9), "operating_cash_flow": num(118)}},
	}
	years := usCashFlows(income, cash)
	require.Len(t, years, 3)
	require.Equal(t, "2025", years[0].Year)
	require.Equal(t, 11.0, *years[0].DA)
	require.Nil(t, years[1].DA)
	require.Nil(t, years[2].OCF)
	require.Equal(t, 97.0, *years[2].NetProfit)
}

// Analyze 总是读取年报现金流和国债收益率（收益率对照要用）；读取失败时只影响 DCF 和收益率对照。
func TestAnalyzeDCFInputs(t *testing.T) {
	origHistory, origReports, origPlans, origSina, origCash, origTreasury := getValuationHistory, getPerformanceReports, getDividendPlans, querySinaDividends, getAShareCashFlows, getTreasury10Y
	t.Cleanup(func() {
		getValuationHistory, getPerformanceReports, getDividendPlans, querySinaDividends, getAShareCashFlows, getTreasury10Y = origHistory, origReports, origPlans, origSina, origCash, origTreasury
	})
	getValuationHistory = func(context.Context, string) ([]*eastmoney.ValuationPoint, error) {
		return []*eastmoney.ValuationPoint{{Date: "2026-10-30", Name: "测试", Board: "银行Ⅱ", Close: 50, MarketCap: 5e9, Shares: 1e8, PE: num(10), PB: num(2), PS: num(5)}}, nil
	}
	getPerformanceReports = func(context.Context, string) ([]*eastmoney.PerformanceReport, error) { return nil, nil }
	getDividendPlans = func(context.Context, string) ([]*eastmoney.DividendPlan, error) { return nil, nil }
	querySinaDividends = func(context.Context, string) ([]sina.Dividend, error) { return nil, nil }
	cashCalls, treasuryCalls := 0, 0
	getAShareCashFlows = func(_ context.Context, code string, kind eastmoney.CompanyType) ([]CashFlowYear, error) {
		require.Equal(t, eastmoney.CompanyBank, kind, "按行业判断报表格式")
		cashCalls++
		require.Equal(t, "SZ000001", code)
		return []CashFlowYear{cashYear("2025", num(5), num(2), num(1), num(6))}, nil
	}
	getTreasury10Y = func(_ context.Context, market string, _ time.Time) (*TreasuryYield, error) {
		treasuryCalls++
		require.Equal(t, marketCN, market)
		return nil, errors.New("boom")
	}

	r, err := Analyze(context.Background(), "SZ000001", DefaultDCFParams())
	require.NoError(t, err)
	require.True(t, r.DCF.Applicable, r.DCF.Note)
	require.InDelta(t, 6e8, *r.DCF.BaseCash, 1e-6)
	require.Equal(t, 1, cashCalls)
	require.Equal(t, 1, treasuryCalls, "收益率对照总是读取国债收益率")
	require.Equal(t, "固定 8%", r.DCF.WACCSource, "固定折现率时不用国债收益率")
	require.Nil(t, r.Yields.Treasury)
	require.Contains(t, r.Yields.TreasuryNote, "获取失败")
	require.InDelta(t, 6e8/5e9*100, *r.Yields.OwnerYield, 1e-9)

	params := profitParams()
	params.WACCMode = WACCTreasury
	r, err = Analyze(context.Background(), "SZ000001", params)
	require.NoError(t, err)
	require.Equal(t, 2, cashCalls, "profit 口径也读取现金流量表，用于所有者收益率")
	require.Equal(t, 2, treasuryCalls)
	require.True(t, r.DCF.Applicable)
	require.Contains(t, r.DCF.WACCSource, "获取失败，回退为固定 8%")
}
