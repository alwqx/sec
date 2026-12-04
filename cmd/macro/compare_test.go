package macro

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/alwqx/sec/provider/macrodata"
	"github.com/stretchr/testify/require"
)

// 每个配对引用的指标和分类都必须在目录里。序列 id 是否存在需要联网导出才能确认，这里只检查地区前缀（Validate）；
// 序列改名时运行结果会在该序列的 error 中写明「导出结果中没有序列」。
func TestComparisonPairsMatchCatalog(t *testing.T) {
	for _, pair := range macrodata.ComparisonPairs() {
		require.NoError(t, pair.Validate())
		require.True(t, slices.ContainsFunc(categories, func(c Category) bool { return c.ID == pair.Category }), pair.ID)
		for _, leg := range append(append([]macrodata.ComparisonLeg{}, pair.CN...), pair.US...) {
			require.True(t, slices.ContainsFunc(indicators, func(item Indicator) bool { return item.Region == leg.Region && item.Command == leg.Command }),
				"%s 引用了不存在的指标 %s %s", pair.ID, leg.Region, leg.Command)
		}
	}
}

func fakeCompare(t *testing.T) *[]ExportQuery {
	t.Helper()
	queries := []ExportQuery{}
	var mu sync.Mutex
	overviewNow = func() time.Time { return time.Date(2025, 12, 10, 0, 0, 0, 0, time.UTC) }
	compareExport = func(ctx context.Context, query ExportQuery) ([]byte, error) {
		mu.Lock()
		queries = append(queries, query)
		mu.Unlock()
		if !query.Summary {
			return nil, errors.New("没有请求摘要")
		}
		v := func(x float64) *float64 { return &x }
		series := func(id string) macrodata.Series {
			return macrodata.Series{ID: id, Measure: "yoy_percent", Unit: "percent", Frequency: "monthly", PeriodBasis: "month"}
		}
		var d *macrodata.Dataset
		switch query.Region + "/" + query.Command {
		case "cn/cpi":
			d = &macrodata.Dataset{Region: "CN", Begin: query.Begin, Series: []macrodata.Series{series("cn.cpi.yoy_percent"), series("cn.cpi.mom_percent")}}
			d.Observations = []macrodata.Observation{
				{SeriesID: "cn.cpi.yoy_percent", Period: "202511", Value: v(0.7)},
				{SeriesID: "cn.cpi.mom_percent", Period: "202511", Value: v(-0.1)},
			}
		case "us/cpi":
			d = &macrodata.Dataset{Region: "US", Begin: query.Begin, Series: []macrodata.Series{series("us.cpi.nsa.yoy_percent"), series("us.cpi.sa.mom_percent")}}
			d.Observations = []macrodata.Observation{
				{SeriesID: "us.cpi.nsa.yoy_percent", Period: "202511", Value: v(2.7)},
				{SeriesID: "us.cpi.sa.mom_percent", Period: "202511", Value: v(0.3)},
			}
		default:
			return nil, errors.New("上游超时")
		}
		return json.Marshal(d.WithSummary())
	}
	t.Cleanup(func() {
		compareExport = nil
		compareDeadlineMargin = 3 * time.Second
		overviewNow = func() time.Time { return time.Now().In(time.FixedZone("CST", 8*60*60)) }
	})
	return &queries
}

func TestCompareSharesQueriesAndGuards(t *testing.T) {
	queries := fakeCompare(t)
	items, err := Compare(context.Background(), "", false)
	require.NoError(t, err)
	require.Len(t, items, len(macrodata.ComparisonPairs()))
	// cn/cpi、us/cpi 被 cpi-yoy 和 cpi-mom 共用，只查询一次。
	seen := map[string]int{}
	for _, q := range *queries {
		seen[q.Region+"/"+q.Command]++
	}
	for key, n := range seen {
		require.Equal(t, 1, n, key)
	}
	byID := map[string]macrodata.Comparison{}
	for _, item := range items {
		byID[item.ID] = item
	}
	yoy := byID["cpi-yoy"]
	require.NotNil(t, yoy.Spread)
	require.InDelta(t, -2.0, yoy.Spread.CNMinusUS, 1e-9)
	require.Equal(t, "us", yoy.Spread.Higher)
	mom := byID["cpi-mom"]
	require.Nil(t, mom.Spread, "季调口径不同，不计算差值")
	require.Equal(t, macrodata.SpreadNotComparable, mom.SpreadReason)
	require.NotNil(t, mom.CNValues[0].Summary.Latest)
	failed := byID["gdp-headline"]
	require.Equal(t, "上游超时", failed.CNValues[0].Error)
	require.Nil(t, failed.Spread)
}

func TestCompareUnknownPair(t *testing.T) {
	_, err := Compare(context.Background(), "nope", false)
	require.ErrorIs(t, err, ErrInvalidQuery)
}

func TestCompareTable(t *testing.T) {
	fakeCompare(t)
	root := NewMacroCLI()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"compare", "--pair", "cpi-yoy"})
	require.NoError(t, root.Execute())
	text := out.String()
	require.Contains(t, text, "CPI同比")
	require.Contains(t, text, "-2 百分点（-200bp）（202511，美国较高）")
	require.Contains(t, text, "口径说明")
	require.Contains(t, text, "住房")

	out.Reset()
	root = NewMacroCLI()
	root.SetOut(&out)
	root.SetArgs([]string{"compare", "--pair", "cpi-mom"})
	require.NoError(t, root.Execute())
	text = out.String()
	require.Contains(t, text, "不计算：口径不同")
	require.Contains(t, text, "不可直接比较")
	require.NotContains(t, text, "美国较高")
	require.NotContains(t, text, "中国较高")

	out.Reset()
	root = NewMacroCLI()
	root.SetOut(&out)
	root.SetArgs([]string{"compare", "--pair", "cpi-mom", "--json"})
	require.NoError(t, root.Execute())
	var items []macrodata.Comparison
	require.NoError(t, json.Unmarshal(out.Bytes(), &items))
	requirePublicationJSON(t, out.Bytes())
	require.Len(t, items, 1)
	require.Nil(t, items[0].Spread)
	require.NotEmpty(t, items[0].Methodology)
}

// 某个指标阻塞到截止时间（甚至不响应 ctx）时，其他配对仍然返回，阻塞的指标记为超时。
func TestCompareDeadlineReturnsPartialResults(t *testing.T) {
	fakeCompare(t)
	base := compareExport
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	compareExport = func(ctx context.Context, query ExportQuery) ([]byte, error) {
		switch query.Region + "/" + query.Command {
		case "us/gdp":
			<-ctx.Done()
			return nil, ctx.Err()
		case "cn/gdp":
			<-release // 不响应 ctx 的上游
			return nil, errors.New("不应等到这里")
		}
		return base(ctx, query)
	}
	compareDeadlineMargin = 50 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	start := time.Now()
	items, err := Compare(ctx, "", false)
	require.NoError(t, err)
	require.Less(t, time.Since(start), 400*time.Millisecond, "要在调用方超时之前返回")
	byID := map[string]macrodata.Comparison{}
	for _, item := range items {
		byID[item.ID] = item
	}
	require.Contains(t, byID["gdp-headline"].CNValues[0].Error, "超时")
	require.Contains(t, byID["gdp-headline"].USValues[0].Error, "超时")
	require.NotNil(t, byID["cpi-yoy"].Spread, "其他配对照常返回")
}

func TestCompareCanceled(t *testing.T) {
	fakeCompare(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Compare(ctx, "", false)
	require.ErrorIs(t, err, context.Canceled)
}

// 某个指标查询 panic 时只记为该指标的错误，进程不退出，其他配对照常返回（CLI 没有截止时间也不会卡住）。
func TestComparePanicIsolated(t *testing.T) {
	fakeCompare(t)
	base := compareExport
	compareExport = func(ctx context.Context, query ExportQuery) ([]byte, error) {
		if query.Region == "us" && query.Command == "gdp" {
			panic("boom")
		}
		return base(ctx, query)
	}
	items, err := Compare(context.Background(), "", false)
	require.NoError(t, err)
	byID := map[string]macrodata.Comparison{}
	for _, item := range items {
		byID[item.ID] = item
	}
	require.Contains(t, byID["gdp-headline"].USValues[0].Error, "查询出错")
	require.NotContains(t, byID["gdp-headline"].USValues[0].Error, "boom", "不把 panic 的值暴露给输出")
	require.NotNil(t, byID["cpi-yoy"].Spread)
}

func TestFormatRoundedNormalizesNegativeZero(t *testing.T) {
	require.Equal(t, "0", formatRounded(-0.001, 2))
	require.Equal(t, "+2.21", formatRounded(2.2098, 2))
	require.Equal(t, "-221", formatRounded(-220.98, 0))
}
