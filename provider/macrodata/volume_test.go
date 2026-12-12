package macrodata

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/alwqx/sec/provider/nbs"
	"github.com/stretchr/testify/require"
)

func volumeSample(indicator, period string) nbs.VolumeObservation {
	unit := map[string]string{"rail-freight": "万吨", "power-generation": "亿千瓦时"}[indicator]
	return nbs.VolumeObservation{Indicator: indicator, Region: "CN", Period: period, YTDPeriod: period[:4] + "01-" + period, Value: value(10), YoY: value(2), YTDValue: value(100), YTDGrowth: value(5), ValueUnit: unit, GrowthUnit: "%", Source: "https://data.stats.gov.cn/dg/website/publicrelease/web/external/stream/esData", ValueSeriesID: "monthly-level", YoYSeriesID: "monthly-growth", YTDValueSeriesID: "ytd-level", YTDGrowthSeriesID: "ytd-growth", FetchedAt: time.Date(2026, 12, 11, 1, 2, 3, 0, time.UTC)}
}

func TestVolumeSeriesAndCombinedJanFeb(t *testing.T) {
	for indicator, unit := range map[string]string{"rail-freight": "tonnes_10000", "power-generation": "kWh_100_million"} {
		t.Run(indicator, func(t *testing.T) {
			jan, feb, mar := volumeSample(indicator, "202601"), volumeSample(indicator, "202602"), volumeSample(indicator, "202603")
			jan.Value, jan.YoY, jan.YTDValue, jan.YTDGrowth, jan.Note = nil, nil, nil, nil, "1月未单独发布，1月数据并入2月累计值"
			feb.Value, feb.YoY, feb.YTDValue, feb.YTDGrowth, feb.Note = nil, nil, value(80), value(7), "1—2月合并累计，不是2月单月值"
			mar.Value, mar.YoY = value(0), value(0)
			items := []nbs.VolumeObservation{jan, feb, mar}
			d, err := Volume(items, indicator, "202601", "202603")
			require.NoError(t, err)
			require.Len(t, d.Series, 4)
			require.Len(t, d.Observations, 12)
			ids := []string{}
			for _, s := range d.Series {
				ids = append(ids, s.ID)
				require.Equal(t, indicator, s.Indicator)
				require.Equal(t, "official", s.ValueOrigin)
				require.Equal(t, "not_applicable", s.PriceBasis)
				require.Equal(t, "not-seasonally-adjusted", s.SeasonalAdjustment)
				require.Equal(t, publisherNBS, s.Publisher)
				require.Equal(t, copyrightNBS, s.Copyright)
				require.Equal(t, "https://data.stats.gov.cn/", s.SourceURL)
			}
			require.Equal(t, []string{"cn." + indicator + ".level", "cn." + indicator + ".yoy_percent", "cn." + indicator + ".ytd_level", "cn." + indicator + ".ytd_yoy_percent"}, ids)
			require.Equal(t, unit, d.Series[0].Unit)
			require.Equal(t, "percent", d.Series[1].Unit)
			require.Equal(t, unit, d.Series[2].Unit)
			require.Equal(t, "month", d.Series[0].PeriodBasis)
			require.Equal(t, "year-to-date", d.Series[2].PeriodBasis)
			// 1 月四项全空，2 月单月为空：带说明、标为缺失，不插值、不从累计值拆分。
			for _, o := range d.Observations[:4] {
				require.Nil(t, o.Value)
				require.Equal(t, "missing", o.Status)
				require.Equal(t, "source_value_missing", *o.MissingReason)
				require.Equal(t, jan.Note, o.Note)
			}
			require.Nil(t, d.Observations[4].Value, "不把1—2月累计视为2月单月")
			require.Equal(t, feb.Note, d.Observations[4].Note)
			require.Equal(t, "202601", d.Observations[6].PeriodBegin)
			require.Equal(t, "202602", d.Observations[6].PeriodEnd)
			require.Equal(t, 80.0, *d.Observations[6].Value)
			require.Equal(t, 0.0, *d.Observations[8].Value, "不把累计差额20覆盖官方单月零值")
			require.Equal(t, "monthly-level", d.Observations[8].SourceSeriesID)
			var original []nbs.VolumeObservation
			require.NoError(t, json.Unmarshal(d.Original, &original))
			require.Equal(t, items, original)
		})
	}
}

func TestVolumeRejectsInvalidData(t *testing.T) {
	for _, mutate := range []func(*nbs.VolumeObservation){
		func(o *nbs.VolumeObservation) { o.YTDPeriod = "202602-202603" },
		func(o *nbs.VolumeObservation) { o.Period = "202613" },
		func(o *nbs.VolumeObservation) { o.ValueUnit = "亿千瓦时" },
		func(o *nbs.VolumeObservation) { o.Indicator = "power-generation" },
		func(o *nbs.VolumeObservation) { o.GrowthUnit = "百分点" },
		func(o *nbs.VolumeObservation) { o.SeasonallyAdjusted = true },
		func(o *nbs.VolumeObservation) { o.Value = value(math.Inf(1)) },
	} {
		o := volumeSample("rail-freight", "202603")
		mutate(&o)
		d, err := Volume([]nbs.VolumeObservation{o}, "rail-freight", "202601", "202603")
		require.Error(t, err)
		require.Nil(t, d)
	}
	o := volumeSample("rail-freight", "202603")
	_, err := Volume([]nbs.VolumeObservation{o, o}, "rail-freight", "202601", "202603")
	require.ErrorContains(t, err, "重复")
	_, err = Volume([]nbs.VolumeObservation{o}, "rail-freight", "202601", "202602")
	require.ErrorContains(t, err, "范围")
	_, err = Volume(nil, "unknown", "202601", "202603")
	require.ErrorContains(t, err, "未知")
	d, err := Volume(nil, "power-generation", "202601", "202603")
	require.NoError(t, err)
	require.Empty(t, d.Observations)
}
