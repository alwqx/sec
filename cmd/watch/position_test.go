package watch

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/alwqx/sec/lookthrough"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/types"
	"github.com/alwqx/sec/valuation"
	"github.com/alwqx/sec/watchlist"
	"github.com/stretchr/testify/require"
)

func positionStore(t *testing.T) watchlist.Store {
	store := watchlist.Store{Path: filepath.Join(t.TempDir(), "watchlist.json")}
	previous := newWatchStore
	newWatchStore = func() (watchlist.Store, error) { return store, nil }
	t.Cleanup(func() { newWatchStore = previous })
	for _, sec := range []sina.BasicSecurity{
		{Code: "600519", ExCode: "SH600519", Name: "贵州茅台", ExChange: types.ExChangeSse, SecurityType: types.SecurityTypeStock},
		{Code: "000001", ExCode: "SH000001", Name: "上证指数", ExChange: types.ExChangeSse, SecurityType: types.SecurityTypeIndex},
	} {
		_, _, err := store.Add(context.Background(), sec)
		require.NoError(t, err)
	}
	return store
}

func runWatch(t *testing.T, args ...string) (string, error) {
	command := NewWatchCLI()
	out := &bytes.Buffer{}
	command.SetOut(out)
	command.SetErr(out)
	command.SetArgs(args)
	err := command.Execute()
	return out.String(), err
}

func TestWatchPosition(t *testing.T) {
	store := positionStore(t)
	out, err := runWatch(t, "position")
	require.NoError(t, err)
	require.Contains(t, out, "还没有设置持仓股数")

	out, err = runWatch(t, "position", "600519", "1,000.5")
	require.NoError(t, err)
	require.Contains(t, out, "持仓 1000.5 股")
	items, err := store.List(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1000.5, *items[0].Shares)

	out, err = runWatch(t, "position", "--json")
	require.NoError(t, err)
	var list struct {
		Results   []watchPositionJSON `json:"results"`
		WatchOnly int                 `json:"watch_only"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &list))
	require.Len(t, list.Results, 1)
	require.Equal(t, 1, list.WatchOnly)

	_, err = runWatch(t, "position", "SH000001", "10")
	require.ErrorContains(t, err, "指数不能设置持仓股数")
	_, err = runWatch(t, "position", "600519", "0")
	require.ErrorContains(t, err, "正数")
	_, err = runWatch(t, "position", "600519", "10", "--clear")
	require.Error(t, err)

	out, err = runWatch(t, "position", "600519", "--clear", "--json")
	require.NoError(t, err)
	var cleared watchPositionJSON
	require.NoError(t, json.Unmarshal([]byte(out), &cleared))
	require.Nil(t, cleared.Shares)
}

func TestWatchEarnings(t *testing.T) {
	positionStore(t)
	out, err := runWatch(t, "earnings")
	require.NoError(t, err)
	require.Contains(t, out, "还没有设置持仓股数")
	_, err = runWatch(t, "earnings", "--period", "quarter")
	require.Error(t, err)
	_, err = runWatch(t, "earnings", "--currency", "EUR")
	require.Error(t, err)

	_, err = runWatch(t, "position", "600519", "100")
	require.NoError(t, err)
	previous := loadLookThrough
	t.Cleanup(func() { loadLookThrough = previous })
	var gotOpts lookthrough.Options
	loadLookThrough = func(_ context.Context, positions []watchlist.Item, opts lookthrough.Options) (*lookthrough.Report, error) {
		gotOpts = opts
		require.Len(t, positions, 1)
		basics := &valuation.Basics{Currency: "CNY", Price: 1500, Shares: 1e9,
			Annual:   &valuation.ProfitPeriod{FiscalYear: "2025", ReportEnd: "2025-12-31", Profit: 8e10},
			Dividend: &valuation.FiscalDividend{FiscalYear: "2025", PerShare: 50, Pending: true}}
		return lookthrough.Compute([]lookthrough.Input{{Item: positions[0], Basics: basics}}, opts.Period), nil
	}
	out, err = runWatch(t, "earnings", "--period", "ANNUAL")
	require.NoError(t, err)
	require.Equal(t, lookthrough.PeriodAnnual, gotOpts.Period)
	require.Contains(t, out, "8000.00")
	require.Contains(t, out, "5000.00*")
	require.Contains(t, out, "含已公告、尚未除息的分红方案")
	require.Contains(t, out, "所有权比例 = 持仓股数 ÷ 当前总股本")

	out, err = runWatch(t, "earnings", "--json", "--period", "ttm", "--currency", "usd")
	require.NoError(t, err)
	require.Equal(t, "USD", gotOpts.Currency)
	var report lookthrough.Report
	require.NoError(t, json.Unmarshal([]byte(out), &report))
	require.Equal(t, lookthrough.PeriodTTM, report.Period)
	require.Nil(t, report.Rows[0].LookProfit, "测试数据没有 TTM 利润")
}

func TestAmountText(t *testing.T) {
	require.Equal(t, "—", amountText(nil))
	v := -1.5e8
	require.Equal(t, "-1.50亿", amountText(&v))
	v = 12345
	require.Equal(t, "1.23万", amountText(&v))
	v = 0.25
	require.Equal(t, "0.25", amountText(&v))
	p := 7.999e-8
	require.Equal(t, "7.999e-06%", ownershipText(&p))
}
