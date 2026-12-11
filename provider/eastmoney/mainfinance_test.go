package eastmoney

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func TestGetMainFinance(t *testing.T) {
	defer gock.Off()
	gock.New("https://datacenter-web.eastmoney.com").Get("/api/data/v1/get").MatchParam("reportName", "^RPT_F10_FINANCE_MAINFINADATA$").
		MatchParam("filter", `^\(SECUCODE="600519\.SH"\)\(REPORT_TYPE="年报"\)$`).Reply(200).BodyString(`{"success":true,"code":0,"result":{"data":[
{"SECUCODE":"600519.SH","SECURITY_NAME_ABBR":"贵州茅台","ORG_TYPE":"通用","REPORT_DATE":"2025-12-31 00:00:00","NOTICE_DATE":"2026-04-17 00:00:00",
 "ROEJQ":32.51,"XSMLL":91.18,"XSJLL":50.52,"NCO_NETPROFIT":0.7211,"NETCASH_OPERATE_PK":61522204989.35,"OPERATE_INCOME_PK":168858000000,"TOTALOPERATEREVE":172054171890.91,"PARENTNETPROFIT":82320067101.68,"BPS":191.2,"TOTAL_SHARE":1256197800},
{"SECUCODE":"600519.SH","SECURITY_NAME_ABBR":"贵州茅台","ORG_TYPE":"通用","REPORT_DATE":"2024-12-31 00:00:00","NOTICE_DATE":"2025-04-03 00:00:00",
 "ROEJQ":36.02,"XSMLL":91.93,"XSJLL":52.27,"NCO_NETPROFIT":null,"NETCASH_OPERATE_PK":-100,"OPERATE_INCOME_PK":170899152276.34,"TOTALOPERATEREVE":174144069958.25,"PARENTNETPROFIT":-50}]}}`)

	list, err := GetMainFinance(context.Background(), "sh600519", 0)
	require.NoError(t, err)
	require.Len(t, list, 2)
	first := list[0]
	require.Equal(t, "SH600519", first.ExCode)
	require.Equal(t, "贵州茅台", first.Name)
	require.Equal(t, "通用", first.OrgType)
	require.Equal(t, "2025-12-31", first.ReportDate)
	require.Equal(t, "2026-04-17", first.NoticeDate)
	require.InDelta(t, 32.51, *first.ROE, 1e-9)
	require.InDelta(t, 91.18, *first.GrossMargin, 1e-9)
	require.InDelta(t, 50.52, *first.NetMarginRate, 1e-9)
	require.InDelta(t, 0.7211, *first.CashToProfit, 1e-9)
	require.Nil(t, list[1].CashToProfit)

	// 瞬时错误重试一次成功。
	gock.New("https://datacenter-web.eastmoney.com").Get("/api/data/v1/get").MatchParam("reportName", "^RPT_F10_FINANCE_MAINFINADATA$").Reply(502)
	gock.New("https://datacenter-web.eastmoney.com").Get("/api/data/v1/get").MatchParam("reportName", "^RPT_F10_FINANCE_MAINFINADATA$").Reply(200).
		BodyString(`{"success":false,"code":9201,"message":"返回数据为空","result":null}`)
	empty, err := GetMainFinance(context.Background(), "SH600036", 10)
	require.NoError(t, err)
	require.Empty(t, empty)

	_, err = GetMainFinance(context.Background(), "HK00700", 10)
	require.ErrorIs(t, err, ErrUnsupportedCode)
	require.True(t, gock.IsDone())
}
