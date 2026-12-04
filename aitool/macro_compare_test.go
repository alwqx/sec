package aitool

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/alwqx/sec/provider/macrodata"
	"github.com/stretchr/testify/require"
)

type fakeComparer struct {
	fakeMacro
	pairs []string
}

func (f *fakeComparer) CompareMacro(ctx context.Context, pair string) ([]macrodata.Comparison, error) {
	f.pairs = append(f.pairs, pair)
	v := func(x float64) *float64 { return &x }
	all := macrodata.ComparisonPairs()
	var yoy, mom macrodata.ComparisonPair
	for _, p := range all {
		switch p.ID {
		case "cpi-yoy":
			yoy = p
		case "cpi-mom":
			mom = p
		}
	}
	summary := func(id string, value float64) *macrodata.SeriesSummary {
		return &macrodata.SeriesSummary{SeriesID: id, WindowLabel: "近三月", Latest: &macrodata.SummaryPoint{Period: "202511", Value: v(value)}}
	}
	bp := -200.0
	return []macrodata.Comparison{
		{ComparisonPair: yoy,
			CNValues: []macrodata.ComparisonValue{{ComparisonLeg: yoy.CN[0], Unit: "percent", Summary: summary(yoy.CN[0].SeriesID, 0.7)}},
			USValues: []macrodata.ComparisonValue{{ComparisonLeg: yoy.US[0], Unit: "percent", Summary: summary(yoy.US[0].SeriesID, 2.7)}},
			Spread:   &macrodata.ComparisonSpread{Period: "202511", CNMinusUS: -2, Unit: "percentage_points", BasisPoints: &bp, Higher: "us"}},
		{ComparisonPair: mom,
			CNValues:     []macrodata.ComparisonValue{{ComparisonLeg: mom.CN[0], Summary: summary(mom.CN[0].SeriesID, -0.1)}},
			USValues:     []macrodata.ComparisonValue{{ComparisonLeg: mom.US[0], Error: "上游超时"}},
			SpreadReason: macrodata.SpreadNotComparable, SpreadReasonText: "口径不同"},
	}, nil
}

func TestDefaultRegistersCompareOnlyWithComparer(t *testing.T) {
	_, ok := Default(&fakeMacro{}).Lookup("compare_cn_us_macro")
	require.False(t, ok)
	_, ok = Default(&fakeComparer{}).Lookup("compare_cn_us_macro")
	require.True(t, ok)
}

func TestMacroCompareTool(t *testing.T) {
	source := &fakeComparer{}
	tool := MacroCompareTool(source)
	require.Contains(t, string(tool.InputSchema), "gdp-headline")

	_, err := tool.Call(context.Background(), json.RawMessage(`{"pair":"nope"}`))
	require.True(t, IsInputError(err))
	_, err = tool.Call(context.Background(), json.RawMessage(`{"region":"cn"}`))
	require.True(t, IsInputError(err))
	require.Empty(t, source.pairs)

	result, err := tool.Call(context.Background(), json.RawMessage(`{"pair":" CPI-YOY "}`))
	require.NoError(t, err)
	require.Equal(t, []string{"cpi-yoy"}, source.pairs)
	raw, err := json.Marshal(result)
	require.NoError(t, err)
	var out struct {
		Notes []string `json:"notes"`
		Data  []struct {
			ID          string `json:"id"`
			Comparable  bool   `json:"comparable"`
			Methodology string `json:"methodology"`
			CN          []struct {
				Latest *float64 `json:"latest"`
			} `json:"cn"`
			US []struct {
				Error string `json:"error"`
			} `json:"us"`
			Spread *struct {
				CNMinusUS float64 `json:"cn_minus_us"`
				Higher    string  `json:"higher"`
			} `json:"spread"`
			NoSpreadReason string `json:"no_spread_reason"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(raw, &out))
	require.Len(t, out.Data, 2)
	require.True(t, out.Data[0].Comparable)
	require.Equal(t, -2.0, out.Data[0].Spread.CNMinusUS)
	require.Equal(t, "us", out.Data[0].Spread.Higher)
	require.InDelta(t, 0.7, *out.Data[0].CN[0].Latest, 1e-9)
	require.False(t, out.Data[1].Comparable)
	require.Nil(t, out.Data[1].Spread)
	require.Equal(t, "口径不同", out.Data[1].NoSpreadReason)
	require.Equal(t, "上游超时", out.Data[1].US[0].Error)
	for _, item := range out.Data {
		require.NotEmpty(t, item.Methodology)
	}
	require.Contains(t, out.Notes[0], "不要计算中美差值")
}
