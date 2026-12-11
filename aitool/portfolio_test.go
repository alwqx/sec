package aitool

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alwqx/sec/lookthrough"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/types"
	"github.com/alwqx/sec/valuation"
	"github.com/alwqx/sec/watchlist"
	"github.com/stretchr/testify/require"
)

func TestPortfolioLookThroughInputErrors(t *testing.T) {
	stubPortfolio(t, nil)
	for _, input := range []string{
		`{"period":"quarter"}`,
		`{"currency":"EUR"}`,
		`{"tag":"` + strings.Repeat("长", 65) + `"}`,
		`{"code":"SH600519"}`,
		`{"period":1}`,
	} {
		_, err := PortfolioLookThroughTool().Call(context.Background(), json.RawMessage(input))
		require.Error(t, err, input)
		require.True(t, IsInputError(err), input)
	}
}

func TestPortfolioLookThroughEmpty(t *testing.T) {
	calls := stubPortfolio(t, map[string]float64{})
	result, err := PortfolioLookThroughTool().Call(context.Background(), json.RawMessage(`{"period":"ttm"}`))
	require.NoError(t, err)
	require.Zero(t, *calls, "没有持仓时不取数")
	data := result.Data.(*portfolioData)
	require.Equal(t, "ttm", data.Period)
	require.Zero(t, data.Holdings)
	require.Empty(t, data.Rows)
	require.NotNil(t, data.Rows)
	require.Contains(t, strings.Join(result.Notes, "\n"), "还没有设置持仓股数")
	encoded, err := json.Marshal(result)
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"rows":[]`)
}

func TestPortfolioLookThroughPartialCoverage(t *testing.T) {
	calls := stubPortfolio(t, map[string]float64{"SH600519": 100, "SH510300": 1000})
	result, err := PortfolioLookThroughTool().Call(context.Background(), nil)
	require.NoError(t, err)
	require.Equal(t, 1, *calls)
	require.Equal(t, "get_portfolio_lookthrough", result.Tool)
	require.NotEmpty(t, result.Disclaimer)

	data := result.Data.(*portfolioData)
	require.Equal(t, 2, data.Holdings, "只计入填了股数的自选，观察股不计")
	moutai, etf := data.Rows[0], data.Rows[1]
	require.Equal(t, 8000.0, *moutai.LookProfit)
	require.Equal(t, 800.0, *moutai.CompanyProfit, "单位亿")
	require.Equal(t, 5000.0, *moutai.LookDividend)
	require.Equal(t, 3000.0, *moutai.LookRetained)
	require.Nil(t, etf.LookProfit)
	require.NotEmpty(t, etf.Notes, "未覆盖原因")

	b := data.Buckets[0]
	require.Equal(t, "CNY", b.Currency)
	require.Equal(t, 154000.0, b.MarketValue)
	require.Equal(t, 97.4, *b.ProfitCoverage)
	require.Equal(t, 18.75, *b.PE, "只用覆盖市值作分母")
	require.Equal(t, 5.33, *b.EarningsYield)
	require.Equal(t, 62.5, *b.PayoutRatio)
	require.Nil(t, data.Total)
}

func TestPortfolioLookThroughCurrencyAndTag(t *testing.T) {
	stubPortfolio(t, map[string]float64{"SH600519": 100})
	var got lookthrough.Options
	inner := loadPortfolio
	loadPortfolio = func(ctx context.Context, positions []watchlist.Item, opts lookthrough.Options) (*lookthrough.Report, error) {
		got = opts
		return inner(ctx, positions, opts)
	}
	result, err := PortfolioLookThroughTool().Call(context.Background(), json.RawMessage(`{"currency":"cny","tag":"能力圈内"}`))
	require.NoError(t, err)
	require.Equal(t, "CNY", got.Currency)
	require.Equal(t, "能力圈内", got.Tag)
	require.Nil(t, got.Client, "没有美股时不读取 SEC 配置")
	data := result.Data.(*portfolioData)
	require.Equal(t, 1, data.Holdings)
	require.NotNil(t, data.Total)
	require.Equal(t, "CNY", data.Total.Currency)
	require.Equal(t, 8000.0, *data.Total.LookProfit)

	// 标签不匹配时是空结果。
	result, err = PortfolioLookThroughTool().Call(context.Background(), json.RawMessage(`{"tag":"不存在"}`))
	require.NoError(t, err)
	require.Empty(t, result.Data.(*portfolioData).Rows)
}

// stubPortfolio 把共享自选换成临时文件（贵州茅台、沪深300ETF、平安银行，按 shares 设置持仓股数），取数和行情换成示例数据，
// 仍走真实的 lookthrough.Load。shares 为 nil 时不建自选。返回 Load 的调用次数。
func stubPortfolio(t *testing.T, shares map[string]float64) *int {
	t.Helper()
	savedStore, savedLoad := portfolioStore, loadPortfolio
	t.Cleanup(func() { portfolioStore, loadPortfolio = savedStore, savedLoad })
	dir := t.TempDir()
	store := watchlist.Store{Path: filepath.Join(dir, "watchlist.json"), WorkspacePath: filepath.Join(dir, "desktop", "workspace.json")}
	portfolioStore = func() (watchlist.Store, error) { return store, nil }
	ctx := context.Background()
	if shares != nil {
		for _, sec := range []sina.BasicSecurity{
			{Code: "600519", ExCode: "SH600519", Name: "贵州茅台", SecurityType: types.SecurityTypeStock, ExChange: types.ExChangeSse},
			{Code: "510300", ExCode: "SH510300", Name: "沪深300ETF", SecurityType: types.SecurityTypeFund, ExChange: types.ExChangeSse},
			{Code: "000001", ExCode: "SZ000001", Name: "平安银行", SecurityType: types.SecurityTypeStock, ExChange: types.ExChangeSzse},
		} {
			_, _, err := store.Add(ctx, sec)
			require.NoError(t, err)
		}
		_, _, err := store.Update(ctx, "SH600519", watchlist.Patch{AddTags: []string{"能力圈内"}})
		require.NoError(t, err)
		for code, n := range shares {
			_, _, err := store.Update(ctx, code, watchlist.Patch{Shares: &n})
			require.NoError(t, err)
		}
	}
	calls := new(int)
	loadPortfolio = func(ctx context.Context, positions []watchlist.Item, opts lookthrough.Options) (*lookthrough.Report, error) {
		*calls++
		inner := opts.Fetch
		require.NotNil(t, inner)
		opts.Fetch = func(_ context.Context, item watchlist.Item) (*valuation.Basics, error) {
			if item.ExCode != "SH600519" {
				return nil, valuation.ErrNoData
			}
			return &valuation.Basics{
				Code: "SH600519", Name: "贵州茅台", Currency: "CNY", TradeDate: "2026-12-10", Price: 1500, MarketCap: 1.5e12, Shares: 1e9,
				Annual:     &valuation.ProfitPeriod{FiscalYear: "2025", ReportEnd: "2025-12-31", Profit: 8e10},
				Dividend:   &valuation.FiscalDividend{FiscalYear: "2025", PerShare: 50},
				OwnerYears: []valuation.CashFlowYear{{Year: "2025", Owner: ptrTo(9e10)}, {Year: "2024", Owner: ptrTo(8e10)}, {Year: "2023", Owner: ptrTo(7e10)}},
				Source:     "test",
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
