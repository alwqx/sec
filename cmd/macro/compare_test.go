package macro

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/alwqx/sec/macroservice"
	"github.com/alwqx/sec/provider/macrodata"
	"github.com/stretchr/testify/require"
)

func fakeCompare(t *testing.T) {
	t.Helper()
	t.Cleanup(macroservice.StubCompare(func(ctx context.Context, query macroservice.ExportQuery) ([]byte, error) {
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
	}, func() time.Time { return time.Date(2025, 12, 10, 0, 0, 0, 0, time.UTC) }))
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

func TestFormatRoundedNormalizesNegativeZero(t *testing.T) {
	require.Equal(t, "0", formatRounded(-0.001, 2))
	require.Equal(t, "+2.21", formatRounded(2.2098, 2))
	require.Equal(t, "-221", formatRounded(-220.98, 0))
}
