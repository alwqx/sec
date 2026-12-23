package holding

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/alwqx/sec/backtest"
	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/sina"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func plan(report, exDate string, cash, stock float64) *eastmoney.DividendPlan {
	return &eastmoney.DividendPlan{ReportDate: report, ExDate: exDate, Progress: "实施分配", CashPerTen: cash, StockPerTen: stock}
}

func TestSupported(t *testing.T) {
	// 沪深 A 股个股
	require.NoError(t, Supported("SH600036"))
	require.NoError(t, Supported("sz000001"))
	require.NoError(t, Supported("SH688981"))
	require.NoError(t, Supported("SZ300750"))
	// 沪深 ETF / LOF
	for _, code := range []string{"SH510300", "sh510500", "SH501018", "SH520500", "SH562060", "SH588000", "SZ159915", "SZ161725", "SZ180101"} {
		kind, err := Classify(code)
		require.NoError(t, err, code)
		require.Equal(t, MarketCNFund, kind, code)
		require.Equal(t, "CNY", Currency(code), code)
		require.Equal(t, int64(100), Lot(code), code)
		require.True(t, IsCNFund(code), code)
	}
	// 美股个股
	for _, code := range []string{"$AAPL", "$brk.b", "$MSFT", "$BRK-B"} {
		kind, err := Classify(code)
		require.NoError(t, err, code)
		require.Equal(t, MarketUSStock, kind, code)
		require.Equal(t, "USD", Currency(code), code)
		require.Equal(t, int64(1), Lot(code), code)
		require.True(t, IsUSStock(code), code)
	}
	// 港股：每手股数不固定，Lot 返回 0 由 Simulate 读取。
	for _, code := range []string{"HK00700", "hk09988", "HK02800"} {
		kind, err := Classify(code)
		require.NoError(t, err, code)
		require.Equal(t, MarketHKStock, kind, code)
		require.Equal(t, "HKD", Currency(code), code)
		require.Equal(t, int64(0), Lot(code), code)
	}
	// 不支持：北交所、港股非数字代码、指数、场外基金、转债、B 股
	require.ErrorContains(t, Supported("BJ830799"), "北交所")
	require.ErrorContains(t, Supported("HK700"), "港股")
	require.ErrorContains(t, Supported("SH000001"), "指数")
	require.ErrorContains(t, Supported("SZ399001"), "指数")
	require.ErrorContains(t, Supported("$.DJI"), "指数")
	require.ErrorContains(t, Supported("HKHSI"), "指数")
	require.ErrorContains(t, Supported("OF005827"), "场外基金")
	require.ErrorContains(t, Supported("OF510300"), "场外基金")
	require.ErrorContains(t, Supported("SH519001"), "不支持")
	require.ErrorContains(t, Supported("SH113050"), "不支持")
	require.ErrorContains(t, Supported("SH900901"), "不支持")
	require.ErrorContains(t, Supported("$"), "不支持")
}

func TestActionsFromFactors(t *testing.T) {
	// 1. 纯分红（含拆股前段 f_prev = 0.25 和拆股后段 f_prev = 1）
	divSegs := []sina.AdjustSegment{
		{Date: "1970-01-01", Scale: 0.25, Offset: -6.225},
		{Date: "2020-08-07", Scale: 0.25, Offset: -6.020}, // D = 0.205 / 0.25 = 0.82
		{Date: "2020-08-31", Scale: 1.0, Offset: -6.020},  // R = 1 / 0.25 = 4（纯拆股）
		{Date: "2020-11-06", Scale: 1.0, Offset: -5.815},  // D = 0.205 / 1 = 0.205（纯分红）
		{Date: "2026-12-31", Scale: 1.0, Offset: -5.500},  // 晚于 end，不纳入
	}
	actions, warnings := ActionsFromFactors(divSegs, "2020-01-01", "2020-12-31")
	require.Empty(t, warnings)
	require.Equal(t, []backtest.Action{
		{ExDate: "2020-08-07", Cash: 0.82, Source: "factor"},
		{ExDate: "2020-08-31", Split: 4, Source: "factor"},
		{ExDate: "2020-11-06", Cash: 0.205, Source: "factor"},
	}, actions)

	// 2. 同日拆股加分红：先分红后拆股
	// 除权前 100 元，每股派 2 元后 1 拆 2 → 除权参考价 (100 − 2) / 2 = 49，前复权变换为 P × 0.5 − 1。
	sameDaySegs := []sina.AdjustSegment{
		{Date: "1970-01-01", Scale: 0.5, Offset: -1},
		{Date: "2026-07-01", Scale: 1.0, Offset: 0},
	}
	actions, warnings = ActionsFromFactors(sameDaySegs, "2026-06-01", "2026-07-31")
	require.Empty(t, warnings)
	require.Equal(t, []backtest.Action{
		{ExDate: "2026-07-01", Cash: 2, Split: 2, Source: "factor"},
	}, actions)
	// 用 Hold 端到端校验：10 股 @ 100 买入，07-01 收盘 49，先拿 20 元分红再拆成 20 股，总资产正好 1000。
	res, err := backtest.Hold([]backtest.Bar{
		{Date: "2026-06-30", Open: 100, Close: 100, Volume: 100},
		{Date: "2026-07-01", Open: 49, Close: 49, Volume: 100},
	}, actions, backtest.Order{Date: "2026-06-30", Shares: 10}, backtest.HoldOptions{Lot: 1})
	require.NoError(t, err)
	require.Equal(t, 20.0, res.Summary.Dividends)
	require.Equal(t, int64(20), res.Summary.FinalShares)
	require.Equal(t, 1000.0, res.Summary.FinalEquity)

	// 3. 沪深基金份额折算（含份额合并 R < 1、份额拆分 R > 1、现金分红）
	// 参考 510500：Scale = 1/s，Offset = -u。
	convSegs := []sina.AdjustSegment{
		{Date: "1900-01-01", Scale: 1 / 0.5, Offset: -0.389},     // s=0.5
		{Date: "2015-04-15", Scale: 1 / 1.14539, Offset: -0.389}, // s=1.14539 → R = 0.5 / 1.14539（份额合并）
		{Date: "2022-08-29", Scale: 1.0, Offset: -0.389},         // s=1 → R = 1.14539（份额折算拆分）
		{Date: "2024-05-17", Scale: 1.0, Offset: -0.302},         // u 变化 → D = 0.087（现金分红）
	}
	actions, warnings = ActionsFromFactors(convSegs, "2015-01-01", "2025-12-31")
	require.Empty(t, warnings)
	require.Len(t, actions, 3)
	require.Equal(t, "2015-04-15", actions[0].ExDate)
	require.InDelta(t, 0.5/1.14539, actions[0].Split, 1e-7)
	require.Zero(t, actions[0].Cash)
	require.Equal(t, backtest.Action{ExDate: "2022-08-29", Split: 1.14539, Source: "factor"}, actions[1])
	require.Equal(t, backtest.Action{ExDate: "2024-05-17", Cash: 0.087, Source: "factor"}, actions[2])

	// 4. 负偏移异常时写 Warning 且不生成负现金事件
	badSegs := []sina.AdjustSegment{
		{Date: "1900-01-01", Scale: 1, Offset: 0},
		{Date: "2026-07-01", Scale: 1, Offset: -0.5},
	}
	actions, warnings = ActionsFromFactors(badSegs, "2026-06-01", "2026-07-31")
	require.Empty(t, actions)
	require.Len(t, warnings, 1)
	require.Contains(t, warnings[0], "为负")
}

func TestMergeActions(t *testing.T) {
	plans := []*eastmoney.DividendPlan{
		plan("2023-12-31", "2024-07-11", 9.74, 0),
		plan("2024-12-31", "2025-07-10", 10, 5), // 新浪拆成送 2 转 3
		plan("2025-06-30", "2025-11-10", 3, 4),  // 新浪送转不一致
		plan("2025-12-31", "2026-07-10", 20, 0), // 新浪金额不同
		plan("2026-06-30", "2026-12-10", 5, 0),  // 晚于结束日
		{ReportDate: "2026-06-30", ExDate: "2026-09-01", Progress: "股东大会决议通过", CashPerTen: 8},
	}
	dividends := []sina.Dividend{
		{DividendedDate: "2024-07-11", Bonus: 9.74},
		{DividendedDate: "2025-01-24", Bonus: 2.5},          // 东方财富缺少的特别分红
		{DividendedDate: "2025-03-03", Shares: 1, Bonus: 1}, // 东方财富缺少的送股
		{DividendedDate: "2025-07-10", Shares: 2, AddShares: 3, Bonus: 10},
		{DividendedDate: "2025-11-10", AddShares: 3, Bonus: 3},
		{DividendedDate: "2026-07-10", Bonus: 21},
		{DividendedDate: "--", Bonus: 9},
	}
	actions, warnings := MergeActions(plans, dividends, "2024-01-01", "2026-11-30")
	require.Equal(t, []backtest.Action{
		{ExDate: "2024-07-11", Cash: 0.974, Source: "eastmoney"},
		{ExDate: "2025-01-24", Cash: 0.25, Source: "sina"},
		{ExDate: "2025-03-03", Cash: 0.1, Bonus: 0.1, Source: "sina"},
		{ExDate: "2025-07-10", Cash: 1, Bonus: 0.2, Transfer: 0.3, Source: "eastmoney"},
		{ExDate: "2025-11-10", Cash: 0.3, Transfer: 0.4, Source: "eastmoney"},
		{ExDate: "2026-07-10", Cash: 2, Source: "eastmoney"},
	}, actions)
	require.Equal(t, []string{
		"2025-01-24 东方财富没有这次分红送转，按新浪记录（10 派 2.5 元）补充",
		"2025-03-03 东方财富没有这次分红送转，按新浪记录（10 派 1 元 送 1）补充",
		"2025-11-10 送转比例不一致：东方财富每 10 股 4 股，新浪送 0 转 3，按东方财富计算",
		"2026-07-10 每股现金分红不一致：东方财富 2 元，新浪 2.1 元，按东方财富计算",
	}, warnings)

	// 没有新浪记录时只用东方财富，送转全部记为转增。
	actions, warnings = MergeActions(plans, nil, "2025-07-01", "2025-07-31")
	require.Equal(t, []backtest.Action{{ExDate: "2025-07-10", Cash: 1, Transfer: 0.5, Source: "eastmoney"}}, actions)
	require.Empty(t, warnings)

	// 东方财富那天只有现金、新浪有送转时补上送转。
	actions, _ = MergeActions([]*eastmoney.DividendPlan{plan("2024-12-31", "2025-07-10", 10, 0)}, []sina.Dividend{{DividendedDate: "2025-07-10", AddShares: 2, Bonus: 10}}, "2025-01-01", "2025-12-31")
	require.Equal(t, []backtest.Action{{ExDate: "2025-07-10", Cash: 1, Transfer: 0.2, Source: "eastmoney+sina"}}, actions)
}

// cmbBars 是不复权日线：07-01 每股派 1 元（前收 10），07-03 有一次没有记录的除权（配股）。
func cmbBars() []backtest.Bar {
	return []backtest.Bar{
		{Date: "2026-06-29", Close: 10, Volume: 1},
		{Date: "2026-06-30", Close: 10, Volume: 1},
		{Date: "2026-07-01", Close: 9, Volume: 1},
		{Date: "2026-07-02", Close: 9, Volume: 1},
		{Date: "2026-07-03", Close: 8.6, Volume: 1},
	}
}

func TestCheckActions(t *testing.T) {
	segments := []sina.AdjustSegment{{Date: "1900-01-01", Scale: 0.9 * 0.95}, {Date: "2026-07-01", Scale: 0.95}, {Date: "2026-07-03", Scale: 1}}
	warnings := CheckActions(cmbBars(), []backtest.Action{{ExDate: "2026-07-01", Cash: 1}}, segments)
	require.Equal(t, []string{"2026-07-03 有除权但没有分红送转记录，可能是配股，当日总资产会出现虚假下跌"}, warnings)

	// 事件推出 0.95，因子是 0.9：相差超过 0.5%。
	warnings = CheckActions(cmbBars(), []backtest.Action{{ExDate: "2026-07-01", Cash: 0.5}, {ExDate: "2026-07-03", Cash: 0.45}}, segments)
	require.Equal(t, []string{"2026-07-01 除权比例对不上：按分红送转推算 0.9500，按复权因子 0.9000，相差 5.56%，可能有遗漏或错误的记录"}, warnings)

	// 事件有、因子没有。
	warnings = CheckActions(cmbBars(), []backtest.Action{{ExDate: "2026-06-30", Bonus: 1}, {ExDate: "2026-07-01", Cash: 1}, {ExDate: "2026-07-03", Cash: 0.45}}, segments)
	require.Len(t, warnings, 1)
	require.Contains(t, warnings[0], "2026-06-30 除权比例对不上：按分红送转推算 0.5000，按复权因子 1.0000")

	// 停牌期间两次除权在复牌日合并核对：07-01、07-02 都没有 K 线。
	bars := []backtest.Bar{{Date: "2026-06-30", Close: 10, Volume: 1}, {Date: "2026-07-03", Close: 6, Volume: 1}}
	twice := []sina.AdjustSegment{{Date: "1900-01-01", Scale: 0.9 / 1.5}, {Date: "2026-07-01", Scale: 1 / 1.5}, {Date: "2026-07-02", Scale: 1}}
	require.Empty(t, CheckActions(bars, []backtest.Action{{ExDate: "2026-07-01", Cash: 1}, {ExDate: "2026-07-02", Transfer: 0.5}}, twice))

	require.Empty(t, CheckActions(cmbBars(), nil, nil), "指数没有因子")
	require.Equal(t, []string{"新浪复权因子不是等比口径，没有核对除权比例"}, CheckActions(cmbBars(), nil, []sina.AdjustSegment{{Date: "1900-01-01", Scale: 1, Offset: -1}}))
}

const klinePath = "/api/qt/stock/kline/get"

// mockUpstream 模拟招商银行的四份数据和等比复权用到的请求。daily 的字段是 日期,开盘,收盘,最高,最低,成交量。
func mockUpstream(sinaStatus int) {
	days := []string{
		"2026-06-29,10,10,10,10,100,0,0,0,0,0.1",
		"2026-06-30,10,10,10,10,100,0,0,0,0,0.1",
		"2026-07-01,9,9,9,9,100,0,0,0,0,0.1",
		"2026-07-02,9,9,9,9,100,0,0,0,0,0.1",
		"2026-07-03,8.6,8.6,8.6,8.6,100,0,0,0,0,0.1",
	}
	gock.New("https://push2his.eastmoney.com").Get(klinePath).MatchParam("fqt", "0").Persist().Reply(200).
		BodyString(`{"data":{"code":"600036","market":1,"klines":["` + strings.Join(days, `","`) + `"]}}`)
	gock.New("https://datacenter-web.eastmoney.com").Get("/api/data/v1/get").MatchParam("reportName", "RPT_SHAREBONUS_DET").Reply(200).
		BodyString(`{"success":true,"code":0,"result":{"data":[{"REPORT_DATE":"2025-12-31 00:00:00","EX_DIVIDEND_DATE":"2026-07-01 00:00:00","ASSIGN_PROGRESS":"实施分配","PRETAX_BONUS_RMB":10}]}}`)
	if sinaStatus == 200 {
		gock.New("https://vip.stock.finance.sina.com.cn").Get("/corp/go.php/vISSUE_ShareBonus/stockid/600036.phtml").Reply(200).
			BodyString(`<table id="sharebonus_1"><tr><td>2026-06-01</td><td>0</td><td>0</td><td>10</td><td>实施</td><td>2026-07-01</td><td>2026-06-30</td><td></td><td></td></tr></table>`)
	} else {
		gock.New("https://vip.stock.finance.sina.com.cn").Get("/corp/go.php/vISSUE_ShareBonus/stockid/600036.phtml").Reply(sinaStatus)
	}
	// 前复权价 = 不复权价 ÷ f：07-01 比例 0.9，07-03 比例 0.95（配股，没有分红送转记录）。
	gock.New("https://finance.sina.com.cn").Get("/realstock/company/sh600036/qfq.js").Persist().Reply(200).
		BodyString(fmt.Sprintf(`var sh600036qfq={"total":3,"data":[{"d":"2026-07-03","f":"1"},{"d":"2026-07-01","f":"%v"},{"d":"1900-01-01","f":"%v"}]}`, 1/0.95, 1/0.95/0.9))
}

func TestLoad(t *testing.T) {
	defer gock.Off()
	mockUpstream(200)
	data, err := Load(context.Background(), "sh600036", "2026-06-30", "2026-07-03")
	require.NoError(t, err)
	require.Equal(t, "SH600036", data.ExCode)
	require.Len(t, data.Bars, 4, "只保留区间内的交易日")
	require.Equal(t, backtest.Bar{Date: "2026-06-30", Open: 10, Close: 10, Volume: 10000}, data.Bars[0])
	require.Equal(t, []backtest.Action{{ExDate: "2026-07-01", Cash: 1, Source: "eastmoney"}}, data.Actions)
	require.Equal(t, []string{"2026-07-03 有除权但没有分红送转记录，可能是配股，当日总资产会出现虚假下跌"}, data.Warnings)
	require.Len(t, data.Reference, 4)
	require.InDelta(t, 10*0.9*0.95, data.Reference[0].Equity, 1e-6)
	require.InDelta(t, 8.6, data.Reference[3].Equity, 1e-6)
}

func TestLoadSinaFailure(t *testing.T) {
	defer gock.Off()
	mockUpstream(500)
	data, err := Load(context.Background(), "SH600036", "2026-06-30", "2026-07-03")
	require.NoError(t, err, "新浪分红取不到时只提示")
	require.Len(t, data.Actions, 1)
	require.Contains(t, data.Warnings[0], "新浪分红记录取不到")
}

func TestLoadRequiredFailure(t *testing.T) {
	defer gock.Off()
	gock.New("https://push2his.eastmoney.com").Get(klinePath).Persist().Reply(200).BodyString(`{"data":{"code":"600036","market":1,"klines":["2026-06-30,10,10,10,10,100,0,0,0,0,0.1"]}}`)
	gock.New("https://datacenter-web.eastmoney.com").Get("/api/data/v1/get").Reply(500)
	gock.New("https://vip.stock.finance.sina.com.cn").Persist().Reply(200).BodyString("")
	gock.New("https://finance.sina.com.cn").Persist().Reply(404)
	_, err := Load(context.Background(), "SH600036", "2026-06-30", "2026-07-03")
	require.ErrorContains(t, err, "查询东方财富分红送转失败")
}

func TestSimulate(t *testing.T) {
	defer gock.Off()
	mockUpstream(200)
	r, err := Simulate(context.Background(), "SH600036", backtest.Order{Date: "2026-06-30", Shares: 1000}, "2026-07-31", backtest.HoldOptions{})
	require.NoError(t, err)
	require.Equal(t, "2026-06-30", r.Summary.Begin)
	require.Equal(t, 1000.0, r.Summary.Dividends)
	require.Equal(t, 1000.0+8600, r.Summary.FinalEquity)
	require.NotNil(t, r.Reference)
	// 对照按等比复权价格：8.6 ÷ (10 × 0.9 × 0.95) − 1，配股的除权也算作下跌，和持有模拟一样。
	require.InDelta(t, (8.6/8.55-1)*100, r.Reference.TotalReturn, 1e-6)
	require.Contains(t, r.Warnings, "2026-07-03 有除权但没有分红送转记录，可能是配股，当日总资产会出现虚假下跌")

	_, err = Simulate(context.Background(), "SH600036", backtest.Order{Date: "2026-06-30", Shares: 1000}, "2026-06-01", backtest.HoldOptions{})
	require.ErrorContains(t, err, "早于买入日")
	_, err = Simulate(context.Background(), "SH000001", backtest.Order{Date: "2026-06-30", Shares: 1000}, "", backtest.HoldOptions{})
	require.ErrorContains(t, err, "指数")
	_, err = Simulate(context.Background(), "$.DJI", backtest.Order{Date: "2026-06-30", Shares: 10}, "", backtest.HoldOptions{})
	require.ErrorContains(t, err, "指数")
}

func TestLoadAndSimulateETF(t *testing.T) {
	// 沪深 ETF：2026-06-30 不复权 4.000，07-01 多出一段 07-01（和 1900-01-01 一致，会被核对去掉），
	// 07-02 现金分红 0.100 且 1 份折算为 2 份（除权参考价 (4 − 0.1)/2 = 1.950）。
	// 前复权价：07-02 起为 raw×1+0；之前为 raw×0.5−0.05（4×0.5−0.05 = 1.950）。
	defer gock.Off()
	rawDays := []string{
		"2026-06-30,4.000,4.000,4.000,4.000,100,0,0,0,0,0.1",
		"2026-07-01,4.000,4.000,4.000,4.000,100,0,0,0,0,0.1",
		"2026-07-02,1.950,1.950,1.950,1.950,100,0,0,0,0,0.1",
	}
	qfqDays := []string{
		"2026-06-30,1.950,1.950,1.950,1.950,100,0,0,0,0,0.1",
		"2026-07-01,1.950,1.950,1.950,1.950,100,0,0,0,0,0.1",
		"2026-07-02,1.950,1.950,1.950,1.950,100,0,0,0,0,0.1",
	}
	gock.New("https://push2his.eastmoney.com").Get(klinePath).MatchParam("fqt", "0").Persist().Reply(200).
		BodyString(`{"data":{"code":"510300","market":1,"klines":["` + strings.Join(rawDays, `","`) + `"]}}`)
	gock.New("https://push2his.eastmoney.com").Get(klinePath).MatchParam("fqt", "1").Persist().Reply(200).
		BodyString(`{"data":{"code":"510300","market":1,"klines":["` + strings.Join(qfqDays, `","`) + `"]}}`)
	// 07-01 为新浪多出的基准日记录（s=1, u=0），核对时匹配上一段 1900-01-01 被去掉。
	gock.New("https://finance.sina.com.cn").Get("/realstock/company/sh510300/qfq.js").Persist().Reply(200).
		BodyString(`var sh510300qfq={"total":3,"data":[{"d":"2026-07-02","f":"1","s":"1","u":"0"},{"d":"2026-07-01","f":"1","s":"1","u":"0"},{"d":"1900-01-01","f":"1","s":"2","u":"0.05"}]}`)

	// 故意传入非 0 印花税，确认沪深基金卖出不收印花税。
	opts := backtest.HoldOptions{Fees: backtest.Config{Commission: 0.00025, MinCommission: 5, StampTax: 0.0005}}
	r, err := Simulate(context.Background(), "SH510300", backtest.Order{Date: "2026-06-30", Shares: 1000}, "2026-07-02", opts)
	require.NoError(t, err)
	require.Empty(t, r.Warnings, "多出的 07-01 段已去掉，无虚假事件和提示")
	require.Equal(t, int64(100), r.Options.Lot)
	require.Zero(t, r.Options.Fees.StampTax, "沪深基金卖出没有印花税")
	require.Equal(t, 5.0, r.Summary.SellFee, "期末卖出只扣最低佣金 5 元，不含印花税")
	require.Equal(t, 100.0, r.Summary.Dividends, "1000 份 × 0.10 元")
	require.Equal(t, int64(2000), r.Summary.FinalShares, "1000 份折算为 2000 份")
	require.Equal(t, 4000.0, r.Summary.FinalEquity, "现金 100 + 2000 × 1.95 = 4000")
	require.NotNil(t, r.Reference)
	require.InDelta(t, 0, r.Reference.TotalReturn, 1e-6)

	// 沪深基金不能用 --tax cn。
	_, err = Simulate(context.Background(), "SH510300", backtest.Order{Date: "2026-06-30", Shares: 1000}, "2026-07-02", backtest.HoldOptions{Tax: "cn"})
	require.ErrorContains(t, err, "只适用于沪深 A 股个股")
}

func TestLoadAndSimulateETFAdjustMismatchWarning(t *testing.T) {
	// 新浪复权因子与东方财富前复权对不上时：不报错，写 Warning 并继续模拟。
	defer gock.Off()
	rawDays := []string{
		"2026-06-30,4.000,4.000,4.000,4.000,100,0,0,0,0,0.1",
		"2026-07-01,3.900,3.900,3.900,3.900,100,0,0,0,0,0.1",
	}
	qfqDays := []string{
		"2026-06-30,3.500,3.500,3.500,3.500,100,0,0,0,0,0.1", // 东方财富减了 0.5，新浪只减了 0.1
		"2026-07-01,3.900,3.900,3.900,3.900,100,0,0,0,0,0.1",
	}
	gock.New("https://push2his.eastmoney.com").Get(klinePath).MatchParam("fqt", "0").Persist().Reply(200).
		BodyString(`{"data":{"code":"510300","market":1,"klines":["` + strings.Join(rawDays, `","`) + `"]}}`)
	gock.New("https://push2his.eastmoney.com").Get(klinePath).MatchParam("fqt", "1").Persist().Reply(200).
		BodyString(`{"data":{"code":"510300","market":1,"klines":["` + strings.Join(qfqDays, `","`) + `"]}}`)
	gock.New("https://finance.sina.com.cn").Get("/realstock/company/sh510300/qfq.js").Persist().Reply(200).
		BodyString(`var sh510300qfq={"total":2,"data":[{"d":"2026-07-01","f":"1","s":"1","u":"0"},{"d":"1900-01-01","f":"1","s":"1","u":"0.1"}]}`)

	data, err := Load(context.Background(), "SH510300", "2026-06-30", "2026-07-01")
	require.NoError(t, err)
	require.Equal(t, []backtest.Action{{ExDate: "2026-07-01", Cash: 0.1, Source: "factor"}}, data.Actions)
	require.True(t, containsSubstring(data.Warnings, "与东方财富前复权对不上"), "warnings: %v", data.Warnings)
}

func TestLoadETFEdgeCases(t *testing.T) {
	// 1. 东方财富前复权返回空 K 线时应写 Warning，不静默当成核对通过。
	func() {
		defer gock.Off()
		rawDays := []string{"2026-06-30,4.000,4.000,4.000,4.000,100,0,0,0,0,0.1", "2026-07-01,3.900,3.900,3.900,3.900,100,0,0,0,0,0.1"}
		gock.New("https://push2his.eastmoney.com").Get(klinePath).MatchParam("fqt", "0").Persist().Reply(200).
			BodyString(`{"data":{"code":"510300","market":1,"klines":["` + strings.Join(rawDays, `","`) + `"]}}`)
		gock.New("https://push2his.eastmoney.com").Get(klinePath).MatchParam("fqt", "1").Persist().Reply(200).
			BodyString(`{"data":{"code":"510300","market":1,"klines":[]}}`)
		gock.New("https://finance.sina.com.cn").Get("/realstock/company/sh510300/qfq.js").Persist().Reply(200).
			BodyString(`var sh510300qfq={"total":2,"data":[{"d":"2026-07-01","f":"1","s":"1","u":"0"},{"d":"1900-01-01","f":"1","s":"1","u":"0.1"}]}`)

		data, err := Load(context.Background(), "SH510300", "2026-06-30", "2026-07-01")
		require.NoError(t, err)
		require.True(t, containsSubstring(data.Warnings, "东方财富前复权日线为空"), "warnings: %v", data.Warnings)
	}()

	// 2. 买入日恰好是紧随多余基准日段（如 510500 的 2022-08-26）之后的除权日（2022-08-29）或前一个非交易日（2022-08-27）：
	// 2022-08-29 不会被结算，也不应发出虚假的负偏移 Warning。
	for _, begin := range []string{"2022-08-29", "2022-08-27"} {
		func() {
			defer gock.Off()
			rawDays := []string{"2022-08-29,6.000,6.000,6.000,6.000,100,0,0,0,0,0.1", "2022-08-30,6.050,6.050,6.050,6.050,100,0,0,0,0,0.1"}
			qfqDays := []string{"2022-08-29,5.611,5.611,5.611,5.611,100,0,0,0,0,0.1", "2022-08-30,5.661,5.661,5.661,5.661,100,0,0,0,0,0.1"}
			gock.New("https://push2his.eastmoney.com").Get(klinePath).MatchParam("fqt", "0").Persist().Reply(200).
				BodyString(`{"data":{"code":"510500","market":1,"klines":["` + strings.Join(rawDays, `","`) + `"]}}`)
			gock.New("https://push2his.eastmoney.com").Get(klinePath).MatchParam("fqt", "1").Persist().Reply(200).
				BodyString(`{"data":{"code":"510500","market":1,"klines":["` + strings.Join(qfqDays, `","`) + `"]}}`)
			gock.New("https://finance.sina.com.cn").Get("/realstock/company/sh510500/qfq.js").Persist().Reply(200).
				BodyString(`var sh510500qfq={"total":3,"data":[{"d":"2022-08-29","f":"1","s":"1","u":"0.389"},{"d":"2022-08-26","f":"1","s":"1","u":"0"},{"d":"2015-04-15","f":"1","s":"1.14539","u":"0.389"}]}`)

			data, err := Load(context.Background(), "SH510500", begin, "2022-08-30")
			require.NoError(t, err, begin)
			require.False(t, containsSubstring(data.Warnings, "为负"), "begin=%s warnings=%v", begin, data.Warnings)
		}()
	}
}

func TestLoadAndSimulateUS(t *testing.T) {
	// 美股 AAPL：08-07 每股分红 0.82（拆股前 f=0.25），08-31 一拆四（f: 0.25 -> 1），11-06 每股分红 0.205。
	defer gock.Off()
	rawDays := []string{
		"2020-08-06,400,400,400,400,100,0,0,0,0,0.1",
		"2020-08-07,399.18,399.18,399.18,399.18,100,0,0,0,0,0.1",
		"2020-08-31,99.795,99.795,99.795,99.795,100,0,0,0,0,0.1",
		"2020-11-06,99.59,99.59,99.59,99.59,100,0,0,0,0,0.1",
	}
	// 对应前复权价（相对 11-06 段 f=1, c=0）：
	// 08-06: 400*0.25 - 0.41 = 99.59
	// 08-07: 399.18*0.25 - 0.205 = 99.59
	// 08-31: 99.795*1 - 0.205 = 99.59
	// 11-06: 99.59*1 + 0 = 99.59
	qfqDays := []string{
		"2020-08-06,99.59,99.59,99.59,99.59,100,0,0,0,0,0.1",
		"2020-08-07,99.59,99.59,99.59,99.59,100,0,0,0,0,0.1",
		"2020-08-31,99.59,99.59,99.59,99.59,100,0,0,0,0,0.1",
		"2020-11-06,99.59,99.59,99.59,99.59,100,0,0,0,0,0.1",
	}
	gock.New("https://push2his.eastmoney.com").Get(klinePath).MatchParam("fqt", "0").Persist().Reply(200).
		BodyString(`{"data":{"code":"AAPL","market":105,"klines":["` + strings.Join(rawDays, `","`) + `"]}}`)
	gock.New("https://push2his.eastmoney.com").Get(klinePath).MatchParam("fqt", "1").Persist().Reply(200).
		BodyString(`{"data":{"code":"AAPL","market":105,"klines":["` + strings.Join(qfqDays, `","`) + `"]}}`)
	gock.New("https://finance.sina.com.cn").Get("/us_stock/company/reinstatement/AAPL_qfq.js").Persist().Reply(200).
		BodyString(`var AAPL_qfq={"total":4,"data":[{"d":"2020-11-06","f":"1","c":"0"},{"d":"2020-08-31","f":"1","c":"-0.205"},{"d":"2020-08-07","f":"0.25","c":"-0.205"},{"d":"1970-01-01","f":"0.25","c":"-0.41"}]}`)

	// 买 10 股（美股一手 1 股），税前，无费用。
	r, err := Simulate(context.Background(), "$AAPL", backtest.Order{Date: "2020-08-06", Shares: 10}, "2020-11-06", backtest.HoldOptions{})
	require.NoError(t, err)
	require.Empty(t, r.Warnings)
	require.Equal(t, int64(1), r.Options.Lot)
	require.Equal(t, int64(40), r.Summary.FinalShares, "10 股一拆四变 40 股")
	require.InDelta(t, 10*0.82+40*0.205, r.Summary.Dividends, 1e-6, "08-07 拿 8.20，11-06 拿 8.20，共 16.40 USD")
	require.InDelta(t, 4000.0, r.Summary.FinalEquity, 1e-6, "现金 16.40 + 40 × 99.59 = 4000")
	require.NotNil(t, r.Reference)
	require.InDelta(t, 0, r.Reference.TotalReturn, 1e-6)
}

func containsSubstring(items []string, sub string) bool {
	for _, s := range items {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// TestSimulateLiveUS 用苹果（跨越 2020-08-31 一拆四）核对：无费用、分红再投入时，总收益和等比复权对照相差 2 个百分点以内。
func TestSimulateLiveUS(t *testing.T) {
	t.Skip("仅用于开发调试")
	r, err := Simulate(context.Background(), "$AAPL", backtest.Order{Date: "2019-01-02", Cash: 100000}, "2025-12-31", backtest.HoldOptions{Reinvest: true})
	require.NoError(t, err)
	require.NotNil(t, r.Reference)
	t.Logf("AAPL 2019-2025：持有模拟 %.2f%%，等比复权 %.2f%%，股数 %d -> %d，提示 %v", r.Summary.TotalReturn, r.Reference.TotalReturn, r.Summary.InitialShares, r.Summary.FinalShares, r.Warnings)
	require.Greater(t, r.Summary.FinalShares, r.Summary.InitialShares*4, "跨越 2020-08-31 一拆四并再投入")
	require.InDelta(t, r.Reference.TotalReturn, r.Summary.TotalReturn, 2)
}

// TestSimulateLiveETF 用沪深 300ETF（SH510300）核对：无费用、分红再投入时，总收益和等比复权对照相差 2 个百分点以内。
func TestSimulateLiveETF(t *testing.T) {
	t.Skip("仅用于开发调试")
	r, err := Simulate(context.Background(), "SH510300", backtest.Order{Date: "2015-01-05", Cash: 1000000}, "2025-12-31", backtest.HoldOptions{Reinvest: true})
	require.NoError(t, err)
	require.NotNil(t, r.Reference)
	t.Logf("SH510300 2015-2025：持有模拟 %.2f%%，等比复权 %.2f%%，提示 %v", r.Summary.TotalReturn, r.Reference.TotalReturn, r.Warnings)
	require.InDelta(t, r.Reference.TotalReturn, r.Summary.TotalReturn, 2)
}

// TestSimulateLive 用招商银行核对：无费用、分红再投入时，总收益应和等比复权对照相差 2 个百分点以内。
// 2010-01-04 到 2025-12-31 区间里有 2010-03-15、2013-09-05 两次配股，持有模拟只提示不修正（当天资产虚假下跌），
// 等比复权按除权比例连续，所以对照要先乘上这两次配股的除权比例；2014 年起没有配股，直接比较。
func TestSimulateLive(t *testing.T) {
	t.Skip("仅用于开发调试")
	ctx := context.Background()
	segments, err := sina.QueryAdjustFactors(ctx, "SH600036")
	require.NoError(t, err)
	rights := 1.0
	for k := 1; k < len(segments); k++ {
		if segments[k].Date == "2010-03-15" || segments[k].Date == "2013-09-05" {
			rights *= segments[k-1].Scale / segments[k].Scale
		}
	}
	r, err := Simulate(ctx, "SH600036", backtest.Order{Date: "2010-01-04", Cash: 1000000}, "2025-12-31", backtest.HoldOptions{Reinvest: true})
	require.NoError(t, err)
	require.NotNil(t, r.Reference)
	expected := ((1+r.Reference.TotalReturn/100)*rights - 1) * 100
	t.Logf("2010 起：持有模拟 %.2f%%，等比复权 %.2f%%，扣除配股后 %.2f%%，提示 %v", r.Summary.TotalReturn, r.Reference.TotalReturn, expected, r.Warnings)
	require.Len(t, r.Warnings, 2, "两次配股都要提示")
	require.InDelta(t, expected, r.Summary.TotalReturn, 2)

	r, err = Simulate(ctx, "SH600036", backtest.Order{Date: "2014-01-02", Cash: 1000000}, "2025-12-31", backtest.HoldOptions{Reinvest: true})
	require.NoError(t, err)
	t.Logf("2014 起：持有模拟 %.2f%%，等比复权 %.2f%%", r.Summary.TotalReturn, r.Reference.TotalReturn)
	require.InDelta(t, r.Reference.TotalReturn, r.Summary.TotalReturn, 2)
}

// 读取数据失败时返回 LoadError，入口据此区分上游故障和输入错误；错误文字不变。
func TestSimulateLoadError(t *testing.T) {
	defer gock.Off()
	mockUpstream(200)
	saved := getDividendPlans
	defer func() { getDividendPlans = saved }()
	getDividendPlans = func(context.Context, string) ([]*eastmoney.DividendPlan, error) {
		return nil, fmt.Errorf("上游超时")
	}
	_, err := Simulate(context.Background(), "SH600036", backtest.Order{Date: "2026-06-30", Shares: 1000}, "2026-07-31", backtest.HoldOptions{})
	var loadErr *LoadError
	require.ErrorAs(t, err, &loadErr)
	require.EqualError(t, err, "查询东方财富分红送转失败: 上游超时")

	_, err = Simulate(context.Background(), "SH600036", backtest.Order{Date: "2026-06-30", Shares: 1000}, "2026-06-01", backtest.HoldOptions{})
	require.False(t, errors.As(err, &loadErr), "输入错误不是 LoadError")
}
