package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alwqx/sec/backtest"
	"github.com/alwqx/sec/holding"
	"github.com/alwqx/sec/internal/memcache"
	"github.com/alwqx/sec/provider/sina"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

// stubSimulate 换掉上游和缓存，测试结束后恢复。
func stubSimulate(t *testing.T, simulate func(context.Context, string, backtest.Order, string, backtest.HoldOptions) (*backtest.HoldResult, error), resolve func(context.Context, string) ([]*sina.BasicSecurity, error)) {
	t.Helper()
	savedSimulate, savedResolve, savedCache := simulateHolding, resolveSecurity, simulateCache
	t.Cleanup(func() { simulateHolding, resolveSecurity, simulateCache = savedSimulate, savedResolve, savedCache })
	simulateCache = memcache.New[string, *simulateResponse](memcache.Options{TTL: simulateCacheTTL, MaxEntries: simulateCacheMaxEntries})
	if simulate != nil {
		simulateHolding = simulate
	}
	if resolve != nil {
		resolveSecurity = resolve
	}
}

func resolveCMB(context.Context, string) ([]*sina.BasicSecurity, error) {
	return []*sina.BasicSecurity{{ExCode: "sh600036", Name: "招商银行"}}, nil
}

func TestSimulateParamErrors(t *testing.T) {
	stubSimulate(t, func(context.Context, string, backtest.Order, string, backtest.HoldOptions) (*backtest.HoldResult, error) {
		t.Fatal("参数错误不应模拟")
		return nil, nil
	}, func(context.Context, string) ([]*sina.BasicSecurity, error) {
		t.Fatal("参数错误不应搜索")
		return nil, nil
	})
	for _, c := range []struct{ query, want string }{
		{"date=2015-06-01&shares=100", "沪深代码或美股代码"},
		{"code=HK00700&date=2015-06-01&shares=100", "沪深代码或美股代码"},
		{"code=$.DJI&date=2015-06-01&shares=10", "沪深代码或美股代码"},
		{"code=SH000001&date=2015-06-01&shares=100", "指数"},
		{"code=SH510300&date=2015-06-01&shares=100&tax=cn", "只适用于沪深 A 股个股"},
		{"code=$AAPL&date=2020-01-02&shares=10&tax=cn", "只适用于沪深 A 股个股"},
		{"code=SH600036&shares=100", "请填写买入日"},
		{"code=SH600036&date=2015/06/01&shares=100", "买入日须为 YYYY-MM-DD"},
		{"code=SH600036&date=2015-06-01&shares=100&end=2015-05-01", "早于买入日"},
		{"code=SH600036&date=2015-06-01&shares=1.5", "股数须为整数"},
		{"code=SH600036&date=2015-06-01", "股数和现金至少给一个"},
		{"code=SH600036&date=2015-06-01&shares=150", "100 股的整数倍"},
		{"code=SH600036&date=2015-06-01&cash=-1", "不能为负数"},
		{"code=SH600036&date=2015-06-01&cash=abc", "投入现金须为数字"},
		{"code=SH600036&date=2015-06-01&shares=100&at=noon", "成交时点"},
		{"code=SH600036&date=2015-06-01&shares=100&reinvest=yes", "reinvest"},
		{"code=SH600036&date=2015-06-01&shares=100&tax=2", "红利税"},
		{"code=SH600036&date=2015-06-01&shares=100&commission=5", "佣金费率"},
		{"code=SH600036&date=2015-06-01&shares=100&slippage=NaN", "滑点须为数字"},
	} {
		rr := macroRequest(t, "/api/v1/simulate?"+c.query)
		require.Equal(t, http.StatusBadRequest, rr.Code, c.query)
		require.Contains(t, rr.Body.String(), c.want, c.query)
	}
}

func TestSimulateParams(t *testing.T) {
	var got struct {
		code  string
		order backtest.Order
		end   string
		opts  backtest.HoldOptions
	}
	stubSimulate(t, func(_ context.Context, code string, order backtest.Order, end string, opts backtest.HoldOptions) (*backtest.HoldResult, error) {
		got.code, got.order, got.end, got.opts = code, order, end, opts
		return &backtest.HoldResult{Warnings: []string{}}, nil
	}, resolveCMB)

	rr := macroRequest(t, "/api/v1/simulate?code=sh600036&date=20150601&end=2025-12-31&shares=1000&cash=20000&price=18.5&at=open&reinvest=true&tax=cn&commission=0.03&min_commission=1&stamp_tax=0.1&slippage=0.2")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, "SH600036", got.code)
	require.Equal(t, backtest.Order{Date: "2015-06-01", Shares: 1000, Cash: 20000, Price: 18.5, AtOpen: true}, got.order)
	require.Equal(t, "2025-12-31", got.end)
	require.True(t, got.opts.Reinvest)
	require.Equal(t, backtest.TaxCN, got.opts.Tax)
	require.InDelta(t, 0.0003, got.opts.Fees.Commission, 1e-12, "费率以 % 为单位")
	require.Equal(t, 1.0, got.opts.Fees.MinCommission)
	require.InDelta(t, 0.001, got.opts.Fees.StampTax, 1e-12)
	require.InDelta(t, 0.002, got.opts.Fees.Slippage, 1e-12)
	var data simulateResponse
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &data))
	require.Equal(t, "SH600036", data.ExCode)
	require.Equal(t, "招商银行", data.Name)
	require.Equal(t, "CNY", data.Currency)

	// 默认值和 sec simulate 一致：收盘成交、税前、滑点 0、佣金和印花税用回测默认值；只有六位数字时按搜索结果补交易所。
	rr = macroRequest(t, "/api/v1/simulate?code=600036&date=2015-06-01&shares=100")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, "SH600036", got.code)
	require.Empty(t, got.end)
	require.False(t, got.order.AtOpen)
	require.False(t, got.opts.Reinvest)
	require.Equal(t, backtest.TaxNone, got.opts.Tax)
	defaults := backtest.DefaultConfig()
	require.Equal(t, backtest.Config{Commission: defaults.Commission, MinCommission: defaults.MinCommission, StampTax: defaults.StampTax}, got.opts.Fees)

	// 沪深 ETF：一手 100 份，卖出无印花税（即使传了 stamp_tax 也会归零）。
	rr = macroRequest(t, "/api/v1/simulate?code=SH510300&date=2020-01-02&shares=1000&stamp_tax=0.05")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, "SH510300", got.code)
	require.Zero(t, got.opts.Fees.StampTax)
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &data))
	require.Equal(t, "CNY", data.Currency)

	// 美股：一手 1 股，--shares 10 合法，默认无印花税，币种 USD。
	resolveSecurity = func(context.Context, string) ([]*sina.BasicSecurity, error) {
		return []*sina.BasicSecurity{{ExCode: "$AAPL", Name: "苹果"}}, nil
	}
	rr = macroRequest(t, "/api/v1/simulate?code=$aapl&date=2020-01-02&shares=10")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, "$AAPL", got.code)
	require.Equal(t, int64(1), got.opts.Lot)
	require.Zero(t, got.opts.Fees.StampTax)
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &data))
	require.Equal(t, "$AAPL", data.ExCode)
	require.Equal(t, "苹果", data.Name)
	require.Equal(t, "USD", data.Currency)
}

func TestSimulateErrors(t *testing.T) {
	var fail error
	stubSimulate(t, func(context.Context, string, backtest.Order, string, backtest.HoldOptions) (*backtest.HoldResult, error) {
		return nil, fail
	}, resolveCMB)

	fail = &holding.LoadError{Err: errors.New("查询不复权日线失败: 上游 500")}
	rr := macroRequest(t, "/api/v1/simulate?code=SH600036&date=2015-06-01&shares=100")
	require.Equal(t, http.StatusBadGateway, rr.Code)
	require.Contains(t, rr.Body.String(), "数据获取失败")
	require.NotContains(t, rr.Body.String(), "上游 500", "不把上游错误原文给页面")

	fail = errors.New("投入现金 100.00 元不够买 100 股")
	rr = macroRequest(t, "/api/v1/simulate?code=SH600036&date=2015-06-01&shares=100&cash=100")
	require.Equal(t, http.StatusBadRequest, rr.Code)
	require.Contains(t, rr.Body.String(), "不够买 100 股")

	// 名称取不到时照常模拟；只有六位数字时必须搜到证券。
	fail = nil
	resolveSecurity = func(context.Context, string) ([]*sina.BasicSecurity, error) { return nil, errors.New("搜索超时") }
	simulateHolding = func(context.Context, string, backtest.Order, string, backtest.HoldOptions) (*backtest.HoldResult, error) {
		return &backtest.HoldResult{}, nil
	}
	rr = macroRequest(t, "/api/v1/simulate?code=SZ000001&date=2015-06-01&shares=100")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), `"name":""`)
	rr = macroRequest(t, "/api/v1/simulate?code=000001&date=2015-06-01&shares=100")
	require.Equal(t, http.StatusBadGateway, rr.Code)
	resolveSecurity = func(context.Context, string) ([]*sina.BasicSecurity, error) { return nil, nil }
	rr = macroRequest(t, "/api/v1/simulate?code=000002&date=2015-06-01&shares=100")
	require.Equal(t, http.StatusBadRequest, rr.Code)
	require.Contains(t, rr.Body.String(), "未找到证券")
}

// 超时（包括等待同参数加载的请求超时）返回 504，不当成输入错误。
func TestSimulateTimeout(t *testing.T) {
	stubSimulate(t, func(ctx context.Context, _ string, _ backtest.Order, _ string, _ backtest.HoldOptions) (*backtest.HoldResult, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}, resolveCMB)
	saved := simulateTimeout
	t.Cleanup(func() { simulateTimeout = saved })
	simulateTimeout = 20 * time.Millisecond
	rr := macroRequest(t, "/api/v1/simulate?code=SH600036&date=2015-06-01&shares=100")
	require.Equal(t, http.StatusGatewayTimeout, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), "数据获取超时")
}

// 相同参数同时请求只模拟一次，之后读缓存；参数不同时分别模拟，错误不缓存。
func TestSimulateCache(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	stubSimulate(t, func(context.Context, string, backtest.Order, string, backtest.HoldOptions) (*backtest.HoldResult, error) {
		calls.Add(1)
		<-release
		return &backtest.HoldResult{}, nil
	}, resolveCMB)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rr := macroRequest(t, "/api/v1/simulate?code=SH600036&date=2015-06-01&shares=100"); rr.Code != http.StatusOK {
				t.Errorf("status %d: %s", rr.Code, rr.Body.String())
			}
		}()
	}
	// 等第一个请求开始模拟；之后到达的请求要么等同一次加载，要么读缓存。
	for calls.Load() == 0 {
		runtime.Gosched()
	}
	close(release)
	wg.Wait()
	require.Equal(t, int32(1), calls.Load())
	macroRequest(t, "/api/v1/simulate?code=SH600036&date=2015-06-01&shares=100")
	require.Equal(t, int32(1), calls.Load(), "读缓存")
	macroRequest(t, "/api/v1/simulate?code=SH600036&date=2015-06-01&shares=100&reinvest=true")
	require.Equal(t, int32(2), calls.Load(), "参数不同重新模拟")
}

// 用 sec simulate 的 mock 数据跑真实的 holding.Simulate，结果和 sec simulate --json 的基准输出一致。
func TestSimulateMatchesCLI(t *testing.T) {
	defer gock.Off()
	stubSimulate(t, nil, nil)
	gock.New("https://suggest3.sinajs.cn").Get("/suggest/").Reply(200).
		BodyString(`var suggestvalue="招商银行,11,600036,sh600036,招商银行,,招商银行,99,1,ESG,,";`)
	days := `"2026-06-30,10,10,10,10,100,0,0,0,0,0.1","2026-07-01,9,9,9,9,100,0,0,0,0,0.1","2026-07-02,9.5,9.5,9.5,9.5,100,0,0,0,0,0.1"`
	gock.New("https://push2his.eastmoney.com").Get("/api/qt/stock/kline/get").MatchParam("fqt", "0").Persist().Reply(200).
		BodyString(`{"data":{"code":"600036","market":1,"klines":[` + days + `]}}`)
	gock.New("https://datacenter-web.eastmoney.com").Get("/api/data/v1/get").MatchParam("reportName", "RPT_SHAREBONUS_DET").Reply(200).
		BodyString(`{"success":true,"code":0,"result":{"data":[{"REPORT_DATE":"2025-12-31 00:00:00","EX_DIVIDEND_DATE":"2026-07-01 00:00:00","ASSIGN_PROGRESS":"实施分配","PRETAX_BONUS_RMB":10}]}}`)
	gock.New("https://vip.stock.finance.sina.com.cn").Get("/corp/go.php/vISSUE_ShareBonus/stockid/600036.phtml").Reply(200).
		BodyString(`<table id="sharebonus_1"><tr><td>2026-06-01</td><td>0</td><td>0</td><td>10</td><td>实施</td><td>2026-07-01</td><td>2026-06-30</td><td></td><td></td></tr></table>`)
	gock.New("https://finance.sina.com.cn").Get("/realstock/company/sh600036/qfq.js").Persist().Reply(200).
		BodyString(`var sh600036qfq={"total":2,"data":[{"d":"2026-07-01","f":"1"},{"d":"1900-01-01","f":"1.1111111111111112"}]}`)

	// 参数同 cmd/simulate 的 none_json.golden：600036 --date 2026-06-30 --cash 20000 --end 2026-07-02 --json
	rr := macroRequest(t, "/api/v1/simulate?code=600036&date=2026-06-30&cash=20000&end=2026-07-02")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	golden, err := os.ReadFile(filepath.Join("..", "..", "cmd", "simulate", "testdata", "none_json.golden"))
	require.NoError(t, err)
	var want, got any
	require.NoError(t, json.Unmarshal(golden, &want))
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &got))
	require.Equal(t, want, got)
}
