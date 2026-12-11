package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alwqx/sec/lookthrough"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/types"
	"github.com/alwqx/sec/valuation"
	"github.com/alwqx/sec/watchlist"
	"github.com/stretchr/testify/require"
)

// stubLookThrough 用示例数据替换取数和行情，仍走真实的 lookthrough.Load；返回每次调用收到的持仓代码和参数。
func stubLookThrough(t *testing.T) *[]lookthrough.Options {
	t.Helper()
	saved := loadLookThrough
	t.Cleanup(func() { loadLookThrough = saved })
	calls := &[]lookthrough.Options{}
	loadLookThrough = func(ctx context.Context, positions []watchlist.Item, opts lookthrough.Options) (*lookthrough.Report, error) {
		*calls = append(*calls, opts)
		if opts.Fetch == nil {
			return nil, errors.New("缺少有时限的取数函数")
		}
		opts.Fetch = func(_ context.Context, item watchlist.Item) (*valuation.Basics, error) {
			if item.ExCode != "SH600519" {
				return nil, valuation.ErrNoData
			}
			// 总股本 10 亿股，2025 年报归母净利润 800 亿，每股分红 50 元。
			return &valuation.Basics{
				Code: "SH600519", Name: "贵州茅台", Currency: "CNY", TradeDate: "2026-12-10", Price: 1500, MarketCap: 1.5e12, Shares: 1e9,
				Annual:   &valuation.ProfitPeriod{FiscalYear: "2025", ReportEnd: "2025-12-31", Profit: 8e10},
				Dividend: &valuation.FiscalDividend{FiscalYear: "2025", PerShare: 50},
				Source:   "test",
			}, nil
		}
		opts.Quotes = func(_ context.Context, codes []string) ([]*sina.SecurityQuote, error) {
			out := []*sina.SecurityQuote{}
			for _, code := range codes {
				out = append(out, &sina.SecurityQuote{ExCode: code, Current: 4, TradeDate: "2026-12-10"})
			}
			return out, nil
		}
		return lookthrough.Load(ctx, positions, opts)
	}
	return calls
}

func lookThroughServer(t *testing.T) (*desktopServer, watchlist.Store) {
	t.Helper()
	isolateHome(t)
	s := &desktopServer{dev: true, workspace: workspaceStore{path: filepath.Join(t.TempDir(), "workspace.json")}}
	store, err := s.sharedWatchlist()
	require.NoError(t, err)
	return s, store
}

func getLookThrough(t *testing.T, s *desktopServer, query string) (*httptest.ResponseRecorder, lookthrough.Report) {
	t.Helper()
	rr := httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/watchlist/lookthrough"+query, nil))
	var report lookthrough.Report
	if rr.Code == http.StatusOK {
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &report), rr.Body.String())
	}
	return rr, report
}

func TestWatchlistLookThroughValidatesParams(t *testing.T) {
	s, _ := lookThroughServer(t)
	calls := stubLookThrough(t)
	for _, query := range []string{"?period=quarter", "?currency=EUR", "?tag=" + strings.Repeat("长", maxLookThroughTag+1)} {
		rr, _ := getLookThrough(t, s, query)
		require.Equal(t, http.StatusBadRequest, rr.Code, query)
		require.Contains(t, rr.Body.String(), `"error"`)
	}
	require.Empty(t, *calls)
}

func TestWatchlistLookThroughWithoutPositions(t *testing.T) {
	s, store := lookThroughServer(t)
	calls := stubLookThrough(t)
	// 只有观察的自选、没有持仓股数时返回空报告，不取数。
	_, _, err := store.Add(context.Background(), sina.BasicSecurity{Code: "600519", ExCode: "SH600519", Name: "贵州茅台", SecurityType: types.SecurityTypeStock, ExChange: types.ExChangeSse})
	require.NoError(t, err)
	rr, report := getLookThrough(t, s, "?period=ttm&tag=消费")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), `"rows":[]`)
	require.Equal(t, lookthrough.PeriodTTM, report.Period)
	require.Equal(t, "消费", report.Tag)
	require.Empty(t, report.Buckets)
	require.Nil(t, report.Total)
	require.NotEmpty(t, report.Disclaimer)
	require.Empty(t, *calls)
}

func TestWatchlistLookThroughPartialCoverage(t *testing.T) {
	s, store := lookThroughServer(t)
	calls := stubLookThrough(t)
	ctx := context.Background()
	for _, sec := range []sina.BasicSecurity{
		{Code: "600519", ExCode: "SH600519", Name: "贵州茅台", SecurityType: types.SecurityTypeStock, ExChange: types.ExChangeSse},
		{Code: "510300", ExCode: "SH510300", Name: "沪深300ETF", SecurityType: types.SecurityTypeFund, ExChange: types.ExChangeSse},
		{Code: "000001", ExCode: "SZ000001", Name: "平安银行", SecurityType: types.SecurityTypeStock, ExChange: types.ExChangeSzse},
	} {
		_, _, err := store.Add(ctx, sec)
		require.NoError(t, err)
	}
	// 平安银行只观察；茅台 100 股有财报，ETF 1000 股未覆盖。
	for code, shares := range map[string]float64{"SH600519": 100, "SH510300": 1000} {
		_, _, err := store.Update(ctx, code, watchlist.Patch{Shares: &shares})
		require.NoError(t, err)
	}

	rr, report := getLookThrough(t, s, "")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Len(t, *calls, 1)
	require.Equal(t, lookthrough.PeriodAnnual, (*calls)[0].Period)
	require.Nil(t, (*calls)[0].Client, "没有美股持仓时不读取 SEC 配置")
	require.Len(t, report.Rows, 2, "只算填了股数的自选")

	moutai, etf := report.Rows[0], report.Rows[1]
	require.Equal(t, "SH600519", moutai.ExCode)
	require.InDelta(t, 8000, *moutai.LookProfit, 1e-6, "100 ÷ 10 亿 × 800 亿")
	require.InDelta(t, 5000, *moutai.LookDividend, 1e-6)
	require.InDelta(t, 3000, *moutai.LookRetained, 1e-6)
	require.Nil(t, etf.LookProfit)
	require.NotEmpty(t, etf.Notes)

	require.Len(t, report.Buckets, 1)
	b := report.Buckets[0]
	require.Equal(t, "CNY", b.Currency)
	require.InDelta(t, 154000, b.MarketValue, 1e-6, "150000 + 1000 × 4")
	require.InDelta(t, 150000, b.ProfitCovered, 1e-6, "ETF 只计入持仓市值")
	require.InDelta(t, 150000.0/154000*100, *b.ProfitCoverage, 1e-6)
	require.InDelta(t, 18.75, *b.PE, 1e-9, "覆盖市值 ÷ 应占净利润")

	// 参数透传：ttm、币种（持仓都是 CNY，不需要汇率）、标签。
	rr, report = getLookThrough(t, s, "?period=TTM&currency=cny")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, lookthrough.PeriodTTM, (*calls)[1].Period)
	require.Equal(t, "CNY", (*calls)[1].Currency)
	require.NotNil(t, report.Total)
	require.Nil(t, report.Total.FX)
}

func TestDesktopAndCLISharesStaySynced(t *testing.T) {
	s, store := lookThroughServer(t)
	stubLookThrough(t)
	ctx := context.Background()
	_, _, err := store.Add(ctx, sina.BasicSecurity{Code: "600519", ExCode: "SH600519", Name: "贵州茅台", SecurityType: types.SecurityTypeStock, ExChange: types.ExChangeSse})
	require.NoError(t, err)
	_, _, err = store.Add(ctx, sina.BasicSecurity{Code: "000001", ExCode: "SH000001", Name: "上证指数", SecurityType: types.SecurityTypeIndex, ExChange: types.ExChangeSse})
	require.NoError(t, err)
	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/watchlist", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		s.Handler().ServeHTTP(rr, req)
		return rr
	}
	lookProfit := func() float64 {
		rr, report := getLookThrough(t, s, "")
		require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
		require.Len(t, report.Rows, 1)
		return *report.Rows[0].LookProfit
	}

	// Desktop 设置股数：CLI 存储读到，看透盈余随之变化。
	rr := post(`{"action":"update","code":"SH600519","shares":200}`)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), `"shares":200`)
	items, err := store.List(ctx)
	require.NoError(t, err)
	require.Equal(t, 200.0, *items[0].Shares)
	require.InDelta(t, 16000, lookProfit(), 1e-6)

	// CLI（sec watch position）改股数：Desktop 接口立即看到。
	shares := 50.5
	_, _, err = store.Update(ctx, "SH600519", watchlist.Patch{Shares: &shares})
	require.NoError(t, err)
	rr = httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/watchlist", nil))
	require.Contains(t, rr.Body.String(), `"shares":50.5`)
	require.InDelta(t, 4040, lookProfit(), 1e-6)

	// 只改备注不会清掉股数。
	require.Equal(t, http.StatusOK, post(`{"action":"update","code":"SH600519","note":"x"}`).Code)
	items, err = store.List(ctx)
	require.NoError(t, err)
	require.Equal(t, 50.5, *items[0].Shares)

	// 非法输入：负数、0、超上限、同时设置和清除、指数设股数、类型错误。
	for _, body := range []string{
		`{"action":"update","code":"SH600519","shares":-1}`,
		`{"action":"update","code":"SH600519","shares":0}`,
		`{"action":"update","code":"SH600519","shares":1e13}`,
		`{"action":"update","code":"SH600519","shares":10,"clear_shares":true}`,
		`{"action":"update","code":"SH000001","shares":10}`,
		`{"action":"update","code":"SH600519","shares":"10"}`,
	} {
		require.Equal(t, http.StatusBadRequest, post(body).Code, body)
	}
	items, err = store.List(ctx)
	require.NoError(t, err)
	require.Equal(t, 50.5, *items[0].Shares, "非法输入不修改")

	// Desktop 清空股数：回到只观察，看透盈余为空报告。
	rr = post(`{"action":"update","code":"SH600519","clear_shares":true}`)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.NotContains(t, rr.Body.String(), `"shares"`)
	items, err = store.List(ctx)
	require.NoError(t, err)
	require.Nil(t, items[0].Shares)
	_, report := getLookThrough(t, s, "")
	require.Empty(t, report.Rows)
}

func TestWatchlistLookThroughErrors(t *testing.T) {
	s, store := lookThroughServer(t)
	ctx := context.Background()
	for _, sec := range []sina.BasicSecurity{
		{Code: "600519", ExCode: "SH600519", Name: "贵州茅台", SecurityType: types.SecurityTypeStock, ExChange: types.ExChangeSse},
		{Code: "AAPL", ExCode: "$AAPL", Name: "苹果", SecurityType: types.SecurityTypeStock, ExChange: types.ExChangeNasdaq},
	} {
		_, _, err := store.Add(ctx, sec)
		require.NoError(t, err)
	}
	shares := 100.0
	_, _, err := store.Update(ctx, "SH600519", watchlist.Patch{Shares: &shares})
	require.NoError(t, err)

	saved := loadLookThrough
	t.Cleanup(func() { loadLookThrough = saved })
	for _, tc := range []struct {
		err    error
		status int
		text   string
	}{
		{context.DeadlineExceeded, http.StatusGatewayTimeout, "超时"},
		{errors.New("获取汇率失败: upstream"), http.StatusBadGateway, "获取汇率失败"},
	} {
		loadLookThrough = func(context.Context, []watchlist.Item, lookthrough.Options) (*lookthrough.Report, error) {
			return nil, tc.err
		}
		rr, _ := getLookThrough(t, s, "")
		require.Equal(t, tc.status, rr.Code, rr.Body.String())
		require.Contains(t, rr.Body.String(), tc.text)
	}

	// 有美股持仓时读取共享配置，配置读不了返回 500，不取数。
	_, _, err = store.Update(ctx, "$AAPL", watchlist.Patch{Shares: &shares})
	require.NoError(t, err)
	called := false
	loadLookThrough = func(context.Context, []watchlist.Item, lookthrough.Options) (*lookthrough.Report, error) {
		called = true
		return nil, nil
	}
	configPath, err := s.configPath()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(configPath, 0o700), "配置路径是目录，读取失败")
	rr, _ := getLookThrough(t, s, "")
	require.Equal(t, http.StatusInternalServerError, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), "读取配置失败")
	require.False(t, called)
}

func TestWatchlistLookThroughSlowHoldingDoesNotFailSummary(t *testing.T) {
	s, store := lookThroughServer(t)
	ctx := context.Background()
	savedTimeout, savedFetch, savedReserve, savedLoad := lookThroughTimeout, lookThroughFetchTimeout, lookThroughFetchReserve, loadLookThrough
	t.Cleanup(func() {
		lookThroughTimeout, lookThroughFetchTimeout, lookThroughFetchReserve, loadLookThrough = savedTimeout, savedFetch, savedReserve, savedLoad
	})
	lookThroughTimeout, lookThroughFetchTimeout, lookThroughFetchReserve = 2*time.Second, 50*time.Millisecond, 100*time.Millisecond
	for _, sec := range []sina.BasicSecurity{
		{Code: "600519", ExCode: "SH600519", Name: "贵州茅台", SecurityType: types.SecurityTypeStock, ExChange: types.ExChangeSse},
		{Code: "00700", ExCode: "HK00700", Name: "腾讯控股", SecurityType: types.SecurityTypeStock, ExChange: types.ExChangeHKex},
	} {
		_, _, err := store.Add(ctx, sec)
		require.NoError(t, err)
		shares := 100.0
		_, _, err = store.Update(ctx, sec.ExCode, watchlist.Patch{Shares: &shares})
		require.NoError(t, err)
	}
	// 只替换底层取数，保留接口包上的单只时限：港股一直不返回，茅台正常。
	loadLookThrough = func(ctx context.Context, positions []watchlist.Item, opts lookthrough.Options) (*lookthrough.Report, error) {
		opts.Fetch = lookthrough.BoundedFetch(func(ctx context.Context, item watchlist.Item) (*valuation.Basics, error) {
			if item.ExCode == "HK00700" {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return &valuation.Basics{Code: "SH600519", Currency: "CNY", Price: 1500, Shares: 1e9,
				Annual: &valuation.ProfitPeriod{FiscalYear: "2025", ReportEnd: "2025-12-31", Profit: 8e10}}, nil
		}, lookThroughFetchTimeout, lookThroughFetchReserve)
		opts.Quotes = func(context.Context, []string) ([]*sina.SecurityQuote, error) { return nil, nil }
		return lookthrough.Load(ctx, positions, opts)
	}
	rr, report := getLookThrough(t, s, "")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.InDelta(t, 8000, *report.Rows[0].LookProfit, 1e-6)
	require.Nil(t, report.Rows[1].LookProfit)
	require.Contains(t, strings.Join(report.Rows[1].Notes, ""), "取数超过")
}
