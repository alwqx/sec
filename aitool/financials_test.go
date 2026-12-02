package aitool

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/alwqx/sec/financials"
	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/edgar"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func callFinancialsJSON(t *testing.T, input string) (*Result, *financialsData, error) {
	t.Helper()
	result, err := FinancialsTool().Call(context.Background(), json.RawMessage(input))
	if err != nil {
		return nil, nil, err
	}
	data, ok := result.Data.(*financialsData)
	require.True(t, ok)
	return result, data, nil
}

func period(date string, revenue, profit, margin float64) financials.Period {
	return financials.Period{Date: date, Metrics: financials.Metrics{Revenue: &revenue, ParentNetProfit: &profit, GrossMargin: &margin}}
}

func TestFinancialPeriods(t *testing.T) {
	periods := []financials.Period{
		period("2021-12-31", 80e8, -1e8, 30),
		period("2022-12-31", 100e8, 10e8, 40),
		period("2023-12-31", 120e8, 9e8, 41.5),
		// 2024 年缺失：2025 年没有上年同期。
		period("2025-12-31", 150e8, 12e8, 42),
	}

	got, suspect := financialPeriods(periods, 3)
	require.Empty(t, suspect)
	require.Len(t, got, 3, "只留最近 3 期")
	require.Equal(t, "2025-12-31", got[0].Date, "从新到旧")
	require.Equal(t, 150.0, *got[0].Revenue, "换成亿")
	require.Nil(t, got[0].RevenueYoY, "上年同期缺失")
	require.Nil(t, got[0].GrossMarginChange)

	require.Equal(t, 20.0, *got[1].RevenueYoY, "120 / 100 - 1")
	require.Equal(t, -10.0, *got[1].NetProfitYoY, "9 / 10 - 1")
	require.Equal(t, 1.5, *got[1].GrossMarginChange, "41.5 - 40，单位是百分点")
	require.Nil(t, got[1].DeductNetProfitYoY, "没有扣非净利润")

	require.Equal(t, 25.0, *got[2].RevenueYoY)
	require.Nil(t, got[2].NetProfitYoY, "上年亏损，同比没有意义")
	require.Equal(t, 10.0, *got[2].GrossMarginChange)

	// 美股财年末不在月底，相隔 364 天也是上年同期。
	us, _ := financialPeriods([]financials.Period{period("2024-09-28", 100e8, 1e8, 40), period("2025-09-27", 110e8, 1e8, 40)}, 5)
	require.Equal(t, 10.0, *us[0].RevenueYoY)
}

func TestFinancialPeriodsBadRevenue(t *testing.T) {
	// 蔚来的情况：FY2023 营收取错科目，毛利率远超 100%。
	bad := period("2023-12-31", 1.67e8, -211e8, 1825)
	bad.Metrics.NetMargin = ptrTo(-12650)
	got, suspect := financialPeriods([]financials.Period{
		period("2022-12-31", 1.23e8, -145e8, 4180), bad, period("2024-12-31", 657e8, -226e8, 9.88),
	}, 2)
	require.Equal(t, []string{"2023-12-31", "2022-12-31"}, suspect, "返回的一期和作为基数的上一期，从新到旧")

	require.Equal(t, 657.0, *got[0].Revenue, "本期数据正常")
	require.Nil(t, got[0].RevenueYoY, "基数有误，不算同比")
	require.Nil(t, got[0].GrossMarginChange)
	require.NotNil(t, got[0].GrossMargin)
	require.Nil(t, got[0].NetProfitYoY, "上年亏损")

	require.Nil(t, got[1].Revenue)
	require.Nil(t, got[1].GrossMargin)
	require.Nil(t, got[1].NetMargin)
	require.Equal(t, -211.0, *got[1].NetProfit, "利润不依赖营收，照常返回")
}

// 两个财年的美股：营收 900 亿到 1000 亿美元，净利润 200 亿到 250 亿美元。
const financialsSECFacts = `{"entityName":"Test Inc.","facts":{"us-gaap":{
"Revenues":{"units":{"USD":[
 {"start":"2024-01-01","end":"2024-12-31","val":90000000000,"form":"10-K","filed":"2025-02-01"},
 {"start":"2025-01-01","end":"2025-12-31","val":100000000000,"form":"10-K","filed":"2026-02-01"}]}},
"CostOfRevenue":{"units":{"USD":[{"start":"2025-01-01","end":"2025-12-31","val":40000000000,"form":"10-K","filed":"2026-02-01"}]}},
"NetIncomeLoss":{"units":{"USD":[
 {"start":"2024-01-01","end":"2024-12-31","val":20000000000,"form":"10-K","filed":"2025-02-01"},
 {"start":"2025-01-01","end":"2025-12-31","val":25000000000,"form":"10-K","filed":"2026-02-01"}]}},
"Assets":{"units":{"USD":[{"end":"2025-12-31","val":200000000000,"form":"10-K","filed":"2026-02-01"}]}},
"Liabilities":{"units":{"USD":[{"end":"2025-12-31","val":120000000000,"form":"10-K","filed":"2026-02-01"}]}},
"NetCashProvidedByUsedInOperatingActivities":{"units":{"USD":[{"start":"2025-01-01","end":"2025-12-31","val":30000000000,"form":"10-K","filed":"2026-02-01"}]}}
}}}`

// stubSECFacts 让美股取数返回 body 或 err，测试结束后恢复。
func stubSECFacts(t *testing.T, body string, err error) {
	t.Helper()
	original := loadSECFacts
	t.Cleanup(func() { loadSECFacts = original })
	loadSECFacts = func(ctx context.Context, ticker string) (edgar.Company, *edgar.Facts, error) {
		require.Equal(t, "TEST", ticker, "去掉 $ 前缀")
		if err != nil {
			return edgar.Company{}, nil, err
		}
		facts, parseErr := edgar.ParseFacts(1, []byte(body))
		require.NoError(t, parseErr)
		return edgar.Company{CIK: 1, Ticker: ticker}, facts, nil
	}
}

const testSuggest = `var suggestvalue="测试,41,test,test,测试公司,,测试公司,99,1,,,,";`

func TestFinancialsUS(t *testing.T) {
	defer gock.Off()
	suggestKey(`\$TEST`).Reply(200).BodyString(testSuggest)
	stubSECFacts(t, financialsSECFacts, nil)

	result, data, err := callFinancialsJSON(t, `{"code":"$TEST"}`)
	require.NoError(t, err)
	require.Equal(t, "get_financials", result.Tool)
	require.Equal(t, "SEC EDGAR XBRL", result.Source)
	require.Equal(t, "2025-12-31", result.AsOf)
	require.Equal(t, "$TEST", data.ExCode)
	require.Equal(t, "测试公司", data.Name, "名称和其他工具一样用新浪的")
	require.Equal(t, "annual", data.Period)
	require.Equal(t, "USD", data.Currency)
	require.Equal(t, "US GAAP", data.Standard)
	require.Equal(t, "亿", data.Unit)
	require.Len(t, data.Periods, 2)

	latest := data.Periods[0]
	require.Equal(t, "2025", latest.Label)
	require.Equal(t, 1000.0, *latest.Revenue)
	require.Equal(t, 11.11, *latest.RevenueYoY)
	require.Equal(t, 250.0, *latest.NetProfit)
	require.Equal(t, 25.0, *latest.NetProfitYoY)
	require.Equal(t, 60.0, *latest.GrossMargin)
	require.Equal(t, 25.0, *latest.NetMargin)
	require.Equal(t, 300.0, *latest.OperatingCash)
	require.Equal(t, 1.2, *latest.CashToProfit)
	require.Equal(t, 60.0, *latest.DebtRatio)
	require.Nil(t, latest.DeductNetProfit, "SEC 没有扣非净利润")
	require.Nil(t, data.Periods[1].RevenueYoY, "最早一期没有上年同期")

	notes := strings.Join(result.Notes, "\n")
	require.Contains(t, notes, "金额单位是亿美元")
	require.Contains(t, notes, "财年")
	require.Contains(t, notes, "只有 2 期数据")
	require.NotContains(t, notes, "毛利率超过 100%")
	require.NotContains(t, notes, "单季")
}

func TestFinancialsErrors(t *testing.T) {
	for input, want := range map[string]string{
		`{}`:                          "code 不能为空",
		`{"code":"x","period":"ttm"}`: "period 只能是",
	} {
		_, _, err := callFinancialsJSON(t, input)
		require.True(t, IsInputError(err), input)
		require.ErrorContains(t, err, want, input)
	}

	defer gock.Off()
	suggestKey("nosuch").Reply(200).BodyString(`var suggestvalue="";`)
	_, _, err := callFinancialsJSON(t, `{"code":"nosuch"}`)
	require.True(t, IsInputError(err))
	require.ErrorContains(t, err, "没有找到证券 nosuch")

	// 基金和指数不支持。
	for key, body := range map[string]string{
		"005827": `var suggestvalue="易方达蓝筹,21,005827,of005827,易方达蓝筹精选混合,,易方达蓝筹精选混合,99,1,,,,";`,
		"000300": `var suggestvalue="sh000300,11,000300,sh000300,沪深300,,沪深300,99,1,,,,";`,
	} {
		suggestKey(key).Reply(200).BodyString(body)
		_, _, err := callFinancialsJSON(t, `{"code":"`+key+`"}`)
		require.True(t, IsInputError(err), key)
		require.ErrorContains(t, err, "暂不支持财报", key)
	}
	suggestKey("SH000300").Reply(503)
	_, _, err = callFinancialsJSON(t, `{"code":"SH000300"}`)
	require.True(t, IsInputError(err))
	require.ErrorContains(t, err, "SH000300 暂不支持财报")

	// SEC 没有这家公司是参数问题，其他失败是上游问题。
	suggestKey(`\$TEST`).Persist().Reply(200).BodyString(testSuggest)
	stubSECFacts(t, "", edgar.ErrNotFound)
	_, _, err = callFinancialsJSON(t, `{"code":"$TEST"}`)
	require.True(t, IsInputError(err))
	require.ErrorContains(t, err, "SEC EDGAR 没有 $TEST")

	stubSECFacts(t, "", errors.New("HTTP 503"))
	_, _, err = callFinancialsJSON(t, `{"code":"$TEST"}`)
	require.False(t, IsInputError(err))
	require.ErrorContains(t, err, "SEC 财报获取失败")

	// IFRS 公司没有季度数据。
	stubSECFacts(t, `{"facts":{"ifrs-full":{"Revenue":{"units":{"TWD":[{"start":"2024-01-01","end":"2024-12-31","val":1,"form":"20-F","filed":"2025-04-17"}]}}}}}`, nil)
	_, _, err = callFinancialsJSON(t, `{"code":"$TEST","period":"quarter"}`)
	require.True(t, IsInputError(err))
	require.ErrorContains(t, err, "IFRS")

	// 半年度只用于在 6-K 里提交中报的 IFRS 公司：US GAAP 公司、没有中报的 IFRS 公司都是参数问题。
	_, _, err = callFinancialsJSON(t, `{"code":"$TEST","period":"halfyear"}`)
	require.True(t, IsInputError(err))
	require.ErrorContains(t, err, "6-K")
	stubSECFacts(t, financialsSECFacts, nil)
	_, _, err = callFinancialsJSON(t, `{"code":"$TEST","period":"halfyear"}`)
	require.True(t, IsInputError(err))
	require.ErrorContains(t, err, "季度数据")
}

// 汇丰在 6-K 里提交中报：period=halfyear 返回最近 6 个半年，和上年同一半年比较。
func TestFinancialsUSHalfYear(t *testing.T) {
	defer gock.Off()
	suggestKey(`\$TEST`).Reply(200).BodyString(testSuggest)
	body, err := os.ReadFile("../provider/edgar/testdata/hsbc_companyfacts.json")
	require.NoError(t, err)
	stubSECFacts(t, string(body), nil)
	result, data, err := callFinancialsJSON(t, `{"code":"$TEST","period":"halfyear"}`)
	require.NoError(t, err)
	require.Equal(t, "halfyear", data.Period)
	require.Equal(t, "IFRS", data.Standard)
	require.Len(t, data.Periods, 6)
	require.Equal(t, "FY2025H2", data.Periods[0].Label)
	require.Equal(t, "FY2025H1", data.Periods[1].Label)
	require.NotNil(t, data.Periods[1].NetProfitYoY, "和 FY2024H1 比较")
	require.InDelta(t, (11.51/16.586-1)*100, *data.Periods[1].NetProfitYoY, 0.01)
	require.Contains(t, strings.Join(result.Notes, "\n"), "半年数据")
}

// A 股、港股没有 halfyear。
func TestFinancialsHalfYearOnlyUS(t *testing.T) {
	defer gock.Off()
	suggestKey("600036").Reply(200).BodyString(`var suggestvalue="sh600036,11,600036,sh600036,招商银行,,招商银行,99,1,,,,";`)
	_, _, err := callFinancialsJSON(t, `{"code":"600036","period":"halfyear"}`)
	require.True(t, IsInputError(err))
	require.ErrorContains(t, err, "period=halfyear 只用于")
}

func TestFinancialsSearchDown(t *testing.T) {
	defer gock.Off()
	// 新浪搜索失败时按代码返回，没有名称：用 SEC 的公司名。
	suggestKey(`\$TEST`).Persist().Reply(500)
	stubSECFacts(t, financialsSECFacts, nil)
	_, data, err := callFinancialsJSON(t, `{"code":"$TEST"}`)
	require.NoError(t, err)
	require.Equal(t, "Test Inc.", data.Name)

	stubSECFacts(t, "", edgar.ErrNotFound)
	_, _, err = callFinancialsJSON(t, `{"code":"$TEST"}`)
	require.EqualError(t, err, "SEC EDGAR 没有 $TEST 的财报数据，可能不向 SEC 申报", "没有名称时不写空括号")
}

func stubHKFinancials(t *testing.T, err error) {
	t.Helper()
	original := queryHKFinancials
	t.Cleanup(func() { queryHKFinancials = original })
	queryHKFinancials = func(ctx context.Context, req *eastmoney.HKFinancialsReq) (*eastmoney.HKFinancials, error) {
		require.Equal(t, &eastmoney.HKFinancialsReq{Code: "00700", Period: "FY", Limit: 6}, req)
		if err != nil {
			return nil, err
		}
		f := func(v float64) *float64 { return &v }
		lines := []eastmoney.HKLine{{Key: "r", Label: "营运收入"}, {Key: "g", Label: "毛利"}, {Key: "n", Label: "除税后溢利"}, {Key: "p", Label: "股东应占溢利"}}
		income := &eastmoney.HKReport{Statement: eastmoney.HKIncome, Lines: lines, Periods: []*eastmoney.HKPeriod{
			{ReportDate: "2025-12-31", FiscalYear: 2025, Values: map[string]*float64{"r": f(1100e8), "g": f(550e8), "n": f(300e8), "p": f(250e8)}},
			{ReportDate: "2024-12-31", FiscalYear: 2024, Values: map[string]*float64{"r": f(1000e8), "g": f(450e8), "n": f(220e8), "p": f(200e8)}},
		}, TTM: &eastmoney.HKTTM{End: "2026-09-30", Basis: "FY2026 三季报 + FY2025 年报 − FY2025 三季报", Values: map[string]*float64{"r": f(1200e8), "n": f(320e8), "p": f(270e8)}}}
		balance := &eastmoney.HKReport{Statement: eastmoney.HKBalance, Lines: []eastmoney.HKLine{{Key: "a", Label: "总资产"}, {Key: "l", Label: "总负债"}},
			Periods: []*eastmoney.HKPeriod{{ReportDate: "2025-12-31", Values: map[string]*float64{"a": f(1000e8), "l": f(400e8)}}}}
		cash := &eastmoney.HKReport{Statement: eastmoney.HKCashFlow, Lines: []eastmoney.HKLine{{Key: "o", Label: "经营业务现金净额"}},
			Periods: []*eastmoney.HKPeriod{
				{ReportDate: "2025-12-31", Values: map[string]*float64{"o": f(360e8)}},
				{ReportDate: "2024-12-31", CNY: true, Values: map[string]*float64{"o": f(1e8)}},
			}}
		return &eastmoney.HKFinancials{Code: "00700", Name: "腾讯控股", OrgType: "general", Currency: "CNY", CurrencyName: "人民币", Standard: "国际会计准则",
			Statements: []*eastmoney.HKReport{income, balance, cash}}, nil
	}
}

func TestFinancialsHK(t *testing.T) {
	defer gock.Off()
	suggestKey("00700").Persist().Reply(200).BodyString(`var suggestvalue="腾讯控股,31,00700,00700,腾讯控股,,腾讯控股,99,1,ESG,,,";`)
	stubHKFinancials(t, nil)

	result, data, err := callFinancialsJSON(t, `{"code":"00700"}`)
	require.NoError(t, err)
	require.Equal(t, "东方财富港股 F10", result.Source)
	require.Equal(t, "2026-09-30", result.AsOf, "有 TTM 时截止日是 TTM 的")
	require.Equal(t, "HK00700", data.ExCode)
	require.Equal(t, "CNY", data.Currency)
	require.Equal(t, "国际会计准则", data.Standard)
	require.Equal(t, "general", data.CompanyType)
	require.Len(t, data.Periods, 2)

	latest := data.Periods[0]
	require.Equal(t, "FY2025", latest.Label)
	require.Equal(t, 1100.0, *latest.Revenue)
	require.Equal(t, 10.0, *latest.RevenueYoY)
	require.Equal(t, 250.0, *latest.NetProfit)
	require.Equal(t, 25.0, *latest.NetProfitYoY)
	require.Equal(t, 50.0, *latest.GrossMargin)
	require.Equal(t, 5.0, *latest.GrossMarginChange)
	require.Equal(t, 27.27, *latest.NetMargin)
	require.Equal(t, 360.0, *latest.OperatingCash)
	require.Equal(t, 1.2, *latest.CashToProfit)
	require.Equal(t, 40.0, *latest.DebtRatio)
	require.Nil(t, data.Periods[1].OperatingCash, "没能换回原币的现金流不用")

	require.NotNil(t, data.TTM)
	require.Equal(t, "TTM", data.TTM.Label)
	require.Equal(t, 1200.0, *data.TTM.Revenue)
	require.Equal(t, 270.0, *data.TTM.NetProfit)
	require.Nil(t, data.TTM.GrossMargin)
	require.Nil(t, data.TTM.DebtRatio, "资产负债率是时点数，ttm 不给")

	notes := strings.Join(result.Notes, "\n")
	require.Contains(t, notes, "金额单位是亿元（人民币）")
	require.Contains(t, notes, "FY2026 三季报 + FY2025 年报 − FY2025 三季报")
	require.Contains(t, notes, "ttm 里为 null")

	_, _, err = callFinancialsJSON(t, `{"code":"00700","period":"quarter"}`)
	require.True(t, IsInputError(err))
	require.ErrorContains(t, err, "不提供单季数据")

	stubHKFinancials(t, eastmoney.ErrHKNoFinancials)
	_, _, err = callFinancialsJSON(t, `{"code":"00700"}`)
	require.True(t, IsInputError(err))
	require.ErrorContains(t, err, "东方财富没有 HK00700")

	stubHKFinancials(t, errors.New("HTTP 503"))
	_, _, err = callFinancialsJSON(t, `{"code":"00700"}`)
	require.False(t, IsInputError(err))
	require.ErrorContains(t, err, "港股财报获取失败")
}

// 跨会计准则（丰田 FY2020 由 US GAAP 转为 IFRS）的同比口径不同，置为 null；同一准则内照常计算。
func TestFinancialPeriodsStandardTransition(t *testing.T) {
	periods := []financials.Period{
		period("2018-03-31", 290e8, 20e8, 18), period("2019-03-31", 300e8, 19e8, 18), period("2020-03-31", 298e8, 20e8, 17), period("2021-03-31", 272e8, 22e8, 16),
	}
	periods[0].Standard, periods[1].Standard, periods[2].Standard, periods[3].Standard = "US GAAP", "US GAAP", "IFRS", "IFRS"
	got, _ := financialPeriods(periods, 4)
	require.NotNil(t, got[0].RevenueYoY, "IFRS 之间")
	require.Equal(t, "IFRS", got[1].Standard)
	require.Nil(t, got[1].RevenueYoY, "FY2020 IFRS 对 FY2019 US GAAP")
	require.Nil(t, got[1].NetProfitYoY)
	require.Nil(t, got[1].GrossMarginChange)
	require.NotNil(t, got[2].RevenueYoY, "US GAAP 之间")
}
