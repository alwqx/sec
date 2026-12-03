package macrodata

import (
	"testing"
	"time"

	"github.com/alwqx/sec/provider/bls"
	"github.com/alwqx/sec/provider/nbs"
	"github.com/alwqx/sec/provider/pbc"
	"github.com/stretchr/testify/require"
)

func TestStalenessAcrossFrequenciesAndExemptions(t *testing.T) {
	ref := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

	t.Run("daily_us_and_cn", func(t *testing.T) {
		v := 4.25
		d, err := newDatasetFrequency("US", "20261101", "20261120", "daily", map[string]any{})
		require.NoError(t, err)
		d.Series = []Series{{ID: "us.treasury.10y.yield", Indicator: "treasury.10y", Frequency: "daily"}}
		require.NoError(t, d.append(Observation{SeriesID: "us.treasury.10y.yield", Period: "20261110", Value: &v}, "source_value_missing"))
		d.EvaluateStaleness(ref)
		require.False(t, d.Stale)
		require.Equal(t, "20261110", d.Series[0].ExpectedLatestPeriod)

		d.Observations[0].Period = "20261105"
		d.EvaluateStaleness(ref)
		require.True(t, d.Stale)
		require.True(t, d.Series[0].Stale)

		// 纯历史切片不应误判为过期。
		hist, err := newDatasetFrequency("US", "20240101", "20240131", "daily", map[string]any{})
		require.NoError(t, err)
		hist.Series = []Series{{ID: "us.treasury.10y.yield", Indicator: "treasury.10y", Frequency: "daily"}}
		require.NoError(t, hist.append(Observation{SeriesID: "us.treasury.10y.yield", Period: "20240131", Value: &v}, "source_value_missing"))
		hist.EvaluateStaleness(ref)
		require.False(t, hist.Stale)
		require.Empty(t, hist.Series[0].ExpectedLatestPeriod)
	})

	t.Run("weekly_initial_vs_continued_claims", func(t *testing.T) {
		// 2026-11-20（周五）：14天前为 2026-11-06（周五），上一个周六为 2026-10-31；
		// 21天前为 2026-10-30（周五），上一个周六为 2026-10-24。
		v := 215000.0
		d, err := newDatasetFrequency("US", "20261001", "20261120", "weekly", map[string]any{})
		require.NoError(t, err)
		d.Series = []Series{
			{ID: "us.initial-claims.count", Indicator: "initial-claims", Frequency: "weekly"},
			{ID: "us.continued-claims.count", Indicator: "continued-claims", Frequency: "weekly"},
		}
		require.NoError(t, d.append(Observation{SeriesID: "us.initial-claims.count", Period: "20261024", Value: &v}, "source_value_missing"))
		require.NoError(t, d.append(Observation{SeriesID: "us.continued-claims.count", Period: "20261024", Value: &v}, "source_value_missing"))
		d.EvaluateStaleness(ref)
		require.Equal(t, "20261031", d.Series[0].ExpectedLatestPeriod)
		require.True(t, d.Series[0].Stale, "初请失业金已落后于14天窗口")
		require.Equal(t, "20261024", d.Series[1].ExpectedLatestPeriod)
		require.False(t, d.Series[1].Stale, "续请失业金在21天滞后窗口内仍属最新")
		require.True(t, d.Stale)
	})

	t.Run("monthly_cn_january_combined_exemption", func(t *testing.T) {
		// 2026-03-05 时 1 月末已满 30 天，但工业、社零等 1—2 月合并发布，预期最新单月应回退至上年 12 月。
		earlyMarch := time.Date(2026, 3, 5, 8, 0, 0, 0, time.UTC)
		v := 5.8
		d, err := newDataset("CN", "202512", "202602", map[string]any{})
		require.NoError(t, err)
		d.Series = []Series{
			{ID: "cn.industrial.yoy_percent", Indicator: "industrial", Frequency: "monthly"},
			{ID: "cn.cpi.yoy_percent", Indicator: "cpi", Frequency: "monthly"},
		}
		require.NoError(t, d.append(Observation{SeriesID: "cn.industrial.yoy_percent", Period: "202512", Value: &v}, "source_value_missing"))
		require.NoError(t, d.append(Observation{SeriesID: "cn.cpi.yoy_percent", Period: "202512", Value: &v}, "source_value_missing"))
		d.EvaluateStaleness(earlyMarch)
		require.Equal(t, "202512", d.Series[0].ExpectedLatestPeriod)
		require.False(t, d.Series[0].Stale, "1—2月合并发布指标在3月初仅有上年12月不应误标过期")
		require.Equal(t, "202601", d.Series[1].ExpectedLatestPeriod)
		require.True(t, d.Series[1].Stale, "CPI在1月正常单月发布，3月初仍停留在12月应标过期")
	})

	t.Run("monthly_household_deposit_official_yoy_quarter_end_only", func(t *testing.T) {
		// 官方住户存款同比只在季报公布季末值：2026-12-03 时 9 月末已满 60 天、10、11 月不是季末，预期最新所属期为 202609。
		v := 6.9
		d, err := newDataset("CN", "202608", "202611", map[string]any{})
		require.NoError(t, err)
		id := "cn.deposits.households.since-202301.reported_yoy_percent"
		d.Series = []Series{
			{ID: id, Indicator: "deposits.households", Measure: "reported_yoy_percent", Frequency: "monthly"},
			{ID: "cn.deposits.households.since-202301.level", Indicator: "deposits.households", Measure: "level", Frequency: "monthly"},
		}
		require.NoError(t, d.append(Observation{SeriesID: id, Period: "202609", Value: &v}, "source_value_missing"))
		require.NoError(t, d.append(Observation{SeriesID: "cn.deposits.households.since-202301.level", Period: "202609", Value: &v}, "source_value_missing"))
		d.EvaluateStaleness(time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC))
		require.Equal(t, "202609", d.Series[0].ExpectedLatestPeriod)
		require.False(t, d.Series[0].Stale, "非季末月份没有官方值，不应误标过期")
		require.Equal(t, "202610", d.Series[1].ExpectedLatestPeriod, "余额仍按月度30天滞后")
		require.True(t, d.Series[1].Stale)

		// 2027-03-05 时 12 月末已满 60 天，快照仍停在 2026Q3 应标过期；60 天之内仍以 9 月为预期。
		late, err := newDataset("CN", "202609", "202702", map[string]any{})
		require.NoError(t, err)
		late.Series = d.Series[:1]
		require.NoError(t, late.append(Observation{SeriesID: id, Period: "202609", Value: &v}, "source_value_missing"))
		late.EvaluateStaleness(time.Date(2027, 2, 20, 8, 0, 0, 0, time.UTC))
		require.Equal(t, "202609", late.Series[0].ExpectedLatestPeriod)
		require.False(t, late.Series[0].Stale)
		late.EvaluateStaleness(time.Date(2027, 3, 5, 8, 0, 0, 0, time.UTC))
		require.Equal(t, "202612", late.Series[0].ExpectedLatestPeriod)
		require.True(t, late.Series[0].Stale)
	})

	t.Run("quarterly_corporate_profits_q4_lag", func(t *testing.T) {
		// 2026-03-20 距 2025Q4 季末 79 天：普通季度指标（45天）与房价（70天）应已更新至 2025Q4，
		// 但企业利润 Q4 需随三月末第三次 GDP 估计发布（95天），预期仍为 2025Q3。
		lateMarch := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
		v := 100.0
		d, err := newDatasetFrequency("US", "2025Q1", "2025Q4", "quarterly", map[string]any{})
		require.NoError(t, err)
		d.Series = []Series{
			{ID: "us.corporate-profits.level", Indicator: "corporate-profits", Frequency: "quarterly"},
			{ID: "us.gdp.level", Indicator: "gdp", Frequency: "quarterly"},
		}
		require.NoError(t, d.append(Observation{SeriesID: "us.corporate-profits.level", Period: "2025Q3", Value: &v}, "source_value_missing"))
		require.NoError(t, d.append(Observation{SeriesID: "us.gdp.level", Period: "2025Q3", Value: &v}, "source_value_missing"))
		d.EvaluateStaleness(lateMarch)
		require.Equal(t, "2025Q3", d.Series[0].ExpectedLatestPeriod)
		require.False(t, d.Series[0].Stale)
		require.Equal(t, "2025Q4", d.Series[1].ExpectedLatestPeriod)
		require.True(t, d.Series[1].Stale)
	})

	t.Run("event_and_legacy_series_exemptions", func(t *testing.T) {
		v := 1.5
		d, err := newDatasetFrequency("CN", "20240722", "20261120", "event", map[string]any{})
		require.NoError(t, err)
		d.Series = []Series{{ID: "cn.reverse-repo.7d.rate", Indicator: "reverse-repo.7d", Frequency: "event"}}
		require.NoError(t, d.append(Observation{SeriesID: "cn.reverse-repo.7d.rate", Period: "20240927", Value: &v}, "source_value_missing"))
		d.EvaluateStaleness(ref)
		require.False(t, d.Stale, "不定期政策利率调整事件无新公告不代表数据过期")

		auctions, err := newDatasetFrequency("US", "20261001", "20261120", "event", map[string]any{})
		require.NoError(t, err)
		auctions.Series = []Series{{ID: "us.treasury-auctions.offering", Indicator: "treasury-auctions", Frequency: "event"}}
		require.NoError(t, auctions.append(Observation{SeriesID: "us.treasury-auctions.offering", Period: "20261015", Value: &v}, "source_value_missing"))
		auctions.EvaluateStaleness(ref)
		require.True(t, auctions.Stale, "国债拍卖长期无新记录应标记过期")

		// 历史已封账或已切换口径的序列通过 stalenessExempt 显式豁免，而新口径序列正常参与过期判定。
		fetched := time.Date(2025, 2, 14, 12, 0, 0, 0, time.UTC)
		cnMoney, err := CNMoney([]pbc.MoneySupplyObservation{
			{Region: "CN", Period: "202412", M1Definition: "original", M1Balance: value(100), M1YoY: value(-2), M2Balance: value(300), M2YoY: value(7), Source: "https://www.pbc.gov.cn/old.html", FetchedAt: fetched},
			{Region: "CN", Period: "202501", M1Definition: "revised-2025", M1Balance: value(200), M1YoY: value(1), M2Balance: value(310), M2YoY: value(7), Source: "https://www.pbc.gov.cn/new.html", FetchedAt: fetched},
		}, "202412", "202611")
		require.NoError(t, err)
		cnMoney.EvaluateStaleness(ref)
		byID := seriesByID(cnMoney)
		require.False(t, byID["cn.m1.original.level"].Stale, "2024年底封存的旧口径M1序列不应误报过期")
		require.True(t, byID["cn.m1.revised-2025.level"].Stale, "现行新口径M1序列停留在2025-01应标记过期")

		// 默认零值参考时刻采用真实当前墙钟时间，不被旧缓存的 FetchedAt 掩盖滞后。
		oldFetched := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)
		wallClockDataset, err := newDataset("CN", "202501", time.Now().UTC().Format("200601"), map[string]any{})
		require.NoError(t, err)
		wallClockDataset.Series = []Series{{ID: "cn.cpi.yoy_percent", Indicator: "cpi", Frequency: "monthly"}}
		require.NoError(t, wallClockDataset.append(Observation{SeriesID: "cn.cpi.yoy_percent", Period: "202501", Value: &v, FetchedAt: &oldFetched}, "source_value_missing"))
		wallClockDataset.EvaluateStaleness(time.Time{})
		require.True(t, wallClockDataset.Stale, "默认按真实当前时间评估，旧缓存时间不得掩盖数据滞后")
	})
}

func TestStructuredBreaksForPriceGDPMoneyAndCPS(t *testing.T) {
	t.Run("cn_cpi_and_ppi_rotation_breaks", func(t *testing.T) {
		first := priceItem("cpi", "居民消费价格指数", "202512", "上年同月=100", "id1", 100.1)
		first.CatalogID = "cat-2021-2025"
		second := priceItem("cpi", "居民消费价格指数", "202601", "上年同月=100", "id2", 100.5)
		second.CatalogID = "cat-2026"
		d, err := CNPrices([]nbs.Observation{first, second}, "cpi", "202512", "202601")
		require.NoError(t, err)
		s := seriesByID(d)["cn.cpi.yoy_index"]
		require.Contains(t, s.BasePeriodNote, "五年")
		require.NotEmpty(t, s.Breaks)
		require.False(t, s.Breaks[0].Comparable)
		require.Empty(t, d.Observations[0].BreakNote)
		require.Contains(t, d.Observations[2].BreakNote, "五年基期轮换首月")
		require.Contains(t, d.Observations[2].BreakNote, "目录分段切换")

		ppiItem := priceItem("ppi", "工业生产者出厂价格指数", "201101", "上年同月=100", "ppi-id", 106.6)
		ppiDataset, err := CNPrices([]nbs.Observation{ppiItem}, "ppi", "201101", "201101")
		require.NoError(t, err)
		ppiBreaks := seriesByID(ppiDataset)["cn.ppi.yoy_index"].Breaks
		foundScope := false
		for _, b := range ppiBreaks {
			if b.Period == "201101" && b.Kind == "survey_scope_change" {
				foundScope = true
			}
		}
		require.True(t, foundScope, "PPI应暴露2011-01调查范围调整断点")
	})

	t.Run("cn_gdp_segmented_base_and_household_q4", func(t *testing.T) {
		sample := cnGDPSample()
		sample.Begin, sample.End = "2026Q1", "2026Q1"
		sample.Observations[0].Period = "2026Q1"
		d, err := CNGDP(sample)
		require.NoError(t, err)
		series := seriesByID(d)
		require.Contains(t, series["cn.gdp.level"].BasePeriodNote, "五年分段不变价基期")
		require.NotEmpty(t, series["cn.gdp.level"].Breaks)
		require.False(t, series["cn.gdp.level"].Breaks[0].Comparable)
		require.Contains(t, series["cn.gdp.yoy_percent"].BasePeriodNote, "可比价格")
		require.Empty(t, series["cn.gdp.yoy_percent"].Breaks)
		require.Contains(t, observationOf(t, d, "cn.gdp.level").BreakNote, "五年不变价基期切换首季")
		require.Empty(t, observationOf(t, d, "cn.gdp.yoy_percent").BreakNote)

		hh, err := Household(householdSample("2026Q4"))
		require.NoError(t, err)
		require.NotEmpty(t, hh.Series[0].Breaks)
		require.Contains(t, hh.Observations[0].BreakNote, "自产自用")
	})

	t.Run("us_m2_and_cn_m1_breaks", func(t *testing.T) {
		r := usSample()
		r.Begin, r.End = "202005", "202005"
		r.Observations[0].Period = "202005"
		r.Observations[0].YoYBase.Period = "201905"
		r.Observations[0].MoMBase.Period = "202004"
		d, err := USMoney(r)
		require.NoError(t, err)
		require.Len(t, d.Series[0].Breaks, 2)
		require.Equal(t, "202005", d.Series[0].Breaks[0].Period)
		require.True(t, d.Series[0].Breaks[0].Comparable)
		require.Contains(t, d.Observations[0].BreakNote, "Regulation D")

		fetched := time.Date(2025, 2, 14, 12, 0, 0, 0, time.UTC)
		cn, err := CNMoney([]pbc.MoneySupplyObservation{
			{Region: "CN", Period: "202501", M1Definition: "revised-2025", M1Balance: value(200), M1YoY: value(1), M2Balance: value(300), M2YoY: value(7), Source: "https://www.pbc.gov.cn/new.html", FetchedAt: fetched},
		}, "202501", "202501")
		require.NoError(t, err)
		m1 := seriesByID(cn)["cn.m1.revised-2025.level"]
		require.Len(t, m1.Breaks, 1)
		require.Equal(t, "202501", m1.Breaks[0].Period)
		require.False(t, m1.Breaks[0].Comparable)
		require.Contains(t, observationOf(t, cn, "cn.m1.revised-2025.level").BreakNote, "新M1口径")
	})

	t.Run("us_cps_population_control_footnotes", func(t *testing.T) {
		fetched := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
		fn := []bls.Footnote{{Code: "12", Text: "January 2026 estimates were revised to incorporate updated population controls."}}
		pt := func(period string, v float64, notes []bls.Footnote) bls.LaborForceValue {
			return bls.LaborForceValue{Period: period, SeriesID: "LNS14000000", Rate: value(v), RawValue: "4.3", Footnotes: notes, FetchedAt: fetched}
		}
		r := laborForceSample()
		r.Begin, r.End = "202601", "202602"
		r.Observations = []bls.LaborForceObservation{
			{LaborForceValue: pt("202601", 4.3, fn), YoYChange: value(0.3), MoMChange: value(-0.1), YoYBase: pt("202501", 4.0, nil), MoMBase: pt("202512", 4.4, nil)},
			{LaborForceValue: pt("202602", 4.4, nil), YoYChange: value(0.3), MoMChange: value(0.1), YoYBase: pt("202502", 4.1, nil), MoMBase: pt("202601", 4.3, fn)},
		}
		d, err := LaborForce(r)
		require.NoError(t, err)
		require.Len(t, d.Series[0].Breaks, 2)
		require.Equal(t, "annual_january", d.Series[0].Breaks[0].Period)
		require.Equal(t, "202601", d.Series[0].Breaks[1].Period)

		bySeriesPeriod := map[string]Observation{}
		for _, o := range d.Observations {
			bySeriesPeriod[o.SeriesID+"@"+o.Period] = o
		}
		require.Contains(t, bySeriesPeriod["us.unemployment.rate@202601"].BreakNote, "updated population controls")
		require.Contains(t, bySeriesPeriod["us.unemployment.mom_percentage_points@202601"].BreakNote, "跨越 202601 CPS人口控制数调整")
		require.Contains(t, bySeriesPeriod["us.unemployment.yoy_percentage_points@202601"].BreakNote, "跨越 202601 CPS人口控制数调整")
		require.Empty(t, bySeriesPeriod["us.unemployment.mom_percentage_points@202602"].BreakNote, "2026-02与2026-01同属新人口控制基准，环比未跨断点")
		require.Contains(t, bySeriesPeriod["us.unemployment.yoy_percentage_points@202602"].BreakNote, "跨越 202601 CPS人口控制数调整", "2026-02与2025-02跨2026-01人口控制调整")
	})
}
