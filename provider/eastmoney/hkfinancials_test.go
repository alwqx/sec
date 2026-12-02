package eastmoney

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

// hkRows 拼出数据中心的响应。
func hkRows(rows ...string) string {
	return fmt.Sprintf(`{"success":true,"code":0,"result":{"pages":1,"count":%d,"data":[%s]}}`, len(rows), strings.Join(rows, ","))
}

func hkPeriodRow(date, start, report string) string {
	return fmt.Sprintf(`{"SECURITY_NAME_ABBR":"汇丰控股","REPORT_DATE":"%s 00:00:00","START_DATE":"%s 00:00:00","REPORT":"%s","CURRENCY_CODE":"USD","CURRENCY":"美元","ACCOUNT_STANDARD":"国际会计准则","FISCAL_YEAR":"12-31","ORG_TYPE":"001"}`, date, start, report)
}

func hkItem(date, code, name string, amount any) string {
	return fmt.Sprintf(`{"REPORT_DATE":"%s 00:00:00","STD_ITEM_CODE":"%s","ITEM_NAME":"%s","STD_ITEM_NAME":"%s","AMOUNT":%v}`, date, code, name, name, amount)
}

func mockHKStatement(report string, body string) {
	gock.New("https://datacenter-web.eastmoney.com").Get("/api/data/v1/get").MatchParam("reportName", "^"+report+"$").Reply(200).BodyString(body)
}

// 汇丰：美元列报，现金流量表从人民币换回美元；最新一期是中报，TTM = 本年中报 + 上年年报 − 上年中报。
func TestGetHKFinancials(t *testing.T) {
	defer gock.Off()
	gock.New("https://datacenter-web.eastmoney.com").Get("/api/data/v1/get").MatchParam("reportName", "^RPT_HKF10_FN_INCOME$").
		MatchParam("filter", `ITEM_NAME="股东应占溢利"`).Reply(200).BodyString(hkRows(
		hkPeriodRow("2025-06-30", "2025-01-01", "2025/Q6"),
		hkPeriodRow("2024-12-31", "2024-01-01", "2024/FY"),
		hkPeriodRow("2024-06-30", "2024-01-01", "2024/Q6"),
		hkPeriodRow("2023-12-31", "2023-01-01", "2023/FY"),
	))
	income := hkRows(
		hkItem("2025-06-30", "001025002", "股东应占溢利", 11510000000), hkItem("2025-06-30", "001027002", "每股基本盈利", 0.65),
		hkItem("2024-12-31", "001025002", "股东应占溢利", 22917000000), hkItem("2024-12-31", "001027002", "每股基本盈利", 1.25),
		hkItem("2024-12-31", "001099000", "非运算项目", 1),
		hkItem("2024-06-30", "001025002", "股东应占溢利", 16586000000), hkItem("2024-06-30", "001027002", "每股基本盈利", 0.9),
		hkItem("2023-12-31", "001025002", "股东应占溢利", 22432000000),
	)
	gock.New("https://datacenter-web.eastmoney.com").Get("/api/data/v1/get").MatchParam("reportName", "^RPT_HKF10_FN_INCOME$").
		MatchParam("filter", `REPORT_DATE in \('2024-06-30','2024-12-31','2025-06-30'\)`).Reply(200).BodyString(income)
	mockHKStatement("RPT_HKF10_FN_INCOME_PC", hkRows(
		hkItem("2025-06-30", "001025002", "股东应占溢利", 11510000000*7.1586), hkItem("2025-06-30", "001027002", "每股基本盈利", 9),
		hkItem("2024-12-31", "001025002", "股东应占溢利", 164736562800),
		hkItem("2024-06-30", "001025002", "股东应占溢利", 16586000000*7.1268),
	))
	mockHKStatement("RPT_HKF10_FN_BALANCE", hkRows(hkItem("2024-12-31", "001001999", "总资产", 3017048000000), hkItem("2025-06-30", "001001999", "总资产", 3214000000000)))
	mockHKStatement("RPT_HKF10_FN_CASHFLOW_PC", hkRows(
		hkItem("2025-06-30", "003999", "经营业务现金净额", 81762000000*7.1586), hkItem("2025-06-30", "011999", "期末现金", 424272000000*7.1586),
		hkItem("2024-12-31", "003999", "经营业务现金净额", 469438462000), hkItem("2024-12-31", "011001", "期初现金", 3529022777200), hkItem("2024-12-31", "011999", "期末现金", 434940000000*7.1884),
		hkItem("2024-06-30", "003999", "经营业务现金净额", 13182000000*7.1268), hkItem("2024-06-30", "011999", "期末现金", 428907000000*7.1268),
	))

	f, err := GetHKFinancials(context.Background(), &HKFinancialsReq{Code: "00005", Period: "FY", Limit: 1})
	require.NoError(t, err)
	require.True(t, gock.IsDone())
	require.Equal(t, "汇丰控股", f.Name)
	require.Equal(t, "bank", f.OrgType)
	require.Equal(t, "USD", f.Currency)
	require.Equal(t, "美元", f.CurrencyName)
	require.Equal(t, "国际会计准则", f.Standard)

	inc := f.Statement(HKIncome)
	require.Len(t, inc.Periods, 1, "只返回所选期间，TTM 用到的报告期不返回")
	p := inc.Periods[0]
	require.Equal(t, "FY2024 年报", p.Label)
	require.Equal(t, "2024-01-01", p.StartDate)
	require.Equal(t, 22917000000.0, *inc.Value(p.Values, "股东应占溢利"))
	require.Equal(t, []HKLine{{Key: "001025002", Label: "股东应占溢利"}, {Key: "001027002", Label: "每股基本盈利", PerShare: true}}, inc.Lines, "不含非运算项目")
	require.Equal(t, "FY2025 中报 + FY2024 年报 − FY2024 中报", inc.TTM.Basis)
	require.Equal(t, "2025-06-30", inc.TTM.End)
	require.False(t, inc.TTM.Fallback)
	require.Equal(t, 11510000000.0+22917000000-16586000000, *inc.TTM.Values["001025002"])

	bal := f.Statement(HKBalance)
	require.Nil(t, bal.TTM)
	require.Empty(t, bal.Periods[0].StartDate)

	cash := f.Statement(HKCashFlow)
	c := cash.Periods[0]
	require.Equal(t, "USD", c.Currency)
	require.InDelta(t, 7.1884, *c.Rate, 1e-9)
	require.Equal(t, 65305000000.0, *cash.Value(c.Values, "经营业务现金净额"), "换回美元")
	require.Equal(t, 81762000000.0+65305000000-13182000000, *cash.TTM.Values["003999"])
	require.Equal(t, 424272000000.0, *cash.TTM.Values["011999"], "TTM 的期末现金取最新一期")
	require.Equal(t, 428907000000.0, *cash.TTM.Values["011001"], "TTM 的期初现金是上年同期的期末现金")
}

func TestGetHKFinancialsNoData(t *testing.T) {
	defer gock.Off()
	mockHKStatement("RPT_HKF10_FN_INCOME", `{"success":false,"code":9201,"message":"返回数据为空","result":null}`)
	_, err := GetHKFinancials(context.Background(), &HKFinancialsReq{Code: "02800"})
	require.ErrorIs(t, err, ErrHKNoFinancials)
}

func TestHKPeriodFilter(t *testing.T) {
	for text, want := range map[string]string{"": "FY", "annual": "FY", "halfyear": "Q6", "q1": "Q1", "Q3": "Q9", "all": ""} {
		got, ok := HKPeriodFilter(text)
		require.True(t, ok, text)
		require.Equal(t, want, got, text)
	}
	_, ok := HKPeriodFilter("quarter")
	require.False(t, ok)
}

func hkTestPeriod(date, report string, values map[string]float64) *HKPeriod {
	year, period := parseHKReport(report)
	p := &HKPeriod{ReportDate: date, Report: report, FiscalYear: year, FiscalPeriod: period, Label: hkPeriodLabel(year, period), Currency: "HKD", Values: map[string]*float64{}}
	for k, v := range values {
		p.Values[k] = &v
	}
	return p
}

// 阿里巴巴：3 月财年，截至 2025-09-30 的中报属于 FY2026。
func TestHKTTMFiscalYear(t *testing.T) {
	report := &HKReport{Periods: []*HKPeriod{
		hkTestPeriod("2025-09-30", "2026/Q6", map[string]float64{"x": 10}),
		hkTestPeriod("2025-06-30", "2026/Q1", map[string]float64{"x": 4}),
		hkTestPeriod("2025-03-31", "2025/FY", map[string]float64{"x": 30}),
		hkTestPeriod("2024-09-30", "2025/Q6", map[string]float64{"x": 12}),
	}}
	require.Equal(t, "FY2026 中报", report.Periods[0].Label)
	ttm := hkTTM(report)
	require.Equal(t, "FY2026 中报 + FY2025 年报 − FY2025 中报", ttm.Basis)
	require.Equal(t, 28.0, *ttm.Values["x"])
}

// 缺上年同期（只有年报的新上市公司、改财年）时退回最近年报；最新一期是年报时就是年报。
func TestHKTTMFallback(t *testing.T) {
	report := &HKReport{Periods: []*HKPeriod{
		hkTestPeriod("2025-06-30", "2025/Q6", map[string]float64{"x": 10}),
		hkTestPeriod("2024-12-31", "2024/FY", map[string]float64{"x": 30}),
	}}
	ttm := hkTTM(report)
	require.True(t, ttm.Fallback)
	require.Equal(t, "2024-12-31", ttm.End)
	require.Equal(t, 30.0, *ttm.Values["x"])

	ttm = hkTTM(&HKReport{Periods: report.Periods[1:]})
	require.False(t, ttm.Fallback)
	require.Equal(t, "FY2024 年报", ttm.Basis)

	require.Nil(t, hkTTM(&HKReport{Periods: report.Periods[:1]}), "没有年报")

	// 上年同期是另一种币种时不相加。
	prior := hkTestPeriod("2024-06-30", "2024/Q6", map[string]float64{"x": 5})
	prior.Currency = "CNY"
	ttm = hkTTM(&HKReport{Periods: []*HKPeriod{report.Periods[0], report.Periods[1], prior}})
	require.True(t, ttm.Fallback)
}

func TestHKTTMDates(t *testing.T) {
	periods := []*hkPeriodInfo{}
	for _, r := range [][2]string{{"2026-06-30", "2026/Q6"}, {"2025-12-31", "2025/FY"}, {"2025-06-30", "2025/Q6"}, {"2024-12-31", "2024/FY"}, {"2024-06-30", "2024/Q6"}} {
		year, period := parseHKReport(r[1])
		periods = append(periods, &hkPeriodInfo{HKPeriod: HKPeriod{ReportDate: r[0], FiscalYear: year, FiscalPeriod: period}})
	}
	require.Equal(t, []string{"2026-06-30", "2025-12-31", "2025-06-30"}, hkTTMDates(periods))
	// 最近两个财年没有年报时补上最近一期年报。
	require.Equal(t, []string{"2026-06-30", "2024-12-31"}, hkTTMDates([]*hkPeriodInfo{periods[0], periods[3], periods[4]}))
}

// 没有可比的利润表时不能反推汇率，现金流量表这一期保留人民币；列报币种是人民币时不换算。
func TestBuildHKCashFlowRates(t *testing.T) {
	periods := map[string]*hkPeriodInfo{
		"2024-12-31": {HKPeriod: HKPeriod{ReportDate: "2024-12-31", Currency: "HKD", CurrencyName: "港元"}},
		"2023-12-31": {HKPeriod: HKPeriod{ReportDate: "2023-12-31", Currency: "HKD", CurrencyName: "港元"}},
	}
	var rows []map[string]any
	for _, r := range []struct {
		date   string
		amount float64
	}{{"2024-12-31", 926}, {"2023-12-31", 900}} {
		rows = append(rows, map[string]any{"REPORT_DATE": r.date + " 00:00:00", "STD_ITEM_CODE": "003999", "STD_ITEM_NAME": "经营业务现金净额", "AMOUNT": r.amount})
	}
	rates := hkRates(
		[]map[string]any{{"REPORT_DATE": "2024-12-31 00:00:00", "STD_ITEM_CODE": "a", "AMOUNT": 1000.0}, {"REPORT_DATE": "2024-12-31 00:00:00", "STD_ITEM_CODE": "b", "AMOUNT": 10.0}},
		[]map[string]any{{"REPORT_DATE": "2024-12-31 00:00:00", "STD_ITEM_CODE": "a", "AMOUNT": 926.0}, {"REPORT_DATE": "2024-12-31 00:00:00", "STD_ITEM_CODE": "b", "AMOUNT": 9.0}},
	)
	require.Equal(t, map[string]float64{"2024-12-31": 0.926}, rates, "取原币绝对值最大的项目")
	report := buildHKReport(HKCashFlow, rows, "STD_ITEM_NAME", periods, rates)
	require.Equal(t, 1000.0, *report.Periods[0].Values["003999"])
	require.False(t, report.Periods[0].CNY)
	old := report.Periods[1]
	require.True(t, old.CNY)
	require.Equal(t, "CNY", old.Currency)
	require.Nil(t, old.Rate)
	require.Equal(t, 900.0, *old.Values["003999"])

	periods["2024-12-31"].Currency = "CNY"
	report = buildHKReport(HKCashFlow, rows, "STD_ITEM_NAME", periods, map[string]float64{})
	require.Nil(t, report.Periods[0].Rate)
	require.False(t, report.Periods[0].CNY)
	require.Equal(t, 926.0, *report.Periods[0].Values["003999"])
}

// 返回整页时可能还有下一页，报错而不是静默少数据；Limit 为 0 时按 hkMaxPeriods 截断。
func TestGetHKFinancialsFullPage(t *testing.T) {
	defer gock.Off()
	periods := []string{}
	for year := 2026; year > 2026-hkMaxPeriods-5; year-- {
		periods = append(periods, hkPeriodRow(fmt.Sprintf("%d-12-31", year), fmt.Sprintf("%d-01-01", year), fmt.Sprintf("%d/FY", year)))
	}
	gock.New("https://datacenter-web.eastmoney.com").Get("/api/data/v1/get").MatchParam("reportName", "^RPT_HKF10_FN_INCOME$").
		MatchParam("filter", `ITEM_NAME="股东应占溢利"`).Reply(200).BodyString(hkRows(periods...))
	rows := make([]string, hkPageSize)
	for i := range rows {
		rows[i] = hkItem("2026-12-31", fmt.Sprintf("%09d", i), "项目", 1)
	}
	var filter string
	gock.New("https://datacenter-web.eastmoney.com").Get("/api/data/v1/get").MatchParam("reportName", "^RPT_HKF10_FN_BALANCE$").
		AddMatcher(func(req *http.Request, _ *gock.Request) (bool, error) {
			filter = req.URL.Query().Get("filter")
			return true, nil
		}).Reply(200).BodyString(hkRows(rows...))
	_, err := GetHKFinancials(context.Background(), &HKFinancialsReq{Code: "00700", Statements: []HKStatement{HKBalance}, Period: "FY"})
	require.ErrorContains(t, err, "超过一页")
	require.Equal(t, hkMaxPeriods, strings.Count(filter, "-12-31"), "Limit 为 0 时最多查询 hkMaxPeriods 期")
}
