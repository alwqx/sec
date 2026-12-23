package backtest

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// dated 按给定日期生成开盘价和收盘价相同的交易日。
func dated(dates []string, prices ...float64) []Bar {
	result := make([]Bar, len(dates))
	for i, date := range dates {
		result[i] = Bar{Date: date, Open: prices[i], Close: prices[i], Volume: 100}
	}
	return result
}

func free() HoldOptions { return HoldOptions{} }

func holdEquityIdentity(t *testing.T, r *HoldResult) {
	t.Helper()
	s := r.Summary
	require.InDelta(t, s.FinalEquity-s.Invested, s.Dividends+s.PriceGain-s.Fees, 0.02, "总收益 = 分红 + 市值变化 − 费用")
}

func TestHoldBuyOnExDate(t *testing.T) {
	data := bars(10, 9.5, 9.6)
	// 买入日当天除权：前一交易日收盘没有持股，拿不到。
	r, err := Hold(data, []Action{{ExDate: "2026-01-01", Cash: 0.5}, {ExDate: "2026-01-02", Cash: 0.5, Source: "eastmoney"}}, Order{Date: "2026-01-01", Shares: 1000}, free())
	require.NoError(t, err)
	require.Equal(t, 500.0, r.Summary.Dividends, "只拿到 01-02 的分红")
	require.Len(t, r.Ledger, 2)
	require.Equal(t, HoldDividend, r.Ledger[1].Type)
	require.Equal(t, "10 派 5 元", r.Ledger[1].Note)
	require.Equal(t, "eastmoney", r.Ledger[1].Source)

	r, err = Hold(data, []Action{{ExDate: "2026-01-02", Cash: 0.5}}, Order{Date: "2026-01-02", Shares: 1000}, free())
	require.NoError(t, err)
	require.Zero(t, r.Summary.Dividends, "D 日当天就是除权日，拿不到")
	require.Equal(t, 9500.0, r.Summary.Invested)
}

func TestHoldExDateBeforeBuy(t *testing.T) {
	data := bars(10, 10, 10, 10)
	r, err := Hold(data, []Action{{ExDate: "2026-01-02", Cash: 1, Bonus: 1}}, Order{Date: "2026-01-03", Shares: 100}, free())
	require.NoError(t, err)
	require.Zero(t, r.Summary.Dividends)
	require.Equal(t, int64(100), r.Summary.FinalShares)
	require.Equal(t, "2026-01-03", r.Summary.Begin)
	require.Len(t, r.Curve, 2, "曲线从买入日开始")
}

func TestHoldBonusTransferFloor(t *testing.T) {
	data := bars(10, 6, 6)
	// 10 送 3 转 2 派 1：现金按除权前的 1100 股计算，股数 1100 × 1.5 = 1650。
	r, err := Hold(data, []Action{{ExDate: "2026-01-02", Cash: 0.1, Bonus: 0.3, Transfer: 0.2}}, Order{Date: "2026-01-01", Shares: 1100}, free())
	require.NoError(t, err)
	require.Equal(t, int64(1650), r.Summary.FinalShares)
	require.Equal(t, 110.0, r.Summary.Dividends)
	require.Equal(t, "10 派 1 元 送 3 转 2", r.Ledger[2].Note)
	require.Equal(t, int64(550), r.Ledger[2].Shares)

	// 零碎股向下取整：1300 × 1.33 = 1729。
	r, err = Hold(data, []Action{{ExDate: "2026-01-02", Bonus: 0.33}}, Order{Date: "2026-01-01", Shares: 1300}, free())
	require.NoError(t, err)
	require.Equal(t, int64(1729), r.Summary.FinalShares)
	// 1000 × 1.3 浮点可能算成 1299.9999，不能少一股。
	r, err = Hold(data, []Action{{ExDate: "2026-01-02", Bonus: 0.3}}, Order{Date: "2026-01-01", Shares: 1000}, free())
	require.NoError(t, err)
	require.Equal(t, int64(1300), r.Summary.FinalShares)
	require.Equal(t, int64(300), r.Years[0].BonusShares)
	holdEquityIdentity(t, r)
}

func TestHoldSplit(t *testing.T) {
	r, err := Hold(bars(40, 10), []Action{{ExDate: "2026-01-02", Split: 4}}, Order{Date: "2026-01-01", Shares: 100}, HoldOptions{Lot: 1})
	require.NoError(t, err)
	require.Equal(t, int64(400), r.Summary.FinalShares)
	require.Equal(t, HoldSplit, r.Ledger[1].Type)
	require.Equal(t, "1 股拆为 4 股", r.Ledger[1].Note)

	// 同日既有分红又有拆股（来自差价复权因子）：先按拆股前股数派现，再拆股。
	// 10 股 @ 100，同日每股派 2 再 1 拆 2，除权后收盘 49：现金 20 + 20 股 × 49 = 1000。
	r, err = Hold(bars(100, 49), []Action{{ExDate: "2026-01-02", Cash: 2, Split: 2, Source: "factor"}}, Order{Date: "2026-01-01", Shares: 10}, HoldOptions{Lot: 1})
	require.NoError(t, err)
	require.Equal(t, 20.0, r.Summary.Dividends)
	require.Equal(t, int64(20), r.Summary.FinalShares)
	require.Equal(t, 1000.0, r.Summary.FinalEquity)
	require.Equal(t, "每股派 2，1 股拆为 2 股", r.Ledger[1].Note)
	require.Equal(t, "每股派 2，1 股拆为 2 股", r.Ledger[2].Note)
	holdEquityIdentity(t, r)

	// 合股 / 份额折算（Split < 1）：1000 份合为 500 份。
	r, err = Hold(bars(1, 2), []Action{{ExDate: "2026-01-02", Split: 0.5, Source: "factor"}}, Order{Date: "2026-01-01", Shares: 1000}, HoldOptions{Lot: 100})
	require.NoError(t, err)
	require.Equal(t, int64(500), r.Summary.FinalShares)
	require.Equal(t, int64(-500), r.Ledger[1].Shares)
	require.Equal(t, "1 股合为 0.5 股", r.Ledger[1].Note)
	require.Equal(t, int64(-500), r.Years[0].BonusShares)
	holdEquityIdentity(t, r)

	// 停牌期间跨越不同除权日：01-02 先 1 拆 2，01-03 每股派 1（按拆股后的 20 股计），01-05 复牌结算。
	suspended := dated([]string{"2026-01-01", "2026-01-05"}, 100, 49)
	r, err = Hold(suspended, []Action{{ExDate: "2026-01-02", Split: 2, Source: "factor"}, {ExDate: "2026-01-03", Cash: 1, Source: "factor"}}, Order{Date: "2026-01-01", Shares: 10}, HoldOptions{Lot: 1})
	require.NoError(t, err)
	require.Equal(t, int64(20), r.Summary.FinalShares)
	require.Equal(t, 20.0, r.Summary.Dividends)
	require.Equal(t, 1000.0, r.Summary.FinalEquity)
}

func TestHoldCashRemainder(t *testing.T) {
	cfg := HoldOptions{Fees: Config{Commission: 0.00025, MinCommission: 5}}
	r, err := Hold(bars(10.3, 10.3), nil, Order{Date: "2026-01-01", Cash: 10000}, cfg)
	require.NoError(t, err)
	// 10000 元按 10.3 元买 900 股：9270 + 佣金 5 = 9275，剩 725。
	require.Equal(t, int64(900), r.Summary.InitialShares)
	require.Equal(t, 725.0, r.Summary.FinalCash)
	require.Equal(t, 10000.0, r.Summary.Invested)
	require.Equal(t, 9995.0, r.Summary.FinalEquity, "价格没变，期末资产 = 投入 − 费用")
	require.InDelta(t, -0.05, r.Summary.TotalReturn, 1e-9)

	_, err = Hold(bars(10.3), nil, Order{Date: "2026-01-01", Cash: 1000}, cfg)
	require.ErrorContains(t, err, "不够买 100 股")
}

func TestHoldSharesAndCash(t *testing.T) {
	r, err := Hold(bars(10, 11), nil, Order{Date: "2026-01-01", Shares: 500, Cash: 6000}, free())
	require.NoError(t, err)
	require.Equal(t, 6000.0, r.Summary.Invested, "两个都给时按现金计算总投入")
	require.Equal(t, 1000.0, r.Summary.FinalCash)
	require.Equal(t, 6500.0, r.Summary.FinalEquity)

	_, err = Hold(bars(10, 11), nil, Order{Date: "2026-01-01", Shares: 500, Cash: 4999}, free())
	require.ErrorContains(t, err, "不够买 500 股，需要 5000.00 元")
}

func TestHoldPrice(t *testing.T) {
	data := bars(10, 10)
	data[0].Open = 9
	r, err := Hold(data, nil, Order{Date: "2026-01-01", Shares: 100, AtOpen: true}, HoldOptions{Fees: Config{Slippage: 0.01}})
	require.NoError(t, err)
	require.Equal(t, 9.09, r.Summary.BuyPrice, "开盘价加滑点")
	r, err = Hold(data, nil, Order{Date: "2026-01-01", Shares: 100, Price: 9.5, AtOpen: true}, HoldOptions{Fees: Config{Slippage: 0.01}})
	require.NoError(t, err)
	require.Equal(t, 9.5, r.Summary.BuyPrice, "给了成交价时原样使用")
	r, err = Hold(data, nil, Order{Date: "2026-01-01", Shares: 100}, free())
	require.NoError(t, err)
	require.Equal(t, 10.0, r.Summary.BuyPrice, "默认收盘价")
}

func TestHoldReinvest(t *testing.T) {
	data := bars(10, 9, 9, 9)
	cfg := HoldOptions{Reinvest: true, Fees: Config{Commission: 0.00025, MinCommission: 5}}
	// 2000 股分红 1 元 = 2000 元，按 9 元买 200 股 1800 + 5 = 1805，剩 195。
	r, err := Hold(data, []Action{{ExDate: "2026-01-02", Cash: 1}}, Order{Date: "2026-01-01", Shares: 2000}, cfg)
	require.NoError(t, err)
	require.Equal(t, int64(2200), r.Summary.FinalShares)
	require.Equal(t, 195.0, r.Summary.FinalCash)
	require.Equal(t, 1800.0, r.Summary.Reinvested)
	require.Equal(t, 10.0, r.Summary.Fees)
	last := r.Ledger[len(r.Ledger)-1]
	require.Equal(t, HoldReinvest, last.Type)
	require.Equal(t, int64(200), last.Shares)
	require.Equal(t, 195.0, last.CashAfter)
	holdEquityIdentity(t, r)

	// 剩下的零头和下一次分红一起再投入，买入时的剩余现金不动用。
	r, err = Hold(bars(10, 9, 9, 9), []Action{{ExDate: "2026-01-02", Cash: 1}, {ExDate: "2026-01-04", Cash: 0.5}}, Order{Date: "2026-01-01", Shares: 2000, Cash: 30000}, cfg)
	require.NoError(t, err)
	// 第二次分红 2200 × 0.5 = 1100，加上 195 = 1295，买 100 股 900 + 5，剩 390；买入剩下 30000 − 20005 = 9995。
	require.Equal(t, int64(2300), r.Summary.FinalShares)
	require.InDelta(t, 9995+390, r.Summary.FinalCash, 1e-6)
	holdEquityIdentity(t, r)
}

func TestHoldSuspension(t *testing.T) {
	data := dated([]string{"2026-01-05", "2026-01-06", "2026-01-07", "2026-01-12"}, 10, 10, 0, 8)
	data[2].Volume = 0 // 01-07 停牌，没有价格
	// 01-09 除权时停牌（没有 K 线），在 01-12 复牌日结算；再投入也在复牌日。
	r, err := Hold(data, []Action{{ExDate: "2026-01-09", Cash: 2}}, Order{Date: "2026-01-03", Shares: 1000}, HoldOptions{Reinvest: true})
	require.NoError(t, err)
	require.Equal(t, "2026-01-05", r.Summary.Begin, "买入日顺延到下一个交易日")
	require.Contains(t, r.Ledger[0].Note, "顺延到 2026-01-05")
	require.Equal(t, 10.0, r.Curve[2].Close, "停牌日沿用上一个收盘价")
	require.Equal(t, 10000.0, r.Curve[2].Equity)
	require.Equal(t, "2026-01-12", r.Ledger[1].Date)
	require.Contains(t, r.Ledger[1].Note, "除权日 2026-01-09 停牌")
	require.Equal(t, int64(1200), r.Summary.FinalShares, "2000 元按 8 元再买 200 股")

	// 买入日停牌时顺延。
	r, err = Hold(data, nil, Order{Date: "2026-01-07", Shares: 100}, free())
	require.NoError(t, err)
	require.Equal(t, "2026-01-12", r.Summary.Begin)
	r, err = Hold(data, []Action{{ExDate: "2026-01-09", Cash: 2}}, Order{Date: "2026-01-07", Shares: 100}, free())
	require.NoError(t, err)
	require.Zero(t, r.Summary.Dividends)
	require.Equal(t, "2026-01-07 不能成交，顺延到 2026-01-12，期间 2026-01-09 的除权除息不计入", r.Ledger[0].Note)
	_, err = Hold(data, nil, Order{Date: "2026-02-01", Shares: 100}, free())
	require.ErrorContains(t, err, "之后没有可以成交的交易日")
}

func TestHoldYears(t *testing.T) {
	data := dated([]string{"2024-12-30", "2024-12-31", "2025-06-20", "2025-12-31", "2026-01-05"}, 10, 11, 10, 12, 12)
	r, err := Hold(data, []Action{{ExDate: "2025-06-20", Cash: 0.5, Transfer: 0.2}}, Order{Date: "2024-12-30", Shares: 1000}, free())
	require.NoError(t, err)
	require.Len(t, r.Years, 3)
	require.Equal(t, HoldYear{Year: "2024", BeginEquity: 10000, EndEquity: 11000, Return: 10.000000000000009, EndShares: 1000, EndClose: 11}, r.Years[0])
	y := r.Years[1]
	require.Equal(t, "2025", y.Year)
	require.Equal(t, 11000.0, y.BeginEquity)
	require.Equal(t, 500.0+1200*12, y.EndEquity)
	require.Equal(t, 500.0, y.Dividends)
	require.Equal(t, int64(200), y.BonusShares)
	require.Equal(t, int64(1200), y.EndShares)
	require.Equal(t, "2026", r.Years[2].Year)
	require.InDelta(t, 0, r.Years[2].Return, 1e-9)
	require.InDelta(t, 500.0/10000*100, r.Summary.YieldOnCost, 1e-9, "最近 12 个月（2025-01-05 之后）的分红 ÷ 投入")
	require.InDelta(t, 49, r.Summary.TotalReturn, 1e-9)
	require.NotNil(t, r.Summary.Annualized)
	holdEquityIdentity(t, r)
}

func TestHoldLiquidation(t *testing.T) {
	r, err := Hold(bars(10, 20), nil, Order{Date: "2026-01-01", Shares: 1000}, HoldOptions{Fees: Config{Commission: 0.00025, MinCommission: 5, StampTax: 0.0005}})
	require.NoError(t, err)
	// 卖出 20000：佣金 5 + 印花税 10。
	require.Equal(t, 15.0, r.Summary.SellFee)
	require.Equal(t, 19985.0, r.Summary.LiquidationValue)
	require.Equal(t, 20000.0, r.Summary.FinalEquity, "期末资产不扣卖出成本")
}

func TestValidateHold(t *testing.T) {
	ok := Order{Date: "2026-01-01", Shares: 100}
	require.NoError(t, ValidateHold(ok, free()))
	for name, c := range map[string]struct {
		order Order
		opts  HoldOptions
		want  string
	}{
		"没有股数和现金": {Order{Date: "2026-01-01"}, free(), "至少给一个"},
		"不是整手":    {Order{Date: "2026-01-01", Shares: 150}, free(), "100 股的整数倍"},
		"日期无效":    {Order{Date: "20260101", Shares: 100}, free(), "YYYY-MM-DD"},
		"负数":      {Order{Date: "2026-01-01", Shares: 100, Price: -1}, free(), "不能为负数"},
		"税制":      {ok, HoldOptions{Tax: "hk"}, "none、cn"},
		"税率过大":    {ok, HoldOptions{Tax: "1"}, "0 到 1 之间"},
		"费率":      {ok, HoldOptions{Fees: Config{Commission: 0.5}}, "佣金费率"},
	} {
		require.ErrorContains(t, ValidateHold(c.order, c.opts), c.want, name)
	}
	require.NoError(t, ValidateHold(Order{Date: "2026-01-01", Shares: 150}, HoldOptions{Lot: 1}))
	_, err := Hold(nil, nil, ok, free())
	require.ErrorIs(t, err, ErrNoBars)
}

func TestHoldReference(t *testing.T) {
	prices := []Point{{Date: "2026-01-01", Equity: 5}, {Date: "2026-01-02", Equity: 10}, {Date: "2026-01-03", Equity: 8}, {Date: "2026-01-04", Equity: 12}}
	p := HoldReference(prices, "2026-01-02", 1000)
	require.NotNil(t, p)
	require.InDelta(t, 20, p.TotalReturn, 1e-9)
	require.Equal(t, 1200.0, p.FinalEquity)
	require.InDelta(t, 20, p.MaxDrawdown, 1e-9)
	require.Nil(t, HoldReference(prices, "2026-02-01", 1000))

	require.Equal(t, []ReferencePoint{{"2026-01-02", 1000}, {"2026-01-03", 800}, {"2026-01-04", 1200}}, HoldReferenceCurve(prices, "2026-01-02", 1000))
	require.Equal(t, []ReferencePoint{{"2026-01-02", 333.33}, {"2026-01-03", 266.67}, {"2026-01-04", 400}}, HoldReferenceCurve(prices, "2026-01-02", 333.333))
	require.Nil(t, HoldReferenceCurve(prices, "2026-02-01", 1000))
}
