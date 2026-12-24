package edgar

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func balanceByEnd(t *testing.T, f *Facts) map[string]Period {
	t.Helper()
	byEnd := map[string]Period{}
	for _, p := range f.Build(Balance, false, 0).Periods {
		byEnd[p.End] = p
	}
	return byEnd
}

// 只申报 DebtCurrent：短期借款取 DebtCurrent，一年内到期的长期债务留空，即使同一期也申报了 LongTermDebtCurrent（已含在 DebtCurrent 里）。
func TestDebtLinesDebtCurrentOnly(t *testing.T) {
	f, err := parseFacts(1, []byte(`{"facts":{"us-gaap":{
"Revenues":{"units":{"USD":[
 {"start":"2023-01-01","end":"2023-12-31","val":100,"form":"10-K","filed":"2024-02-01"},
 {"start":"2024-01-01","end":"2024-12-31","val":120,"form":"10-K","filed":"2025-02-01"}]}},
"Assets":{"units":{"USD":[
 {"end":"2023-12-31","val":900,"form":"10-K","filed":"2024-02-01"},
 {"end":"2024-12-31","val":1000,"form":"10-K","filed":"2025-02-01"}]}},
"DebtCurrent":{"units":{"USD":[
 {"end":"2023-12-31","val":30,"form":"10-K","filed":"2024-02-01"},
 {"end":"2024-12-31","val":50,"form":"10-K","filed":"2025-02-01"}]}},
"ShortTermBorrowings":{"units":{"USD":[{"end":"2024-12-31","val":20,"form":"10-K","filed":"2025-02-01"}]}},
"LongTermDebtCurrent":{"units":{"USD":[{"end":"2024-12-31","val":25,"form":"10-K","filed":"2025-02-01"}]}},
"InterestExpense":{"units":{"USD":[{"start":"2024-01-01","end":"2024-12-31","val":7,"form":"10-K","filed":"2025-02-01"}]}}
}}}`))
	require.NoError(t, err)
	byEnd := balanceByEnd(t, f)
	require.Len(t, byEnd, 2)
	latest := byEnd["2024-12-31"]
	require.Equal(t, 50.0, value(t, latest, "short_term_borrowings"), "DebtCurrent 优先")
	require.NotContains(t, latest.Values, "current_portion_long_term_debt", "DebtCurrent 已含一年内到期的长期债务，不再单列")
	require.NotContains(t, latest.Filed, "current_portion_long_term_debt")
	require.NotContains(t, latest.Reported, "current_portion_long_term_debt")
	require.Equal(t, "2025-02-01", latest.Filed["short_term_borrowings"])
	require.Equal(t, 30.0, value(t, byEnd["2023-12-31"], "short_term_borrowings"))
	require.Equal(t, 1000.0, value(t, latest, "total_assets"))

	income := f.Build(Income, false, 0)
	require.Len(t, income.Periods, 2)
	require.Equal(t, 7.0, value(t, income.Periods[0], "interest_expense"))
	require.NotContains(t, income.Periods[1].Values, "interest_expense")
}

// ShortTermBorrowings 和 LongTermDebtCurrent 分开申报：两行都有值，由使用方相加；没有 ShortTermBorrowings 时用 CommercialPaper；
// 利息费用没有 InterestExpense 时用 InterestExpenseDebt。
func TestDebtLinesSeparateComponents(t *testing.T) {
	f, err := parseFacts(1, []byte(`{"facts":{"us-gaap":{
"Revenues":{"units":{"USD":[
 {"start":"2023-01-01","end":"2023-12-31","val":100,"form":"10-K","filed":"2024-02-01"},
 {"start":"2024-01-01","end":"2024-12-31","val":120,"form":"10-K","filed":"2025-02-01"}]}},
"Assets":{"units":{"USD":[
 {"end":"2023-12-31","val":900,"form":"10-K","filed":"2024-02-01"},
 {"end":"2024-12-31","val":1000,"form":"10-K","filed":"2025-02-01"}]}},
"ShortTermBorrowings":{"units":{"USD":[{"end":"2024-12-31","val":20,"form":"10-K","filed":"2025-02-01"}]}},
"CommercialPaper":{"units":{"USD":[{"end":"2023-12-31","val":15,"form":"10-K","filed":"2024-02-01"}]}},
"LongTermDebtCurrent":{"units":{"USD":[
 {"end":"2023-12-31","val":10,"form":"10-K","filed":"2024-02-01"},
 {"end":"2024-12-31","val":25,"form":"10-K","filed":"2025-02-01"}]}},
"InterestExpenseDebt":{"units":{"USD":[{"start":"2024-01-01","end":"2024-12-31","val":6,"form":"10-K","filed":"2025-02-01"}]}}
}}}`))
	require.NoError(t, err)
	byEnd := balanceByEnd(t, f)
	latest, older := byEnd["2024-12-31"], byEnd["2023-12-31"]
	require.Equal(t, 20.0, value(t, latest, "short_term_borrowings"))
	require.Equal(t, 25.0, value(t, latest, "current_portion_long_term_debt"))
	require.Equal(t, 15.0, value(t, older, "short_term_borrowings"), "没有 ShortTermBorrowings 时用 CommercialPaper")
	require.Equal(t, 10.0, value(t, older, "current_portion_long_term_debt"))
	require.Equal(t, 6.0, value(t, f.Build(Income, false, 0).Periods[0], "interest_expense"))
}

// IFRS 公司：短期借款、一年内到期的长期借款分别取 ShorttermBorrowings、CurrentPortionOfLongtermBorrowings；利息费用没有 InterestExpense 时用 FinanceCosts。
func TestDebtLinesIFRS(t *testing.T) {
	f, err := parseFacts(1, []byte(`{"facts":{"ifrs-full":{
"Revenue":{"units":{"EUR":[
 {"start":"2023-01-01","end":"2023-12-31","val":100,"form":"20-F","filed":"2024-03-01"},
 {"start":"2024-01-01","end":"2024-12-31","val":120,"form":"20-F","filed":"2025-03-01"}]}},
"Assets":{"units":{"EUR":[{"end":"2024-12-31","val":1000,"form":"20-F","filed":"2025-03-01"}]}},
"ShorttermBorrowings":{"units":{"EUR":[{"end":"2024-12-31","val":40,"form":"20-F","filed":"2025-03-01"}]}},
"CurrentPortionOfLongtermBorrowings":{"units":{"EUR":[{"end":"2024-12-31","val":35,"form":"20-F","filed":"2025-03-01"}]}},
"InterestExpense":{"units":{"EUR":[{"start":"2024-01-01","end":"2024-12-31","val":9,"form":"20-F","filed":"2025-03-01"}]}},
"FinanceCosts":{"units":{"EUR":[
 {"start":"2023-01-01","end":"2023-12-31","val":8,"form":"20-F","filed":"2024-03-01"},
 {"start":"2024-01-01","end":"2024-12-31","val":11,"form":"20-F","filed":"2025-03-01"}]}}
}}}`))
	require.NoError(t, err)
	require.Equal(t, IFRS, f.Standard)
	require.Equal(t, "EUR", f.Currency)
	balance := f.Build(Balance, false, 0)
	require.Len(t, balance.Periods, 1)
	require.Equal(t, 40.0, value(t, balance.Periods[0], "short_term_borrowings"))
	require.Equal(t, 35.0, value(t, balance.Periods[0], "current_portion_long_term_debt"))
	units := map[string]string{}
	for _, line := range balance.Lines {
		units[line.Key] = line.Unit
	}
	require.Equal(t, "EUR", units["short_term_borrowings"])

	income := f.Build(Income, false, 0)
	require.Len(t, income.Periods, 2)
	require.Equal(t, 9.0, value(t, income.Periods[0], "interest_expense"), "InterestExpense 优先")
	require.Equal(t, 8.0, value(t, income.Periods[1], "interest_expense"), "没有 InterestExpense 时用 FinanceCosts")
}

// 补充行不参与识别报告期：只有补充行有值的年份不会出现在报表里，季度报表也不会因为补充行多出季度。
func TestSupplementLinesDoNotAddPeriods(t *testing.T) {
	f, err := parseFacts(1, []byte(`{"facts":{"us-gaap":{
"Revenues":{"units":{"USD":[{"start":"2024-01-01","end":"2024-12-31","val":120,"form":"10-K","filed":"2025-02-01"}]}},
"Assets":{"units":{"USD":[{"end":"2024-12-31","val":1000,"form":"10-K","filed":"2025-02-01"}]}},
"DebtCurrent":{"units":{"USD":[
 {"end":"2023-12-31","val":30,"form":"10-K","filed":"2025-02-01"},
 {"end":"2024-12-31","val":50,"form":"10-K","filed":"2025-02-01"}]}},
"InterestExpense":{"units":{"USD":[
 {"start":"2023-01-01","end":"2023-12-31","val":5,"form":"10-K","filed":"2025-02-01"},
 {"start":"2024-01-01","end":"2024-12-31","val":7,"form":"10-K","filed":"2025-02-01"},
 {"start":"2024-01-01","end":"2024-03-31","val":2,"form":"10-Q","fp":"Q1","filed":"2024-05-01"}]}}
}}}`))
	require.NoError(t, err)
	income := f.Build(Income, false, 0)
	require.Len(t, income.Periods, 1, "2023 年只有利息费用，不算报告期")
	require.Equal(t, 7.0, value(t, income.Periods[0], "interest_expense"))
	require.Equal(t, []string{"2024-12-31"}, f.fiscalYearEnds())

	balance := f.Build(Balance, false, 0)
	require.Len(t, balance.Periods, 1)
	require.Equal(t, 50.0, value(t, balance.Periods[0], "short_term_borrowings"))

	for _, p := range f.Build(Income, true, 0).Periods {
		require.NotEqual(t, "2024-03-31", p.End, "只有利息费用的季度不算报告期")
	}
}

// dropDebtOverlap 只在短期借款取自 DebtCurrent 时去掉一年内到期的长期债务；年度、季度和半年度报表共用这条规则。
func TestDropDebtOverlap(t *testing.T) {
	newPeriod := func() Period {
		p := Period{Values: map[string]*float64{}, Filed: map[string]string{}, Reported: map[string]string{}}
		return p
	}
	for _, tc := range []struct {
		concept string
		kept    bool
	}{{debtCurrentConcept, false}, {"ShortTermBorrowings", true}, {"ShorttermBorrowings", true}, {"", true}} {
		p, picked := newPeriod(), map[string]string{}
		if tc.concept != "" {
			p.set("short_term_borrowings", fact{Val: 50, Filed: "2025-02-01", reported: "2025-02-01", concept: tc.concept}, picked)
		}
		p.set("current_portion_long_term_debt", fact{Val: 25, Filed: "2025-02-01", reported: "2025-02-01", concept: "LongTermDebtCurrent"}, picked)
		dropDebtOverlap(&p, picked)
		if tc.kept {
			require.Equal(t, 25.0, value(t, p, "current_portion_long_term_debt"), tc.concept)
			continue
		}
		require.NotContains(t, p.Values, "current_portion_long_term_debt")
		require.NotContains(t, p.Filed, "current_portion_long_term_debt")
		require.NotContains(t, p.Reported, "current_portion_long_term_debt")
		require.Equal(t, 50.0, value(t, p, "short_term_borrowings"))
	}
}
