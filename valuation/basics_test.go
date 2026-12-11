package valuation

import (
	"context"
	"testing"

	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/stretchr/testify/require"
)

func TestAShareFiscalDividend(t *testing.T) {
	plans := []*eastmoney.DividendPlan{
		// 2025 年报方案已公告未除息：按公告金额计入。
		{ReportDate: "2025-12-31", Progress: "股东大会决议通过", CashPerTen: 20},
		// 2025 中期分红已除息，之后 10 送 10，按当前股本摊薄一半。
		{ReportDate: "2025-06-30", ExDate: "2025-09-01", Progress: "实施分配", CashPerTen: 10},
		{ReportDate: "2024-12-31", ExDate: "2025-10-01", Progress: "实施分配", StockPerTen: 10},
		{ReportDate: "2024-06-30", ExDate: "2024-09-01", Progress: "实施分配", CashPerTen: 5},
	}
	d, note := aShareFiscalDividend(plans, "2025", "2026-03-31")
	require.Empty(t, note)
	require.True(t, d.Pending)
	require.InDelta(t, 0.5+2, d.PerShare, 1e-12)
	require.Equal(t, "含已公告、尚未除息的分红方案", d.Note)

	// 已作废的方案不计入。
	withRejected := append([]*eastmoney.DividendPlan{{ReportDate: "2025-12-31", Progress: "股东大会未通过", CashPerTen: 30}}, plans...)
	d, _ = aShareFiscalDividend(withRejected, "2025", "2026-03-31")
	require.InDelta(t, 0.5+2, d.PerShare, 1e-12)
	d, _ = aShareFiscalDividend([]*eastmoney.DividendPlan{{ReportDate: "2025-12-31", Progress: "停止实施", CashPerTen: 30}}, "2025", "2026-03-31")
	require.Zero(t, d.PerShare)
	require.Contains(t, d.Note, "按未分红计 0")

	// 只有中期分红、没有年报方案：只计入中期并说明。
	d, _ = aShareFiscalDividend(plans[1:], "2025", "2026-03-31")
	require.False(t, d.Pending)
	require.InDelta(t, 0.5, d.PerShare, 1e-12)
	require.Contains(t, d.Note, "没有查到 2025 年报的分配方案")

	// 没有任何记录：按 0 计并说明，不是 nil。
	d, _ = aShareFiscalDividend(plans, "2023", "2026-03-31")
	require.Zero(t, d.PerShare)
	require.Contains(t, d.Note, "按未分红计 0")

	// 年报决议不分配：有记录，金额为 0。
	d, _ = aShareFiscalDividend([]*eastmoney.DividendPlan{{ReportDate: "2025-12-31", Progress: "董事会决议通过"}}, "2025", "2026-04-30")
	require.Zero(t, d.PerShare)
	require.Empty(t, d.Note)
}

func TestUSAndHKFiscalDividend(t *testing.T) {
	r := &Result{Dividends: &Dividends{FiscalYear: "2026", PerShare: 1.08}}
	d, note := usFiscalDividend(r, "2026")
	require.Empty(t, note)
	require.Equal(t, 1.08, d.PerShare)
	d, note = usFiscalDividend(r, "2025")
	require.Nil(t, d)
	require.Contains(t, note, "不一致")
	d, _ = usFiscalDividend(&Result{DividendsNote: "SEC 数据中没有现金股息记录，可能不分红"}, "2026")
	require.Zero(t, d.PerShare)
	require.Contains(t, d.Note, "按未分红计 0")

	hk := &Result{Dividends: &Dividends{Years: []DividendYear{{Year: "2025", PerShare: 1.2}, {Year: "2024", PerShare: 4}},
		Pending: []PendingDividend{{Report: "2025", PerShare: ptr(3.3)}}}}
	d, _ = hkFiscalDividend(hk, "2025")
	require.True(t, d.Pending)
	require.InDelta(t, 4.5, d.PerShare, 1e-12)
	d, _ = hkFiscalDividend(hk, "2023")
	require.Zero(t, d.PerShare)
	// 以人民币宣派、还没有港元金额的待除净分红：不能按 0 计，也不能漏计。
	rmb := &Result{Dividends: &Dividends{Years: []DividendYear{{Year: "2025", PerShare: 1.2}},
		Pending: []PendingDividend{{Report: "2025", Plan: "每股派人民币0.2元"}}}}
	d, note = hkFiscalDividend(rmb, "2025")
	require.Nil(t, d)
	require.Equal(t, "2025 财年有已宣派但尚未确定港元金额的现金分红（每股派人民币0.2元）", note)
	d, note = hkFiscalDividend(&Result{DividendsNote: "分红数据获取失败，规则汇总未计入股息率"}, "2025")
	require.Nil(t, d)
	require.Contains(t, note, "获取失败")
}

func TestAnalyzeBasics(t *testing.T) {
	prevLatest, prevReports, prevPlans, prevCash := getLatestValuation, getPerformanceReports, getDividendPlans, getAShareCashFlows
	t.Cleanup(func() {
		getLatestValuation, getPerformanceReports, getDividendPlans, getAShareCashFlows = prevLatest, prevReports, prevPlans, prevCash
	})
	getLatestValuation = func(_ context.Context, code string, days int) ([]*eastmoney.ValuationPoint, error) {
		require.Equal(t, basicsValuationDays, days)
		return []*eastmoney.ValuationPoint{{Date: "2026-12-10", Name: "贵州茅台", Board: "白酒", Close: 1500, MarketCap: 1.5e12, Shares: 1e9, PE: ptr(20)}}, nil
	}
	getPerformanceReports = func(context.Context, string) ([]*eastmoney.PerformanceReport, error) {
		return []*eastmoney.PerformanceReport{
			{Date: "2026-09-30", Profit: ptr(6e10)},
			{Date: "2025-12-31", Profit: ptr(8e10)},
		}, nil
	}
	getDividendPlans = func(context.Context, string) ([]*eastmoney.DividendPlan, error) {
		return []*eastmoney.DividendPlan{{ReportDate: "2025-12-31", ExDate: "2026-06-20", Progress: "实施分配", CashPerTen: 500}}, nil
	}
	getAShareCashFlows = func(context.Context, string, eastmoney.CompanyType) ([]CashFlowYear, error) {
		return []CashFlowYear{
			{Year: "2025", NetProfit: ptr(8e10), DA: ptr(2e9), Capex: ptr(5e9), OCF: ptr(9e10)},
			{Year: "2024", NetProfit: ptr(7e10), DA: ptr(2e9), Capex: ptr(1e9), OCF: ptr(8e10)},
		}, nil
	}
	b, err := AnalyzeBasics(context.Background(), "sh600519")
	require.NoError(t, err)
	require.Equal(t, "SH600519", b.Code)
	require.Equal(t, "CNY", b.Currency)
	require.Equal(t, 1e9, b.Shares)
	require.Equal(t, &ProfitPeriod{FiscalYear: "2025", ReportEnd: "2025-12-31", Profit: 8e10}, b.Annual)
	require.Equal(t, "2026-09-30", b.TTM.ReportEnd)
	require.InDelta(t, 1.5e12/20, b.TTM.Profit, 1e-3, "TTM 与 sec valuation 一样由 PE TTM 反推")
	require.Equal(t, 50.0, b.Dividend.PerShare)
	require.Len(t, b.OwnerYears, 2)
	require.InDelta(t, 8e10, *b.OwnerYears[0].Owner, 1e-3)
	require.InDelta(t, 7e10+2e9-1e9, *b.OwnerYears[1].Owner, 1e-3)

	getLatestValuation = func(context.Context, string, int) ([]*eastmoney.ValuationPoint, error) { return nil, nil }
	_, err = AnalyzeBasics(context.Background(), "SH600519")
	require.ErrorIs(t, err, ErrNoData)
}

func TestBasicsFromResult(t *testing.T) {
	b := basicsFromResult(&Result{Code: "$AAPL", Currency: "USD", Price: 200, Shares: 1.5e10,
		Annuals:   []Annual{{Year: "2026", End: "2026-09-26", Profit: ptr(1.2e11)}},
		ProfitTTM: ptr(1.25e11), ProfitTTMEnd: "2026-12-27"})
	require.Equal(t, "2026-09-26", b.Annual.ReportEnd)
	require.Equal(t, "2026", b.TTM.FiscalYear)
	require.Empty(t, b.TTMNote)

	b = basicsFromResult(&Result{Annuals: []Annual{{Year: "2025"}}, PE: Multiple{Note: "金融机构不适用"}})
	require.Nil(t, b.Annual)
	require.Equal(t, "2025 年报缺少归母净利润", b.AnnualNote)
	require.Nil(t, b.TTM)
	require.Equal(t, "PE(TTM) 金融机构不适用", b.TTMNote)
}
