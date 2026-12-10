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
	"github.com/stretchr/testify/require"
)

func addDays(date string, days int) string {
	t, _ := time.Parse(time.DateOnly, date)
	return t.AddDate(0, 0, days).Format(time.DateOnly)
}

func yieldPoints(pe *float64) []*eastmoney.ValuationPoint {
	return []*eastmoney.ValuationPoint{{Date: "2026-12-08", Name: "测试", Board: "白酒Ⅱ", Close: 50, MarketCap: 1e10, Shares: 2e8, PE: pe, PB: num(2), PS: num(5)}}
}

// 盈利收益率 = 100 ÷ PE，所有者收益率和 FCF 收益率用最近一个财年 ÷ 市值，利差 = 收益率 − 国债收益率。
func TestComputeYields(t *testing.T) {
	in := DCFInputs{
		CashFlows: []CashFlowYear{cashYear("2025", num(8), num(2), num(3), num(9)), cashYear("2024", num(1), num(1), num(1), num(1))},
		Treasury:  &TreasuryYield{Rate: 1.8, Date: "2026-12-07", Source: "中债国债收益率曲线"},
	}
	r := ComputeWith(yieldPoints(num(20)), nil, profitParams(), in)
	y := r.Yields
	require.True(t, y.Supported)
	require.Equal(t, "2026-12-08", y.TradeDate)
	require.Equal(t, 1e10, y.MarketCap)
	require.InDelta(t, 5, *y.EarningsYield, 1e-9)
	require.Equal(t, 20.0, *y.PE)
	require.Equal(t, "2025", y.CashYear, "只用最近一个财年")
	// 所有者收益 = 8 + 2 − min(2, 3) = 8 亿；FCF = 9 − 3 = 6 亿。
	require.InDelta(t, 8e8, *y.OwnerEarnings, 1e-6)
	require.InDelta(t, 8, *y.OwnerYield, 1e-9)
	require.InDelta(t, 6, *y.FCFYield, 1e-9)
	require.InDelta(t, 3.2, *y.EarningsSpread, 1e-9)
	require.InDelta(t, 6.2, *y.OwnerSpread, 1e-9)
	require.InDelta(t, 4.2, *y.FCFSpread, 1e-9)
	require.Equal(t, "2026-12-07", y.Treasury.Date)
	require.Empty(t, y.TreasuryNote)
	require.Nil(t, y.History, "历史只在 LoadYieldHistory 后计算")
}

// 亏损时 PE 无效，盈利收益率和利差为 nil 并说明；现金流为负时收益率为负并说明。
func TestComputeYieldsLoss(t *testing.T) {
	in := DCFInputs{
		CashFlows: []CashFlowYear{cashYear("2025", num(-3), num(1), num(4), num(-2))},
		Treasury:  &TreasuryYield{Rate: 4.2, Date: "2026-12-05", Source: "美国财政部国债收益率曲线"},
	}
	r := ComputeWith(yieldPoints(num(-12.5)), nil, profitParams(), in)
	y := r.Yields
	require.Nil(t, y.EarningsYield)
	require.Nil(t, y.EarningsSpread)
	require.Contains(t, y.EarningsYieldNote, "亏损")
	require.InDelta(t, -3, *y.OwnerYield, 1e-9)
	require.Contains(t, y.OwnerYieldNote, "为负")
	require.InDelta(t, -6, *y.FCFYield, 1e-9)
	require.InDelta(t, -10.2, *y.FCFSpread, 1e-9)

	r = ComputeWith(yieldPoints(nil), nil, profitParams(), in)
	require.Nil(t, r.Yields.EarningsYield)
	require.Contains(t, r.Yields.EarningsYieldNote, "不可用")
}

// 国债收益率或年报现金流缺失时，对应收益率或利差为 nil 并说明原因，其他项照常计算。
func TestComputeYieldsMissing(t *testing.T) {
	r := ComputeWith(yieldPoints(num(25)), nil, profitParams(), DCFInputs{CashFlowsNote: "年报现金流量表获取失败", TreasuryNote: "10 年期国债收益率获取失败"})
	y := r.Yields
	require.InDelta(t, 4, *y.EarningsYield, 1e-9)
	require.Nil(t, y.Treasury)
	require.Nil(t, y.EarningsSpread)
	require.Equal(t, "10 年期国债收益率获取失败，不计算利差", y.TreasuryNote)
	require.Nil(t, y.OwnerYield)
	require.Nil(t, y.FCFYield)
	require.Equal(t, "年报现金流量表获取失败", y.OwnerYieldNote)

	// 最近一年缺科目时不往前找，说明缺了什么。
	in := DCFInputs{CashFlows: []CashFlowYear{cashYear("2025", num(5), nil, num(1), num(6))}}
	y = ComputeWith(yieldPoints(num(25)), nil, profitParams(), in).Yields
	require.Nil(t, y.OwnerYield)
	require.Contains(t, y.OwnerYieldNote, "缺少折旧摊销")
	require.InDelta(t, 5, *y.FCFYield, 1e-9)
	require.Contains(t, y.TreasuryNote, "不可用")
}

// 历史序列按交易日对齐：用当天或之前最近一个收益率，超过 yieldAlignDays 天没有收益率或 PE 无效的交易日为空。
func TestBuildYieldHistory(t *testing.T) {
	dates := []string{"2026-01-02", "2026-01-05", "2026-01-06", "2026-01-07", "2026-02-20"}
	pe := []*float64{num(10), num(20), nil, num(25), num(50)}
	rates := []DatedRate{{"2026-01-06", 2.5}, {"2025-12-31", 1.5}, {"2026-01-05", 2}} // 无序
	h, note := buildYieldHistory(dates, pe, num(50), rates)
	require.Contains(t, note, "不计算分位")
	require.Equal(t, "2025-12-31", h.TreasuryStart)
	require.Equal(t, "2026-01-06", h.TreasuryEnd)
	require.Len(t, h.Series, len(dates))
	require.InDelta(t, 10-1.5, *h.Series[0], 1e-9, "1 月 2 日沿用 12 月 31 日的收益率")
	require.InDelta(t, 5-2, *h.Series[1], 1e-9, "同一天对齐")
	require.Nil(t, h.Series[2], "PE 无效")
	require.InDelta(t, 4-2.5, *h.Series[3], 1e-9, "1 月 7 日沿用 1 月 6 日")
	require.Nil(t, h.Series[4], "最近的收益率在 10 天以前，不沿用")
	require.Equal(t, 3, h.Stats.Samples)
	require.Equal(t, "2026-01-02", h.Stats.Since)
	require.True(t, h.Stats.Short)
	require.Nil(t, h.Stats.Percentile)

	_, note = buildYieldHistory(dates, pe, nil, nil)
	require.Contains(t, note, "没有 10 年期国债收益率")
	_, note = buildYieldHistory(dates, pe, nil, []DatedRate{{"2027-01-01", 2}})
	require.Contains(t, note, "都没有对应")
}

// 样本足够时计算当前利差在历史中的分位。
func TestBuildYieldHistoryPercentile(t *testing.T) {
	n := minPercentileSamples
	dates, pe, rates := make([]string, n), make([]*float64, n), []DatedRate{}
	for i := range n {
		dates[i] = addDays("2025-01-01", i)
		pe[i] = num(float64(10 + i%20))
		rates = append(rates, DatedRate{dates[i], 2})
	}
	h, note := buildYieldHistory(dates, pe, pe[n-1], rates)
	require.Empty(t, note)
	require.False(t, h.Stats.Short)
	require.NotNil(t, h.Stats.Percentile)
}

// LoadYieldHistory 按币种选市场；失败时只写入说明。港股不计算。
func TestLoadYieldHistory(t *testing.T) {
	orig := getTreasury10YHistory
	t.Cleanup(func() { getTreasury10YHistory = orig })
	r := ComputeWith(yieldPoints(num(20)), nil, profitParams(), DCFInputs{})
	var gotMarket, gotStart, gotEnd string
	getTreasury10YHistory = func(_ context.Context, market, start, end string) ([]DatedRate, error) {
		gotMarket, gotStart, gotEnd = market, start, end
		return []DatedRate{{"2026-12-04", 1.8}}, nil
	}
	LoadYieldHistory(context.Background(), r)
	require.Equal(t, marketCN, gotMarket)
	require.Equal(t, "2026-11-28", gotStart, "往前多取 10 天")
	require.Equal(t, "2026-12-08", gotEnd)
	require.InDelta(t, 5-1.8, *r.Yields.History.Series[0], 1e-9)

	r.Currency = "USD"
	getTreasury10YHistory = func(_ context.Context, market, _, _ string) ([]DatedRate, error) {
		gotMarket = market
		return nil, errors.New("boom")
	}
	r.Yields.History = nil
	LoadYieldHistory(context.Background(), r)
	require.Equal(t, marketUS, gotMarket)
	require.Nil(t, r.Yields.History)
	require.Equal(t, "10 年期国债收益率历史获取失败", r.Yields.HistoryNote)

	hk := &Result{TradeDate: "2026-12-08", Currency: "HKD"}
	hk.Yields = unsupportedYields(hk, "港股暂不支持")
	LoadYieldHistory(context.Background(), hk)
	require.False(t, hk.Yields.Supported)
	require.Empty(t, hk.Yields.HistoryNote)
}

// 金融行业在收益率对照里提示所有者收益率与 FCF 收益率参考价值很低，盈利收益率不受影响。
func TestComputeYieldsFinancialWarning(t *testing.T) {
	for _, board := range []string{"银行Ⅱ", "保险Ⅱ", "证券Ⅱ", "Banks（金融业）"} {
		pts := yieldPoints(num(10))
		pts[0].Board = board
		y := ComputeWith(pts, nil, profitParams(), DCFInputs{}).Yields
		require.NotEmpty(t, y.Warning, board)
		require.Contains(t, y.Warning, "金融行业", board)
		require.InDelta(t, 10, *y.EarningsYield, 1e-9, board)
	}
	require.Empty(t, ComputeWith(yieldPoints(num(10)), nil, profitParams(), DCFInputs{}).Yields.Warning)
}

// loadTreasury 使用独立子超时，上游卡顿不会拖垮或取消外层上下文。
func TestLoadTreasuryTimeout(t *testing.T) {
	origTreasury, origTimeout := getTreasury10Y, treasuryTimeout
	t.Cleanup(func() { getTreasury10Y, treasuryTimeout = origTreasury, origTimeout })

	treasuryTimeout = 25 * time.Millisecond
	var gotErr error
	getTreasury10Y = func(ctx context.Context, _ string, _ time.Time) (*TreasuryYield, error) {
		<-ctx.Done()
		gotErr = ctx.Err()
		return nil, ctx.Err()
	}

	parent := context.Background()
	var in DCFInputs
	start := time.Now()
	loadTreasury(parent, marketCN, &in)
	require.Less(t, time.Since(start), time.Second)
	require.ErrorIs(t, gotErr, context.DeadlineExceeded)
	require.NoError(t, parent.Err(), "外层上下文不受子超时影响")
	require.Nil(t, in.Treasury)
	require.Equal(t, "10 年期国债收益率获取失败", in.TreasuryNote)
}

// fetchTreasury10YHistory 按自然年分段读取中债（裁剪到覆盖起点并跳过早于覆盖起点的区间），过滤 NaN/Inf 和越界日期。
func TestFetchTreasury10YHistory(t *testing.T) {
	origCN, origUS := queryChinaBondHistory, queryUSBondHistory
	t.Cleanup(func() { queryChinaBondHistory, queryUSBondHistory = origCN, origUS })

	var reqs []chinabond.GetChinaBondReq
	queryChinaBondHistory = func(_ context.Context, _ string, req *chinabond.GetChinaBondReq) (*chinabond.GetChinaBondResp, error) {
		reqs = append(reqs, *req)
		switch req.Start[:4] {
		case "2006":
			return &chinabond.GetChinaBondResp{HeList: []*chinabond.ChinaBondItem{
				nil,
				{Date: "2006-03-01", TenYear: "3.05"},
				{Date: "2006-03-02", TenYear: "NaN"},
				{Date: "2006-03-03", TenYear: "Inf"},
				{Date: "2006-03-06", TenYear: "-Inf"},
				{Date: "2006-03-07", TenYear: "--"},
			}}, nil
		case "2007":
			return &chinabond.GetChinaBondResp{HeList: []*chinabond.ChinaBondItem{
				{Date: "2007-01-04", TenYear: "3.20"},
				{Date: "2007-03-11", TenYear: "3.30"}, // 晚于 end，应过滤
			}}, nil
		default:
			return nil, errors.New("unexpected year")
		}
	}

	rates, err := fetchTreasury10YHistory(context.Background(), marketCN, "2005-12-01", "2007-03-10")
	require.NoError(t, err)
	require.Equal(t, []chinabond.GetChinaBondReq{
		{Start: "2006-03-01", End: "2006-12-31"},
		{Start: "2007-01-01", End: "2007-03-10"},
	}, reqs)
	require.Equal(t, []DatedRate{{"2006-03-01", 3.05}, {"2007-01-04", 3.20}}, rates)

	// 结束日期在 2006 年但早于 CoverageStart（2006-03-01）时直接跳过，不发请求也不报错。
	reqs = nil
	rates, err = fetchTreasury10YHistory(context.Background(), marketCN, "2006-01-10", "2006-02-15")
	require.NoError(t, err)
	require.Empty(t, reqs)
	require.Empty(t, rates)

	// 美债历史过滤 nil、缺失期限和 NaN/Inf。
	queryUSBondHistory = func(_ context.Context, req *bond.QueryBondReq) (*bond.QueryBondResp, error) {
		require.Equal(t, "2026-01-01", req.Start)
		require.Equal(t, "2026-01-10", req.End)
		return &bond.QueryBondResp{Data: []*bond.BondYieldItem{
			nil,
			{Date: "2026-01-02", BC10Year: 4.5, MissingTenors: map[string]bool{}},
			{Date: "2026-01-05", BC10Year: 0, MissingTenors: map[string]bool{"10y": true}},
			{Date: "2026-01-06", BC10Year: math.NaN(), MissingTenors: map[string]bool{}},
			{Date: "2026-01-07", BC10Year: math.Inf(1), MissingTenors: map[string]bool{}},
		}}, nil
	}
	rates, err = fetchTreasury10YHistory(context.Background(), marketUS, "2026-01-01", "2026-01-10")
	require.NoError(t, err)
	require.Equal(t, []DatedRate{{"2026-01-02", 4.5}}, rates)

	_, err = fetchTreasury10YHistory(context.Background(), "HK", "2026-01-01", "2026-01-10")
	require.Error(t, err)
}
