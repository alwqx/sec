package qualityref

import (
	"errors"
	"fmt"
	"testing"

	"github.com/alwqx/sec/quality"
	"github.com/alwqx/sec/types"
	"github.com/alwqx/sec/watchlist"
	"github.com/stretchr/testify/require"
)

func fptr(v float64) *float64 { return &v }

func sampleYear(year int, roe, profit, dividend, cap, shares, buyback float64) quality.Year {
	y := quality.Year{
		Year:            fmt.Sprint(year),
		End:             fmt.Sprintf("%d-12-31", year),
		ROE:             fptr(roe),
		ROESource:       "reported",
		Revenue:         fptr(profit * 4),
		NetProfit:       fptr(profit),
		ParentNetProfit: fptr(profit),
		DeductNetProfit: fptr(profit * 0.95),
		TotalAssets:     fptr(profit * 8),
		TotalEquity:     fptr(profit * 5),
		ParentEquity:    fptr(profit * 5),
		GrossMargin:     fptr(75),
		NetMargin:       fptr(35),
		OperatingCash:   fptr(profit * 1.15),
		Capex:           fptr(profit * 0.12),
		InterestDebt:    fptr(profit * 0.2),
		Dividends:       fptr(dividend),
		MarketCap:       fptr(cap),
		MarketCapDate:   fmt.Sprintf("%d-12-31", year),
		Shares:          fptr(shares),
		SharesDate:      fmt.Sprintf("%d-12-31", year),
		ShareFactor:     fptr(1),
		Buyback:         fptr(buyback),
	}
	return y
}

func findViewItem(t *testing.T, view *watchlist.ChecklistView, id string) watchlist.ChecklistViewItem {
	t.Helper()
	for _, item := range view.Items {
		if item.ID == id {
			return item
		}
	}
	t.Fatalf("missing checklist item %s", id)
	return watchlist.ChecklistViewItem{}
}

func findMetric(t *testing.T, ref *watchlist.ChecklistReference, key string) watchlist.ChecklistMetric {
	t.Helper()
	require.NotNil(t, ref)
	for _, m := range ref.Metrics {
		if m.Key == key {
			return m
		}
	}
	t.Fatalf("missing metric %s", key)
	return watchlist.ChecklistMetric{}
}

func TestAttachGeneralCompanyNeverAutoChecks(t *testing.T) {
	var years []quality.Year
	for i := 0; i <= 10; i++ {
		years = append(years, sampleYear(2015+i, 22+float64(i%3), 100+float64(i*10), 40, 1000+float64(i*200), 1000-float64(i*5), 10))
	}
	res := quality.Compute(quality.Input{
		Code:     "SH600519",
		Name:     "贵州茅台",
		Market:   "cn",
		Currency: "CNY",
		Source:   "东方财富年报",
		Years:    years,
	})

	item := watchlist.Item{
		Code:         "600519",
		ExCode:       "SH600519",
		Name:         "贵州茅台",
		SecurityType: types.SecurityTypeStock,
		Checklist:    []watchlist.ChecklistState{{ID: "business_circle", Checked: true}},
	}
	view := watchlist.BuildChecklistView(item)
	Attach(view, item, res, nil)

	require.NotNil(t, view.QualitySupported)
	require.True(t, *view.QualitySupported)
	require.False(t, view.QualityShort)
	require.Equal(t, "2016", view.QualityFromYear)
	require.Equal(t, "2025", view.QualityToYear)
	require.Equal(t, 1, view.CheckedCount, "挂载质量参考指标绝不能自动改变用户的勾选结果")
	require.Contains(t, view.Disclaimer, quality.Disclaimer)

	roeItem := findViewItem(t, view, "fin_roe")
	require.False(t, roeItem.Checked)
	require.NotNil(t, roeItem.Reference)
	require.Contains(t, roeItem.Reference.Summary, "ROE > 15%")
	require.InDelta(t, 10, *findMetric(t, roeItem.Reference, "roe_above_15_years").Value, 1e-9)

	retItem := findViewItem(t, view, "fin_retention")
	require.NotNil(t, retItem.Reference)
	require.NotNil(t, findMetric(t, retItem.Reference, "per_dollar").Value)
	require.NotNil(t, findMetric(t, retItem.Reference, "incremental_roe").Value)

	allocItem := findViewItem(t, view, "mgmt_allocation")
	require.NotNil(t, allocItem.Reference)
	require.Negative(t, *findMetric(t, allocItem.Reference, "shares_cagr").Value)
}

func TestAttachFinancialAndShortHistoryUsesNilNotZero(t *testing.T) {
	// 仅 3 年银行年报：金融企业不计毛利率、现金含量、资本支出与有息负债，且样本不足 10 年、留存检验不足 4 年。
	var years []quality.Year
	for i := 0; i < 3; i++ {
		y := sampleYear(2022+i, 15, 500, 150, 4000, 200, 0)
		y.CostIncomeRatio = fptr(30.5)
		y.DeductNetProfit = nil
		years = append(years, y)
	}
	res := quality.Compute(quality.Input{
		Code:      "SH600036",
		Name:      "招商银行",
		Market:    "cn",
		Currency:  "CNY",
		Financial: true,
		Years:     years,
	})

	item := watchlist.Item{Code: "600036", ExCode: "SH600036", Name: "招商银行", SecurityType: types.SecurityTypeStock}
	view := watchlist.BuildChecklistView(item)
	Attach(view, item, res, nil)

	require.True(t, *view.QualitySupported)
	require.True(t, view.QualityShort)
	require.Contains(t, view.QualityNote, "样本不足")

	margins := findViewItem(t, view, "fin_margins")
	gm := findMetric(t, margins.Reference, "gross_margin_mean")
	require.Nil(t, gm.Value, "金融企业毛利率必须是 nil 而非 0")
	require.Contains(t, gm.Note, "金融企业")
	cir := findMetric(t, margins.Reference, "cost_income_ratio_mean")
	require.NotNil(t, cir.Value)
	require.InDelta(t, 30.5, *cir.Value, 1e-9)

	moat := findViewItem(t, view, "business_moat")
	require.Nil(t, findMetric(t, moat.Reference, "capex_to_profit").Value)
	require.NotEmpty(t, findMetric(t, moat.Reference, "capex_to_profit").Note)
	require.Nil(t, findMetric(t, moat.Reference, "debt_to_profit_latest").Value)

	cash := findViewItem(t, view, "fin_owner_earnings")
	require.Nil(t, findMetric(t, cash.Reference, "cash_to_profit").Value)
	require.NotEmpty(t, findMetric(t, cash.Reference, "cash_to_profit").Note)

	ret := findViewItem(t, view, "fin_retention")
	require.Nil(t, findMetric(t, ret.Reference, "per_dollar").Value)
	require.Contains(t, findMetric(t, ret.Reference, "per_dollar").Note, "不足")
	require.True(t, ret.Reference.Short)
}

func TestAttachUnsupportedMarketsAndUpstreamErrors(t *testing.T) {
	// 港股：不发起请求，直接标注暂不支持。
	hk := watchlist.Item{Code: "00700", ExCode: "HK00700", Name: "腾讯控股", SecurityType: types.SecurityTypeStock}
	hkView := watchlist.BuildChecklistView(hk)
	Attach(hkView, hk, nil, nil)
	require.NotNil(t, hkView.QualitySupported)
	require.False(t, *hkView.QualitySupported)
	require.Contains(t, hkView.QualityNote, "港股暂不支持")

	// 美股外国公司：Analyze 返回 ErrUnsupported，输出说明暂不支持。
	baba := watchlist.Item{Code: "BABA", ExCode: "$BABA", Name: "阿里巴巴", SecurityType: types.SecurityTypeStock}
	babaView := watchlist.BuildChecklistView(baba)
	Attach(babaView, baba, nil, fmt.Errorf("美股外国公司（20-F）暂不支持：%w", quality.ErrUnsupported))
	require.NotNil(t, babaView.QualitySupported)
	require.False(t, *babaView.QualitySupported)
	require.Contains(t, babaView.QualityNote, "暂不支持")

	// 指数与基金：说明无企业年报质量指标。
	fund := watchlist.Item{Code: "510300", ExCode: "SH510300", Name: "沪深300ETF", SecurityType: types.SecurityTypeFund}
	fundView := watchlist.BuildChecklistView(fund)
	Attach(fundView, fund, nil, nil)
	require.NotNil(t, fundView.QualitySupported)
	require.False(t, *fundView.QualitySupported)
	require.Contains(t, fundView.QualityNote, "指数与基金")

	// 临时网络错误：QualitySupported 为 nil（JSON null），不谎称不支持，也不影响查看清单。
	aapl := watchlist.Item{Code: "AAPL", ExCode: "$AAPL", Name: "苹果", SecurityType: types.SecurityTypeStock}
	errView := watchlist.BuildChecklistView(aapl)
	Attach(errView, aapl, nil, errors.New("upstream timeout"))
	require.Nil(t, errView.QualitySupported)
	require.Contains(t, errView.QualityNote, "upstream timeout")
}
