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
	for _, c := range []struct {
		code, suggest, want string
	}{
		{"SH000001", `var suggestvalue="上证指数,11,000001,sh000001,上证指数,,上证指数,99,1,,,";`, "指数"},
		{"$.DJI", `var suggestvalue="道琼斯,41,.dji,.dji,道琼斯,,道琼斯,99,1,,,";`, "指数"},
		{"OF005827", `var suggestvalue="易方达蓝筹精选混合,22,005827,of005827,易方达蓝筹精选混合,,易方达蓝筹精选混合,99,1,,,";`, "场外基金"},
	} {
		func() {
			defer gock.Off()
			gock.New("https://suggest3.sinajs.cn").Get("/suggest/").Reply(200).BodyString(c.suggest)
			_, err := execute(t, c.code, "--date", "2026-06-30", "--shares", "100")
			require.ErrorContains(t, err, c.want, c.code)
		}()
	}
}

func TestSimulateETF(t *testing.T) {
	defer gock.Off()
	// 新浪搜索对 510300 只返回 OF510300，对 SH510300 返回空；两种输入都能识别为 SH510300 并带出基金名称。
	gock.New("https://suggest3.sinajs.cn").Get("/suggest/.*key=510300$").Persist().Reply(200).
		BodyString(`var suggestvalue="沪深300ETF,22,510300,of510300,沪深300ETF,,沪深300ETF,99,1,,,";`)
	gock.New("https://suggest3.sinajs.cn").Get("/suggest/.*key=SH510300$").Persist().Reply(200).
		BodyString(`var suggestvalue="";`)
	rawDays := `"2026-06-30,4.000,4.000,4.000,4.000,100,0,0,0,0,0.1","2026-07-01,3.900,3.900,3.900,3.900,100,0,0,0,0,0.1"`
	qfqDays := `"2026-06-30,3.900,3.900,3.900,3.900,100,0,0,0,0,0.1","2026-07-01,3.900,3.900,3.900,3.900,100,0,0,0,0,0.1"`
	gock.New("https://push2his.eastmoney.com").Get(klinePath).MatchParam("fqt", "0").Persist().Reply(200).
		BodyString(`{"data":{"code":"510300","market":1,"klines":[` + rawDays + `]}}`)
	gock.New("https://push2his.eastmoney.com").Get(klinePath).MatchParam("fqt", "1").Persist().Reply(200).
		BodyString(`{"data":{"code":"510300","market":1,"klines":[` + qfqDays + `]}}`)
	gock.New("https://finance.sina.com.cn").Get("/realstock/company/sh510300/qfq.js").Persist().Reply(200).
		BodyString(`var sh510300qfq={"total":2,"data":[{"d":"2026-07-01","f":"1","s":"1","u":"0"},{"d":"1900-01-01","f":"1","s":"1","u":"0.1"}]}`)

	for _, code := range []string{"510300", "SH510300"} {
		out, err := execute(t, code, "--date", "2026-06-30", "--shares", "1000", "--end", "2026-07-01")
		require.NoError(t, err, code)
		for _, want := range []string{
			"沪深300ETF SH510300",
			"新浪差价复权因子反推事件",
			"沪深基金卖出无印花税",
			"1000 份，成交价 4.000",
			"持仓 1000 份 × 收盘 3.900",
			"扣佣金 5.00，无印花税",
			"每股派 0.1（复权因子）",
		} {
			require.Contains(t, out, want, code)
		}
	}

	outJSON, err := execute(t, "510300", "--date", "2026-06-30", "--shares", "1000", "--end", "2026-07-01", "--json")
	require.NoError(t, err)
	var data struct {
		ExCode   string `json:"ex_code"`
		Currency string `json:"currency"`
		Result   struct {
			Options struct {
				Lot  int64 `json:"lot"`
				Fees struct {
					StampTax float64 `json:"stamp_tax"`
				} `json:"fees"`
			} `json:"options"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(outJSON), &data))
	require.Equal(t, "SH510300", data.ExCode)
	require.Equal(t, "CNY", data.Currency)
	require.Equal(t, int64(100), data.Result.Options.Lot)
	require.Zero(t, data.Result.Options.Fees.StampTax)
}

func TestSimulateUS(t *testing.T) {
	defer gock.Off()
	gock.New("https://suggest3.sinajs.cn").Get("/suggest/").Persist().Reply(200).
		BodyString(`var suggestvalue="AAPL,41,aapl,aapl,苹果,,苹果,99,1,ESG,,,";`)
	rawDays := `"2020-08-28,400,400,400,400,100,0,0,0,0,0.1","2020-08-31,100,100,100,100,100,0,0,0,0,0.1","2020-11-06,99.795,99.795,99.795,99.795,100,0,0,0,0,0.1"`
	qfqDays := `"2020-08-28,99.795,99.795,99.795,99.795,100,0,0,0,0,0.1","2020-08-31,99.795,99.795,99.795,99.795,100,0,0,0,0,0.1","2020-11-06,99.795,99.795,99.795,99.795,100,0,0,0,0,0.1"`
	gock.New("https://push2his.eastmoney.com").Get(klinePath).MatchParam("fqt", "0").Persist().Reply(200).
		BodyString(`{"data":{"code":"AAPL","market":105,"klines":[` + rawDays + `]}}`)
	gock.New("https://push2his.eastmoney.com").Get(klinePath).MatchParam("fqt", "1").Persist().Reply(200).
		BodyString(`{"data":{"code":"AAPL","market":105,"klines":[` + qfqDays + `]}}`)
	gock.New("https://finance.sina.com.cn").Get("/us_stock/company/reinstatement/AAPL_qfq.js").Persist().Reply(200).
		BodyString(`var AAPL_qfq={"total":3,"data":[{"d":"2020-11-06","f":"1","c":"0"},{"d":"2020-08-31","f":"1","c":"-0.205"},{"d":"1970-01-01","f":"0.25","c":"-0.205"}]}`)

	// 美股一手 1 股，--shares 10 应当在联网前校验通过，且结果标明 USD。
	out, err := execute(t, "AAPL", "--date", "2020-08-28", "--shares", "10", "--end", "2020-11-06", "--commission", "0", "--min-commission", "0")
	require.NoError(t, err)
	for _, want := range []string{
		"苹果 $AAPL",
		"美元（USD，不换算汇率）",
		"无印花税",
		"10 → 40",
		"1 股拆为 4 股（复权因子）",
		"每股派 0.205（复权因子）",
		"USD）",
	} {
		require.Contains(t, out, want)
	}

	outJSON, err := execute(t, "AAPL", "--date", "2020-08-28", "--shares", "10", "--end", "2020-11-06", "--commission", "0", "--min-commission", "0", "--json")
	require.NoError(t, err)
	var data struct {
		ExCode   string `json:"ex_code"`
		Currency string `json:"currency"`
		Result   struct {
			Options struct {
				Lot int64 `json:"lot"`
			} `json:"options"`
			Summary struct {
				FinalShares int64   `json:"final_shares"`
				Dividends   float64 `json:"dividends"`
			} `json:"summary"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(outJSON), &data))
	require.Equal(t, "$AAPL", data.ExCode)
	require.Equal(t, "USD", data.Currency)
	require.Equal(t, int64(1), data.Result.Options.Lot)
	require.Equal(t, int64(40), data.Result.Summary.FinalShares)
	require.InDelta(t, 8.2, data.Result.Summary.Dividends, 1e-6)
}

func TestSimulateHK(t *testing.T) {
	defer gock.Off()
	gock.New("https://suggest3.sinajs.cn").Get("/suggest/").Persist().Reply(200).
		BodyString(`var suggestvalue="腾讯控股,31,00700,00700,腾讯控股,,腾讯控股,99,1,,,";`)
	gock.New("https://hq.sinajs.cn").Get("/list=hk00700,hk00700_i").Persist().Reply(200).BodyString(`var hq_str_hk00700="TENCENT,腾讯控股,508.500,510.000,514.500,507.000,512.000,2.000,0.392,512.00000,512.50000,7662280393,14986877,0.000,0.000,542.266,345.980,2025/05/27,16:08";
var hq_str_hk00700_i="EQTY,MAIN,542.266,345.980,2.9127,0,0,9189794319,0,9189794319,0,195076015710.40,51819945047.20,5.69,1,腾讯控股,3.700,0.5,100,腾讯控股,50028.230,209573020603.860,216730058624.020,1216841671768.900,,,0.8788,122.528696,,413.391|473.070|518.000,4.756824,2.589747,51,HKD";
`)
	days := `"2026-06-30,400,400,400,400,100,0,0,0,0,0.1","2026-07-01,396,396,396,396,100,0,0,0,0,0.1","2026-07-02,79.2,79.2,79.2,79.2,100,0,0,0,0,0.1"`
	gock.New("https://push2his.eastmoney.com").Get(klinePath).MatchParam("secid", "116.00700").Persist().Reply(200).
		BodyString(`{"data":{"code":"00700","market":116,"klines":[` + days + `]}}`)
	gock.New("https://datacenter-web.eastmoney.com").Get("/api/data/v1/get").MatchParam("reportName", "RPT_HKF10_MAIN_DIVBASIC").Persist().Reply(200).
		BodyString(`{"success":true,"code":0,"result":{"pages":1,"count":1,"data":[{"SECURITY_CODE":"00700","NOTICE_DATE":"2026-03-18 00:00:00","YEAR":"2025","REPORT_TYPE":"年度分配","PLAN_EXPLAIN":"每股派美元0.5元(相当于港币4元(计算值))","EX_DIVIDEND_DATE":"2026/07/01","DIVIDEND_DATE":null,"TRANSFER_END_DATE":null,"IS_BFP":"0"}]}}`)
	// 港股前复权价 = 不复权价 × f：07-01 派 4（比例 0.99），07-02 一拆五（比例 0.2）。
	gock.New("https://finance.sina.com.cn").Get("/stock/hkstock/00700/qfq.js").Persist().Reply(200).
		BodyString(`var hk00700qfq={"total":3,"data":[{"d":"2026-07-02","f":"1"},{"d":"2026-07-01","f":"0.2"},{"d":"1900-01-01","f":"0.198"}]}`)

	out, err := execute(t, "HK00700", "--date", "2026-06-30", "--shares", "100", "--end", "2026-07-02")
	require.NoError(t, err)
	for _, want := range []string{
		"腾讯控股 HK00700",
		"东方财富港股分红派息",
		"金额单位港币（HKD，不换算汇率）",
		"期末卖出另计印花税 0.1%",
		"每股派美元 0.5 元，折合港币 4 元（港币金额为折算值）（东方财富）",
		"1 股拆为 5 股（复权因子）",
		"股数        \t100 → 500",
		"按复权因子补一次送股或拆股（1 股变 5 股）",
		"模拟按东方财富港股分红派息机械计算",
	} {
		require.Contains(t, out, want)
	}

	// 不是整手报错。
	_, err = execute(t, "HK00700", "--date", "2026-06-30", "--shares", "150", "--end", "2026-07-02")
	require.ErrorContains(t, err, "100 股的整数倍")

	outJSON, err := execute(t, "HK00700", "--date", "2026-06-30", "--shares", "100", "--end", "2026-07-02", "--json")
	require.NoError(t, err)
	var data struct {
		Currency string `json:"currency"`
		Result   struct {
			Options struct {
				Lot int64 `json:"lot"`
			} `json:"options"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(outJSON), &data))
	require.Equal(t, "HKD", data.Currency)
	require.Equal(t, int64(100), data.Result.Options.Lot)
}
