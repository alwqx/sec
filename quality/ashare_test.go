package quality

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/sina"
	"github.com/stretchr/testify/require"
)

// fakeA 替换 AnalyzeA 的上游：2021–2025 五个年报，股本 5 亿元、面值 0.5 元（10 亿股）。
type fakeA struct {
	kind       eastmoney.CompanyType
	reportsErr error
	plansErr   error
	closesErr  error
	sinaErr    error
	plans      []*eastmoney.DividendPlan // 不为 nil 时替换默认的分红方案
	// capital 按财年末替换股本（元），latestShares 替换估值历史里的总股数（用于核对面值），buybacks 是回购方案。
	capital      map[string]float64
	latestShares float64
	buybacks     []*eastmoney.Buyback
	buybacksErr  error
}

func (f fakeA) install(t *testing.T) {
	saved := []any{companyTypeOf, statementDates, getStatements, getPerformanceReports, getDividendPlans, getValuationHistory, getMonthlyCloses, querySinaDividends, getBuybacks}
	t.Cleanup(func() {
		getBuybacks = saved[8].(func(context.Context, string) ([]*eastmoney.Buyback, error))
		companyTypeOf = saved[0].(func(context.Context, string) (eastmoney.CompanyType, error))
		statementDates = saved[1].(func(context.Context, string, eastmoney.CompanyType, bool) ([]string, error))
		getStatements = saved[2].(func(context.Context, string, eastmoney.CompanyType, eastmoney.Statement, bool, []string) (map[string]map[string]any, error))
		getPerformanceReports = saved[3].(func(context.Context, string) ([]*eastmoney.PerformanceReport, error))
		getDividendPlans = saved[4].(func(context.Context, string) ([]*eastmoney.DividendPlan, error))
		getValuationHistory = saved[5].(func(context.Context, string) ([]*eastmoney.ValuationPoint, error))
		getMonthlyCloses = saved[6].(func(context.Context, string, string) ([]closePoint, error))
		querySinaDividends = saved[7].(func(context.Context, string) ([]sina.Dividend, error))
	})
	companyTypeOf = func(context.Context, string) (eastmoney.CompanyType, error) { return f.kind, nil }
	statementDates = func(_ context.Context, _ string, _ eastmoney.CompanyType, annual bool) ([]string, error) {
		require.True(t, annual)
		return []string{"2025-12-31", "2024-12-31", "2023-12-31", "2022-12-31", "2021-12-31"}, nil
	}
	getStatements = func(_ context.Context, _ string, _ eastmoney.CompanyType, statement eastmoney.Statement, _ bool, dates []string) (map[string]map[string]any, error) {
		rows := map[string]map[string]any{}
		for i, date := range dates {
			profit := 100e8 - float64(i)*10e8 // 2025 年 100 亿，逐年减 10 亿
			switch statement {
			case eastmoney.StatementIncome:
				rows[date] = map[string]any{"TOTAL_OPERATE_INCOME": profit * 4, "OPERATE_INCOME": profit * 4, "OPERATE_COST": profit * 2,
					"NETPROFIT": profit, "PARENT_NETPROFIT": profit, "DEDUCT_PARENT_NETPROFIT": profit * 0.9, "BUSINESS_MANAGE_EXPENSE": profit}
			case eastmoney.StatementBalance:
				rows[date] = map[string]any{"TOTAL_ASSETS": profit * 10, "TOTAL_LIABILITIES": profit * 5, "TOTAL_EQUITY": profit * 5,
					"TOTAL_PARENT_EQUITY": profit * 5, "SHARE_CAPITAL": 5e8, "SHORT_LOAN": 10e8, "LONG_LOAN": 20e8}
				if v, ok := f.capital[date]; ok {
					rows[date]["SHARE_CAPITAL"] = v
				}
			case eastmoney.StatementCash:
				rows[date] = map[string]any{"NETCASH_OPERATE": profit * 1.1, "CONSTRUCT_LONG_ASSET": profit * 0.2}
			}
		}
		return rows, nil
	}
	getPerformanceReports = func(context.Context, string) ([]*eastmoney.PerformanceReport, error) {
		if f.reportsErr != nil {
			return nil, f.reportsErr
		}
		reports := []*eastmoney.PerformanceReport{{Date: "2025-09-30", ROE: ptr(15)}}
		for y := 2025; y >= 2021; y-- {
			reports = append(reports, &eastmoney.PerformanceReport{Date: fmt.Sprintf("%d-12-31", y), ROE: ptr(float64(y - 2000))})
		}
		return reports, nil
	}
	getDividendPlans = func(context.Context, string) ([]*eastmoney.DividendPlan, error) {
		if f.plansErr != nil {
			return nil, f.plansErr
		}
		if f.plans != nil {
			return f.plans, nil
		}
		return []*eastmoney.DividendPlan{
			{ReportDate: "2025-12-31", Progress: "股东大会决议通过", CashPerTen: 20},
			{ReportDate: "2025-06-30", ExDate: "2025-09-10", Progress: "实施分配", CashPerTen: 5},
			{ReportDate: "2024-12-31", ExDate: "2025-06-10", Progress: "实施分配", CashPerTen: 20},
			{ReportDate: "2023-12-31", ExDate: "2024-06-10", Progress: "实施分配", CashPerTen: 20},
			{ReportDate: "2022-12-31", ExDate: "2023-06-10", Progress: "停止实施", CashPerTen: 50},
			{ReportDate: "2021-12-31", ExDate: "2022-06-10", Progress: "实施分配", CashPerTen: 10},
		}, nil
	}
	getValuationHistory = func(context.Context, string) ([]*eastmoney.ValuationPoint, error) {
		shares := 10e8
		if f.latestShares > 0 {
			shares = f.latestShares
		}
		return []*eastmoney.ValuationPoint{{Date: "2025-12-31", Name: "测试股份", Board: "白酒", Shares: shares}}, nil
	}
	getBuybacks = func(context.Context, string) ([]*eastmoney.Buyback, error) { return f.buybacks, f.buybacksErr }
	getMonthlyCloses = func(_ context.Context, _ string, begin string) ([]closePoint, error) {
		require.Equal(t, "20211201", begin)
		if f.closesErr != nil {
			return nil, f.closesErr
		}
		return []closePoint{{"2021-12-31", 50}, {"2022-12-30", 60}, {"2023-12-29", 70}, {"2024-12-31", 80}, {"2025-11-28", 85}, {"2025-12-31", 90}}, nil
	}
	querySinaDividends = func(context.Context, string) ([]sina.Dividend, error) {
		if f.sinaErr != nil {
			return nil, f.sinaErr
		}
		// 2023-12-20 的特别分红东方财富没有，归入 2023 财年。
		return []sina.Dividend{{DividendedDate: "2025-06-10", Bonus: 20}, {DividendedDate: "2023-12-20", Bonus: 10}}, nil
	}
}

func TestAnalyzeA(t *testing.T) {
	fakeA{kind: eastmoney.CompanyGeneral}.install(t)
	r, err := AnalyzeA(context.Background(), "sh600000")
	require.NoError(t, err)
	require.Equal(t, "SH600000", r.Code)
	require.Equal(t, "测试股份", r.Name)
	require.Equal(t, "白酒", r.Industry)
	require.False(t, r.Financial)
	require.True(t, r.Short)
	require.Len(t, r.Years, 5)

	byYear := map[string]Year{}
	for _, y := range r.Years {
		byYear[y.Year] = y
	}
	y := byYear["2025"]
	require.InDelta(t, 25, *y.ROE, 1e-9) // 年报的 ROE，不用三季报
	require.Equal(t, "reported", y.ROESource)
	require.InDelta(t, 50, *y.GrossMargin, 1e-9)
	require.InDelta(t, 30e8, *y.InterestDebt, 1e-6)
	require.InDelta(t, 20e8, *y.Capex, 1e-6)
	// 面值 0.5 元：10 亿股。2025 年度每 10 股 20 元 + 中期 5 元 = 每股 2.5 元。
	require.InDelta(t, 25e8, *y.Dividends, 1e-6)
	require.InDelta(t, 90*10e8, *y.MarketCap, 1e-3)
	require.Equal(t, "2025-12-31", y.MarketCapDate)
	// 新浪 2025-06-10 的记录和东方财富 2024 年度方案同一天除息，不重复计入。
	require.InDelta(t, 20e8, *byYear["2024"].Dividends, 1e-6)
	// 停止实施的方案不计；2023 年加上新浪的特别分红。
	require.InDelta(t, 0, *byYear["2022"].Dividends, 1e-9)
	require.InDelta(t, 30e8, *byYear["2023"].Dividends, 1e-6)

	require.Contains(t, fmt.Sprint(r.Notes), "每股面值 0.5 元")
	require.Contains(t, fmt.Sprint(r.Notes), "2023-12-20")
	require.True(t, r.Retention.Applicable)
	require.Equal(t, "2021", r.Retention.BaseYear)
	require.Equal(t, "2021-12-31", r.Retention.StartDate)
}

func TestAnalyzeAPartialFailures(t *testing.T) {
	fakeA{kind: eastmoney.CompanyBank, reportsErr: errors.New("boom"), plansErr: errors.New("boom"), closesErr: errors.New("boom"), sinaErr: errors.New("boom"),
		buybacksErr: errors.New("boom")}.install(t)
	r, err := AnalyzeA(context.Background(), "SH601398")
	require.NoError(t, err)
	require.True(t, r.Financial)
	require.Equal(t, "bank", r.CompanyType)
	y := r.Years[len(r.Years)-1]
	// 业绩报表失败时 ROE 用平均归母股东权益计算：100 ÷ 平均（450、500）。
	require.Equal(t, "computed", y.ROESource)
	require.InDelta(t, 100.0/475*100, *y.ROE, 1e-9)
	require.Nil(t, y.InterestDebt)
	require.Nil(t, y.Dividends)
	require.Nil(t, y.MarketCap)
	require.False(t, r.Retention.Applicable)
	notes := fmt.Sprint(r.Notes)
	require.Contains(t, notes, "业绩报表获取失败")
	require.Contains(t, notes, "分红送转记录获取失败")
	require.Contains(t, notes, "月线获取失败")
	shareNotes := fmt.Sprint(r.Shares.Notes)
	require.Contains(t, shareNotes, "回购记录获取失败")
	require.Contains(t, shareNotes, "没有按送转调整")
	for _, y := range r.Shares.Years {
		require.Nil(t, y.Buyback)
	}
}

// 股本变化按送转调整：2023 年度每 10 股送转 5 股，2024-06-10 除权；2025 年回购注销 4%。
func TestAnalyzeAShares(t *testing.T) {
	fakeA{kind: eastmoney.CompanyGeneral, latestShares: 14.4e8,
		capital: map[string]float64{"2024-12-31": 7.5e8, "2025-12-31": 7.2e8},
		plans: []*eastmoney.DividendPlan{
			{ReportDate: "2025-12-31", Progress: "股东大会决议通过", CashPerTen: 10},
			{ReportDate: "2024-12-31", ExDate: "2025-06-10", Progress: "实施分配", CashPerTen: 10},
			{ReportDate: "2023-12-31", ExDate: "2024-06-10", Progress: "实施分配", CashPerTen: 10, StockPerTen: 5},
			{ReportDate: "2022-12-31", ExDate: "2023-06-10", Progress: "停止实施", StockPerTen: 10}, // 停止实施的送转不调整
			{ReportDate: "2019-12-31", ExDate: "2020-06-10", Progress: "实施分配", StockPerTen: 2},  // 面板之前的送转不影响
		},
		buybacks: []*eastmoney.Buyback{
			{NoticeDate: "2026-01-10", StartDate: "2026-01-15", UpdateDate: "2026-02-28", Progress: "004", Amount: ptr(5e8), Shares: ptr(0.05e8), Objective: "用于股权激励"},
			{NoticeDate: "2025-03-01", StartDate: "2025-03-10", FinishDate: "2025-11-30", UpdateDate: "2025-12-05", Progress: "006", Amount: ptr(48e8), Shares: ptr(0.6e8), Objective: "回购股份将用于注销并减少注册资本"},
			{NoticeDate: "2025-12-20", Progress: "001", Objective: "维护公司价值"},
			{NoticeDate: "2019-03-01", FinishDate: "2019-12-01", Progress: "006", Amount: ptr(1e8), Shares: ptr(0.01e8)},
		}}.install(t)
	r, err := AnalyzeA(context.Background(), "SH600000")
	require.NoError(t, err)
	s := r.Shares
	require.Len(t, s.Years, 5)
	byYear := map[string]ShareYear{}
	for _, y := range s.Years {
		byYear[y.Year] = y
	}
	require.InDelta(t, 10e8, *byYear["2023"].Shares, 1e-3)
	require.InDelta(t, 1.5, *byYear["2023"].Factor, 1e-9)
	require.InDelta(t, 15e8, *byYear["2023"].Adjusted, 1e-3)
	require.InDelta(t, 1, *byYear["2024"].Factor, 1e-9)
	require.InDelta(t, 0, *byYear["2024"].Change, 1e-9, "送转后的股数可比，不算稀释")
	require.Equal(t, "flat", byYear["2024"].Direction)
	require.InDelta(t, -4, *byYear["2025"].Change, 1e-9)
	require.Equal(t, []string{"2025"}, s.Shrunk)
	require.Empty(t, s.Diluted)
	require.Equal(t, "2021", s.FromYear)
	require.InDelta(t, -4, *s.Change, 1e-9)
	require.Len(t, s.Events, 1)
	require.Equal(t, ShareEvent{Date: "2024-06-10", Kind: "bonus", Ratio: 1.5, Detail: "2023 财年方案每 10 股送转 5 股"}, s.Events[0])

	// 回购：完成的方案按完成日与最新进展日中较早的一天归属 2025 年；实施中的方案归属 2026 年，不在面板里；面板之前的方案不列出。
	require.InDelta(t, 48e8, *byYear["2025"].Buyback, 1e-3)
	require.InDelta(t, 80, *byYear["2025"].BuybackPrice, 1e-9)
	require.InDelta(t, 0, *byYear["2024"].Buyback, 1e-9)
	require.Nil(t, byYear["2024"].BuybackPrice)
	require.Equal(t, []string{"2025"}, s.BuybackYears)
	require.Len(t, s.Programs, 3)
	require.Equal(t, "2025-11-30", s.Programs[0].Date)
	require.Equal(t, "2025", s.Programs[0].FiscalYear)
	require.Equal(t, "注销", s.Programs[0].Purpose)
	require.Equal(t, "董事会预案", s.Programs[1].Status)
	require.Nil(t, s.Programs[1].Amount)
	require.Equal(t, "", s.Programs[1].FiscalYear)
	require.Equal(t, "2026", s.Programs[2].FiscalYear)
	require.Equal(t, "股权激励或员工持股", s.Programs[2].Purpose)
	// 5 年都有正的 PE、PB，可以计算分位。
	require.NotNil(t, byYear["2025"].PEPercentile)
	require.Contains(t, s.BuybackRule, "2025 年 PE 分位")
}

// 停止实施但已部分回购的方案按已回购部分计入，归属日取期限截止日与最新进展日中较早的一天，避免后期用途变更刷新进展日导致跨年错归；
// 未实际回购的停止实施及否决/提议方案只列状态不计金额。
func TestApplyBuybacksStoppedAndStatuses(t *testing.T) {
	years := []Year{
		{Year: "2021", End: "2021-12-31"},
		{Year: "2022", End: "2022-12-31"},
		{Year: "2023", End: "2023-12-31"},
		{Year: "2024", End: "2024-12-31"},
		{Year: "2025", End: "2025-12-31"},
	}
	list := []*eastmoney.Buyback{
		// 提前终止且已部分回购：UpdateDate 早于 EndDate，取 UpdateDate（2021）。
		{NoticeDate: "2021-01-10", StartDate: "2021-01-15", EndDate: "2022-01-15", UpdateDate: "2021-06-20", Progress: "005", Amount: ptr(2e8), Shares: ptr(0.04e8), Objective: "用于注销"},
		// 终止多年后变更库存股用途刷新了 UpdateDate：EndDate 早于 UpdateDate，取 EndDate（2023），不误归 2025。
		{NoticeDate: "2022-05-07", StartDate: "2022-05-24", EndDate: "2023-05-24", UpdateDate: "2025-11-08", Progress: "005", Amount: ptr(1.2e8), Shares: ptr(0.03e8), Objective: "用于股权激励"},
		// 停止实施但未实际回购：不计金额。
		{NoticeDate: "2023-02-01", StartDate: "2023-02-10", EndDate: "2024-02-10", UpdateDate: "2023-08-01", Progress: "005"},
		// 否决与提议状态：只列可读状态，不计金额。
		{NoticeDate: "2024-03-01", UpdateDate: "2024-03-15", Progress: "003"},
		{NoticeDate: "2024-04-01", UpdateDate: "2024-04-01", Progress: "007"},
		{NoticeDate: "2024-05-01", UpdateDate: "2024-05-20", Progress: "008"},
	}
	var in Input
	applyBuybacks(years, list, nil, &in)

	byYear := map[string]Year{}
	for _, y := range years {
		byYear[y.Year] = y
	}
	require.InDelta(t, 2e8, *byYear["2021"].Buyback, 1e-3)
	require.InDelta(t, 50, *byYear["2021"].BuybackPrice, 1e-9)
	require.InDelta(t, 0, *byYear["2022"].Buyback, 1e-9)
	require.InDelta(t, 1.2e8, *byYear["2023"].Buyback, 1e-3)
	require.InDelta(t, 40, *byYear["2023"].BuybackPrice, 1e-9)
	require.InDelta(t, 0, *byYear["2024"].Buyback, 1e-9)
	require.InDelta(t, 0, *byYear["2025"].Buyback, 1e-9)

	require.Len(t, in.Programs, 6)
	require.Equal(t, "停止实施", in.Programs[0].Status)
	require.Equal(t, "2021-06-20", in.Programs[0].Date)
	require.Equal(t, "2021", in.Programs[0].FiscalYear)
	require.Equal(t, "停止实施", in.Programs[1].Status)
	require.Equal(t, "2023-05-24", in.Programs[1].Date)
	require.Equal(t, "2023", in.Programs[1].FiscalYear)
	require.Equal(t, "停止实施", in.Programs[2].Status)
	require.Nil(t, in.Programs[2].Amount)
	require.Equal(t, "", in.Programs[2].FiscalYear)
	require.Equal(t, "股东大会否决", in.Programs[3].Status)
	require.Equal(t, "股东提议", in.Programs[4].Status)
	require.Equal(t, "董事会否决", in.Programs[5].Status)
}

func TestAnalyzeAUnsupported(t *testing.T) {
	saved := companyTypeOf
	t.Cleanup(func() { companyTypeOf = saved })
	companyTypeOf = func(context.Context, string) (eastmoney.CompanyType, error) { return 0, eastmoney.ErrUnsupportedCode }
	_, err := AnalyzeA(context.Background(), "HK00700")
	require.ErrorIs(t, err, ErrNoData)
	_, err = Analyze(context.Background(), "hk00700", nil)
	require.ErrorIs(t, err, ErrUnsupported)
}

func TestSinaFiscalYear(t *testing.T) {
	require.Equal(t, "2024", sinaFiscalYear("2025-06-26"))
	require.Equal(t, "2024", sinaFiscalYear("2025-01-24"))
	require.Equal(t, "2025", sinaFiscalYear("2025-12-19"))
	require.Equal(t, "2025", sinaFiscalYear("2025-09-01"))
}

// 最新财年的方案还没有决议或还没有披露时，最新年份的分红为 nil，留存检验截至上一年。
func TestAnalyzeALatestDividendUndecided(t *testing.T) {
	history := []*eastmoney.DividendPlan{
		{ReportDate: "2024-12-31", ExDate: "2025-06-10", Progress: "实施分配", CashPerTen: 20},
		{ReportDate: "2023-12-31", ExDate: "2024-06-10", Progress: "实施分配", CashPerTen: 20},
		{ReportDate: "2022-12-31", ExDate: "2023-06-10", Progress: "实施分配", CashPerTen: 20},
		{ReportDate: "2021-12-31", ExDate: "2022-06-10", Progress: "实施分配", CashPerTen: 10},
	}
	for name, latest := range map[string][]*eastmoney.DividendPlan{
		"预案未决议": {{ReportDate: "2025-12-31", Progress: "预案", CashPerTen: 25}},
		"方案未披露": nil,
	} {
		t.Run(name, func(t *testing.T) {
			fakeA{kind: eastmoney.CompanyGeneral, plans: append(latest, history...)}.install(t)
			setNow(t, "2026-03-31")
			r, err := AnalyzeA(context.Background(), "SH600000")
			require.NoError(t, err)
			last := r.Years[len(r.Years)-1]
			require.Equal(t, "2025", last.Year)
			require.Nil(t, last.Dividends)
			require.Nil(t, last.Retained)
			require.InDelta(t, 20e8, *r.Years[len(r.Years)-2].Dividends, 1e-6)
			require.Contains(t, fmt.Sprint(r.Notes), "2025 财年")
			ret := r.Retention
			require.True(t, ret.Applicable)
			require.Equal(t, "2024", ret.ToYear)
			require.Equal(t, "2024-12-31", ret.EndDate)
			require.Contains(t, ret.Note, "检验截至 2024 年")
		})
	}
}

// 停止实施的最新方案不算未决议：没有分红就是 0。
func TestAnalyzeALatestDividendRejected(t *testing.T) {
	fakeA{kind: eastmoney.CompanyGeneral, plans: []*eastmoney.DividendPlan{
		{ReportDate: "2025-12-31", Progress: "停止实施", CashPerTen: 25},
		{ReportDate: "2024-12-31", ExDate: "2025-06-10", Progress: "实施分配", CashPerTen: 20},
	}}.install(t)
	r, err := AnalyzeA(context.Background(), "SH600000")
	require.NoError(t, err)
	require.InDelta(t, 0, *r.Years[len(r.Years)-1].Dividends, 1e-9)
}

func setNow(t *testing.T, date string) {
	saved := now
	t.Cleanup(func() { now = saved })
	day, err := time.Parse(time.DateOnly, date)
	require.NoError(t, err)
	now = func() time.Time { return day }
}

// 过了次年 4 月 30 日还没有年度方案：公司不分红，按 0 计。
func TestAnalyzeALatestDividendNone(t *testing.T) {
	fakeA{kind: eastmoney.CompanyGeneral, plans: []*eastmoney.DividendPlan{
		{ReportDate: "2024-12-31", ExDate: "2025-06-10", Progress: "实施分配", CashPerTen: 20},
	}}.install(t)
	setNow(t, "2026-05-01")
	r, err := AnalyzeA(context.Background(), "SH600000")
	require.NoError(t, err)
	require.InDelta(t, 0, *r.Years[len(r.Years)-1].Dividends, 1e-9)
	require.Equal(t, "2025", r.Retention.ToYear)
}
