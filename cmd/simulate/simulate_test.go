package simulate

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func execute(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := NewSimulateCLI()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestOptionsErrorsBeforeNetwork(t *testing.T) {
	// Intercept 拦截全部请求，没有 mock 的请求记为未匹配；不调用 EnableNetworking，否则会打开后面测试的真实网络。
	defer gock.OffAll()
	gock.CleanUnmatchedRequest()
	gock.Intercept()
	gock.DisableNetworking()
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"600036", "--shares", "100"}, "--date"},
		{[]string{"600036", "--date", "2015/06/01", "--shares", "100"}, "--date 须为 YYYY-MM-DD"},
		{[]string{"600036", "--date", "2015-06-01"}, "--shares 和 --cash 至少给一个"},
		{[]string{"600036", "--date", "2015-06-01", "--shares", "150"}, "100 股的整数倍"},
		{[]string{"600036", "--date", "2015-06-01", "--shares", "100", "--at", "noon"}, "--at 只能是 close 或 open"},
		{[]string{"600036", "--date", "2015-06-01", "--shares", "100", "--end", "2015-05-01"}, "早于 --date"},
		{[]string{"600036", "--date", "2015-06-01", "--shares", "100", "--commission", "5"}, "佣金费率"},
		{[]string{"600036", "--date", "2015-06-01", "--cash", "-1"}, "不能为负数"},
	} {
		_, err := execute(t, c.args...)
		require.ErrorContains(t, err, c.want, strings.Join(c.args, " "))
	}
	require.False(t, gock.HasUnmatchedRequest(), "参数错误不联网")
}

const klinePath = "/api/qt/stock/kline/get"

func mockUpstream() {
	gock.New("https://suggest3.sinajs.cn").Get("/suggest/").Reply(200).
		BodyString(`var suggestvalue="招商银行,11,600036,sh600036,招商银行,,招商银行,99,1,ESG,,";`)
	days := `"2026-06-30,10,10,10,10,100,0,0,0,0,0.1","2026-07-01,9,9,9,9,100,0,0,0,0,0.1","2026-07-02,9.5,9.5,9.5,9.5,100,0,0,0,0,0.1"`
	gock.New("https://push2his.eastmoney.com").Get(klinePath).MatchParam("fqt", "0").Persist().Reply(200).
		BodyString(`{"data":{"code":"600036","market":1,"klines":[` + days + `]}}`)
	gock.New("https://datacenter-web.eastmoney.com").Get("/api/data/v1/get").MatchParam("reportName", "RPT_SHAREBONUS_DET").Reply(200).
		BodyString(`{"success":true,"code":0,"result":{"data":[{"REPORT_DATE":"2025-12-31 00:00:00","EX_DIVIDEND_DATE":"2026-07-01 00:00:00","ASSIGN_PROGRESS":"实施分配","PRETAX_BONUS_RMB":10}]}}`)
	gock.New("https://vip.stock.finance.sina.com.cn").Get("/corp/go.php/vISSUE_ShareBonus/stockid/600036.phtml").Reply(200).
		BodyString(`<table id="sharebonus_1"><tr><td>2026-06-01</td><td>0</td><td>0</td><td>10</td><td>实施</td><td>2026-07-01</td><td>2026-06-30</td><td></td><td></td></tr></table>`)
	gock.New("https://finance.sina.com.cn").Get("/realstock/company/sh600036/qfq.js").Persist().Reply(200).
		BodyString(`var sh600036qfq={"total":2,"data":[{"d":"2026-07-01","f":"1"},{"d":"1900-01-01","f":"1.1111111111111112"}]}`)
}

func TestSimulateTable(t *testing.T) {
	defer gock.Off()
	mockUpstream()
	out, err := execute(t, "600036", "--date", "20260630", "--shares", "1000", "--end", "2026-07-02", "--reinvest", "--commission", "0", "--min-commission", "0")
	require.NoError(t, err)
	for _, want := range []string{
		"SH600036，2026-06-30 买入，持有到 2026-07-02",
		"现金分红当天按收盘价整手再投入",
		"总投入", "10000.00",
		"累计现金分红", "1000.00",
		"再投入金额", "900.00",
		"1000 → 1100",
		"等比复权对照",
		"【年度明细】", "【事件流水】",
		"现金分红", "10 派 10 元（东方财富）", "分红再投入",
		"不构成投资建议",
	} {
		require.Contains(t, out, want)
	}
	require.NotContains(t, out, "【提示】", "数据一致时没有提示")
}

func TestSimulateJSON(t *testing.T) {
	defer gock.Off()
	mockUpstream()
	out, err := execute(t, "600036", "--date", "2026-06-30", "--cash", "20000", "--end", "2026-07-02", "--json")
	require.NoError(t, err)
	var data struct {
		ExCode   string `json:"ex_code"`
		Name     string `json:"name"`
		Currency string `json:"currency"`
		Result   struct {
			Summary struct {
				Invested      float64 `json:"invested"`
				InitialShares int64   `json:"initial_shares"`
				Dividends     float64 `json:"dividends"`
				Tax           string  `json:"tax"`
				TotalReturn   float64 `json:"total_return"`
			} `json:"summary"`
			Curve     []map[string]any `json:"curve"`
			Ledger    []map[string]any `json:"ledger"`
			Years     []map[string]any `json:"years"`
			Reference map[string]any   `json:"reference"`
			Warnings  []string         `json:"warnings"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &data), out)
	require.Equal(t, "SH600036", data.ExCode)
	require.Equal(t, "CNY", data.Currency)
	require.Equal(t, 20000.0, data.Result.Summary.Invested)
	require.Equal(t, int64(1900), data.Result.Summary.InitialShares, "默认佣金万 2.5、最低 5 元，20000 元按 10 元买 19 手")
	require.Equal(t, 1900.0, data.Result.Summary.Dividends)
	require.Equal(t, "none", data.Result.Summary.Tax)
	require.Len(t, data.Result.Curve, 3)
	require.Contains(t, data.Result.Curve[0], "dividends_cum")
	require.Len(t, data.Result.Ledger, 2)
	require.Len(t, data.Result.Years, 1)
	require.NotNil(t, data.Result.Reference)
	require.Empty(t, data.Result.Warnings)
}

func TestSimulateUnsupported(t *testing.T) {
	defer gock.Off()
	gock.New("https://suggest3.sinajs.cn").Get("/suggest/").Reply(200).BodyString(`var suggestvalue="沪深300ETF,201,510300,sh510300,沪深300ETF,,沪深300ETF,99,1,,,";`)
	_, err := execute(t, "510300", "--date", "2026-06-30", "--shares", "100")
	require.ErrorContains(t, err, "只支持沪深 A 股个股")
}
