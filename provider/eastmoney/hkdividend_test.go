package eastmoney

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func TestParseHKDividendPlan(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	for _, tt := range []struct {
		plan      string
		currency  string
		amount    *float64
		hkd       *float64
		estimated bool
		scrip     bool
	}{
		{"每股派港币1.602元", "HKD", f(1.602), f(1.602), false, false},
		{"每股派美元0.1元(相当于港币0.784812元(计算值))", "USD", f(0.1), f(0.784812), true, false},
		{"每股派人民币0.201元(相当于港币0.232375元)", "CNY", f(0.201), f(0.232375), false, false},
		{"每股派港币4.46元(可选择以股代息)", "HKD", f(4.46), f(4.46), false, true},
		{"每股派美元0.10元(可选择以股代息)(相当于港币0.779772元)", "USD", f(0.1), f(0.779772), false, true},
		{"每股派美元0.21元(可选择以股代息,相当于港币1.631031元,相当于英镑0.166757元)", "USD", f(0.21), f(1.631031), false, true},
		// 计算值只修饰英镑时，港币金额不是折算的。
		{"每股派美元0.21元(相当于港币1.631031元,相当于英镑0.166757元(计算值))", "USD", f(0.21), f(1.631031), false, false},
		{"每股派美元0.13125元(相当于港币1.027545元(计算值))", "USD", f(0.13125), f(1.027545), true, false},
		{"每股派人民币0.62元(相当于港币0.707157港元(计算值))", "CNY", f(0.62), f(0.707157), true, false},
		// 汇率说明里的港币不是折合金额。
		{"每股派人民币0.2365元(汇率港币1.00元:人民币0.81419元)(相当于港币0.2904元)", "CNY", f(0.2365), f(0.2904), false, false},
		{"每股派人民币0.25元(相等於每股0.3149港元)", "CNY", f(0.25), f(0.3149), false, false},
		{"每股派人民币0.15元(相当于港币股0.1834元)", "CNY", f(0.15), f(0.1834), false, false},
		{"每股派人民币0.62元(相当于港币0.707157港元)", "CNY", f(0.62), f(0.707157), false, false},
		{"每股派港币1.582元(相当于人民币1.322元)", "HKD", f(1.582), f(1.582), false, false},
		{"每股派人民币0.2元", "CNY", f(0.2), nil, false, false},
		// 非现金分配没有金额。
		{"特殊说明:每10股分派1股美团B类普通股股份(相当于每股派18.13港元)", "", nil, nil, false, false},
		{"每12股派送1股红利认股权证", "", nil, nil, false, false},
	} {
		currency, amount, hkd, estimated, scrip := parseHKDividendPlan(tt.plan)
		require.Equal(t, tt.currency, currency, tt.plan)
		require.Equal(t, tt.amount, amount, tt.plan)
		require.Equal(t, tt.hkd, hkd, tt.plan)
		require.Equal(t, tt.estimated, estimated, tt.plan)
		require.Equal(t, tt.scrip, scrip, tt.plan)
	}
}

func TestGetHKDividends(t *testing.T) {
	defer gock.Off()
	gock.New("https://datacenter-web.eastmoney.com").Get("/api/data/v1/get").
		MatchParam("reportName", "RPT_HKF10_MAIN_DIVBASIC").MatchParam("filter", `\(SECURITY_CODE="00005"\)\(IS_BFP="0"\)`).
		Reply(200).BodyString(`{"success":true,"code":0,"result":{"pages":1,"count":2,"data":[
{"SECURITY_CODE":"00005","NOTICE_DATE":"2026-10-14 00:00:00","YEAR":"2026","REPORT_TYPE":"三季度分配","PLAN_EXPLAIN":"每股派美元0.1元(相当于港币0.784812元(计算值))","EX_DIVIDEND_DATE":"2026/11/05","DIVIDEND_DATE":"2026/12/17","TRANSFER_END_DATE":null,"IS_BFP":"0"},
{"SECURITY_CODE":"00005","NOTICE_DATE":"2026-08-04 00:00:00","YEAR":"2026","REPORT_TYPE":"二季度分配","PLAN_EXPLAIN":"每股派美元0.1元(相当于港币0.784088元)","EX_DIVIDEND_DATE":"2026-08-13 00:00:00","DIVIDEND_DATE":null,"TRANSFER_END_DATE":"2026/08/14","IS_BFP":"0"}]}}`)
	got, err := GetHKDividends(context.Background(), "00005")
	require.NoError(t, err)
	require.Len(t, got, 2)
	d := got[0]
	require.Equal(t, "2026-10-14", d.NoticeDate)
	require.Equal(t, "2026", d.FiscalYear)
	require.Equal(t, "三季度分配", d.Type)
	require.Equal(t, "USD", d.Currency)
	require.InDelta(t, 0.1, *d.Amount, 1e-9)
	require.InDelta(t, 0.784812, *d.HKDAmount, 1e-9)
	require.True(t, d.HKDEstimated)
	require.Equal(t, "2026-11-05", d.ExDate)
	require.Equal(t, "2026-12-17", d.PayDate)
	require.Equal(t, "2026-08-13", got[1].ExDate, "两种日期格式统一")
	require.Equal(t, "", got[1].PayDate)
	require.Equal(t, "2026-08-14", got[1].BookClose)
	require.True(t, gock.IsDone())
}

func TestGetHKDividendsEmpty(t *testing.T) {
	defer gock.Off()
	gock.New("https://datacenter-web.eastmoney.com").Get("/api/data/v1/get").
		Reply(200).BodyString(`{"version":null,"result":null,"success":false,"message":"返回数据为空","code":9201}`)
	got, err := GetHKDividends(context.Background(), "02800")
	require.NoError(t, err)
	require.Empty(t, got)
}

func TestSortHKDividends(t *testing.T) {
	items := []*HKDividend{
		{NoticeDate: "2025-05-15", ExDate: "2025-06-11", Type: "特别分配"},
		{NoticeDate: "2024-05-14", ExDate: "2024-06-12", Type: "年度分配"},
		{NoticeDate: "2026-05-13", ExDate: "2026-06-10", Type: "年度分配"},
		{NoticeDate: "2025-05-15", ExDate: "2025-06-11", Type: "年度分配"},
		{NoticeDate: "2025-05-15", ExDate: "2025-07-01", Type: "特别分配"},
	}
	sortHKDividends(items)
	got := make([]string, 0, len(items))
	for _, d := range items {
		got = append(got, d.NoticeDate+" "+d.ExDate+" "+d.Type)
	}
	require.Equal(t, []string{
		"2026-05-13 2026-06-10 年度分配",
		"2025-05-15 2025-07-01 特别分配",
		"2025-05-15 2025-06-11 年度分配",
		"2025-05-15 2025-06-11 特别分配",
		"2024-05-14 2024-06-12 年度分配",
	}, got)
}
