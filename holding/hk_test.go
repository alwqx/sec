package holding

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alwqx/sec/backtest"
	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/history"
	"github.com/alwqx/sec/provider/sina"
	"github.com/stretchr/testify/require"
)

func f64(v float64) *float64 { return &v }

func TestHKActions(t *testing.T) {
	dividends := []*eastmoney.HKDividend{
		// 港币派息
		{FiscalYear: "2025", Type: "年度分配", Plan: "每股派港币4.5元", Currency: "HKD", Amount: f64(4.5), HKDAmount: f64(4.5), ExDate: "2026-05-15"},
		// 美元派息，港币是东方财富折算的，可选择以股代息
		{FiscalYear: "2026", Type: "中期分配", Plan: "每股派美元0.1元(可选择以股代息)(相当于港币0.784812元(计算值))", Currency: "USD", Amount: f64(0.1), HKDAmount: f64(0.784812), HKDEstimated: true, Scrip: true, ExDate: "2026-08-13"},
		// 人民币派息，公告给出港币金额
		{FiscalYear: "2025", Type: "年度分配", Plan: "每股派人民币0.201元(相当于港币0.232375元)", Currency: "CNY", Amount: f64(0.201), HKDAmount: f64(0.232375), ExDate: "2026-06-20"},
		// 人民币派息但没有港币金额
		{FiscalYear: "2025", Type: "特别分配", Plan: "每股派人民币0.2元", Currency: "CNY", Amount: f64(0.2), ExDate: "2026-06-21"},
		// 实物分派、红利认股权证没有金额
		{FiscalYear: "2025", Type: "特别分配", Plan: "特殊说明:每10股分派1股美团B类普通股股份(相当于每股派18.13港元)", ExDate: "2026-06-22"},
		{FiscalYear: "2025", Type: "特别分配", Plan: "每12股派送1股红利认股权证", ExDate: "2026-06-23"},
		// 区间外和没有除净日的不处理
		{FiscalYear: "2024", Type: "年度分配", Plan: "每股派港币3.4元", Currency: "HKD", Amount: f64(3.4), HKDAmount: f64(3.4), ExDate: "2025-05-16"},
		{FiscalYear: "2026", Type: "年度分配", Plan: "每股派港币5元", Currency: "HKD", Amount: f64(5), HKDAmount: f64(5)},
		nil,
	}
	actions, warnings, inSpecie := HKActions(dividends, "2026-01-01", "2026-12-31")
	require.Equal(t, []string{"2026-06-22", "2026-06-23"}, inSpecie)
	require.Equal(t, []backtest.Action{
		{ExDate: "2026-05-15", Cash: 4.5, Source: "eastmoney", Note: "2025 年度分配：每股派港币 4.5 元"},
		{ExDate: "2026-06-20", Cash: 0.232375, Source: "eastmoney", Note: "2025 年度分配：每股派人民币 0.201 元，折合港币 0.2324 元"},
		{ExDate: "2026-08-13", Cash: 0.784812, Source: "eastmoney", Note: "2026 中期分配：每股派美元 0.1 元，折合港币 0.7848 元（港币金额为折算值）（可选择以股代息，按现金计算）"},
	}, actions)
	require.Len(t, warnings, 3)
	require.Contains(t, warnings[0], "2026-06-21 2025 特别分配「每股派人民币0.2元」没有折合港币的金额")
	require.Contains(t, warnings[1], "2026-06-22")
	require.Contains(t, warnings[1], "实物分派或红利认股权证")
	require.Contains(t, warnings[2], "红利认股权证")
}

func TestSnapRatio(t *testing.T) {
	for _, c := range []struct {
		in   float64
		want float64
		ok   bool
	}{
		{5.0004, 5, true},
		{1.0998, 1.1, true},
		{0.1001, 0.1, true},
		{1.5, 1.5, true},
		{1.0309, 0, false},   // 漏掉的现金分红，不是简单的股数比例
		{10.0 / 9, 0, false}, // 0.9 的除权（多半是供股）不当作送股
		{0.9, 0, false},
		{0.2001, 0.2, true},
		{1.05, 1.05, true},
		{0, 0, false},
	} {
		got, ok := snapRatio(c.in)
		require.Equal(t, c.ok, ok, c.in)
		require.InDelta(t, c.want, got, 1e-9, c.in)
	}
}

func hkBars() []backtest.Bar {
	return []backtest.Bar{
		{Date: "2026-06-30", Open: 400, Close: 400, Volume: 1},
		{Date: "2026-07-01", Open: 396, Close: 396, Volume: 1},
		{Date: "2026-07-02", Open: 79.2, Close: 79.2, Volume: 1},
		{Date: "2026-07-03", Open: 79.2, Close: 79.2, Volume: 1},
		{Date: "2026-07-06", Open: 70, Close: 70, Volume: 1},
	}
}

// hkSegments：07-01 每股派港币 4（比例 0.99），07-02 1 股拆为 5 股（比例 0.2），07-06 除权 0.9 但没有记录。
// 港股前复权价 = 不复权价 × Scale，相邻两段 Scale 之比就是除权比例。
func hkSegments() []sina.AdjustSegment {
	return []sina.AdjustSegment{
		{Date: "1900-01-01", Scale: 0.99 * 0.2 * 0.9},
		{Date: "2026-07-01", Scale: 0.2 * 0.9},
		{Date: "2026-07-02", Scale: 0.9},
		{Date: "2026-07-06", Scale: 1},
	}
}

func TestCheckHKActions(t *testing.T) {
	actions := []backtest.Action{{ExDate: "2026-07-01", Cash: 4, Source: "eastmoney"}}
	splits, warnings := CheckHKActions(hkBars(), actions, hkSegments(), nil)
	require.Equal(t, []backtest.Action{{ExDate: "2026-07-02", Split: 5, Source: "factor"}}, splits)
	require.Len(t, warnings, 2)
	require.Contains(t, warnings[0], "2026-07-02 按现金分红推算的除权比例 1.0000 和复权因子 0.2000 对不上，按复权因子补一次送股或拆股（1 股变 5 股）")
	require.Contains(t, warnings[1], "2026-07-06 有除权但没有分红记录，可能是供股或实物分派")

	// 现金金额对不上又归不成股数比例时只提示。
	splits, warnings = CheckHKActions(hkBars(), []backtest.Action{{ExDate: "2026-07-01", Cash: 1, Source: "eastmoney"}}, hkSegments()[:2], nil)
	require.Empty(t, splits)
	require.Len(t, warnings, 1)
	require.Contains(t, warnings[0], "2026-07-01 除权比例对不上")

	// 合股：10 股合 1 股。
	segments := []sina.AdjustSegment{{Date: "1900-01-01", Scale: 10}, {Date: "2026-07-02", Scale: 1}}
	splits, warnings = CheckHKActions(hkBars(), nil, segments, nil)
	require.Equal(t, []backtest.Action{{ExDate: "2026-07-02", Split: 0.1, Source: "factor"}}, splits)
	require.Contains(t, warnings[0], "合股（1 股变 0.1 股）")

	// 实物分派的日子不补股数变化，也不重复提示。
	splits, warnings = CheckHKActions(hkBars(), nil, segments, []string{"2026-07-02"})
	require.Empty(t, splits)
	require.Empty(t, warnings)

	// 送股（「每10股派送10股」不算实物分派）照常按因子补上。
	require.False(t, isInSpecie("每10股派送10股"))
	require.True(t, isInSpecie("每12股派送1股红利认股权证"))
	require.True(t, isInSpecie("特殊说明:每21股腾讯股份分派1股京东集团A类普通股股份"))

	// 不是等比口径时不核对。
	_, warnings = CheckHKActions(hkBars(), actions, []sina.AdjustSegment{{Date: "1900-01-01", Scale: 1, Offset: 1}, {Date: "2026-07-01", Scale: 1}}, nil)
	require.Equal(t, []string{"新浪复权因子不是等比口径，没有核对除权比例，送股和拆合股不会计入"}, warnings)
}

// stubHK 替换港股的上游：日线、分红派息、复权因子和每手股数。
func stubHK(t *testing.T, lot int64, lotErr, factErr error) {
	stubHKCurrency(t, lot, "HKD", lotErr, factErr)
}

func stubHKCurrency(t *testing.T, lot int64, currency string, lotErr, factErr error) {
	t.Helper()
	savedHistory, savedDiv, savedFact, savedLot := getHistory, getHKDividends, getAdjustFactors, getHKLot
	t.Cleanup(func() {
		getHistory, getHKDividends, getAdjustFactors, getHKLot = savedHistory, savedDiv, savedFact, savedLot
	})
	getHistory = func(_ context.Context, req *eastmoney.GetQuoteHistoryReq) (*history.Result, error) {
		if req.MarketCode != int(eastmoney.MarketTypeHK) || req.Code != "00700" {
			return nil, errors.New("unexpected request")
		}
		quotes := []*eastmoney.Quote{}
		for _, bar := range hkBars() {
			date, _ := time.Parse(time.DateOnly, bar.Date)
			price := bar.Close
			if req.FQT == eastmoney.QuoteFQTRatio {
				price = bar.Close * scaleAt(hkSegments(), bar.Date)
			}
			quotes = append(quotes, &eastmoney.Quote{Date: date, Open: price, Close: price, Volume: bar.Volume})
		}
		return &history.Result{Quotes: quotes}, nil
	}
	getHKDividends = func(_ context.Context, code string) ([]*eastmoney.HKDividend, error) {
		require.Equal(t, "00700", code)
		return []*eastmoney.HKDividend{
			{FiscalYear: "2026", Type: "中期分配", Plan: "每股派港币4元", Currency: "HKD", Amount: f64(4), HKDAmount: f64(4), ExDate: "2026-07-01"},
		}, nil
	}
	getAdjustFactors = func(_ context.Context, exCode string) ([]sina.AdjustSegment, error) {
		require.Equal(t, "HK00700", exCode)
		return hkSegments(), factErr
	}
	getHKLot = func(_ context.Context, exCode string) (int64, string, error) { return lot, currency, lotErr }
}

func scaleAt(segments []sina.AdjustSegment, date string) float64 {
	scale := 1.0
	for _, s := range segments {
		if s.Date <= date {
			scale = s.Scale
		}
	}
	return scale
}

func TestSimulateHK(t *testing.T) {
	stubHK(t, 100, nil, nil)
	r, err := Simulate(context.Background(), "hk00700", backtest.Order{Date: "2026-06-30", Shares: 1000}, "2026-07-06", backtest.HoldOptions{})
	require.NoError(t, err)
	require.Equal(t, int64(100), r.Options.Lot)
	require.Equal(t, 4000.0, r.Summary.Dividends)
	require.Equal(t, int64(5000), r.Summary.FinalShares)
	require.Equal(t, 4000.0+5000*70, r.Summary.FinalEquity)
	require.Len(t, r.Ledger, 3)
	require.Equal(t, "2026 中期分配：每股派港币 4 元", r.Ledger[1].Note)
	require.Equal(t, backtest.HoldSplit, r.Ledger[2].Type)
	require.Equal(t, "factor", r.Ledger[2].Source)
	require.Equal(t, "1 股拆为 5 股", r.Ledger[2].Note)
	require.NotNil(t, r.Reference)
	require.Contains(t, r.Warnings[0], "按复权因子补一次送股或拆股")

	// 买入股数须为整手。
	_, err = Simulate(context.Background(), "HK00700", backtest.Order{Date: "2026-06-30", Shares: 150}, "2026-07-06", backtest.HoldOptions{})
	require.ErrorContains(t, err, "100 股的整数倍")

	// --tax cn 只适用于 A 股。
	_, err = Simulate(context.Background(), "HK00700", backtest.Order{Date: "2026-06-30", Shares: 100}, "2026-07-06", backtest.HoldOptions{Tax: "cn"})
	require.ErrorContains(t, err, "港股")

	// 固定税率（港股通 20%）。
	r, err = Simulate(context.Background(), "HK00700", backtest.Order{Date: "2026-06-30", Shares: 1000}, "2026-07-06", backtest.HoldOptions{Tax: "0.2"})
	require.NoError(t, err)
	require.Equal(t, 800.0, *r.Summary.TaxPaid)
}

func TestSimulateHKMissingLot(t *testing.T) {
	stubHK(t, 0, sina.ErrNoLotSize, nil)
	_, err := Simulate(context.Background(), "HK00700", backtest.Order{Date: "2026-06-30", Cash: 500000}, "2026-07-06", backtest.HoldOptions{})
	require.ErrorContains(t, err, "每手股数")
	require.ErrorContains(t, err, "--shares")

	r, err := Simulate(context.Background(), "HK00700", backtest.Order{Date: "2026-06-30", Shares: 150}, "2026-07-06", backtest.HoldOptions{})
	require.NoError(t, err, "给了股数时按 1 股一手计算")
	require.Equal(t, int64(1), r.Options.Lot)
	require.Equal(t, int64(750), r.Summary.FinalShares)
	require.Contains(t, r.Warnings[0], "读不到每手股数")
}

func TestSimulateHKNonHKDCounter(t *testing.T) {
	stubHKCurrency(t, 100, "CNY", nil, nil)
	_, err := Simulate(context.Background(), "HK00700", backtest.Order{Date: "2026-06-30", Shares: 100}, "2026-07-06", backtest.HoldOptions{})
	require.ErrorContains(t, err, "只支持港币柜台")
}

// 新浪行情请求失败（不是缺少每手股数）时不降级，按取数失败报错。
func TestSimulateHKLotRequestFailure(t *testing.T) {
	stubHKCurrency(t, 0, "", errors.New("hq.sinajs.cn 返回 HTTP 503"), nil)
	_, err := Simulate(context.Background(), "HK00700", backtest.Order{Date: "2026-06-30", Shares: 100}, "2026-07-06", backtest.HoldOptions{})
	var loadErr *LoadError
	require.ErrorAs(t, err, &loadErr)
	require.ErrorContains(t, err, "每手股数失败")
}

func TestLoadHKFactorFailure(t *testing.T) {
	stubHK(t, 100, nil, errors.New("boom"))
	data, err := Load(context.Background(), "HK00700", "2026-06-30", "2026-07-06")
	require.NoError(t, err)
	require.Equal(t, []backtest.Action{{ExDate: "2026-07-01", Cash: 4, Source: "eastmoney", Note: "2026 中期分配：每股派港币 4 元"}}, data.Actions)
	require.Contains(t, data.Warnings[0], "新浪港股复权因子取不到")
}

// TestSimulateLiveHK 用腾讯控股近 5 年核对：无费用、分红再投入时能跑通，有 2022-01-20 京东、2023-01-05 美团两次实物分派，
// 持有模拟只提示不计入（当天资产虚假下跌），等比复权按除权比例连续，所以对照先乘上这两次的除权比例再比较。
func TestSimulateLiveHK(t *testing.T) {
	t.Skip("仅用于开发调试")
	ctx := context.Background()
	segments, err := sina.QueryAdjustFactors(ctx, "HK00700")
	require.NoError(t, err)
	inSpecie := 1.0
	for k := 1; k < len(segments); k++ {
		if segments[k].Date == "2022-01-20" || segments[k].Date == "2023-01-05" {
			inSpecie *= segments[k-1].Scale / segments[k].Scale
		}
	}
	r, err := Simulate(ctx, "HK00700", backtest.Order{Date: "2021-01-04", Cash: 10000000}, "2025-12-31", backtest.HoldOptions{Reinvest: true})
	require.NoError(t, err)
	require.NotNil(t, r.Reference)
	require.Equal(t, int64(100), r.Options.Lot)
	expected := ((1+r.Reference.TotalReturn/100)*inSpecie - 1) * 100
	t.Logf("HK00700 2021-2025：持有模拟 %.2f%%，等比复权 %.2f%%，扣除实物分派后 %.2f%%，提示 %v", r.Summary.TotalReturn, r.Reference.TotalReturn, expected, r.Warnings)
	require.Len(t, r.Warnings, 2, "两次实物分派都要提示")
	require.InDelta(t, expected, r.Summary.TotalReturn, 2)
}
