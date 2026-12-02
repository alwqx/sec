package balancesheet

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

const hkSuggest = `var suggestvalue="00005,31,00005,00005,汇丰控股,,汇丰控股,99,1,ESG,,,";`

// stubHKFinancials 返回汇丰的一期年报和 TTM，记录请求参数。
func stubHKFinancials(t *testing.T, err error) *eastmoney.HKFinancialsReq {
	t.Helper()
	original := queryHKFinancials
	t.Cleanup(func() { queryHKFinancials = original })
	got := &eastmoney.HKFinancialsReq{}
	queryHKFinancials = func(ctx context.Context, req *eastmoney.HKFinancialsReq) (*eastmoney.HKFinancials, error) {
		*got = *req
		if err != nil {
			return nil, err
		}
		f := func(v float64) *float64 { return &v }
		income := &eastmoney.HKReport{Statement: eastmoney.HKIncome,
			Lines:   []eastmoney.HKLine{{Key: "a", Label: "股东应占溢利"}, {Key: "b", Label: "每股基本盈利", PerShare: true}},
			Periods: []*eastmoney.HKPeriod{{ReportDate: "2024-12-31", Label: "FY2024 年报", Currency: "USD", CurrencyName: "美元", Values: map[string]*float64{"a": f(22917000000), "b": f(1.25)}}},
			TTM:     &eastmoney.HKTTM{End: "2025-06-30", Basis: "FY2025 中报 + FY2024 年报 − FY2024 中报", Values: map[string]*float64{"a": f(17841000000), "b": f(0.999999999)}}}
		cash := &eastmoney.HKReport{Statement: eastmoney.HKCashFlow, Lines: []eastmoney.HKLine{{Key: "c", Label: "经营业务现金净额"}},
			Periods: []*eastmoney.HKPeriod{
				{ReportDate: "2024-12-31", Label: "FY2024 年报", Currency: "USD", CurrencyName: "美元", Values: map[string]*float64{"c": f(65305000000)}},
				{ReportDate: "2023-12-31", Label: "FY2023 年报", Currency: "CNY", CurrencyName: "人民币", CNY: true, Values: map[string]*float64{"c": f(1e8)}},
			}}
		out := &eastmoney.HKFinancials{Code: req.Code, Name: "汇丰控股", OrgType: "bank", FiscalYearEnd: "12-31", Currency: "USD", CurrencyName: "美元", Standard: "国际会计准则"}
		for _, s := range req.Statements {
			switch s {
			case eastmoney.HKIncome:
				out.Statements = append(out.Statements, income)
			case eastmoney.HKCashFlow:
				out.Statements = append(out.Statements, cash)
			default:
				out.Statements = append(out.Statements, &eastmoney.HKReport{Statement: s, Lines: []eastmoney.HKLine{}, Periods: []*eastmoney.HKPeriod{}})
			}
		}
		return out, nil
	}
	return got
}

func TestHKFinancialsText(t *testing.T) {
	defer gock.Off()
	gock.New("https://suggest3.sinajs.cn").Get("/suggest/").Persist().Reply(200).BodyString(hkSuggest)
	got := stubHKFinancials(t, nil)

	output, err := runFinancials(t, "00005")
	require.NoError(t, err)
	require.Equal(t, &eastmoney.HKFinancialsReq{Code: "00005", Statements: eastmoney.HKStatements, Period: "FY", Limit: hkTextPeriods}, got)
	for _, want := range []string{
		"汇丰控股（HK00005）· 银行 · 列报币种：美元 · 会计准则：国际会计准则 · 财年截止：12-31",
		"【利润表】", "项目（亿美元）", "TTM 2025-06-30", "FY2024 年报 2024-12-31", "229.17", "178.41",
		"每股基本盈利（美元）", "1.25", "| 1 ",
		"【资产负债表】", "所选期间没有数据",
		"FY2023 年报 2023-12-31（人民币）", "653.05",
		"利润表 TTM = FY2025 中报 + FY2024 年报 − FY2024 中报",
		"现金流量表只有人民币版本", "标（人民币）的报告期",
	} {
		require.Contains(t, output, want)
	}

	_, err = runFinancials(t, "00005", "-t", "cashflow", "-p", "halfyear")
	require.NoError(t, err)
	require.Equal(t, []eastmoney.HKStatement{eastmoney.HKCashFlow}, got.Statements)
	require.Equal(t, "Q6", got.Period)

	_, err = runFinancials(t, "00005", "-p", "quarter")
	require.ErrorContains(t, err, "港股的 --period")
	_, err = runFinancials(t, "00005", "-o", "x.csv")
	require.ErrorContains(t, err, "只支持导出 .json")
}

// 最新一期是年报时 TTM 就是那一期，不重复列出。
func TestHKFinancialsTTMIsAnnual(t *testing.T) {
	defer gock.Off()
	gock.New("https://suggest3.sinajs.cn").Get("/suggest/").Persist().Reply(200).BodyString(hkSuggest)
	stubHKFinancials(t, nil)
	original := queryHKFinancials
	queryHKFinancials = func(ctx context.Context, req *eastmoney.HKFinancialsReq) (*eastmoney.HKFinancials, error) {
		f, err := original(ctx, req)
		income := f.Statement(eastmoney.HKIncome)
		income.Periods[0].FiscalPeriod = "FY"
		income.TTM = &eastmoney.HKTTM{End: "2024-12-31", Basis: "FY2024 年报", Values: income.Periods[0].Values}
		return f, err
	}
	output, err := runFinancials(t, "00005", "-t", "income")
	require.NoError(t, err)
	require.NotContains(t, output, "TTM 2024-12-31")
	require.Contains(t, output, "利润表 TTM 即 FY2024 年报，不单独列出")
}

func TestHKFinancialsJSON(t *testing.T) {
	defer gock.Off()
	gock.New("https://suggest3.sinajs.cn").Get("/suggest/").Persist().Reply(200).BodyString(hkSuggest)
	got := stubHKFinancials(t, nil)

	output, err := runFinancials(t, "00005", "--json", "-t", "income", "-p", "all")
	require.NoError(t, err)
	require.Equal(t, hkJSONPeriods, got.Limit)
	require.Equal(t, "", got.Period)
	var data struct {
		ExCode     string `json:"ex_code"`
		Currency   string `json:"currency"`
		Standard   string `json:"standard"`
		Statements []struct {
			Statement string          `json:"statement"`
			TTM       json.RawMessage `json:"ttm"`
		} `json:"statements"`
	}
	require.NoError(t, json.Unmarshal([]byte(output), &data))
	require.Equal(t, "HK00005", data.ExCode)
	require.Equal(t, "USD", data.Currency)
	require.Equal(t, "国际会计准则", data.Standard)
	require.Equal(t, "income", data.Statements[0].Statement)
	require.Contains(t, string(data.Statements[0].TTM), `"fallback": false`)

	path := filepath.Join(t.TempDir(), "hk.json")
	output, err = runFinancials(t, "00005", "-o", path)
	require.NoError(t, err)
	require.Contains(t, output, "已导出")
	body, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(body), `"ex_code": "HK00005"`)
}

func TestHKFinancialsErrors(t *testing.T) {
	defer gock.Off()
	gock.New("https://suggest3.sinajs.cn").Get("/suggest/").Persist().Reply(200).BodyString(hkSuggest)
	stubHKFinancials(t, eastmoney.ErrHKNoFinancials)
	_, err := runFinancials(t, "00005")
	require.ErrorContains(t, err, "HK00005 没有财务报表")

	stubHKFinancials(t, errors.New("HTTP 503"))
	_, err = runFinancials(t, "00005", "--json")
	require.ErrorContains(t, err, "港股财报获取失败")
}
