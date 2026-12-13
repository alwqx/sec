package pbc

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/stretchr/testify/require"
)

func reportSample(t *testing.T, period string) loanReport {
	t.Helper()
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(sample(t, "loan-report-"+period)))
	require.NoError(t, err)
	report, err := parseLoanReport(doc, period)
	require.NoError(t, err)
	return report
}

func TestRMBLoans(t *testing.T) {
	files := map[string]string{
		statisticsPath:       `<a href="/year2026.html">2026年统计数据</a>`,
		"/year2026.html":     `<a href="/credit.html">金融机构信贷收支统计 Sources and Uses</a>`,
		"/credit.html":       `<table><tr><td>金融机构人民币信贷收支表<br>RMB</td><td><a href="/loans.htm">htm</a></td></tr><tr><td>存款类金融机构人民币信贷收支表</td><td><a href="/wrong.htm">htm</a></td></tr></table>`,
		"/loans.htm":         sample(t, "loans-2026"),
		financialReportsPath: `<a href="/r202609.html">2026年前三季度金融统计数据报告</a><a href="/r202608.html">2026年8月金融统计数据报告</a><a href="/old.html">2026年7月金融统计数据报告</a>`,
		"/r202609.html":      sample(t, "loan-report-202609"), "/r202608.html": sample(t, "loan-report-202608"),
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if body, ok := files[r.URL.Path]; ok {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, body)
		} else {
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := NewClient(t.TempDir())
	client.origin = server.URL
	req := LoanRequest{"202609", "202609"}
	items, err := client.RMBLoans(context.Background(), req)
	require.NoError(t, err)
	require.Len(t, items, 1)
	item := items[0]
	require.Equal(t, 2834357.83, *item.Balance)
	require.Equal(t, 2834400.0, *item.ReportedBalance, "不要覆盖精确余额表为报告四舍五入值")
	require.Equal(t, 4.8, *item.YoY)
	require.Equal(t, 10800.0, *item.MonthlyFlow)
	require.Equal(t, 115200.0, *item.YTDFlow)
	require.Equal(t, "difference-of-rounded-ytd-releases", item.MonthlyFlowMethod)
	require.True(t, item.MonthlyFlowApproximate)
	require.Equal(t, server.URL+"/r202608.html", item.PreviousReportSource)
	require.Equal(t, "2026-10-14", item.ReportPublishedDate)
	require.Len(t, item.Components, 7)
	for _, part := range item.Components {
		if part.Key == "households" {
			require.Equal(t, 822369.11, *part.Balance)
			require.Equal(t, -10300.0, *part.YTDFlow)
			require.Equal(t, 0.0, *part.MonthlyFlow)
		}
		if part.Key == "households-short" {
			require.Equal(t, -900.0, *part.MonthlyFlow)
		}
		if part.Key == "enterprises-long" {
			require.Equal(t, 8900.0, *part.MonthlyFlow)
		}
	}
	require.Equal(t, int32(7), calls.Load())
	cached, err := client.RMBLoans(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, item.Balance, cached[0].Balance)
	require.Equal(t, item.ReportFetchedAt, cached[0].ReportFetchedAt)
	require.Equal(t, int32(7), calls.Load())
	client.Refresh = true
	_, err = client.RMBLoans(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, int32(14), calls.Load())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = client.RMBLoans(ctx, req)
	require.ErrorIs(t, err, context.Canceled)
}

func TestRMBLoansKeepsReportWhenBalanceMissing(t *testing.T) {
	files := map[string]string{
		statisticsPath:       `<a href="/year2026.html">2026年统计数据</a>`,
		"/year2026.html":     `<a href="/credit.html">金融机构信贷收支统计 Sources and Uses</a>`,
		"/credit.html":       `<table><tr><td>金融机构人民币信贷收支表<br>RMB</td><td><a href="/loans.htm">htm</a></td></tr></table>`,
		"/loans.htm":         strings.Replace(sample(t, "loans-2026"), "2834357.83", "", 1),
		financialReportsPath: `<a href="/r202609.html">2026年前三季度金融统计数据报告</a><a href="/r202608.html">2026年8月金融统计数据报告</a>`,
		"/r202609.html":      sample(t, "loan-report-202609"), "/r202608.html": sample(t, "loan-report-202608"),
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if body, ok := files[r.URL.Path]; ok {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, body)
		} else {
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := NewClient(t.TempDir())
	client.origin = server.URL
	items, err := client.RMBLoans(context.Background(), LoanRequest{"202609", "202609"})
	require.NoError(t, err)
	require.Len(t, items, 1, "余额表未更新时不丢弃已发布的报告值")
	require.Nil(t, items[0].Balance)
	require.Equal(t, 4.8, *items[0].YoY)
	require.Equal(t, 104400.0, *items[0].PreviousYTDFlow)
	items, err = client.RMBLoans(context.Background(), LoanRequest{"202610", "202610"})
	require.NoError(t, err)
	require.Empty(t, items, "没有报告的空模板月份仍不输出")
}

func TestLoanReportPeriods(t *testing.T) {
	september := reportSample(t, "202609")
	require.Equal(t, 3596300.0, *september.M2Balance)
	require.Equal(t, 7.2, *september.M2YoY)
	require.Equal(t, 1167600.0, *september.M1Balance)
	require.Equal(t, 3.2, *september.M1YoY)
	require.Equal(t, 2834400.0, *september.Balance)
	require.Equal(t, 115200.0, *september.YTD["total"], "不能选到社融的11.50万亿元")
	require.Equal(t, -11400.0, *september.YTD["households-short"])
	november := reportSample(t, "202111")
	require.Equal(t, 12700.0, *november.Monthly["total"])
	require.Nil(t, november.YTD["total"], "月份后的逗号不能导致单月值被当作累计")
	december := reportSample(t, "202112")
	require.Equal(t, 199500.0, *december.YTD["total"])
	require.Equal(t, 11300.0, *december.Monthly["total"], "年报另列的本月新增应优先保留")
	require.Equal(t, 120200.0, *december.YTD["enterprises"])
	require.Nil(t, december.Monthly["enterprises"])
	n, method, approx := monthlyLoanFlow("202112", "total", december, november)
	require.Equal(t, 11300.0, *n)
	require.Equal(t, "published-monthly", method)
	require.False(t, approx)
	n, _, _ = monthlyLoanFlow("202112", "enterprises", december, november)
	require.Nil(t, n, "没有相邻累计分项时不能作差")
	april := reportSample(t, "202204")
	require.Equal(t, 6454.0, *april.Monthly["total"])
	require.Equal(t, -2170.0, *april.Monthly["households"])
	require.Nil(t, april.Monthly["households-short"], "住房/消费/经营贷款不能替代短期/中长期分组")
	require.Equal(t, 2652.0, *april.Monthly["enterprises-long"])
	february := reportSample(t, "202602")
	require.Equal(t, 56100.0, *february.YTD["total"])
	n, _, _ = monthlyLoanFlow("202602", "total", february, loanReport{})
	require.Nil(t, n)
	jan := loanReport{Period: "202601", YTD: map[string]*float64{"total": february.YTD["total"]}}
	n, method, approx = monthlyLoanFlow("202601", "total", jan, loanReport{})
	require.Equal(t, 56100.0, *n)
	require.Equal(t, "january-published-ytd", method)
	require.False(t, approx)
	require.Equal(t, "202609", financialReportPeriod("2026年前三季度金融统计数据报告"))
	require.Equal(t, "202612", financialReportPeriod("2026年金融统计数据报告"))
	require.Empty(t, financialReportPeriod("2026年三季度小额贷款公司统计数据报告"))
}

func TestLoanBalanceAndUnknownScope(t *testing.T) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(sample(t, "loans-2026")))
	require.NoError(t, err)
	balances, err := parseLoanBalances(doc, 2026)
	require.NoError(t, err)
	require.Equal(t, 837279.32, *balances.Values["202601"]["households"])
	require.Equal(t, 205060.9, *balances.Values["202601"]["households-short"])
	require.Equal(t, 492689.19, *balances.Values["202601"]["enterprises-short"], "相同短期贷款标签需按部门区分")
	require.Nil(t, balances.Values["202610"]["total"])
	body := `<html><body><div id="zoom"><p>月末人民币贷款余额100万亿元，同比增长5%。</p><p>未知期间人民币贷款增加2万亿元。分部门看，住户贷款增加100亿元，其中短期贷款增加20亿元；企（事）业单位贷款增加200亿元。</p></div></body></html>`
	doc, err = goquery.NewDocumentFromReader(strings.NewReader(body))
	require.NoError(t, err)
	_, err = parseLoanReport(doc, "202609")
	require.ErrorContains(t, err, "所属期间")
	body = strings.Replace(body, "未知期间", "1—9月", 1)
	doc, err = goquery.NewDocumentFromReader(strings.NewReader(body))
	require.NoError(t, err)
	report, err := parseLoanReport(doc, "202609")
	require.NoError(t, err)
	require.Equal(t, 20000.0, *report.YTD["total"])
	require.Nil(t, report.Monthly["total"], "累计日期尾部的9月不能误作单月发布值")
	_, err = NewClient("").RMBLoans(context.Background(), LoanRequest{"202609", "202601"})
	require.ErrorContains(t, err, "不能晚于")
}

func TestMoneySupplyParsing(t *testing.T) {
	balance, yoy := parseMoneyPair(narrowMoneyPattern, "狭义货币(M1)余额63.23万亿元,同比下降6.6%")
	require.Equal(t, 632300.0, *balance)
	require.Equal(t, -6.6, *yoy)
	balance, yoy = parseMoneyPair(moneySupplyPattern, "广义货币（M2）余额为359.63万亿元，同比增长7.2%")
	require.Equal(t, 3596300.0, *balance)
	require.Equal(t, 7.2, *yoy)
}

func TestLoanReportPagination(t *testing.T) {
	report := sample(t, "loan-report-202609")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case financialReportsPath:
			fmt.Fprint(w, `<a href="/" tagname="/page2.html">下一页</a>`)
		case "/page2.html":
			fmt.Fprint(w, `<a href="/report.html">2026年前三季度金融统计数据报告</a>`)
		case "/report.html":
			fmt.Fprint(w, report)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := NewClient("")
	client.origin = server.URL
	reports, err := client.loanReports(context.Background(), LoanRequest{"202609", "202609"})
	require.NoError(t, err)
	require.Len(t, reports, 1)
	require.Equal(t, 115200.0, *reports["202609"].YTD["total"])
	money, err := client.MoneySupply(context.Background(), MoneySupplyRequest{"202608", "202609"})
	require.NoError(t, err)
	require.Len(t, money, 2)
	require.Nil(t, money[0].M1Balance)
	require.Contains(t, money[0].Note, "目录未检索到")
	require.Equal(t, "revised-2025", money[1].M1Definition)
	require.Equal(t, 3596300.0, *money[1].M2Balance)
}

func TestRMBLoanBalances(t *testing.T) {
	files := map[string]string{
		statisticsPath:   `<a href="/year2026.html">2026年统计数据</a>`,
		"/year2026.html": `<a href="/credit.html">金融机构信贷收支统计 Sources and Uses</a>`,
		"/credit.html":   `<table><tr><td>金融机构人民币信贷收支表<br>RMB</td><td><a href="/loans.htm">htm</a></td></tr><tr><td>存款类金融机构人民币信贷收支表</td><td><a href="/wrong.htm">htm</a></td></tr></table>`,
		"/loans.htm":     sample(t, "loans-2026"),
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path == financialReportsPath {
			t.Fatalf("RMBLoanBalances 不应请求金融统计报告列表: %s", r.URL.Path)
		}
		if body, ok := files[r.URL.Path]; ok {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, body)
		} else {
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := NewClient(t.TempDir())
	client.origin = server.URL
	req := LoanRequest{"202609", "202610"}
	items, err := client.RMBLoanBalances(context.Background(), req)
	require.NoError(t, err)
	require.Len(t, items, 1, "未发布的 202610 空模板列不应输出")
	item := items[0]
	require.Equal(t, "202609", item.Period)
	require.Equal(t, 2834357.83, *item.Balance)
	require.Nil(t, item.ReportedBalance)
	require.Nil(t, item.YoY)
	require.Empty(t, item.ReportSource)
	require.Equal(t, server.URL+"/loans.htm", item.BalanceSource)
	require.Len(t, item.Components, 7)
	byKey := map[string]LoanComponent{}
	for _, part := range item.Components {
		byKey[part.Key] = part
	}
	require.Equal(t, 629811.86, *byKey["households-long"].Balance)
	require.NotNil(t, byKey["enterprises-long"].Balance)
	require.Equal(t, int32(4), calls.Load())

	cached, err := client.RMBLoanBalances(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, item.Balance, cached[0].Balance)
	require.Equal(t, int32(4), calls.Load())
}

func TestRMBLoanBalancesSkipsUnpublishedCurrentYear(t *testing.T) {
	files := map[string]string{
		statisticsPath:   `<a href="/year2026.html">2026年统计数据</a>`,
		"/year2026.html": `<a href="/credit.html">金融机构信贷收支统计 Sources and Uses</a>`,
		"/credit.html":   `<table><tr><td>金融机构人民币信贷收支表<br>RMB</td><td><a href="/loans.htm">htm</a></td></tr></table>`,
		"/loans.htm":     sample(t, "loans-2026"),
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if body, ok := files[r.URL.Path]; ok {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, body)
		} else {
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := NewClient("")
	client.origin = server.URL
	// 2027 年 2 月上旬：北京时间已进入 2027 年，目录有 2026 年表但尚无 2027 年统计数据页面。
	client.now = func() time.Time { return time.Date(2027, 2, 5, 2, 0, 0, 0, time.UTC) }
	items, err := client.RMBLoanBalances(context.Background(), LoanRequest{"202609", "202701"})
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "202609", items[0].Period)

	// 历史年份缺失（如 2025 年目录缺失）不能静默跳过，必须报错。
	_, err = client.RMBLoanBalances(context.Background(), LoanRequest{"202509", "202609"})
	require.ErrorContains(t, err, "人民银行目录缺少 2025年统计数据")
}
