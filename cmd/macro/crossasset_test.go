package macro

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alwqx/sec/crossasset"
	"github.com/alwqx/sec/provider/macrodata"
	"github.com/stretchr/testify/require"
)

func fakeCrossAsset(t *testing.T, export func(context.Context, ExportQuery) ([]byte, error)) *[]ExportQuery {
	t.Helper()
	oldFetch, oldExport, oldNow := crossAssetFetch, crossMacroExport, crossAssetNow
	t.Cleanup(func() { crossAssetFetch, crossMacroExport, crossAssetNow = oldFetch, oldExport, oldNow })
	crossAssetNow = func() time.Time { return time.Date(2026, 3, 20, 4, 0, 0, 0, time.UTC) }
	crossAssetFetch = func(_ context.Context, spec assetSpec, _, _ time.Time, _ bool) (crossasset.Asset, error) {
		switch spec.kind {
		case "stock":
			return crossasset.Asset{ID: "stock:SH600519", Label: "贵州茅台 SH600519", Market: crossasset.MarketCN, Points: []crossasset.Point{
				{Date: "2026-03-10", Value: 1500}, {Date: "2026-03-11", Value: 1510}, {Date: "2026-03-12", Value: 1520}}}, nil
		case "fx":
			return crossasset.Asset{ID: "fx:USD/CNY", Label: "USD/CNY 纽约 12:00", Market: crossasset.MarketUSFXNoon, Points: []crossasset.Point{
				{Date: "2026-03-10", Value: 7.11}, {Date: "2026-03-11", Value: 7.12}}}, nil
		}
		return crossasset.Asset{}, errors.New("unexpected")
	}
	var mu sync.Mutex
	queries := []ExportQuery{}
	crossMacroExport = func(ctx context.Context, q ExportQuery) ([]byte, error) {
		mu.Lock()
		queries = append(queries, q)
		mu.Unlock()
		return export(ctx, q)
	}
	return &queries
}

func effrDataset(t *testing.T) []byte {
	t.Helper()
	ny, _ := time.LoadLocation("America/New_York")
	v := 3.63
	at := time.Date(2026, 3, 11, 9, 0, 0, 0, ny).UTC()
	published := "2026-03-11"
	d := macrodata.Dataset{Region: "US", Series: []macrodata.Series{
		{ID: "us.effr.rate", Unit: "percent", Frequency: "daily", PublicationBasis: "次一营业日美东 9:00"},
		{ID: "us.effr.p99", Unit: "percent", Frequency: "daily"},
	}, Observations: []macrodata.Observation{
		{SeriesID: "us.effr.rate", Period: "20260310", Value: &v, PublishedDate: &published, PublishedDateStatus: macrodata.PublishedConvention, AvailableAt: &at, AvailableAtBasis: macrodata.AvailableReleaseTime},
		{SeriesID: "us.effr.p99", Period: "20260310", Value: &v, PublishedDateStatus: macrodata.PublishedUnknown},
	}}
	raw, err := json.Marshal(d)
	require.NoError(t, err)
	return raw
}

func TestCrossAssetEndToEnd(t *testing.T) {
	queries := fakeCrossAsset(t, func(context.Context, ExportQuery) ([]byte, error) { return effrDataset(t), nil })
	result, err := CrossAsset(context.Background(), CrossAssetQuery{Assets: []string{"stock:600519", "fx:usd/cny"}, Macros: []string{"us/effr", "us/effr:us.effr.p99"}, Begin: "20260310", End: "20260312"})
	require.NoError(t, err)
	require.Len(t, *queries, 2)
	for _, q := range *queries {
		require.Equal(t, "us", q.Region)
		require.Equal(t, "effr", q.Command)
		require.Equal(t, "20260312", q.End)
		require.Less(t, q.Begin, "20260310", "宏观序列向前多取，第一行也能找到已公布的一期")
	}
	require.Len(t, result.Rows, 3)
	require.Equal(t, "us/effr", result.Macros[0].ID)
	require.Equal(t, "us.effr.rate", result.Macros[0].SeriesID)
	require.Equal(t, "us.effr.p99", result.Macros[1].SeriesID)
	require.Equal(t, 1, result.Macros[1].ExcludedCount)
	// 美东 3 月 11 日 9:00 是北京时间 21:00，晚于 A 股收盘，3 月 12 日行才可用。
	require.Nil(t, result.Rows[1].Macros[0].Value)
	require.Equal(t, 3.63, *result.Rows[2].Macros[0].Value)
	require.Equal(t, "2026-03-12", result.Macros[0].Releases[0].EffectiveDate)
	// 纽约 12:00 汇率晚于当日 A 股收盘。
	require.Equal(t, "2026-03-10", result.Rows[1].Assets[1].Date)

	var out bytes.Buffer
	printCrossAsset(&out, result)
	text := out.String()
	require.Contains(t, text, "贵州茅台 SH600519")
	require.Contains(t, text, "7.11（2026-03-10）")
	require.Contains(t, text, "3.63（2026-03-10）")
	require.Contains(t, text, "公布日未知")
	require.Contains(t, text, "point-in-time")
}

func TestCrossAssetCLIJSON(t *testing.T) {
	fakeCrossAsset(t, func(context.Context, ExportQuery) ([]byte, error) { return effrDataset(t), nil })
	root := NewMacroCLI()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"cross-asset", "--asset", "stock:600519", "--macro", "us/effr", "--begin", "20260310", "--end", "20260312", "--json"})
	require.NoError(t, root.Execute())
	var got crossasset.Result
	require.NoError(t, json.Unmarshal(out.Bytes(), &got))
	require.Equal(t, "stock:SH600519", got.Anchor)
	require.False(t, got.Macros[0].PointInTime)
	require.NotEmpty(t, got.Macros[0].RevisionNote)
}

func TestCrossAssetQueryValidation(t *testing.T) {
	fakeCrossAsset(t, func(context.Context, ExportQuery) ([]byte, error) { return effrDataset(t), nil })
	cases := map[string]CrossAssetQuery{
		"no_asset":         {Macros: []string{"us/effr"}},
		"bad_kind":         {Assets: []string{"crypto:BTC"}},
		"bad_fx":           {Assets: []string{"fx:EUR/USD"}},
		"bad_tenor":        {Assets: []string{"bond:4y"}},
		"bad_gold":         {Assets: []string{"gold:pt"}},
		"bad_macro":        {Assets: []string{"stock:600519"}, Macros: []string{"us/nope"}},
		"dup_asset":        {Assets: []string{"bond:10y", "bond:10Y"}},
		"too_many":         {Assets: []string{"bond:1y", "bond:2y", "bond:3y", "bond:5y", "bond:7y"}},
		"future_end":       {Assets: []string{"bond:10y"}, End: "20260321"},
		"reversed":         {Assets: []string{"bond:10y"}, Begin: "20260310", End: "20260301"},
		"too_long":         {Assets: []string{"bond:10y"}, Begin: "20200101", End: "20260301"},
		"bad_date":         {Assets: []string{"bond:10y"}, Begin: "2026-03-01"},
		"unknown_series":   {Assets: []string{"stock:600519"}, Macros: []string{"us/effr:us.effr.none"}, Begin: "20260310", End: "20260312"},
		"treasury_window":  {Assets: []string{"stock:600519"}, Macros: []string{"cn/treasury"}, Begin: "20250101", End: "20260312"},
		"multi_event_rrr":  {Assets: []string{"stock:600519"}, Macros: []string{"cn/rrr"}},
		"multi_auctions":   {Assets: []string{"stock:600519"}, Macros: []string{"us/auctions"}},
		"no_rows_in_range": {Assets: []string{"stock:600519"}, Begin: "20260313", End: "20260315"},
		"same_security":    {Assets: []string{"stock:600519", "stock:SH600519"}, Begin: "20260310", End: "20260312"},
	}
	for name, q := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := CrossAsset(context.Background(), q)
			require.Error(t, err)
			require.ErrorIs(t, err, ErrInvalidQuery)
			require.True(t, strings.Contains(err.Error(), "跨资产"), err.Error())
		})
	}
}

func TestMacroWindow(t *testing.T) {
	begin := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 3, 12, 0, 0, 0, 0, time.UTC)
	b, e, err := macroWindow(Indicator{Region: "cn", Command: "gdp", Period: "quarter"}, begin, end, end)
	require.NoError(t, err)
	require.Equal(t, "2025Q1", b)
	require.Equal(t, "2026Q1", e)
	b, e, err = macroWindow(Indicator{Region: "cn", Command: "money", Period: "month", EarliestBegin: "202510"}, begin, end, end)
	require.NoError(t, err)
	require.Equal(t, "202510", b)
	require.Equal(t, "202603", e)
	// 有最大跨度的日度指标：向前多取不超过上限。
	b, e, err = macroWindow(Indicator{Region: "cn", Command: "treasury", Period: "date", MaxDays: 364}, begin, end, end)
	require.NoError(t, err)
	require.Equal(t, "20250313", b)
	require.Equal(t, "20260312", e)
}

func TestMacroWindowEvents(t *testing.T) {
	begin := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 3, 12, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, 3, 20, 4, 0, 0, 0, time.UTC)
	// 事件型：从最早可用期取（低频调整可能多年不变），结束期放宽到结束日之后。
	b, e, err := macroWindow(Indicator{Region: "cn", Command: "reverse-repo", Period: "date", EarliestBegin: "20240722"}, begin, end, now)
	require.NoError(t, err)
	require.Equal(t, "20240722", b)
	require.Equal(t, "20260511", e)
	// 不接受未来结束日的命令取到 UTC 今天。
	b, e, err = macroWindow(Indicator{Region: "us", Command: "target-rate", Period: "date", EarliestBegin: "20081216"}, begin, end, now)
	require.NoError(t, err)
	require.Equal(t, "20081216", b)
	require.Equal(t, "20260320", e)
}

// 公告日 ≤ 结束日 < 生效日：所属期（生效日）晚于对齐结束日的事件也要取回，结束日当天收盘后即可得的从下一交易日生效，
// 公告当日盘中可得的在结束日这一行就要出现，结果不随 --end 变化。
func TestCrossAssetEventAnnouncedBeforeEffective(t *testing.T) {
	cst := time.FixedZone("CST", 8*3600)
	queries := fakeCrossAsset(t, func(_ context.Context, q ExportQuery) ([]byte, error) {
		old, next := 1.5, 1.4
		oldAt := time.Date(2025, 9, 1, 9, 0, 0, 0, cst).UTC()
		nextAt := time.Date(2026, 3, 11, 9, 20, 0, 0, cst).UTC()
		d := macrodata.Dataset{Region: "CN", Series: []macrodata.Series{{ID: "cn.reverse-repo.rate", Unit: "percent", Frequency: "event"}}, Observations: []macrodata.Observation{
			{SeriesID: "cn.reverse-repo.rate", Period: "20250901", Value: &old, PublishedDate: ptrString("2025-09-01"), PublishedDateStatus: macrodata.PublishedReported, AvailableAt: &oldAt, AvailableAtBasis: macrodata.AvailablePublishedAt},
		}}
		// 模拟上游按所属期（生效日）过滤：3 月 11 日公告、3 月 13 日生效的调整只有结束期覆盖生效日时才返回。
		if q.End >= "20260313" {
			d.Observations = append(d.Observations, macrodata.Observation{SeriesID: "cn.reverse-repo.rate", Period: "20260313", Value: &next, PublishedDate: ptrString("2026-03-11"),
				PublishedDateStatus: macrodata.PublishedReported, AvailableAt: &nextAt, AvailableAtBasis: macrodata.AvailablePublishedAt})
		}
		return json.Marshal(d)
	})
	result, err := CrossAsset(context.Background(), CrossAssetQuery{Assets: []string{"stock:600519"}, Macros: []string{"cn/reverse-repo"}, Begin: "20260310", End: "20260312"})
	require.NoError(t, err)
	require.Greater(t, (*queries)[0].End, "20260312")
	require.Equal(t, 1.5, *result.Rows[0].Macros[0].Value)
	require.Equal(t, 1.4, *result.Rows[1].Macros[0].Value, "3 月 11 日盘中公告，当日收盘前可得")
	require.Equal(t, "20260313", result.Rows[1].Macros[0].Period)
}

func ptrString(s string) *string { return &s }

func TestCrossAssetFetchLookbackAndDefaultRange(t *testing.T) {
	fakeCrossAsset(t, func(context.Context, ExportQuery) ([]byte, error) { return effrDataset(t), nil })
	var gotBegin time.Time
	inner := crossAssetFetch
	crossAssetFetch = func(ctx context.Context, spec assetSpec, begin, end time.Time, refresh bool) (crossasset.Asset, error) {
		gotBegin = begin
		return inner(ctx, spec, begin, end, refresh)
	}
	_, err := CrossAsset(context.Background(), CrossAssetQuery{Assets: []string{"stock:600519"}, Begin: "20260310", End: "20260312"})
	require.NoError(t, err)
	require.Equal(t, "2026-02-08", gotBegin.Format(time.DateOnly), "资产多取 30 天，第一行也能取到收盘更晚或休市市场的前值")

	// 选了单次跨度有上限的指标时，默认开始日收到上限内，而不是直接报错。
	q := CrossAssetQuery{Assets: []string{"stock:600519"}, Macros: []string{"cn/treasury"}, End: "20260312"}
	begin, _, _, _, err := q.normalize()
	require.NoError(t, err)
	require.Equal(t, "20250313", begin.Format("20060102"))
}
