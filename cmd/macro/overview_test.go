package macro

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/alwqx/sec/provider/macrodata"
	"github.com/stretchr/testify/require"
)

func fakeOverview(t *testing.T) *[]ExportQuery {
	t.Helper()
	queries := []ExportQuery{}
	overviewNow = func() time.Time { return time.Date(2025, 7, 10, 0, 0, 0, 0, time.UTC) }
	overviewExport = func(ctx context.Context, query ExportQuery) ([]byte, error) {
		queries = append(queries, query)
		require.True(t, query.Summary)
		switch query.Command {
		case "cpi":
			v := func(x float64) *float64 { return &x }
			s := macrodata.Series{ID: "cn.cpi.yoy_percent", Indicator: "cpi", Measure: "yoy_percent", Unit: "percent", Frequency: "monthly", PeriodBasis: "month"}
			d := &macrodata.Dataset{Region: "CN", Begin: query.Begin, End: "202506", Series: []macrodata.Series{s}}
			for period, value := range map[string]float64{"202503": -0.1, "202504": -0.1, "202505": -0.1, "202506": 0.1} {
				d.Observations = append(d.Observations, macrodata.Observation{SeriesID: s.ID, Period: period, Value: v(value)})
			}
			return json.Marshal(d.WithSummary())
		case "ppi":
			return nil, errors.New("上游超时")
		}
		d := &macrodata.Dataset{Region: "CN", Begin: query.Begin, End: query.End, Series: []macrodata.Series{}}
		return json.Marshal(d.WithSummary())
	}
	t.Cleanup(func() {
		overviewExport = nil
		overviewNow = func() time.Time { return time.Now().In(time.FixedZone("CST", 8*60*60)) }
	})
	return &queries
}

func TestOverviewTable(t *testing.T) {
	queries := fakeOverview(t)
	root := NewMacroCLI()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"cn", "overview", "--category", "prices"})
	require.NoError(t, root.Execute())
	require.Len(t, *queries, 3, "价格分类：cpi、core-cpi、ppi")
	require.Equal(t, "202410", (*queries)[0].Begin)
	text := out.String()
	require.Contains(t, text, "cn.cpi.yoy_percent")
	require.Contains(t, text, "+0.2 百分点（+20bp）")
	require.Contains(t, text, "近三月 +0.2 百分点（+20bp）（较 202503）")
	require.Contains(t, text, "查询失败：上游超时")
	require.Contains(t, text, "区间内没有观测", "没有数据的指标也列出，不静默省略")
}

func TestOverviewJSONAndValidation(t *testing.T) {
	fakeOverview(t)
	items, err := Overview(context.Background(), "cn", "prices", false)
	require.NoError(t, err)
	require.Len(t, items, 3)
	require.Equal(t, "价格", items[0].Category)
	require.Len(t, items[0].Summary, 1)
	require.Equal(t, "202506", items[0].Summary[0].Latest.Period)
	require.Equal(t, "上游超时", items[2].Error)

	_, err = Overview(context.Background(), "cn", "nope", false)
	require.ErrorIs(t, err, ErrInvalidQuery)
}

func TestOverviewRange(t *testing.T) {
	now := time.Date(2025, 7, 10, 0, 0, 0, 0, time.UTC)
	find := func(region, command string) Indicator {
		for _, item := range indicators {
			if item.Region == region && item.Command == command {
				return item
			}
		}
		t.Fatalf("missing %s %s", region, command)
		return Indicator{}
	}
	begin, end := overviewRange(find("cn", "retail"), now)
	require.Equal(t, "202410", begin)
	require.Empty(t, end)
	begin, _ = overviewRange(find("us", "gdp"), now)
	require.Equal(t, "2023Q3", begin)
	begin, _ = overviewRange(find("cn", "treasury"), now)
	require.Equal(t, "20250302", begin, "日度覆盖约三个月窗口，不超过中债单次 364 天")
	begin, _ = overviewRange(find("us", "target-rate"), now)
	require.Equal(t, "20081216", begin, "事件型使用目录默认开始日期")
	// 已封存序列从截至日往前推算。
	item := find("cn", "reverse-repo-history")
	begin, end = overviewRange(item, now)
	require.Equal(t, item.LatestEnd, end)
	require.Less(t, begin, end)
	// 不早于 EarliestBegin。
	begin, _ = overviewRange(find("cn", "investment"), now)
	require.Equal(t, "202510", begin)
}
