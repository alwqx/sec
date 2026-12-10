package marketcapgdp

import (
	"testing"
	"time"

	"github.com/alwqx/sec/provider/cnexchange"
	"github.com/alwqx/sec/provider/fred"
	"github.com/alwqx/sec/provider/nbs"
	"github.com/stretchr/testify/require"
)

func f(v float64) *float64 { return &v }

// 国家统计局现价当季 GDP（亿元，2026-12 查询时的可见版本）。
func cnGDP() *nbs.NominalGDPResult {
	values := map[string]float64{
		"2024Q4": 373512.4, "2025Q1": 318466.4, "2025Q2": 341395.3, "2025Q3": 354106.2, "2025Q4": 387911.3,
		"2026Q1": 334192.9, "2026Q2": 361511.1, "2026Q3": 375367.2,
	}
	result := &nbs.NominalGDPResult{}
	for _, period := range []string{"2024Q4", "2025Q1", "2025Q2", "2025Q3", "2025Q4", "2026Q1", "2026Q2", "2026Q3", "2026Q4"} {
		item := nbs.NominalGDPObservation{Period: period}
		if v, ok := values[period]; ok {
			item.Value = f(v)
		}
		result.Observations = append(result.Observations, item)
	}
	return result
}

func capMonth(period, date string, sse, szse *float64) cnexchange.MarketCapObservation {
	item := cnexchange.MarketCapObservation{Period: period, TradeDate: date, SSE: cnexchange.ExchangeValue{Value: sse}, SZSE: cnexchange.ExchangeValue{Value: szse}}
	if sse != nil && szse != nil {
		item.Total = f(*sse + *szse)
	}
	return item
}

func TestCNLatestAvailableQuarter(t *testing.T) {
	for date, want := range map[string]string{
		"2026-01-23": "2025Q3", // 季后首月 25 日前：2025Q4 尚不视为已公布
		"2026-01-30": "2025Q4",
		"2026-03-31": "2025Q4", // 季末月份：本季尚未结束
		"2026-04-24": "2025Q4",
		"2026-04-30": "2026Q1",
		"2026-10-30": "2026Q3",
		"2026-12-31": "2026Q3",
	} {
		day, _ := time.Parse("2006-01-02", date)
		require.Equal(t, want, quarterPeriod(cnLatestAvailableQuarter(day)), date)
	}
	begin, end, err := CNGDPQuarterRange("202601", "202611")
	require.NoError(t, err)
	require.Equal(t, "2024Q4", begin) // 2026-01-01 前已公布 2025Q3，回溯三季
	require.Equal(t, "2026Q3", end)
}

func TestCNMonthlyAlignment(t *testing.T) {
	caps := &cnexchange.MarketCapResult{Begin: "202603", End: "202611", Observations: []cnexchange.MarketCapObservation{
		capMonth("202603", "2026-03-31", f(600000), f(350000)),
		capMonth("202604", "2026-04-30", f(610000), f(355000)),
		capMonth("202611", "2026-11-30", f(644901.06), f(371225.17)),
	}}
	result, err := CN(caps, cnGDP())
	require.NoError(t, err)
	require.Equal(t, "monthly", result.Frequency)
	require.Len(t, result.Observations, 3)

	march := result.Observations[0]
	require.Equal(t, "2025Q1", march.GDP.Begin)
	require.Equal(t, "2025Q4", march.GDP.End, "3 月末只能用到 2025Q4")
	require.Equal(t, 1401879.2, *march.GDP.Value)
	require.Equal(t, "2026-01-25", *march.GDP.PublishedDate)
	require.Equal(t, round(950000/1401879.2*100, 2), *march.Ratio)

	april := result.Observations[1]
	require.Equal(t, "2026Q1", april.GDP.End, "4 月 25 日后 2026Q1 视为已公布")
	require.Equal(t, round(334192.9+387911.3+354106.2+341395.3, 1), *april.GDP.Value)

	november := result.Observations[2]
	require.Equal(t, "2025Q4", november.GDP.Begin)
	require.Equal(t, "2026Q3", november.GDP.End)
	require.Equal(t, 1458982.5, *november.GDP.Value)
	require.InDelta(t, 69.65, *november.Ratio, 0.01) // 1016126.23 / 1458982.5
	require.Equal(t, "2026-11-30", *november.MarketCap.PublishedDate)
	require.Equal(t, "2026-11-30", *november.PublishedDate, "分子、分母公布日取较晚者")
	require.Equal(t, PublishedConvention, november.PublishedDateStatus)
	require.Equal(t, "available", november.Status)
}

func TestCNGDPRevisionUsesCurrentVintage(t *testing.T) {
	caps := &cnexchange.MarketCapResult{Begin: "202611", End: "202611", Observations: []cnexchange.MarketCapObservation{capMonth("202611", "2026-11-30", f(644901.06), f(371225.17))}}
	before, err := CN(caps, cnGDP())
	require.NoError(t, err)
	revised := cnGDP()
	for i := range revised.Observations {
		if revised.Observations[i].Period == "2025Q4" {
			revised.Observations[i].Value = f(390000) // 年度核实上修
		}
	}
	after, err := CN(caps, revised)
	require.NoError(t, err)
	require.Equal(t, round(1458982.5-387911.3+390000, 1), *after.Observations[0].GDP.Value)
	require.Less(t, *after.Observations[0].Ratio, *before.Observations[0].Ratio)
	require.Equal(t, "current_visible_revision", after.DataVersion)
	require.Contains(t, after.Observations[0].GDP.PublishedDateNote, "修订")
}

func TestCNMissingInputs(t *testing.T) {
	caps := &cnexchange.MarketCapResult{Begin: "202112", End: "202601", Observations: []cnexchange.MarketCapObservation{
		capMonth("202112", "2021-12-31", nil, f(396389.84)),
		capMonth("202601", "2026-01-30", f(600000), f(350000)),
	}}
	caps.Observations[0].Note = "上交所该月没有股票合计统计"
	gdp := cnGDP()
	gdp.Observations = gdp.Observations[2:] // 去掉 2024Q4、2025Q1
	result, err := CN(caps, gdp)
	require.NoError(t, err)
	missingCap := result.Observations[0]
	require.Nil(t, missingCap.Ratio)
	require.Equal(t, MissingMarketCap, missingCap.MissingReason)
	require.Contains(t, missingCap.Note, "上交所")
	missingGDP := result.Observations[1]
	require.Nil(t, missingGDP.Ratio)
	require.Nil(t, missingGDP.GDP.Value, "四季不全时不用部分合计")
	require.Equal(t, MissingGDP, missingGDP.MissingReason)
	require.Equal(t, "missing", missingGDP.Status)

	_, err = CN(nil, gdp)
	require.Error(t, err)
}

func usData() *fred.EquityGDPResult {
	return &fred.EquityGDPResult{
		Equity: fred.EquityGDPSeries{ID: fred.EquitySeriesID},
		GDP:    fred.EquityGDPSeries{ID: fred.NominalGDPSeriesID},
		EquityRows: []fred.QuarterValue{
			{Period: "1947Q3"}, {Period: "1947Q4", Value: f(95116)},
			{Period: "2026Q1", Value: f(70018384)}, {Period: "2026Q2", Value: f(83050847)},
		},
		GDPRows: []fred.QuarterValue{
			{Period: "1947Q1", Value: f(243.164)}, {Period: "1947Q2", Value: f(245.968)}, {Period: "1947Q3", Value: f(249.585)}, {Period: "1947Q4", Value: f(259.745)},
			{Period: "2025Q3", Value: f(31180.493)}, {Period: "2025Q4", Value: f(31462.523)}, {Period: "2026Q1", Value: f(31906.274)}, {Period: "2026Q2", Value: f(32563.030)}, {Period: "2026Q3", Value: f(33056.203)},
		},
	}
}

func TestUSQuarterly(t *testing.T) {
	result, err := US(usData(), "2026Q2", "2026Q3")
	require.NoError(t, err)
	q2 := result.Observations[0]
	require.Equal(t, "2026-06-30", q2.MarketCap.Date)
	require.Equal(t, 83050.847, *q2.MarketCap.Value)
	require.Equal(t, "2025Q3", q2.GDP.Begin)
	require.Equal(t, round((31180.493+31462.523+31906.274+32563.030)/4, 3), *q2.GDP.Value)
	require.InDelta(t, 261.35, *q2.Ratio, 0.01)
	require.Nil(t, q2.PublishedDate, "FRED 无公布日，不估算")
	require.Equal(t, PublishedUnknown, q2.PublishedDateStatus)

	q3 := result.Observations[1]
	require.Nil(t, q3.Ratio, "Z.1 尚未发布 2026Q3")
	require.Equal(t, MissingMarketCap, q3.MissingReason)

	early, err := US(usData(), "1947Q3", "1947Q4")
	require.NoError(t, err)
	require.Nil(t, early.Observations[0].Ratio, "早期只有年末值，且 GDP 不足四季")
	require.NotNil(t, early.Observations[1].Ratio)

	_, err = US(usData(), "2026Q3", "2026Q2")
	require.Error(t, err)
	begin, end, err := USQuarterRange("2026Q1", "2026Q2")
	require.NoError(t, err)
	require.Equal(t, "2025Q2", begin)
	require.Equal(t, "2026Q2", end)
}
