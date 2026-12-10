package valuation

import (
	"context"
	"testing"
	"time"

	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/history"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/types"
	"github.com/stretchr/testify/require"
)

func makeHKQuotes(start time.Time, count int, priceFn func(i int) float64) []*eastmoney.Quote {
	quotes := make([]*eastmoney.Quote, 0, count)
	d := start
	for len(quotes) < count {
		if d.Weekday() != time.Saturday && d.Weekday() != time.Sunday {
			quotes = append(quotes, &eastmoney.Quote{
				Date:  d,
				Close: priceFn(len(quotes)),
			})
		}
		d = d.AddDate(0, 0, 1)
	}
	return quotes
}

func makeHKFX(start time.Time, count int, rate float64) *hkFXSeries {
	pts := make([]hkFXPoint, 0, count)
	d := start
	for len(pts) < count {
		if d.Weekday() != time.Saturday && d.Weekday() != time.Sunday {
			pts = append(pts, hkFXPoint{Date: d.Format(time.DateOnly), Rate: rate})
		}
		d = d.AddDate(0, 0, 1)
	}
	return &hkFXSeries{Source: "TEST FX", Points: pts}
}

func sampleHKFinancials(orgType, ccy, ccyName, standard string) *eastmoney.HKFinancials {
	incLines := []eastmoney.HKLine{
		{Key: "rev", Label: "营运收入"},
		{Key: "prof", Label: "股东应占溢利"},
		{Key: "eps", Label: "每股基本盈利", PerShare: true},
	}
	balLines := []eastmoney.HKLine{
		{Key: "eq", Label: "归属于母公司股东权益"},
	}
	// 4 年年报 + 2025 中报，股本约 10 亿股。
	incPeriods := []*eastmoney.HKPeriod{
		{ReportDate: "2025-06-30", Report: "2025/Q6", FiscalYear: 2025, FiscalPeriod: "Q6", Label: "FY2025 中报", Currency: ccy, CurrencyName: ccyName, Standard: standard,
			Values: map[string]*float64{"rev": ptr(60e9), "prof": ptr(12e9), "eps": ptr(12.0)}},
		{ReportDate: "2024-12-31", Report: "2024/FY", FiscalYear: 2024, FiscalPeriod: "FY", Label: "FY2024 年报", Currency: ccy, CurrencyName: ccyName, Standard: standard,
			Values: map[string]*float64{"rev": ptr(110e9), "prof": ptr(20e9), "eps": ptr(20.0)}},
		{ReportDate: "2024-06-30", Report: "2024/Q6", FiscalYear: 2024, FiscalPeriod: "Q6", Label: "FY2024 中报", Currency: ccy, CurrencyName: ccyName, Standard: standard,
			Values: map[string]*float64{"rev": ptr(50e9), "prof": ptr(10e9), "eps": ptr(10.0)}},
		{ReportDate: "2023-12-31", Report: "2023/FY", FiscalYear: 2023, FiscalPeriod: "FY", Label: "FY2023 年报", Currency: ccy, CurrencyName: ccyName, Standard: standard,
			Values: map[string]*float64{"rev": ptr(95e9), "prof": ptr(16e9), "eps": ptr(16.0)}},
		{ReportDate: "2022-12-31", Report: "2022/FY", FiscalYear: 2022, FiscalPeriod: "FY", Label: "FY2022 年报", Currency: ccy, CurrencyName: ccyName, Standard: standard,
			Values: map[string]*float64{"rev": ptr(80e9), "prof": ptr(12e9), "eps": ptr(12.0)}},
		{ReportDate: "2021-12-31", Report: "2021/FY", FiscalYear: 2021, FiscalPeriod: "FY", Label: "FY2021 年报", Currency: ccy, CurrencyName: ccyName, Standard: standard,
			Values: map[string]*float64{"rev": ptr(70e9), "prof": ptr(10e9), "eps": ptr(10.0)}},
	}
	balPeriods := []*eastmoney.HKPeriod{
		{ReportDate: "2025-06-30", Report: "2025/Q6", FiscalYear: 2025, FiscalPeriod: "Q6", Label: "FY2025 中报", Currency: ccy, CurrencyName: ccyName, Standard: standard,
			Values: map[string]*float64{"eq": ptr(110e9)}},
		{ReportDate: "2024-12-31", Report: "2024/FY", FiscalYear: 2024, FiscalPeriod: "FY", Label: "FY2024 年报", Currency: ccy, CurrencyName: ccyName, Standard: standard,
			Values: map[string]*float64{"eq": ptr(100e9)}},
		{ReportDate: "2023-12-31", Report: "2023/FY", FiscalYear: 2023, FiscalPeriod: "FY", Label: "FY2023 年报", Currency: ccy, CurrencyName: ccyName, Standard: standard,
			Values: map[string]*float64{"eq": ptr(90e9)}},
		{ReportDate: "2022-12-31", Report: "2022/FY", FiscalYear: 2022, FiscalPeriod: "FY", Label: "FY2022 年报", Currency: ccy, CurrencyName: ccyName, Standard: standard,
			Values: map[string]*float64{"eq": ptr(80e9)}},
		{ReportDate: "2021-12-31", Report: "2021/FY", FiscalYear: 2021, FiscalPeriod: "FY", Label: "FY2021 年报", Currency: ccy, CurrencyName: ccyName, Standard: standard,
			Values: map[string]*float64{"eq": ptr(70e9)}},
	}
	return &eastmoney.HKFinancials{
		Code: "00700", Name: "测试港股", OrgType: orgType, FiscalYearEnd: "12-31",
		Currency: ccy, CurrencyName: ccyName, Standard: standard,
		Statements: []*eastmoney.HKReport{
			{Statement: eastmoney.HKIncome, Lines: incLines, Periods: incPeriods},
			{Statement: eastmoney.HKBalance, Lines: balLines, Periods: balPeriods},
		},
	}
}

func TestComputeHKGeneralCNY(t *testing.T) {
	// 从 2022-04-01 到 2025-10-31，超过 900 个交易日（满足 >= 720 交易日的 3 年分位门槛）。
	start := time.Date(2022, 4, 1, 0, 0, 0, 0, time.UTC)
	quotes := makeHKQuotes(start, 900, func(i int) float64 {
		return 200 + float64(i%100)
	})
	lastDate := quotes[len(quotes)-1].Date

	fin := sampleHKFinancials("general", "CNY", "人民币", "国际会计准则")
	fx := map[string]*hkFXSeries{"CNY": makeHKFX(start.AddDate(-1, 0, 0), 1400, 1.1)}
	annItems := []hkResultAnn{
		{Date: "2022-03-23", Title: "2021年全年业绩公告"},
		{Date: "2023-03-22", Title: "2022年全年业绩公告"},
		{Date: "2024-03-20", Title: "2023年全年业绩公告"},
		{Date: "2024-08-14", Title: "2024年中期业绩公布"},
		{Date: "2025-03-19", Title: "2024年全年业绩公告"},
		{Date: "2025-08-13", Title: "2025年中期业绩公布"},
	}
	dividends := []*eastmoney.HKDividend{
		{FiscalYear: "2025", Type: "年度分配", ExDate: "2025-05-20", Currency: "HKD", Amount: ptr(4.5), HKDAmount: ptr(4.5), Plan: "每股派港币4.5元"},
		{FiscalYear: "2024", Type: "年度分配", ExDate: "2024-05-20", Currency: "HKD", Amount: ptr(3.4), HKDAmount: ptr(3.4), Plan: "每股派港币3.4元"},
		{FiscalYear: "2023", Type: "年度分配", ExDate: "2023-05-20", Currency: "HKD", Amount: ptr(2.4), HKDAmount: ptr(2.4), Plan: "每股派港币2.4元"},
		{FiscalYear: "2022", Type: "年度分配", ExDate: "2022-05-20", Currency: "HKD", Amount: ptr(1.6), HKDAmount: ptr(1.6), Plan: "每股派港币1.6元"},
	}

	curPE, curPB := ptr(12.5), ptr(2.2)
	res, err := computeHK("HK00700", "软件服务", fin, quotes, dividends, nil, curPE, curPB, 3000e8, annItems, fx, DefaultDCFParams(), lastDate)
	require.NoError(t, err)

	require.Equal(t, "HK00700", res.Code)
	require.Equal(t, "HKD", res.Currency)
	require.NotNil(t, res.PE.Current)
	require.InDelta(t, 12.5, *res.PE.Current, 1e-9)
	require.NotNil(t, res.PB.Current)
	require.InDelta(t, 2.2, *res.PB.Current, 1e-9)

	// 样本超过 3 年，应计算出 PE、PB 和股息率分位。
	require.NotNil(t, res.PE.History)
	require.False(t, res.PE.History.Short)
	require.NotNil(t, res.PE.History.Percentile)
	require.NotNil(t, res.PB.History)
	require.False(t, res.PB.History.Short)
	require.NotNil(t, res.PB.History.Percentile)

	// 股息率 = 过去 12 个月除净每股现金分红 4.5 / 最新收盘价。
	require.NotNil(t, res.Dividends)
	require.InDelta(t, 4.5, res.Dividends.PerShare, 1e-9)
	require.NotNil(t, res.Dividends.Yield)
	require.InDelta(t, 4.5/res.Price*100, *res.Dividends.Yield, 1e-6)
	require.NotNil(t, res.Dividends.History)
	require.False(t, res.Dividends.History.Short)
	require.NotNil(t, res.Dividends.History.Percentile)

	// 港股未显式指定现金基数时自动回退为 profit 并注明，保持默认 DCF 可用。
	require.True(t, res.DCF.Applicable, res.DCF.Note)
	require.Equal(t, BaseProfit, res.DCF.Params.Base)
	require.NotNil(t, res.DCF.FairPrice)
	require.Contains(t, res.DCF.BasePeriod, "港股暂只支持 profit")
	require.Contains(t, res.DCF.Note, "港股暂只支持 profit")
	require.NotNil(t, res.Yields)
	require.False(t, res.Yields.Supported)
	require.Contains(t, res.Yields.Note, "港股暂不支持")
	require.Equal(t, res.TradeDate, res.Yields.TradeDate)
	require.Contains(t, res.Disclaimer, "巨潮港股业绩公告日")

	// 显式指定 owner 或 fcf 时，港股 DCF 不适用并说明原因。
	for _, base := range []string{BaseOwner, BaseFCF} {
		explicit := DefaultDCFParams()
		explicit.Base, explicit.BaseExplicit = base, true
		resExplicit, err := computeHK("HK00700", "软件服务", fin, quotes, dividends, nil, curPE, curPB, 3000e8, annItems, fx, explicit, lastDate)
		require.NoError(t, err)
		require.False(t, resExplicit.DCF.Applicable, base)
		require.Contains(t, resExplicit.DCF.Note, "港股暂不支持所有者收益", base)
	}

	// 人民币列报、IFRS、非金融盈利公司显式按净利润口径适用 DCF 且无回退说明；国债收益率折现回退为固定折现率。
	params := DefaultDCFParams()
	params.Base, params.BaseExplicit, params.WACCMode = BaseProfit, true, WACCTreasury
	res, err = computeHK("HK00700", "软件服务", fin, quotes, dividends, nil, curPE, curPB, 3000e8, annItems, fx, params, lastDate)
	require.NoError(t, err)
	require.True(t, res.DCF.Applicable)
	require.Empty(t, res.DCF.Note)
	require.NotNil(t, res.DCF.FairPrice)
	require.Equal(t, 8.0, res.DCF.Params.WACC)
	require.Contains(t, res.DCF.WACCSource, "港股暂不支持按国债收益率折现，回退为固定 8%")
	require.Nil(t, res.DCF.Treasury)
}

func TestComputeHKShortHistoryNoPercentile(t *testing.T) {
	// 仅 400 个交易日（不足 3 年 / 720 个交易日），不给分位。
	start := time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)
	quotes := makeHKQuotes(start, 400, func(i int) float64 { return 100 + float64(i%20) })
	lastDate := quotes[len(quotes)-1].Date
	fin := sampleHKFinancials("general", "HKD", "港币", "香港会计准则")

	res, err := computeHK("HK00388", "其他金融", fin, quotes, nil, nil, ptr(20.0), ptr(8.0), 0, nil, nil, DefaultDCFParams(), lastDate)
	require.NoError(t, err)

	require.NotNil(t, res.PE.History)
	require.True(t, res.PE.History.Short)
	require.Nil(t, res.PE.History.Percentile)
	require.Empty(t, res.PE.Scenarios)
	require.NotNil(t, res.PB.History)
	require.True(t, res.PB.History.Short)
	require.Nil(t, res.PB.History.Percentile)
	require.Contains(t, res.Disclaimer, "报告期末后 3 个月近似")
}

func TestComputeHKFinancialBankOnlyPBAndDividend(t *testing.T) {
	start := time.Date(2022, 4, 1, 0, 0, 0, 0, time.UTC)
	quotes := makeHKQuotes(start, 800, func(i int) float64 { return 50 + float64(i%10) })
	lastDate := quotes[len(quotes)-1].Date
	fin := sampleHKFinancials("bank", "USD", "美元", "国际会计准则")
	fx := map[string]*hkFXSeries{"USD": makeHKFX(start.AddDate(-1, 0, 0), 1300, 7.8)}
	dividends := []*eastmoney.HKDividend{
		{FiscalYear: "2025", ExDate: "2025-03-01", Currency: "USD", Amount: ptr(0.3), HKDAmount: ptr(2.34), Plan: "每股派美元0.3元(相当于港币2.34元)"},
	}

	res, err := computeHK("HK00005", "银行", fin, quotes, dividends, nil, ptr(10.5), ptr(1.4), 0, nil, fx, DefaultDCFParams(), lastDate)
	require.NoError(t, err)

	// 银行不给 PE、PEG、格雷厄姆数，不做 DCF，只给 PB 和股息率，且标明不适用原因。
	require.Nil(t, res.PE.Current)
	require.Nil(t, res.PE.History)
	require.Contains(t, res.PE.Note, "金融机构")
	require.Contains(t, res.PS.Note, "暂不计算")
	require.Nil(t, res.PEG)
	require.Nil(t, res.Graham)
	require.False(t, res.DCF.Applicable)
	require.Contains(t, res.DCF.Note, "金融机构")
	require.NotNil(t, res.PB.Current)
	require.InDelta(t, 1.4, *res.PB.Current, 1e-9)
	require.NotNil(t, res.Dividends)
	for _, sig := range res.Signals {
		require.NotEqual(t, "PE", sig.Name)
		require.NotEqual(t, "PEG", sig.Name)
	}
}

func TestComputeHKUSGAAPAndUSDNoDCF(t *testing.T) {
	start := time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)
	quotes := makeHKQuotes(start, 300, func(i int) float64 { return 100 })
	lastDate := quotes[len(quotes)-1].Date

	usgaap := sampleHKFinancials("general", "CNY", "人民币", "美国会计准则")
	fxCNY := map[string]*hkFXSeries{"CNY": makeHKFX(start.AddDate(-1, 0, 0), 600, 1.1)}
	r1, err := computeHK("HK09988", "零售", usgaap, quotes, nil, nil, ptr(15.0), ptr(1.5), 0, nil, fxCNY, DefaultDCFParams(), lastDate)
	require.NoError(t, err)
	require.False(t, r1.DCF.Applicable)
	require.Contains(t, r1.DCF.Note, "美国会计准则")

	usdRep := sampleHKFinancials("general", "USD", "美元", "国际会计准则")
	fxUSD := map[string]*hkFXSeries{"USD": makeHKFX(start.AddDate(-1, 0, 0), 600, 7.8)}
	r2, err := computeHK("HK01910", "消费", usdRep, quotes, nil, nil, ptr(12.0), ptr(2.0), 0, nil, fxUSD, DefaultDCFParams(), lastDate)
	require.NoError(t, err)
	require.False(t, r2.DCF.Applicable)
	require.Contains(t, r2.DCF.Note, "美元")
}

func TestAnalyzeHKRoutingAndETFNoData(t *testing.T) {
	origFin, origHist, origFb, origDiv, origVal, origProf, origSina, origAnn, origFX :=
		getHKFinancials, getHKQuoteHistory, getHKFallbackBars, getHKDividends, getHKValuation, getHKProfile, getHKQuoteProfile, getHKResultsAnns, getHKFXToHKD
	t.Cleanup(func() {
		getHKFinancials, getHKQuoteHistory, getHKFallbackBars, getHKDividends, getHKValuation, getHKProfile, getHKQuoteProfile, getHKResultsAnns, getHKFXToHKD =
			origFin, origHist, origFb, origDiv, origVal, origProf, origSina, origAnn, origFX
	})

	// 非港股代码返回 ErrNoData。
	_, err := AnalyzeHK(context.Background(), "HKHSI", DefaultDCFParams())
	require.ErrorIs(t, err, ErrNoData)

	// 港股 ETF 没有财报返回 ErrNoData。
	getHKFinancials = func(context.Context, *eastmoney.HKFinancialsReq) (*eastmoney.HKFinancials, error) {
		return nil, eastmoney.ErrHKNoFinancials
	}
	getHKQuoteHistory = func(context.Context, *eastmoney.GetQuoteHistoryReq) (*history.Result, error) {
		return &history.Result{Quotes: []*eastmoney.Quote{{Date: time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC), Close: 20}}}, nil
	}
	getHKFallbackBars = nil
	getHKDividends = func(context.Context, string) ([]*eastmoney.HKDividend, error) { return nil, nil }
	getHKValuation = func(context.Context, string) (*float64, *float64, error) { return nil, nil, nil }
	getHKProfile = func(context.Context, string) (*eastmoney.HKProfile, error) { return nil, nil }
	getHKQuoteProfile = func(context.Context, *types.InfoOptions) (*sina.CorpProfile, error) { return nil, nil }
	getHKResultsAnns = func(context.Context, string, string, string) ([]hkResultAnn, error) { return nil, nil }
	getHKFXToHKD = func(context.Context, string, string, string) (*hkFXSeries, error) { return &hkFXSeries{}, nil }

	_, err = AnalyzeHK(context.Background(), "HK02800", DefaultDCFParams())
	require.ErrorIs(t, err, ErrNoData)
}

func TestIsHKResultsTitle(t *testing.T) {
	require.True(t, isHKResultsTitle("截至二零二六年九月三十日止三个月及九个月业绩公布"))
	require.True(t, isHKResultsTitle("2025年全年业绩公告"))
	require.True(t, isHKResultsTitle("截至2025年6月30日止六个月之中期业绩公布"))
	require.True(t, isHKResultsTitle("2025年第一季业绩"))
	require.False(t, isHKResultsTitle("董事会会议日期 - 考虑批准2025年全年业绩"))
	require.False(t, isHKResultsTitle("盈利预警公告 - 预期业绩下降"))
	require.False(t, isHKResultsTitle("2025年中期业绩发布会演示材料"))
}

func TestMatchHKFiledDatesNoCrossPeriodLeak(t *testing.T) {
	// 场景 1：年报（12-31）在 4 月中旬公布，季报（03-31）即使倒序传入也不会抢占年报公告日而提前生效；
	// 且若 Q1 公告缺失，Q1 窗口（+75 天）不会跨到 8 月中旬抢占中报（06-30）公告日。
	periods := []hkPeriodRef{
		{ReportDate: "2025-06-30", FiscalPeriod: "Q6"},
		{ReportDate: "2025-03-31", FiscalPeriod: "Q1"},
		{ReportDate: "2024-12-31", FiscalPeriod: "FY"},
	}
	// 无标题场景下仅靠升序消费与期间窗口即可隔离。
	annsNoTitle := []hkResultAnn{
		{Date: "2025-04-15"},
		{Date: "2025-08-14"},
	}
	filed, matched, approx := matchHKFiledDates(periods, annsNoTitle)
	require.Equal(t, 2, matched)
	require.Equal(t, 1, approx)
	require.Equal(t, "2025-04-15", filed["2024-12-31"], "年报消费 4 月中旬公告日")
	require.Equal(t, "2025-07-01", filed["2025-03-31"], "Q1 不得复用年报公告日，亦不得跨期拿 8 月中报公告日，退回 AddDate(0,3,0)")
	require.Equal(t, "2025-08-14", filed["2025-06-30"], "中报正常匹配 8 月公告日")

	// 场景 2：即使更早的年报未在 periods 列表内（被 Limit 截断），带标题的年报公告也不会被 Q1 误配。
	onlyQ1 := []hkPeriodRef{{ReportDate: "2025-03-31", FiscalPeriod: "Q1"}}
	annsWithTitle := []hkResultAnn{
		{Date: "2025-04-15", Title: "2024年全年业绩公告"},
		{Date: "2025-05-15", Title: "截至2025年3月31日止三个月第一季度业绩公布"},
	}
	filed2, matched2, approx2 := matchHKFiledDates(onlyQ1, annsWithTitle)
	require.Equal(t, 1, matched2)
	require.Equal(t, 0, approx2)
	require.Equal(t, "2025-05-15", filed2["2025-03-31"])
}

func TestHKDividendsSummaryAverage5YPendingAndStopped(t *testing.T) {
	annuals := []Annual{
		{Year: "2024", EPS: ptr(10.0)},
		{Year: "2023", EPS: ptr(10.0)},
		{Year: "2022", EPS: ptr(10.0)},
		{Year: "2021", EPS: ptr(10.0)},
		{Year: "2020", EPS: ptr(10.0)},
		{Year: "2019", EPS: ptr(10.0)},
	}
	fyDates := map[int]string{
		2024: "2024-12-31", 2023: "2023-12-31", 2022: "2022-12-31",
		2021: "2021-12-31", 2020: "2020-12-31", 2019: "2019-12-31",
	}

	// 场景 1：2025 财年仅派发中期息（1.0），末期息尚未派发；2022 财年停派（0）；
	// 另有 2018 年缺失除净日的陈旧记录与 2025 年近期未定除净日记录。
	raw := []*eastmoney.HKDividend{
		{FiscalYear: "2025", Type: "三季度分配", NoticeDate: "2025-10-15", ExDate: "", Currency: "HKD", Amount: ptr(0.5), HKDAmount: ptr(0.5), Plan: "每股派港币0.5元"},
		{FiscalYear: "2025", Type: "中期分配", NoticeDate: "2025-08-10", ExDate: "2025-09-05", Currency: "HKD", Amount: ptr(1.0), HKDAmount: ptr(1.0), Plan: "每股派港币1元"},
		{FiscalYear: "2024", Type: "年度分配", NoticeDate: "2025-03-20", ExDate: "2025-05-20", Currency: "HKD", Amount: ptr(2.0), HKDAmount: ptr(2.0), Plan: "每股派港币2元"},
		{FiscalYear: "2024", Type: "中期分配", NoticeDate: "2024-08-10", ExDate: "2024-09-05", Currency: "HKD", Amount: ptr(1.0), HKDAmount: ptr(1.0), Plan: "每股派港币1元"},
		{FiscalYear: "2023", Type: "年度分配", NoticeDate: "2024-03-20", ExDate: "2024-05-20", Currency: "HKD", Amount: ptr(3.0), HKDAmount: ptr(3.0), Plan: "每股派港币3元"},
		// 2022 停派
		{FiscalYear: "2021", Type: "年度分配", NoticeDate: "2022-03-20", ExDate: "2022-05-20", Currency: "HKD", Amount: ptr(3.0), HKDAmount: ptr(3.0), Plan: "每股派港币3元"},
		{FiscalYear: "2020", Type: "年度分配", NoticeDate: "2021-03-20", ExDate: "2021-05-20", Currency: "HKD", Amount: ptr(3.0), HKDAmount: ptr(3.0), Plan: "每股派港币3元"},
		{FiscalYear: "2019", Type: "年度分配", NoticeDate: "2020-03-20", ExDate: "2020-05-20", Currency: "HKD", Amount: ptr(3.0), HKDAmount: ptr(3.0), Plan: "每股派港币3元"},
		// 陈旧且缺失 ExDate 的历史记录不应进入 Pending。
		{FiscalYear: "2018", Type: "年度分配", NoticeDate: "2019-03-20", ExDate: "", Currency: "HKD", Amount: ptr(2.5), HKDAmount: ptr(2.5), Plan: "每股派港币2.5元"},
	}
	cash := buildHKCashDividends(raw, nil)
	summary, note := buildHKDividendsSummary(raw, cash, annuals, fyDates, 100.0, "2019-01-02", "2025-10-31", nil, "")
	require.Empty(t, note)
	require.NotNil(t, summary)
	// Average5Y 应锚定最近完整财年 2024，取 2020..2024 连续 5 年（3 + 3 + 0 + 3 + 3 = 12，均值 2.4 -> 股息率 2.4%），
	// 既不纳入不完整的 2025 中期息，也不跳过 2022 空档去取 2019。
	require.NotNil(t, summary.Average5Y)
	require.InDelta(t, 2.4, *summary.Average5Y, 1e-9)
	// Pending 仅包含 2025-10-15 近期未定除净日记录，不包含 2018 陈旧记录。
	require.Len(t, summary.Pending, 1)
	require.Equal(t, "2025", summary.Pending[0].Report)
	// 连续分红：2025（已派中期息）、2024、2023 连续 3 年（2022 停派中断）。
	require.Equal(t, 3, summary.ConsecutiveYears)

	// 场景 2：公司自 2021 年后停止分红，ConsecutiveYears 应置 0，且近 5 年均值按 2020..2024（含 3 个停派 0 年）计算。
	stoppedRaw := []*eastmoney.HKDividend{
		{FiscalYear: "2021", Type: "年度分配", NoticeDate: "2022-03-20", ExDate: "2022-05-20", Currency: "HKD", Amount: ptr(3.0), HKDAmount: ptr(3.0), Plan: "每股派港币3元"},
		{FiscalYear: "2020", Type: "年度分配", NoticeDate: "2021-03-20", ExDate: "2021-05-20", Currency: "HKD", Amount: ptr(2.0), HKDAmount: ptr(2.0), Plan: "每股派港币2元"},
		{FiscalYear: "2019", Type: "年度分配", NoticeDate: "2020-03-20", ExDate: "2020-05-20", Currency: "HKD", Amount: ptr(2.0), HKDAmount: ptr(2.0), Plan: "每股派港币2元"},
	}
	stoppedCash := buildHKCashDividends(stoppedRaw, nil)
	stoppedSummary, _ := buildHKDividendsSummary(stoppedRaw, stoppedCash, annuals, fyDates, 100.0, "2018-01-02", "2025-10-31", nil, "")
	require.NotNil(t, stoppedSummary)
	require.Equal(t, 0, stoppedSummary.ConsecutiveYears, "多年前已停派公司连续分红年数应为 0")
	require.NotNil(t, stoppedSummary.Yield)
	require.InDelta(t, 0.0, *stoppedSummary.Yield, 1e-9)
	require.NotNil(t, stoppedSummary.Average5Y)
	// 2020..2024 合计 = 2.0 + 3.0 + 0 + 0 + 0 = 5.0 -> 5 年均值 1.0%。
	require.InDelta(t, 1.0, *stoppedSummary.Average5Y, 1e-9)
}

func TestAnalyzeHKAndComputeHKInvalidBarsNoPanic(t *testing.T) {
	fin := sampleHKFinancials("general", "HKD", "港币", "香港会计准则")
	invalidQuotes := []*eastmoney.Quote{
		nil,
		{Date: time.Time{}, Close: 100},
		{Date: time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC), Close: 0},
		{Date: time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC), Close: -5},
	}

	// 直接调用 computeHK 遇到全无效日线时返回 ErrNoData，不 panic。
	res, err := computeHK("HK00388", "其他金融", fin, invalidQuotes, nil, nil, nil, nil, 0, nil, nil, DefaultDCFParams(), time.Now())
	require.Nil(t, res)
	require.ErrorIs(t, err, ErrNoData)

	// AnalyzeHK 遇到主数据源全为无效日线且备用日线为空时返回 ErrNoData；备用日线有效时自动回退成功。
	origFin, origHist, origFb, origDiv, origVal, origProf, origSina, origAnn, origFX :=
		getHKFinancials, getHKQuoteHistory, getHKFallbackBars, getHKDividends, getHKValuation, getHKProfile, getHKQuoteProfile, getHKResultsAnns, getHKFXToHKD
	t.Cleanup(func() {
		getHKFinancials, getHKQuoteHistory, getHKFallbackBars, getHKDividends, getHKValuation, getHKProfile, getHKQuoteProfile, getHKResultsAnns, getHKFXToHKD =
			origFin, origHist, origFb, origDiv, origVal, origProf, origSina, origAnn, origFX
	})

	getHKFinancials = func(context.Context, *eastmoney.HKFinancialsReq) (*eastmoney.HKFinancials, error) { return fin, nil }
	getHKQuoteHistory = func(context.Context, *eastmoney.GetQuoteHistoryReq) (*history.Result, error) {
		return &history.Result{Quotes: invalidQuotes}, nil
	}
	getHKFallbackBars = func(context.Context, string, time.Time, time.Time) ([]*eastmoney.Quote, error) {
		return invalidQuotes, nil
	}
	getHKDividends = func(context.Context, string) ([]*eastmoney.HKDividend, error) { return nil, nil }
	getHKValuation = func(context.Context, string) (*float64, *float64, error) { return ptr(20.0), ptr(8.0), nil }
	getHKProfile = func(context.Context, string) (*eastmoney.HKProfile, error) { return nil, nil }
	getHKQuoteProfile = func(context.Context, *types.InfoOptions) (*sina.CorpProfile, error) { return nil, nil }
	getHKResultsAnns = func(context.Context, string, string, string) ([]hkResultAnn, error) { return nil, nil }
	getHKFXToHKD = func(context.Context, string, string, string) (*hkFXSeries, error) { return &hkFXSeries{}, nil }

	_, err = AnalyzeHK(context.Background(), "HK00388", DefaultDCFParams())
	require.ErrorIs(t, err, ErrNoData)

	getHKFallbackBars = func(context.Context, string, time.Time, time.Time) ([]*eastmoney.Quote, error) {
		return []*eastmoney.Quote{{Date: time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC), Close: 300}}, nil
	}
	got, err := AnalyzeHK(context.Background(), "HK00388", DefaultDCFParams())
	require.NoError(t, err)
	require.Equal(t, 300.0, got.Price)
}
