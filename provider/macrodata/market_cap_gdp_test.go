package macrodata

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/alwqx/sec/marketcapgdp"
	"github.com/alwqx/sec/provider/cnexchange"
	"github.com/alwqx/sec/provider/fred"
	"github.com/alwqx/sec/provider/nbs"
	"github.com/stretchr/testify/require"
)

func cnMarketCapGDPSample(t *testing.T) *marketcapgdp.Result {
	t.Helper()
	gdp := &nbs.NominalGDPResult{}
	for period, v := range map[string]float64{"2025Q3": 354106.2, "2025Q4": 387911.3, "2026Q1": 334192.9, "2026Q2": 361511.1, "2026Q3": 375367.2} {
		gdp.Observations = append(gdp.Observations, nbs.NominalGDPObservation{Period: period, Value: value(v)})
	}
	gdp.Series = []nbs.GDPSeries{{FetchedAt: time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)}}
	caps := &cnexchange.MarketCapResult{Begin: "202610", End: "202612", Observations: []cnexchange.MarketCapObservation{
		{Period: "202610", TradeDate: "2026-10-30", Total: value(993168.02)},
		{Period: "202611", TradeDate: "2026-11-30", Total: value(1016126.23)},
		{Period: "202612", Note: "深交所该月没有可查询的交易日统计"},
	}}
	result, err := marketcapgdp.CN(caps, gdp)
	require.NoError(t, err)
	return result
}

func usMarketCapGDPSample(t *testing.T) *marketcapgdp.Result {
	t.Helper()
	data := &fred.EquityGDPResult{
		Equity:     fred.EquityGDPSeries{ID: fred.EquitySeriesID, FetchedAt: time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)},
		GDP:        fred.EquityGDPSeries{ID: fred.NominalGDPSeriesID},
		EquityRows: []fred.QuarterValue{{Period: "2026Q2", Value: value(83050847), RawValue: "83050847"}},
		GDPRows:    []fred.QuarterValue{{Period: "2025Q3", Value: value(31180.493)}, {Period: "2025Q4", Value: value(31462.523)}, {Period: "2026Q1", Value: value(31906.274)}, {Period: "2026Q2", Value: value(32563.030)}, {Period: "2026Q3", Value: value(33056.203)}},
	}
	result, err := marketcapgdp.US(data, "2026Q2", "2026Q3")
	require.NoError(t, err)
	return result
}

func observationFor(d *Dataset, seriesID, period string) Observation {
	for _, o := range d.Observations {
		if o.SeriesID == seriesID && o.Period == period {
			return o
		}
	}
	return Observation{}
}

func TestCNMarketCapGDPDataset(t *testing.T) {
	d, err := MarketCapGDP(cnMarketCapGDPSample(t))
	require.NoError(t, err)
	require.Equal(t, "CN", d.Region)
	require.Len(t, d.Series, 3)
	require.Len(t, d.Observations, 9)
	ratio := d.Series[2]
	require.Equal(t, "cn.market-cap-gdp.ratio_percent", ratio.ID)
	require.Equal(t, "percent", ratio.Unit)
	require.Equal(t, "derived", ratio.ValueOrigin)
	require.NotEmpty(t, ratio.Numerator)
	require.NotEmpty(t, ratio.Denominator)
	require.Contains(t, ratio.PublicationBasis, "月末最后一个交易日")

	november := observationFor(d, "cn.market-cap-gdp.ratio_percent", "202611")
	require.Equal(t, 69.65, *november.Value)
	require.Equal(t, "2026-11-30", *november.AsOfDate)
	require.Equal(t, "2026-11-30", *november.PublishedDate)
	require.Equal(t, PublishedConvention, november.PublishedDateStatus)
	require.Equal(t, AvailableEndOfDay, november.AvailableAtBasis)
	require.Equal(t, time.Date(2026, 11, 30, 15, 59, 59, 0, time.UTC), *november.AvailableAt)
	require.Len(t, november.Inputs, 5, "分子与四个季度分母")
	require.Equal(t, "2026-11-30", november.Inputs[0].Period)
	require.Equal(t, "2025Q4", november.Inputs[1].Period)
	require.Contains(t, november.Note, "2025Q4—2026Q3")
	require.Contains(t, november.Note, "不可用于严格的 point-in-time 回测", "惯例公布日和修订值的提示随观测导出")

	gdp := observationFor(d, "cn.market-cap-gdp.gdp_ttm", "202611")
	require.Equal(t, 1458982.5, *gdp.Value)

	december := observationFor(d, "cn.market-cap-gdp.ratio_percent", "202612")
	require.Nil(t, december.Value)
	require.Equal(t, "current_value_missing", *december.MissingReason)
	require.Equal(t, PublishedNotApplicable, december.PublishedDateStatus)
	require.Contains(t, observationFor(d, "cn.market-cap-gdp.market_cap", "202612").Note, "深交所")

	// 剥离 original 后重新解析公布日，结果不变（as_of_date 随观测保存）。
	stripped := stripOriginalAndDecode(t, d)
	stripped.ResolvePublication()
	require.Equal(t, "2026-11-30", *observationFor(stripped, "cn.market-cap-gdp.ratio_percent", "202611").PublishedDate)
}

func TestUSMarketCapGDPDataset(t *testing.T) {
	d, err := MarketCapGDP(usMarketCapGDPSample(t))
	require.NoError(t, err)
	require.Equal(t, "US", d.Region)
	capSeries := d.Series[0]
	require.Equal(t, "us.market-cap-gdp.market_cap", capSeries.ID)
	require.Equal(t, "USD_billion", capSeries.Unit)
	require.Equal(t, "official", capSeries.ValueOrigin)
	require.Nil(t, capSeries.Formula)
	require.True(t, d.Series[1].Annualized)
	q2 := observationFor(d, "us.market-cap-gdp.ratio_percent", "2026Q2")
	require.Equal(t, 261.35, *q2.Value)
	require.Nil(t, q2.PublishedDate)
	require.Equal(t, PublishedUnknown, q2.PublishedDateStatus)
	require.Contains(t, *q2.PublishedDateNote, "FRED")
	q3 := observationFor(d, "us.market-cap-gdp.ratio_percent", "2026Q3")
	require.Nil(t, q3.Value)
	require.Equal(t, "current_value_missing", *q3.MissingReason)
	require.NotNil(t, observationFor(d, "us.market-cap-gdp.gdp_ttm", "2026Q3").Value)

	raw, err := json.Marshal(d)
	require.NoError(t, err)
	require.Contains(t, string(raw), `"original"`)
}

func TestMarketCapGDPRejectsBadInput(t *testing.T) {
	_, err := MarketCapGDP(nil)
	require.Error(t, err)
	bad := cnMarketCapGDPSample(t)
	bad.Frequency = "quarterly"
	_, err = MarketCapGDP(bad)
	require.Error(t, err)
	dup := cnMarketCapGDPSample(t)
	dup.Observations = append(dup.Observations, dup.Observations[0])
	_, err = MarketCapGDP(dup)
	require.ErrorContains(t, err, "重复")
	region := cnMarketCapGDPSample(t)
	region.Region = "HK"
	_, err = MarketCapGDP(region)
	require.Error(t, err)
}
