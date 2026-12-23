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
	require.NoError(t, Supported("SH600036"))
	require.NoError(t, Supported("sz000001"))
	require.ErrorContains(t, Supported("BJ830799"), "北交所")
	require.ErrorContains(t, Supported("SH510300"), "只支持沪深 A 股个股")
	require.ErrorContains(t, Supported("HK00700"), "只支持沪深 A 股个股")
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
	_, err = Simulate(context.Background(), "SH510300", backtest.Order{Date: "2026-06-30", Shares: 1000}, "", backtest.HoldOptions{})
	require.ErrorContains(t, err, "只支持沪深 A 股个股")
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
