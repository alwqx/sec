package quality

import (
	"testing"

	"github.com/alwqx/sec/provider/edgar"
	"github.com/alwqx/sec/provider/sina"
	"github.com/stretchr/testify/require"
)

func TestUSMarketCaps(t *testing.T) {
	years := []Year{{Year: "2023", End: "2023-09-30"}, {Year: "2024", End: "2024-09-28"}, {Year: "2025", End: "2025-09-27"}}
	covers := []edgar.SharePoint{
		{Date: "2023-07-21", Shares: 99, Classes: 1},  // 上一个季度的封面，不用
		{Date: "2023-10-20", Shares: 100, Classes: 1}, // 10-K 封面
		{Date: "2024-01-19", Shares: 98, Classes: 1},  // 之后的 10-Q 封面，不用
		{Date: "2024-10-18", Shares: 400, Classes: 1}, // 拆股后的股数，和当天的不复权价格同一口径
		{Date: "2025-10-17", Shares: 380, Classes: 2}, // 多类普通股，不计算
	}
	bars := []*sina.Bar{{Date: "2023-10-20", Close: 170}, {Date: "2024-10-17", Close: 50}, {Date: "2025-10-17", Close: 60}}
	notes := usMarketCaps(years, covers, bars)
	require.InDelta(t, 17000, *years[0].MarketCap, 1e-9)
	require.Equal(t, "2023-10-20", years[0].MarketCapDate)
	// 封面统计日不是交易日时用之前最近的收盘价。
	require.InDelta(t, 20000, *years[1].MarketCap, 1e-9)
	require.Equal(t, "2024-10-17", years[1].MarketCapDate)
	require.Nil(t, years[2].MarketCap)
	require.Len(t, notes, 2)
	require.Contains(t, notes[1], "多类普通股")
}

func TestFillComputedROE(t *testing.T) {
	years := []Year{
		{Year: "2024", End: "2024-12-31", ParentNetProfit: ptr(10), ParentEquity: ptr(60)},
		{Year: "2025", End: "2025-12-31", ParentNetProfit: ptr(10), ParentEquity: ptr(40)},
		{Year: "2023", End: "2023-12-31", ParentNetProfit: ptr(10), ParentEquity: ptr(-5)}, // 净资产为负，不计算
	}
	fillComputedROE(years, func(y Year) *float64 { return y.ParentEquity }, 400)
	require.InDelta(t, 20, *years[1].ROE, 1e-9)          // 10 ÷ 平均（60、40）
	require.InDelta(t, 10.0/60*100, *years[0].ROE, 1e-9) // 上年末为负，用本年末
	require.Nil(t, years[2].ROE)
}

func TestFinancialSIC(t *testing.T) {
	for sic, want := range map[string]bool{"6021": true, "6211": true, "6331": true, "6411": true, "6798": false, "6500": false, "3571": false, "": false} {
		require.Equal(t, want, financialSIC(sic), sic)
	}
}
