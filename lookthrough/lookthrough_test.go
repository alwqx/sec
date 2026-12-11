package lookthrough

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alwqx/sec/provider/forex"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/types"
	"github.com/alwqx/sec/valuation"
	"github.com/alwqx/sec/watchlist"
	"github.com/stretchr/testify/require"
)

func f(v float64) *float64 { return &v }

func stock(exCode, name, exchange string, shares float64) watchlist.Item {
	code := exCode[2:]
	if exCode[0] == '$' {
		code = exCode[1:]
	}
	return watchlist.Item{Code: code, ExCode: exCode, Name: name, Exchange: exchange, SecurityType: types.SecurityTypeStock, Shares: f(shares)}
}

func ownerYears(values ...float64) []valuation.CashFlowYear {
	years := []valuation.CashFlowYear{}
	for i, v := range values {
		years = append(years, valuation.CashFlowYear{Year: fmt.Sprint(2025 - i), Owner: f(v)})
	}
	return years
}

// moutai 是 A 股样例：总股本 10 亿股，2025 年报归母净利润 800 亿，每股分红 50 元（当前股本口径）。
func moutai() *valuation.Basics {
	return &valuation.Basics{
		Code: "SH600519", Name: "贵州茅台", Currency: CNY, TradeDate: "2026-12-10", Price: 1500, MarketCap: 1.5e12, Shares: 1e9,
		Annual:     &valuation.ProfitPeriod{FiscalYear: "2025", ReportEnd: "2025-12-31", Profit: 8e10},
		TTM:        &valuation.ProfitPeriod{FiscalYear: "2026", ReportEnd: "2026-09-30", Profit: 8.4e10},
		Dividend:   &valuation.FiscalDividend{FiscalYear: "2025", PerShare: 50},
		OwnerYears: ownerYears(9e10, 8e10, 7e10),
		Source:     "test",
	}
}

func TestOwnershipUsesCurrentShareCount(t *testing.T) {
	// 10 送 10 之后：用户把 100 股更新为 200 股，总股本翻倍，公司盈余不变，应占盈余与送转前一致。
	before := moutai()
	after := moutai()
	after.Shares, after.Price, after.Dividend = 2e9, 750, &valuation.FiscalDividend{FiscalYear: "2025", PerShare: 25}
	r1 := Compute([]Input{{Item: stock("SH600519", "贵州茅台", types.ExChangeSse, 100), Basics: before}}, PeriodAnnual)
	r2 := Compute([]Input{{Item: stock("SH600519", "贵州茅台", types.ExChangeSse, 200), Basics: after}}, PeriodAnnual)
	row1, row2 := r1.Rows[0], r2.Rows[0]
	require.InDelta(t, 1e-7, *row1.Ownership, 1e-15)
	require.InDelta(t, *row1.Ownership, *row2.Ownership, 1e-15)
	require.InDelta(t, 8000, *row1.LookProfit, 1e-6)
	require.InDelta(t, *row1.LookProfit, *row2.LookProfit, 1e-6)
	require.InDelta(t, 5000, *row2.LookDividend, 1e-6)
	require.InDelta(t, 3000, *row2.LookRetained, 1e-6)
	require.InDelta(t, 9000, *row1.LookOwner, 1e-6)
	require.InDelta(t, 8000, *row1.LookOwnerAvg, 1e-6)
	require.Equal(t, "2023–2025", row1.OwnerAverageFor)
	require.InDelta(t, 150000, *row1.MarketValue, 1e-6)
	require.Equal(t, "2025-12-31", row1.ReportEnd)
}

func TestLossAndNegativeRetainedAreNotTruncated(t *testing.T) {
	loss := &valuation.Basics{Code: "SZ000001", Currency: CNY, Price: 10, Shares: 1e8,
		Annual: &valuation.ProfitPeriod{FiscalYear: "2025", ReportEnd: "2025-12-31", Profit: -2e8}, Dividend: &valuation.FiscalDividend{FiscalYear: "2025", PerShare: 0.5},
		OwnerYears: ownerYears(-1e8, 5e7, 6e7)}
	overpay := &valuation.Basics{Code: "SZ000002", Currency: CNY, Price: 20, Shares: 1e8,
		Annual: &valuation.ProfitPeriod{FiscalYear: "2025", ReportEnd: "2025-12-31", Profit: 1e8}, Dividend: &valuation.FiscalDividend{FiscalYear: "2025", PerShare: 1.5},
		OwnerYears: ownerYears(1e8)}
	r := Compute([]Input{
		{Item: stock("SZ000001", "亏损", types.ExChangeSzse, 1000), Basics: loss},
		{Item: stock("SZ000002", "超额分红", types.ExChangeSzse, 1000), Basics: overpay},
	}, PeriodAnnual)
	require.InDelta(t, -2000, *r.Rows[0].LookProfit, 1e-9)
	require.InDelta(t, -2500, *r.Rows[0].LookRetained, 1e-9)
	require.InDelta(t, -500, *r.Rows[1].LookRetained, 1e-9)
	b := r.Buckets[0]
	require.InDelta(t, -1000, *b.LookProfit, 1e-9)
	require.InDelta(t, -3000, *b.LookRetained, 1e-9)
	require.InDelta(t, 2000, *b.LookDividend, 1e-9)
	require.Nil(t, b.PE, "应占净利润为负时组合 PE 没有意义")
	require.InDelta(t, -1000.0/30000*100, *b.EarningsYield, 1e-9)
	require.Nil(t, b.PayoutRatio)
	require.InDelta(t, 0, *b.LookOwner, 1e-9, "亏损年份的负所有者收益照常冲抵")
	require.Contains(t, r.Rows[1].Notes, "所有者收益只有 1 个财年，不计算 3 年均值")
	require.InDelta(t, 1e7/3*1e-5, *b.LookOwnerAvg, 1e-9, "均值只汇总有 3 年数据的持仓")
	require.InDelta(t, 10000, b.OwnerAvgCovered, 1e-9)
}

func TestUncoveredHoldings(t *testing.T) {
	hk := &valuation.Basics{Code: "HK00700", Currency: HKD, Price: 400, Shares: 9e9,
		Annual:   &valuation.ProfitPeriod{FiscalYear: "2025", ReportEnd: "2025-12-31", Profit: 2.7e11},
		Dividend: &valuation.FiscalDividend{FiscalYear: "2025", PerShare: 4.5}, OwnerYears: []valuation.CashFlowYear{},
		OwnerNote: "港股暂未接入现金流量表的折旧摊销，所有者收益暂不支持"}
	fund := watchlist.Item{Code: "510300", ExCode: "SH510300", Name: "沪深300ETF", Exchange: types.ExChangeSse, SecurityType: types.SecurityTypeFund, Shares: f(1000)}
	r := Compute([]Input{
		{Item: stock("SH600519", "贵州茅台", types.ExChangeSse, 100), Basics: moutai()},
		{Item: fund, Reason: unsupported(fund), Price: f(4), PriceDate: "2026-12-10"},
		{Item: stock("$BABA", "阿里巴巴", types.ExChangeNyse, 10), Reason: failureReason(fmt.Errorf("20-F：%w", valuation.ErrForeign)), Price: f(100)},
		{Item: stock("HK00700", "腾讯控股", types.ExChangeHKex, 100), Basics: hk},
		{Item: stock("SZ000003", "无行情", types.ExChangeSzse, 100), Reason: "获取数据失败：timeout"},
	}, PeriodAnnual)
	require.Len(t, r.Rows, 5)
	fundRow := r.Rows[1]
	require.Nil(t, fundRow.LookProfit)
	require.InDelta(t, 4000, *fundRow.MarketValue, 1e-9)
	require.Contains(t, fundRow.Notes[0], "基金")
	require.Contains(t, r.Rows[2].Notes[0], "ADS")
	require.Equal(t, USD, r.Rows[2].Currency)
	require.Contains(t, r.Rows[4].Notes, "没有价格，未计入持仓市值")

	require.Len(t, r.Buckets, 3)
	require.Equal(t, []string{CNY, USD, HKD}, []string{r.Buckets[0].Currency, r.Buckets[1].Currency, r.Buckets[2].Currency})
	cny := r.Buckets[0]
	require.Equal(t, 3, cny.Holdings)
	require.Equal(t, 1, cny.NoPrice)
	require.InDelta(t, 154000, cny.MarketValue, 1e-6)
	require.InDelta(t, 150000, cny.ProfitCovered, 1e-6)
	require.InDelta(t, 150000.0/154000*100, *cny.ProfitCoverage, 1e-9)
	require.InDelta(t, 150000.0/8000, *cny.PE, 1e-9, "组合 PE 只用已覆盖市值作分母")
	usd := r.Buckets[1]
	require.Nil(t, usd.LookProfit)
	require.InDelta(t, 0, *usd.ProfitCoverage, 1e-9)
	require.Nil(t, usd.PE)
	hkd := r.Buckets[2]
	require.InDelta(t, 3000, *hkd.LookProfit, 1e-6)
	require.InDelta(t, 450, *hkd.LookDividend, 1e-9)
	require.Nil(t, hkd.LookOwner, "港股所有者收益为 null，不按 0 计入")
	require.InDelta(t, 0, *hkd.OwnerCoverage, 1e-9)
	require.Nil(t, hkd.OwnerYield)
	require.Contains(t, r.Rows[3].Notes, "所有者收益：港股暂未接入现金流量表的折旧摊销，所有者收益暂不支持")
	require.Contains(t, r.Notes, multiCurrencyNote)
}

func TestTTMAndAnnualPeriods(t *testing.T) {
	us := &valuation.Basics{Code: "$AAPL", Currency: USD, Price: 200, Shares: 1.5e10,
		Annual:   &valuation.ProfitPeriod{FiscalYear: "2026", ReportEnd: "2026-09-26", Profit: 1.2e11},
		TTM:      &valuation.ProfitPeriod{FiscalYear: "2026", ReportEnd: "2026-09-26", Profit: 1.2e11},
		Dividend: &valuation.FiscalDividend{FiscalYear: "2026", PerShare: 1}, OwnerYears: ownerYears(1.3e11, 1e11, 1e11)}
	inputs := []Input{
		{Item: stock("SH600519", "贵州茅台", types.ExChangeSse, 100), Basics: moutai()},
		{Item: stock("$AAPL", "苹果", types.ExChangeNasdaq, 30), Basics: us},
	}
	annual := Compute(inputs, PeriodAnnual)
	require.Equal(t, []YearMix{{"2026 年报", 1}, {"2025 年报", 1}}, annual.FiscalYears)
	require.NotNil(t, annual.Rows[0].LookDividend)
	require.Contains(t, annual.Notes[len(annual.Notes)-2], "2026 年报 1 只、2025 年报 1 只")

	ttm := Compute(inputs, PeriodTTM)
	row := ttm.Rows[0]
	require.Equal(t, "2026-09-30", row.ReportEnd)
	require.InDelta(t, 8400, *row.LookProfit, 1e-6)
	require.Nil(t, row.LookDividend, "TTM 口径不拆分分红与留存")
	require.Nil(t, row.LookRetained)
	require.Nil(t, ttm.Buckets[0].LookDividend)
	require.InDelta(t, 9000, *row.LookOwner, 1e-6, "所有者收益始终按年报")
	require.Equal(t, []YearMix{{"TTM 截至 2026-09-30", 1}, {"TTM 截至 2026-09-26", 1}}, ttm.FiscalYears)

	// 分红财年与净利润财年不一致时不拆分。
	stale := moutai()
	stale.Dividend.FiscalYear = "2024"
	r := Compute([]Input{{Item: stock("SH600519", "贵州茅台", types.ExChangeSse, 100), Basics: stale}}, PeriodAnnual)
	require.Nil(t, r.Rows[0].LookDividend)
	require.Contains(t, r.Rows[0].Notes, "分红财年（2024）与净利润财年（2025）不一致，不拆分分红与留存")
	require.Nil(t, r.Buckets[0].LookRetained)
}

func fredResult() *forex.Result {
	obs := func(date, pair string, v *float64) forex.Observation {
		return forex.Observation{Date: date, Pair: pair, Value: v}
	}
	return &forex.Result{Provider: "Federal Reserve via FRED", PriceType: "noon-buying-rate", ObservationTime: "12:00", Observations: []forex.Observation{
		obs("2026-12-03", "USD/CNY", f(7.0)), obs("2026-12-03", "USD/HKD", f(7.8)),
		// 最新一天港元缺失，不能和前一天的港元拼接。
		obs("2026-12-04", "USD/CNY", f(7.1)), obs("2026-12-04", "USD/HKD", nil),
	}}
}

func TestRatesAndConversion(t *testing.T) {
	table, err := RatesFromResult(fredResult(), []string{"USD/CNY", "USD/HKD"})
	require.NoError(t, err)
	require.Equal(t, "2026-12-03", table.Date)
	only, err := RatesFromResult(fredResult(), []string{"USD/CNY"})
	require.NoError(t, err)
	require.Equal(t, "2026-12-04", only.Date)
	_, err = RatesFromResult(&forex.Result{}, []string{"USD/CNY"})
	require.Error(t, err)

	rate, err := table.Rate(HKD, CNY)
	require.NoError(t, err)
	require.InDelta(t, 7.0/7.8, rate.Rate, 1e-12)
	require.Equal(t, "USD/CNY ÷ USD/HKD", rate.Formula)
	rate, err = table.Rate(CNY, USD)
	require.NoError(t, err)
	require.InDelta(t, 1/7.0, rate.Rate, 1e-12)

	require.Equal(t, []string{"USD/CNY", "USD/HKD"}, neededPairs([]string{CNY, HKD}, USD))
	require.Equal(t, []string{"USD/CNY"}, neededPairs([]string{USD, CNY}, CNY))
	require.Empty(t, neededPairs([]string{USD}, USD))

	us := &valuation.Basics{Currency: USD, Price: 100, Shares: 1e9, Annual: &valuation.ProfitPeriod{FiscalYear: "2025", ReportEnd: "2025-12-31", Profit: 5e9},
		Dividend: &valuation.FiscalDividend{FiscalYear: "2025", PerShare: 2}, OwnerYears: ownerYears(6e9, 6e9, 6e9)}
	r := Compute([]Input{
		{Item: stock("SH600519", "贵州茅台", types.ExChangeSse, 100), Basics: moutai()},
		{Item: stock("$KO", "可口可乐", types.ExChangeNyse, 100), Basics: us},
	}, PeriodAnnual)
	total, err := Convert(r, CNY, table)
	require.NoError(t, err)
	b := total.Bucket
	require.Equal(t, 2, b.Holdings)
	require.InDelta(t, 150000+10000*7.0, b.MarketValue, 1e-6)
	require.InDelta(t, 8000+500*7.0, *b.LookProfit, 1e-6)
	require.InDelta(t, 5000+200*7.0, *b.LookDividend, 1e-6)
	require.InDelta(t, (150000+70000)/(8000+3500.0), *b.PE, 1e-9)
	require.Len(t, total.Rates, 1)
	require.Equal(t, "2026-12-03", total.FX.Date)
	_, err = Convert(r, CNY, &RateTable{})
	require.Error(t, err, "缺少汇率时报错，不静默相加")
}

func TestLoad(t *testing.T) {
	items := []watchlist.Item{
		stock("SH600519", "贵州茅台", types.ExChangeSse, 100),
		stock("$BABA", "阿里巴巴", types.ExChangeNyse, 10),
		{Code: "510300", ExCode: "SH510300", Name: "ETF", Exchange: types.ExChangeSse, SecurityType: types.SecurityTypeFund, Shares: f(1000)},
	}
	for i := range 6 {
		items = append(items, stock(fmt.Sprintf("SZ00000%d", i), "样本", types.ExChangeSzse, 100))
	}
	items = append(items, watchlist.Item{ExCode: "SH600036", Name: "仅观察", Exchange: types.ExChangeSse, SecurityType: types.SecurityTypeStock})
	positions := Positions(items, "")
	require.Len(t, positions, 9, "没有股数的自选不计入")

	var running, peak atomic.Int32
	var mu sync.Mutex
	fetched := map[string]bool{}
	fetch := func(ctx context.Context, item watchlist.Item) (*valuation.Basics, error) {
		n := running.Add(1)
		defer running.Add(-1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
		mu.Lock()
		fetched[item.ExCode] = true
		mu.Unlock()
		switch item.ExCode {
		case "$BABA":
			return nil, fmt.Errorf("20-F: %w", valuation.ErrForeign)
		case "SZ000005":
			return nil, errors.New("timeout")
		}
		return moutai(), nil
	}
	quotes := func(ctx context.Context, codes []string) ([]*sina.SecurityQuote, error) {
		require.ElementsMatch(t, []string{"$BABA", "SH510300", "SZ000005"}, codes)
		return []*sina.SecurityQuote{{ExCode: "SH510300", Current: 4, TradeDate: "2026-12-10"}, {ExCode: "$BABA", YClose: 80}}, nil
	}
	fx := func(ctx context.Context) (*forex.Result, error) { return fredResult(), nil }
	report, err := Load(context.Background(), positions, Options{Concurrency: 2, Fetch: fetch, Quotes: quotes, FX: fx, Currency: "cny"})
	require.NoError(t, err)
	require.LessOrEqual(t, peak.Load(), int32(2), "并发数不超过限制")
	require.False(t, fetched["SH510300"], "基金不取数")
	require.Len(t, report.Rows, 9)
	require.Contains(t, report.Rows[1].Notes[0], "ADS")
	require.InDelta(t, 800, *report.Rows[1].MarketValue, 1e-9, "开盘前用昨收计算市值")
	require.InDelta(t, 4000, *report.Rows[2].MarketValue, 1e-9)
	require.Contains(t, report.Rows[8].Notes[0], "获取数据失败")
	require.NotNil(t, report.Total)
	require.Equal(t, CNY, report.Total.Currency)
	require.NotContains(t, report.Notes, multiCurrencyNote)

	_, err = Load(context.Background(), positions, Options{Period: "quarter", Fetch: fetch})
	require.Error(t, err)
	_, err = Load(context.Background(), positions, Options{Currency: "EUR", Fetch: fetch})
	require.Error(t, err)

	tagged := Positions([]watchlist.Item{{ExCode: "SH600519", Tags: []string{"消费"}, Shares: f(1)}, {ExCode: "SH600036", Shares: f(1)}}, "消费")
	require.Len(t, tagged, 1)
}

func TestSameCurrencyConversionNeedsNoFX(t *testing.T) {
	items := []watchlist.Item{stock("SH600519", "贵州茅台", types.ExChangeSse, 100)}
	fetch := func(context.Context, watchlist.Item) (*valuation.Basics, error) { return moutai(), nil }
	fx := func(context.Context) (*forex.Result, error) {
		t.Fatal("同币种不需要读取汇率")
		return nil, nil
	}
	report, err := Load(context.Background(), items, Options{Fetch: fetch, FX: fx, Currency: "CNY"})
	require.NoError(t, err)
	require.NotNil(t, report.Total)
	require.Nil(t, report.Total.FX, "不需要换算时 fx 为 null")
	require.Empty(t, report.Total.Rates)
	require.Equal(t, "持仓均为 CNY，无需汇率折算。", report.Total.Note)
	require.InDelta(t, 8000, *report.Total.Bucket.LookProfit, 1e-6)

	_, err = Convert(report, USD, nil)
	require.Error(t, err, "跨币种缺少汇率时报错，不会解引用 nil")
}

func TestBShareAndRMBCounter(t *testing.T) {
	bSH := stock("SH900901", "云赛B股", types.ExChangeSse, 100)
	bSZ := stock("SZ200002", "万科B", types.ExChangeSzse, 100)
	rmb := stock("HK80700", "腾讯控股-R", types.ExChangeHKex, 100)
	require.Equal(t, USD, CurrencyOf(bSH))
	require.Equal(t, HKD, CurrencyOf(bSZ))
	require.Equal(t, CNY, CurrencyOf(rmb))
	require.Equal(t, HKD, CurrencyOf(stock("HK00700", "腾讯控股", types.ExChangeHKex, 1)))
	require.Contains(t, unsupported(bSH), "B 股")
	require.Contains(t, unsupported(bSZ), "B 股")
	require.Contains(t, unsupported(rmb), "人民币柜台")
	require.Empty(t, unsupported(stock("SH600519", "贵州茅台", types.ExChangeSse, 1)))

	r := Compute([]Input{{Item: bSH, Reason: unsupported(bSH), Price: f(0.5)}}, PeriodAnnual)
	require.Equal(t, USD, r.Buckets[0].Currency, "B 股市值计入真实报价币种")
}

func TestBasicsWithoutPrice(t *testing.T) {
	b := moutai()
	b.Price = 0
	r := Compute([]Input{
		{Item: stock("SH600519", "贵州茅台", types.ExChangeSse, 100), Basics: b},
		{Item: stock("SH600000", "浦发银行", types.ExChangeSse, 100), Basics: moutai()},
	}, PeriodAnnual)
	row := r.Rows[0]
	require.NotNil(t, row.LookProfit)
	require.Nil(t, row.MarketValue)
	require.Contains(t, row.Notes, "没有价格，未计入持仓市值和分币种汇总")
	require.Equal(t, 1, r.Buckets[0].NoPrice)
	require.InDelta(t, 8000, *r.Buckets[0].LookProfit, 1e-6, "缺价持仓的盈余不计入汇总")
	require.Equal(t, []YearMix{{"2025 年报", 1}}, r.FiscalYears)
	require.Contains(t, r.Notes, "1 只持仓没有价格，不计入持仓市值和分币种汇总（含其应占盈余），见逐只说明。")
}

func TestBoundedFetchTimesOutOneHolding(t *testing.T) {
	slow := func(ctx context.Context, _ watchlist.Item) (*valuation.Basics, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	_, err := BoundedFetch(slow, 20*time.Millisecond, 0)(context.Background(), watchlist.Item{})
	require.ErrorContains(t, err, "取数超过")

	// 父 ctx 剩余时间不够预留时不取数。
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err = BoundedFetch(slow, time.Minute, time.Hour)(ctx, watchlist.Item{})
	require.ErrorContains(t, err, "剩余时间不够")

	// 其他错误原样返回。
	failing := func(context.Context, watchlist.Item) (*valuation.Basics, error) { return nil, valuation.ErrNoData }
	_, err = BoundedFetch(failing, time.Minute, 0)(context.Background(), watchlist.Item{})
	require.ErrorIs(t, err, valuation.ErrNoData)

	// 整次计算里一只持仓超时，其余持仓照常汇总，Load 不返回错误。
	fetch := BoundedFetch(func(ctx context.Context, item watchlist.Item) (*valuation.Basics, error) {
		if item.ExCode == "SZ000001" {
			return slow(ctx, item)
		}
		return moutai(), nil
	}, 30*time.Millisecond, 0)
	report, err := Load(context.Background(), []watchlist.Item{stock("SH600519", "贵州茅台", types.ExChangeSse, 100), stock("SZ000001", "平安银行", types.ExChangeSzse, 100)},
		Options{Fetch: fetch, Quotes: func(context.Context, []string) ([]*sina.SecurityQuote, error) { return nil, nil }})
	require.NoError(t, err)
	require.NotNil(t, report.Rows[0].LookProfit)
	require.Nil(t, report.Rows[1].LookProfit)
	require.Contains(t, report.Rows[1].Notes[0], "取数超过")
}
