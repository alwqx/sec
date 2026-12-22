package backtest

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// holdTaxIdentity 检查扣税后的收益拆分：总收益 = 分红 + 市值变化 − 费用 − 税。
func holdTaxIdentity(t *testing.T, r *HoldResult) {
	t.Helper()
	s := r.Summary
	require.NotNil(t, s.TaxPaid)
	require.InDelta(t, s.FinalEquity-s.Invested, s.Dividends+s.PriceGain-s.Fees-*s.TaxPaid, 0.02, "总收益 = 分红 + 市值变化 − 费用 − 税")
}

func TestParseTax(t *testing.T) {
	for in, want := range map[string]string{"": TaxNone, " None ": TaxNone, "CN": TaxCN, "0.1": "0.1", "0.10": "0.1", "0": "0"} {
		got, _, err := ParseTax(in)
		require.NoError(t, err, in)
		require.Equal(t, want, got, in)
	}
	_, rate, _ := ParseTax("0.2")
	require.Equal(t, 0.2, rate)
	for _, in := range []string{"hk", "-0.1", "1", "10%", "NaN"} {
		_, _, err := ParseTax(in)
		require.Error(t, err, in)
	}
}

func TestCNRate(t *testing.T) {
	for _, c := range []struct {
		acquired, sell string
		want           float64
	}{
		{"2025-03-10", "2025-03-11", 0.2},
		{"2025-03-10", "2025-04-10", 0.2}, // 正好 1 个月，含 1 个月
		{"2025-03-10", "2025-04-11", 0.1},
		{"2025-03-10", "2026-03-10", 0.1}, // 正好 1 年，含 1 年
		{"2025-03-10", "2026-03-11", 0},   // 超过 1 年
		{"2025-01-31", "2025-02-28", 0.2}, // 月末：1 月 31 日加 1 个月是 2 月 28 日
		{"2025-01-31", "2025-03-01", 0.1},
		{"2024-02-29", "2025-02-28", 0.1}, // 闰日加 1 年是 2025-02-28
		{"2024-02-29", "2025-03-01", 0},
	} {
		require.Equal(t, c.want, cnRate(c.acquired, c.sell), "%s → %s", c.acquired, c.sell)
	}
}

// cnCase 在 buy 买入 1000 股，div 日每股派 1 元，最后一个交易日是 end（按这天卖出计算持有期）。
func cnCase(t *testing.T, buy, div, end string) *HoldResult {
	t.Helper()
	r, err := Hold(dated([]string{buy, div, end}, 10, 10, 10), []Action{{ExDate: div, Cash: 1}}, Order{Date: buy, Shares: 1000}, HoldOptions{Tax: "cn"})
	require.NoError(t, err)
	return r
}

func TestHoldTaxCNBrackets(t *testing.T) {
	// 1 个月以内：20%。
	r := cnCase(t, "2026-01-05", "2026-01-12", "2026-02-05")
	require.Equal(t, 1000.0, r.Summary.Dividends, "税前分红不变")
	require.Equal(t, 200.0, *r.Ledger[1].Tax)
	require.Equal(t, 800.0, *r.Summary.DividendsAfterTax)
	require.Equal(t, 200.0, *r.Summary.TaxPaid)
	require.Equal(t, 800.0, r.Summary.FinalCash)
	require.Contains(t, r.Ledger[1].Note, "红利税：持有 1 个月以内 20%")
	require.Equal(t, 200.0, *r.Years[0].Tax)
	require.Contains(t, r.Summary.TaxNote, "按 2026-02-05 全部卖出")
	holdTaxIdentity(t, r)

	// 1 个月到 1 年：10%。
	r = cnCase(t, "2026-01-05", "2026-01-12", "2026-02-06")
	require.Equal(t, 100.0, *r.Summary.TaxPaid)
	require.Contains(t, r.Ledger[1].Note, "持有 1 个月到 1 年 10%")
	holdTaxIdentity(t, r)

	// 超过 1 年：免税，但税后字段仍然输出 0。
	r = cnCase(t, "2025-01-06", "2025-06-12", "2026-01-07")
	require.Equal(t, 0.0, *r.Summary.TaxPaid)
	require.Equal(t, 1000.0, *r.Summary.DividendsAfterTax)
	require.Zero(t, *r.Ledger[1].Tax)
	holdTaxIdentity(t, r)
}

func TestHoldTaxCNYearBoundary(t *testing.T) {
	// 2025-03-10 买入：2026-03-10 卖出正好 1 年，10%；2026-03-11 卖出超过 1 年，免税。
	r := cnCase(t, "2025-03-10", "2025-07-01", "2026-03-10")
	require.Equal(t, 100.0, *r.Summary.TaxPaid)
	r = cnCase(t, "2025-03-10", "2025-07-01", "2026-03-11")
	require.Equal(t, 0.0, *r.Summary.TaxPaid)
}

func TestHoldTaxCNBonusFaceValue(t *testing.T) {
	// 10 送 3：1000 股送 300 股，按面值 1 元计 300 元应税，持有 1 个月以内 20% 即 60 元，从现金里扣。
	r, err := Hold(dated([]string{"2026-01-05", "2026-01-12", "2026-01-20"}, 10, 8, 8), []Action{{ExDate: "2026-01-12", Bonus: 0.3}}, Order{Date: "2026-01-05", Shares: 1000}, HoldOptions{Tax: "cn"})
	require.NoError(t, err)
	require.Equal(t, int64(1300), r.Summary.FinalShares)
	require.Equal(t, HoldBonus, r.Ledger[1].Type)
	require.Equal(t, 60.0, *r.Ledger[1].Tax)
	require.Contains(t, r.Ledger[1].Note, "送股按面值 1 元计税")
	require.Equal(t, -60.0, r.Summary.FinalCash, "没有现金时税额记为负现金")
	require.Equal(t, []string{"2026-01-12 送股税 60.00 元超过账上现金，现金记为 -60.00 元，相当于需要另行补缴（实际在卖出时从卖出款中扣）"}, r.Warnings)
	require.Equal(t, 60.0, *r.Summary.TaxPaid)
	require.Equal(t, 0.0, *r.Summary.DividendsAfterTax, "送股的税不算在现金分红里")
	holdTaxIdentity(t, r)

	// 10 派 1 送 3 转 2：现金 100 元税 20，送股 300 元税 60，转增不计税。
	r, err = Hold(dated([]string{"2026-01-05", "2026-01-12", "2026-01-20"}, 10, 6, 6), []Action{{ExDate: "2026-01-12", Cash: 0.1, Bonus: 0.3, Transfer: 0.2}}, Order{Date: "2026-01-05", Shares: 1000}, HoldOptions{Tax: "cn"})
	require.NoError(t, err)
	require.Equal(t, int64(1500), r.Summary.FinalShares)
	require.Equal(t, 20.0, *r.Ledger[1].Tax)
	require.Equal(t, 60.0, *r.Ledger[2].Tax)
	require.Equal(t, 80.0, *r.Summary.TaxPaid)
	require.Equal(t, 80.0, *r.Summary.DividendsAfterTax)
	require.Empty(t, r.Warnings, "现金分红到账后够付送股税，不提示")
	holdTaxIdentity(t, r)
}

func TestHoldTaxCNTransferFree(t *testing.T) {
	r, err := Hold(dated([]string{"2026-01-05", "2026-01-12", "2026-01-20"}, 10, 5, 5), []Action{{ExDate: "2026-01-12", Transfer: 1}}, Order{Date: "2026-01-05", Shares: 1000}, HoldOptions{Tax: "cn"})
	require.NoError(t, err)
	require.Equal(t, int64(2000), r.Summary.FinalShares)
	require.Zero(t, *r.Ledger[1].Tax)
	require.Equal(t, 0.0, *r.Summary.TaxPaid)
	require.NotContains(t, r.Ledger[1].Note, "计税")
}

func TestHoldTaxCNReinvestLot(t *testing.T) {
	// 2025-01-06 买入 1000 股，2025-06-10 每股派 1 元（卖出日 2026-03-02 时原股份超过 1 年，免税），
	// 当天按 10 元再投入 100 股；2026-02-10 再派 1 元：原 1000 股免税，再投入的 100 股持有不到 1 年，10% 即 10 元。
	dates := []string{"2025-01-06", "2025-06-10", "2026-02-10", "2026-03-02"}
	actions := []Action{{ExDate: "2025-06-10", Cash: 1}, {ExDate: "2026-02-10", Cash: 1}}
	r, err := Hold(dated(dates, 10, 10, 10, 10), actions, Order{Date: "2025-01-06", Shares: 1000}, HoldOptions{Tax: "cn", Reinvest: true})
	require.NoError(t, err)
	require.Equal(t, HoldDividend, r.Ledger[1].Type)
	require.Zero(t, *r.Ledger[1].Tax)
	require.Equal(t, HoldReinvest, r.Ledger[2].Type)
	require.Equal(t, int64(100), r.Ledger[2].Shares)
	require.Equal(t, HoldDividend, r.Ledger[3].Type)
	require.Equal(t, 1100.0, r.Ledger[3].Amount)
	require.Equal(t, 10.0, *r.Ledger[3].Tax)
	require.Contains(t, r.Ledger[3].Note, "2025-01-06 取得的 1000 股持有超过 1 年免税")
	require.Contains(t, r.Ledger[3].Note, "2025-06-10 取得的 100 股持有 1 个月到 1 年 10%")
	require.Equal(t, 10.0, *r.Summary.TaxPaid)
	holdTaxIdentity(t, r)
}

func TestHoldTaxCNLotsAfterBonus(t *testing.T) {
	// 送转得到的股份随原股份计算持有期：1000 股 10 转 10 后 2000 股都按买入日算，超过 1 年免税。
	dates := []string{"2025-01-06", "2025-03-03", "2025-06-10", "2026-03-02"}
	actions := []Action{{ExDate: "2025-03-03", Transfer: 1}, {ExDate: "2025-06-10", Cash: 1}}
	r, err := Hold(dated(dates, 10, 5, 5, 5), actions, Order{Date: "2025-01-06", Shares: 1000}, HoldOptions{Tax: "cn"})
	require.NoError(t, err)
	require.Equal(t, 2000.0, r.Summary.Dividends)
	require.Equal(t, 0.0, *r.Summary.TaxPaid)
}

func TestScaleLots(t *testing.T) {
	lots := []taxLot{{"2025-01-01", 1300}, {"2025-06-01", 100}}
	// 1400 × 1.33 = 1862；按批次 1729 + 133 = 1862，没有剩余。
	scaleLots(lots, 1.33, floorShares(1400*1.33))
	require.Equal(t, int64(1862), lots[0].shares+lots[1].shares)
	lots = []taxLot{{"2025-01-01", 150}, {"2025-06-01", 150}}
	// 300 × 1.01 = 303；每批 150 × 1.01 向下取整是 151，合计 302，剩下的 1 股并入最早的一批。
	scaleLots(lots, 1.01, floorShares(300*1.01))
	require.Equal(t, []taxLot{{"2025-01-01", 152}, {"2025-06-01", 151}}, lots, "取整剩下的股数并入最早的一批")
}

func TestHoldTaxFixed(t *testing.T) {
	data := bars(10, 9, 9)
	r, err := Hold(data, []Action{{ExDate: "2026-01-02", Cash: 1, Bonus: 0.3}}, Order{Date: "2026-01-01", Shares: 1000}, HoldOptions{Tax: "0.10"})
	require.NoError(t, err)
	require.Equal(t, "0.1", r.Summary.Tax)
	require.Equal(t, "0.1", r.Options.Tax)
	require.Equal(t, 100.0, *r.Ledger[1].Tax)
	require.Zero(t, *r.Ledger[2].Tax, "固定税率只对现金分红扣税")
	require.Equal(t, 900.0, *r.Summary.DividendsAfterTax)
	require.Equal(t, "固定税率 10%：每笔现金分红入账时扣税，送转不计税", r.Summary.TaxNote)
	holdTaxIdentity(t, r)

	// 再投入用税后现金：900 元按 9 元买 100 股。
	r, err = Hold(data, []Action{{ExDate: "2026-01-02", Cash: 1}}, Order{Date: "2026-01-01", Shares: 1000}, HoldOptions{Tax: "0.1", Reinvest: true})
	require.NoError(t, err)
	require.Equal(t, int64(100), r.Ledger[2].Shares)
	require.Equal(t, 0.0, r.Summary.FinalCash)
	holdTaxIdentity(t, r)
}

func TestHoldTaxNoneUnchanged(t *testing.T) {
	r, err := Hold(bars(10, 9, 9), []Action{{ExDate: "2026-01-02", Cash: 1, Bonus: 0.3}}, Order{Date: "2026-01-01", Shares: 1000}, free())
	require.NoError(t, err)
	require.Equal(t, TaxNone, r.Summary.Tax)
	require.Nil(t, r.Summary.TaxPaid)
	require.Nil(t, r.Summary.DividendsAfterTax)
	require.Empty(t, r.Summary.TaxNote)
	for _, e := range r.Ledger {
		require.Nil(t, e.Tax)
		require.NotContains(t, e.Note, "税")
	}
}

func TestHoldTaxCNReinvestAfterNegativeCash(t *testing.T) {
	// 1000 股 10 送 3，送股税 300 × 20% = 60，现金 −60；再派 1 元：1300 − 260 税 = 1040 入账，先补 60，现金 980。
	// 再投入只能用 980：按 10 元买不起一手，不能按 1040 买 100 股把现金扣成 −20。
	dates := []string{"2026-01-05", "2026-01-12", "2026-01-19", "2026-01-26"}
	actions := []Action{{ExDate: "2026-01-12", Bonus: 0.3}, {ExDate: "2026-01-19", Cash: 1}}
	r, err := Hold(dated(dates, 10, 10, 10, 10), actions, Order{Date: "2026-01-05", Shares: 1000}, HoldOptions{Tax: "cn", Reinvest: true})
	require.NoError(t, err)
	require.Equal(t, 260.0, *r.Ledger[2].Tax)
	require.Equal(t, 980.0, r.Ledger[2].CashAfter)
	require.Len(t, r.Ledger, 3, "现金不够一手，不再投入")
	require.Equal(t, 980.0, r.Summary.FinalCash)
	holdTaxIdentity(t, r)

	// 一手 1 股时按 980 元买 98 股，现金正好用完，不会透支。
	r, err = Hold(dated(dates, 10, 10, 10, 10), actions, Order{Date: "2026-01-05", Shares: 1000}, HoldOptions{Tax: "cn", Reinvest: true, Lot: 1})
	require.NoError(t, err)
	require.Equal(t, HoldReinvest, r.Ledger[3].Type)
	require.Equal(t, int64(98), r.Ledger[3].Shares)
	require.Equal(t, 0.0, r.Summary.FinalCash)
	for _, p := range r.Curve[2:] {
		require.GreaterOrEqual(t, p.Cash, 0.0, "补上欠税后现金不再为负")
	}
	holdTaxIdentity(t, r)
}

func TestParseTaxNegativeZero(t *testing.T) {
	for _, in := range []string{"-0", "-0.0"} {
		_, _, err := ParseTax(in)
		require.Error(t, err, in)
	}
}

func TestHoldTaxZeroFieldsPresent(t *testing.T) {
	// 免税时税额字段仍是 0（不是 nil），和 summary.tax_paid 一致；买入、再投入流水没有税额。
	r := cnCase(t, "2025-01-06", "2025-06-12", "2026-01-07")
	require.Nil(t, r.Ledger[0].Tax)
	require.NotNil(t, r.Ledger[1].Tax)
	require.Zero(t, *r.Ledger[1].Tax)
	for _, y := range r.Years {
		require.NotNil(t, y.Tax, y.Year)
	}
}

func TestTaxOnGroupsLots(t *testing.T) {
	rule := taxRule{kind: TaxCN, sell: "2026-03-02"}
	lots := []taxLot{{"2020-01-02", 1000}, {"2021-07-01", 50}, {"2022-07-01", 50}, {"2025-07-01", 100}}
	tax, note := rule.taxOn(lots, 1)
	require.Equal(t, 10.0, tax)
	require.Equal(t, "红利税：2020-01-02 至 2022-07-01 取得的 3 批共 1100 股持有超过 1 年免税，2025-07-01 取得的 100 股持有 1 个月到 1 年 10%", note)
}
