package corpaction

import (
	"testing"

	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/sina"
	"github.com/stretchr/testify/require"
)

func TestEvents(t *testing.T) {
	plans := []*eastmoney.DividendPlan{
		{ReportDate: "2025-12-31", ExDate: "2026-07-10", Progress: "实施分配", CashPerTen: 10, StockPerTen: 3},
		{ReportDate: "2026-06-30", ExDate: "", Progress: "实施分配", CashPerTen: 5},
		{ReportDate: "2026-06-30", ExDate: "2026-12-01", Progress: "董事会预案", CashPerTen: 5},
		nil,
	}
	require.Equal(t, []Event{{Report: "2025-12-31", ExDate: "2026-07-10", Cash: 10, Ratio: 3}}, Events(plans))
	require.Equal(t, []Event{}, Events(nil))
}

func TestCashAndMismatches(t *testing.T) {
	events := []Event{{ExDate: "2026-07-10", Cash: 10}, {ExDate: "2026-07-10", Cash: 2}, {ExDate: "2026-08-01", Ratio: 5}}
	cash := CashByDate(events)
	require.Equal(t, map[string]float64{"2026-07-10": 1.2}, cash, "同一天合计，没有现金的不计入")
	check := []sina.Dividend{
		{DividendedDate: "2026-07-10", Bonus: 10},
		{DividendedDate: "2026-07-10", Bonus: 2},
		{DividendedDate: "2026-06-01", Bonus: 3},
		{DividendedDate: "2025-01-01", Bonus: 3},
		{DividendedDate: "--", Bonus: 3},
	}
	sinaCash := SinaCash(check, "2025-01-01", "2026-12-31")
	require.Len(t, sinaCash, 2, "since 不含")
	require.InDelta(t, 1.2, sinaCash["2026-07-10"], 1e-9)
	mismatches := Mismatches(cash, sinaCash)
	require.Len(t, mismatches, 1)
	require.Equal(t, "2026-06-01", mismatches[0].ExDate)
	require.Nil(t, mismatches[0].EastMoney)
	require.Len(t, SinaCash(check, "", "2026-12-31"), 3, "since 为空时不限开始")
}
