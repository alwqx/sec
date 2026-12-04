package macrodata

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestComparisonPairsValid(t *testing.T) {
	pairs := ComparisonPairs()
	ids := map[string]bool{}
	for _, pair := range pairs {
		require.NoError(t, pair.Validate(), pair.ID)
		require.False(t, ids[pair.ID], "配对 id 重复：%s", pair.ID)
		ids[pair.ID] = true
	}
	// 工单要求必须覆盖的配对。
	for _, id := range []string{"gdp-headline", "labor", "consumption", "policy-rate", "cpi-yoy"} {
		require.True(t, ids[id], id)
	}
	byID := map[string]ComparisonPair{}
	for _, pair := range pairs {
		byID[pair.ID] = pair
	}
	for _, id := range []string{"gdp-headline", "labor", "consumption", "policy-rate", "cpi-mom", "m2-yoy", "industrial"} {
		require.False(t, byID[id].Comparable, "%s 口径不同，不能标为可比", id)
	}
	require.Contains(t, byID["gdp-headline"].Methodology, "SAAR")
	require.Contains(t, byID["labor"].Methodology, "CES")
	require.Contains(t, byID["labor"].Methodology, "CPS")
	require.Contains(t, byID["consumption"].Methodology, "real-pce")
	require.Contains(t, byID["consumption"].Methodology, "retail")
	require.Contains(t, byID["policy-rate"].Methodology, "EFFR")
	require.Contains(t, byID["policy-rate"].Methodology, "LPR")
}

func TestComparisonPairValidateRejectsMissingMethodology(t *testing.T) {
	cn := []ComparisonLeg{{"cn", "cpi", "cn.cpi.yoy_percent", "同比"}}
	us := []ComparisonLeg{{"us", "cpi", "us.cpi.nsa.yoy_percent", "同比"}}
	require.ErrorContains(t, ComparisonPair{ID: "x", Title: "x", Category: "prices", CN: cn, US: us, Comparable: true}.Validate(), "口径差异说明")
	require.ErrorContains(t, ComparisonPair{ID: "x", Title: "x", Category: "prices", CN: cn, US: us, Methodology: "  "}.Validate(), "口径差异说明")
	require.ErrorContains(t, ComparisonPair{ID: "x", Title: "x", Category: "prices", CN: cn, US: us, Methodology: "m"}.Validate(), "没有说明原因")
	require.ErrorContains(t, ComparisonPair{ID: "x", Title: "x", Category: "prices", CN: cn, US: append(us, us[0]), Methodology: "m", Comparable: true}.Validate(), "各只有一条")
	require.ErrorContains(t, ComparisonPair{ID: "x", Title: "x", Category: "prices", CN: us, US: us, Methodology: "m", NotComparableReason: "r"}.Validate(), "地区不符")
	require.ErrorContains(t, ComparisonPair{ID: "x", Title: "x", Category: "prices", CN: cn, Methodology: "m", NotComparableReason: "r"}.Validate(), "缺少 us")
}

func compareDataset(region string, series []Series, obs []Observation) *Dataset {
	d := &Dataset{Region: region, Begin: "202501", End: "202512", Series: series, Observations: obs}
	return d.WithSummary()
}

func monthlyPercent(id string) Series {
	return Series{ID: id, Measure: "yoy_percent", Unit: "percent", Frequency: "monthly", PeriodBasis: "month"}
}

func pairLoader(sets map[string]*Dataset) ComparisonDataset {
	return func(region, command string) (*Dataset, error) {
		d, ok := sets[region+"/"+command]
		if !ok {
			return nil, errors.New("上游失败")
		}
		return d, nil
	}
}

var cpiPair = ComparisonPair{
	ID: "cpi-yoy", Title: "CPI同比", Category: "prices", Comparable: true, Methodology: "m",
	CN: []ComparisonLeg{{"cn", "cpi", "cn.cpi.yoy_percent", "同比"}},
	US: []ComparisonLeg{{"us", "cpi", "us.cpi.nsa.yoy_percent", "同比"}},
}

func TestBuildComparisonComparableSpread(t *testing.T) {
	sets := map[string]*Dataset{
		"cn/cpi": compareDataset("CN", []Series{monthlyPercent("cn.cpi.yoy_percent")}, []Observation{
			{SeriesID: "cn.cpi.yoy_percent", Period: "202508", Value: f(0.5)},
			{SeriesID: "cn.cpi.yoy_percent", Period: "202511", Value: f(0.7)},
		}),
		"us/cpi": compareDataset("US", []Series{monthlyPercent("us.cpi.nsa.yoy_percent")}, []Observation{
			{SeriesID: "us.cpi.nsa.yoy_percent", Period: "202511", Value: f(2.95), Preliminary: b(true)},
		}),
	}
	got := BuildComparison(cpiPair, pairLoader(sets))
	require.NotNil(t, got.Spread)
	require.Empty(t, got.SpreadReason)
	require.Equal(t, "202511", got.Spread.Period)
	require.InDelta(t, -2.25, got.Spread.CNMinusUS, 1e-9)
	require.Equal(t, "percentage_points", got.Spread.Unit)
	require.InDelta(t, -225, *got.Spread.BasisPoints, 1e-9)
	require.Equal(t, "us", got.Spread.Higher)
	require.True(t, got.Spread.DerivedFromPreliminary)
	// 两侧摘要复用阶段 1 的 Summarize：中国近三月 +0.2 百分点。
	require.NotNil(t, got.CNValues[0].Summary)
	require.InDelta(t, 0.2, *got.CNValues[0].Summary.Recent.Change, 1e-9)
	require.Equal(t, "percent", got.CNValues[0].Unit)
}

func TestBuildComparisonNonComparableHasNoSpreadOrRanking(t *testing.T) {
	pair := cpiPair
	pair.ID, pair.Comparable, pair.NotComparableReason = "cpi-mom", false, "季调不同"
	sets := map[string]*Dataset{
		"cn/cpi": compareDataset("CN", []Series{monthlyPercent("cn.cpi.yoy_percent")}, []Observation{{SeriesID: "cn.cpi.yoy_percent", Period: "202511", Value: f(0.7)}}),
		"us/cpi": compareDataset("US", []Series{monthlyPercent("us.cpi.nsa.yoy_percent")}, []Observation{{SeriesID: "us.cpi.nsa.yoy_percent", Period: "202511", Value: f(3.0)}}),
	}
	got := BuildComparison(pair, pairLoader(sets))
	require.Nil(t, got.Spread, "不可比配对即使数据齐全也不能给差值")
	require.Equal(t, SpreadNotComparable, got.SpreadReason)
	require.NotEmpty(t, got.SpreadReasonText)
	// 两侧值仍然并排给出。
	require.NotNil(t, got.CNValues[0].Summary.Latest)
	require.NotNil(t, got.USValues[0].Summary.Latest)
}

func TestBuildComparisonRealPairsNeverSpreadWhenNotComparable(t *testing.T) {
	// 任何不可比的正式配对，无论数据如何都不输出差值。
	for _, pair := range ComparisonPairs() {
		if pair.Comparable {
			continue
		}
		load := func(region, command string) (*Dataset, error) {
			var series []Series
			var obs []Observation
			for _, leg := range append(append([]ComparisonLeg{}, pair.CN...), pair.US...) {
				if leg.Region == region && leg.Command == command {
					series = append(series, monthlyPercent(leg.SeriesID))
					obs = append(obs, Observation{SeriesID: leg.SeriesID, Period: "202511", Value: f(1)})
				}
			}
			return compareDataset(region, series, obs), nil
		}
		got := BuildComparison(pair, load)
		require.Nil(t, got.Spread, pair.ID)
		require.Equal(t, SpreadNotComparable, got.SpreadReason, pair.ID)
	}
}

func TestBuildComparisonGuards(t *testing.T) {
	cn := compareDataset("CN", []Series{monthlyPercent("cn.cpi.yoy_percent")}, []Observation{{SeriesID: "cn.cpi.yoy_percent", Period: "202511", Value: f(0.7)}})
	t.Run("period mismatch", func(t *testing.T) {
		us := compareDataset("US", []Series{monthlyPercent("us.cpi.nsa.yoy_percent")}, []Observation{{SeriesID: "us.cpi.nsa.yoy_percent", Period: "202510", Value: f(3.0)}})
		got := BuildComparison(cpiPair, pairLoader(map[string]*Dataset{"cn/cpi": cn, "us/cpi": us}))
		require.Nil(t, got.Spread)
		require.Equal(t, SpreadPeriodMismatch, got.SpreadReason)
		require.Contains(t, got.SpreadReasonText, "中国最新 202511，美国最新 202510")
	})
	t.Run("latest common period", func(t *testing.T) {
		cn := compareDataset("CN", []Series{monthlyPercent("cn.cpi.yoy_percent")}, []Observation{
			{SeriesID: "cn.cpi.yoy_percent", Period: "202509", Value: f(0.2)},
			{SeriesID: "cn.cpi.yoy_percent", Period: "202510", Value: f(0.5)},
			{SeriesID: "cn.cpi.yoy_percent", Period: "202511", Value: f(0.7)},
		})
		us := compareDataset("US", []Series{monthlyPercent("us.cpi.nsa.yoy_percent")}, []Observation{
			{SeriesID: "us.cpi.nsa.yoy_percent", Period: "202509", Value: f(3.0)},
			{SeriesID: "us.cpi.nsa.yoy_percent", Period: "202510"},
		})
		got := BuildComparison(cpiPair, pairLoader(map[string]*Dataset{"cn/cpi": cn, "us/cpi": us}))
		require.NotNil(t, got.Spread)
		require.Equal(t, "202509", got.Spread.Period, "美国 202510 缺失，不按零处理，退到共同的 202509")
		require.InDelta(t, -2.8, got.Spread.CNMinusUS, 1e-9)
		require.Contains(t, got.Spread.Note, "中国 202511，美国 202509")
	})
	t.Run("ambiguous common period skipped", func(t *testing.T) {
		cn := compareDataset("CN", []Series{monthlyPercent("cn.cpi.yoy_percent")}, []Observation{
			{SeriesID: "cn.cpi.yoy_percent", Period: "202510", Value: f(0.5)},
			{SeriesID: "cn.cpi.yoy_percent", Period: "202510", Value: f(0.6)},
			{SeriesID: "cn.cpi.yoy_percent", Period: "202511", Value: f(0.7)},
		})
		us := compareDataset("US", []Series{monthlyPercent("us.cpi.nsa.yoy_percent")}, []Observation{{SeriesID: "us.cpi.nsa.yoy_percent", Period: "202510", Value: f(3.0)}})
		got := BuildComparison(cpiPair, pairLoader(map[string]*Dataset{"cn/cpi": cn, "us/cpi": us}))
		require.Nil(t, got.Spread)
		require.Equal(t, SpreadPeriodMismatch, got.SpreadReason)
	})
	t.Run("missing value is not zero", func(t *testing.T) {
		us := compareDataset("US", []Series{monthlyPercent("us.cpi.nsa.yoy_percent")}, []Observation{{SeriesID: "us.cpi.nsa.yoy_percent", Period: "202511"}})
		got := BuildComparison(cpiPair, pairLoader(map[string]*Dataset{"cn/cpi": cn, "us/cpi": us}))
		require.Nil(t, got.Spread)
		require.Equal(t, SpreadValueUnavailable, got.SpreadReason)
	})
	t.Run("unit mismatch", func(t *testing.T) {
		s := monthlyPercent("us.cpi.nsa.yoy_percent")
		s.Unit = "index"
		us := compareDataset("US", []Series{s}, []Observation{{SeriesID: s.ID, Period: "202511", Value: f(3.0)}})
		got := BuildComparison(cpiPair, pairLoader(map[string]*Dataset{"cn/cpi": cn, "us/cpi": us}))
		require.Nil(t, got.Spread)
		require.Equal(t, SpreadUnitMismatch, got.SpreadReason)
	})
	t.Run("query failed and missing series", func(t *testing.T) {
		got := BuildComparison(cpiPair, pairLoader(map[string]*Dataset{"cn/cpi": {Region: "CN"}}))
		require.Contains(t, got.CNValues[0].Error, "没有序列")
		require.Equal(t, "上游失败", got.USValues[0].Error)
		require.Nil(t, got.Spread)
		require.Equal(t, SpreadValueUnavailable, got.SpreadReason)
	})
	t.Run("below display precision is equal", func(t *testing.T) {
		us := compareDataset("US", []Series{monthlyPercent("us.cpi.nsa.yoy_percent")}, []Observation{{SeriesID: "us.cpi.nsa.yoy_percent", Period: "202511", Value: f(0.7003)}})
		got := BuildComparison(cpiPair, pairLoader(map[string]*Dataset{"cn/cpi": cn, "us/cpi": us}))
		require.InDelta(t, -0.0003, got.Spread.CNMinusUS, 1e-9, "原值保留")
		require.Equal(t, "equal", got.Spread.Higher)
	})
	t.Run("equal", func(t *testing.T) {
		us := compareDataset("US", []Series{monthlyPercent("us.cpi.nsa.yoy_percent")}, []Observation{{SeriesID: "us.cpi.nsa.yoy_percent", Period: "202511", Value: f(0.7)}})
		got := BuildComparison(cpiPair, pairLoader(map[string]*Dataset{"cn/cpi": cn, "us/cpi": us}))
		require.Equal(t, "equal", got.Spread.Higher)
	})
}
