package valuation

import (
	"math"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

// exportScenarios 覆盖 DCF 和收益率对照的主要分支：三种现金基数、自动/手动增长率、国债折现率（含回退、自动下调永续增长率、不适用）、
// 金融行业、亏损、缺少科目、没有收盘价或总股本。
func exportScenarios() []struct {
	name   string
	r      *Result
	params DCFParams
	in     DCFInputs
} {
	years := []CashFlowYear{
		cashYear("2025", num(5), num(2), num(1), num(6)),
		cashYear("2024", num(4), num(1), num(3), num(5)),
		cashYear("2023", num(3), num(1), num(1), num(2)),
	}
	missing := []CashFlowYear{cashYear("2025", num(5), nil, num(1), num(6)), cashYear("2024", num(4), num(1), nil, num(5))}
	negative := []CashFlowYear{cashYear("2025", num(-3), num(1), num(4), num(-2))}
	treasury := &TreasuryYield{Rate: 1.8, Date: "2026-12-08", Source: "中债国债收益率曲线"}
	low := &TreasuryYield{Rate: 0.8, Date: "2026-12-08", Source: "中债国债收益率曲线"}

	base := func() *Result {
		return &Result{Industry: "白酒Ⅱ", TradeDate: "2026-12-08", Price: 50, MarketCap: 5e9, Shares: 1e8, ProfitTTM: num(5e8),
			PE: Multiple{Current: num(10), Raw: num(10)}, Growth: Growth{Rate: num(22.5), FromYear: "2020", ToYear: "2025"}}
	}
	bank := base()
	bank.Industry = "银行Ⅱ"
	loss := base()
	loss.ProfitTTM, loss.PE = num(-1e8), Multiple{Raw: num(-12.5)}
	noPrice := base()
	noPrice.Price, noPrice.MarketCap = 0, 0
	noShares := base()
	noShares.Shares = 0
	noGrowth := base()
	noGrowth.Growth = Growth{}

	treasuryParams := DefaultDCFParams()
	treasuryParams.WACCMode = WACCTreasury
	explicitTerminal := treasuryParams
	explicitTerminal.TerminalGrowthExplicit = true

	type scenario = struct {
		name   string
		r      *Result
		params DCFParams
		in     DCFInputs
	}
	return []scenario{
		{"owner 自动增长率", base(), DefaultDCFParams(), DCFInputs{CashFlows: years, Treasury: treasury}},
		{"owner 手动增长率", base(), manualParams(BaseOwner), DCFInputs{CashFlows: years}},
		{"fcf", base(), manualParams(BaseFCF), DCFInputs{CashFlows: years}},
		{"profit", base(), manualParams(BaseProfit), DCFInputs{}},
		{"缺少科目", base(), manualParams(BaseOwner), DCFInputs{CashFlows: missing}},
		{"现金为负", base(), manualParams(BaseFCF), DCFInputs{CashFlows: negative, TreasuryNote: "国债收益率获取失败"}},
		{"没有年报", base(), manualParams(BaseOwner), DCFInputs{CashFlowsNote: "年报现金流量表获取失败"}},
		{"国债折现", base(), treasuryParams, DCFInputs{CashFlows: years, Treasury: treasury}},
		{"国债回退", base(), treasuryParams, DCFInputs{CashFlows: years, TreasuryNote: "10 年期国债收益率获取失败"}},
		{"国债过低", base(), treasuryParams, DCFInputs{CashFlows: years, Treasury: low}},
		{"显式永续增长率", base(), explicitTerminal, DCFInputs{CashFlows: years, Treasury: treasury}},
		{"金融行业", bank, DefaultDCFParams(), DCFInputs{CashFlows: years}},
		{"亏损", loss, manualParams(BaseProfit), DCFInputs{CashFlows: years}},
		{"没有收盘价", noPrice, DefaultDCFParams(), DCFInputs{CashFlows: years}},
		{"没有总股本", noShares, DefaultDCFParams(), DCFInputs{CashFlows: years}},
		{"没有历史增长率", noGrowth, DefaultDCFParams(), DCFInputs{CashFlows: years}},
	}
}

// 导出的 ComputeDCF 与内部 computeDCF（Result 路径）结果逐位一致，且不修改调用方的年报数据。
func TestComputeDCFMatchesInternal(t *testing.T) {
	for _, tc := range exportScenarios() {
		t.Run(tc.name, func(t *testing.T) {
			before := slices.Clone(tc.in.CashFlows)
			internal := computeDCF(tc.r, tc.params, tc.in)
			exported := ComputeDCF(DCFSubject{Industry: tc.r.Industry, Price: tc.r.Price, Shares: tc.r.Shares, ProfitTTM: tc.r.ProfitTTM, Growth: tc.r.Growth}, tc.params, tc.in)
			require.Equal(t, internal, exported)
			require.Equal(t, before, tc.in.CashFlows, "不修改调用方的年报数据")
		})
	}
}

// 导出的 ComputeYields 与内部 computeYields（Result 路径）结果逐位一致。
func TestComputeYieldsMatchesInternal(t *testing.T) {
	for _, tc := range exportScenarios() {
		t.Run(tc.name, func(t *testing.T) {
			internal := computeYields(tc.r, tc.in)
			exported := ComputeYields(YieldsSubject{TradeDate: tc.r.TradeDate, Industry: tc.r.Industry, MarketCap: tc.r.MarketCap, PECurrent: tc.r.PE.Current, PERaw: tc.r.PE.Raw}, tc.in)
			require.Equal(t, internal, exported)
		})
	}
}

// 估值主流程（ComputeWith）写入的 DCF、收益率对照与直接调用导出函数一致。
func TestComputeWithUsesExportedFunctions(t *testing.T) {
	in := DCFInputs{
		CashFlows: []CashFlowYear{cashYear("2025", num(8), num(2), num(3), num(9)), cashYear("2024", num(1), num(1), num(1), num(1))},
		Treasury:  &TreasuryYield{Rate: 1.8, Date: "2026-12-07", Source: "中债国债收益率曲线"},
	}
	params := DefaultDCFParams()
	r := ComputeWith(yieldPoints(num(20)), nil, params, in)
	require.Equal(t, ComputeDCF(DCFSubject{Industry: r.Industry, Price: r.Price, Shares: r.Shares, ProfitTTM: r.ProfitTTM, Growth: r.Growth}, params, in), r.DCF)
	require.Equal(t, ComputeYields(YieldsSubject{TradeDate: r.TradeDate, Industry: r.Industry, MarketCap: r.MarketCap, PECurrent: r.PE.Current, PERaw: r.PE.Raw}, in), r.Yields)
}

// ImpliedGrowth 与 DCF 中的反向 DCF 一致，代回折现后每股价值等于收盘价；无解时返回原因。
func TestImpliedGrowthExported(t *testing.T) {
	r := dcfResult()
	params := manualParams(BaseProfit)
	dcf := computeDCF(r, params, DCFInputs{})
	require.True(t, dcf.Applicable)
	got, note := ImpliedGrowth(*dcf.BaseCash, r.Shares, r.Price, params.TerminalGrowth, params.WACC)
	require.Empty(t, note)
	require.Equal(t, dcf.ImpliedGrowth, got)
	require.Equal(t, dcf.ImpliedGrowthNote, note)
	growthPV, terminalPV := discount(*dcf.BaseCash, *got, params.TerminalGrowth, params.WACC)
	require.InDelta(t, r.Price, (growthPV+terminalPV)/r.Shares, 1e-6)

	got, note = ImpliedGrowth(3.5e8, 1e8, 1e6, 3, 8)
	require.Nil(t, got)
	require.Contains(t, note, "仍低于收盘价")
	got, note = ImpliedGrowth(3.5e8, 1e8, 0.01, 3, 8)
	require.Nil(t, got)
	require.Contains(t, note, "仍高于收盘价")
}

// Fill 计算维持性资本支出、所有者收益和自由现金流，与 DCF 逐年科目一致；缺少科目时写入 Note。
func TestCashFlowYearFill(t *testing.T) {
	y := cashYear("2025", num(5), num(2), num(1), num(6))
	y.Fill()
	require.InDelta(t, 1e8, *y.Maintenance, 1e-6, "资本支出低于折旧摊销时取资本支出")
	require.InDelta(t, 6e8, *y.Owner, 1e-6)
	require.InDelta(t, 5e8, *y.FCF, 1e-6)
	require.Empty(t, y.Note)

	y = cashYear("2024", num(4), num(1), num(3), num(5))
	y.Fill()
	require.InDelta(t, 1e8, *y.Maintenance, 1e-6, "资本支出高于折旧摊销时取折旧摊销")
	require.InDelta(t, 4e8, *y.Owner, 1e-6)
	require.InDelta(t, 2e8, *y.FCF, 1e-6)

	y = cashYear("2023", nil, num(1), nil, num(5))
	y.Fill()
	require.Nil(t, y.Maintenance)
	require.Nil(t, y.Owner)
	require.Nil(t, y.FCF)
	require.Equal(t, "缺少归母净利润、资本支出", y.Note)

	years := []CashFlowYear{cashYear("2025", num(5), num(2), num(1), num(6)), cashYear("2024", num(4), nil, num(3), num(5))}
	dcf := computeDCF(dcfResult(), manualParams(BaseOwner), DCFInputs{CashFlows: years})
	for i, year := range years {
		year.Fill()
		require.Equal(t, year, dcf.BaseYears[i])
		if year.Owner != nil {
			require.Equal(t, math.Float64bits(*year.Owner), math.Float64bits(*dcf.BaseYears[i].Owner))
		}
	}
}
