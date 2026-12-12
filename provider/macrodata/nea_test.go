package macrodata

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/alwqx/sec/provider/nea"
	"github.com/stretchr/testify/require"
)

func neaSampleResult(sectors bool) *nea.ElectricityResult {
	fetched := time.Date(2026, 12, 12, 5, 0, 0, 0, time.UTC)
	pubOct := time.Date(2026, 11, 23, 16, 55, 30, 0, time.FixedZone("CST", 8*3600))
	pubFeb := time.Date(2026, 3, 17, 11, 24, 49, 0, time.FixedZone("CST", 8*3600))
	return &nea.ElectricityResult{
		Region: "CN", Frequency: "monthly", Measurement: "electricity-consumption",
		Unit: "亿千瓦时", GrowthUnit: "%", PriceBasis: "not_applicable", DataVersion: "current-visible-release",
		Begin: "202601", End: "202610", Sectors: sectors,
		Observations: []nea.ElectricityObservation{
			{
				Period: "202601", YTDPeriod: "202601-202601", Status: "missing-release",
				Note: "1月不单独发布，1月数据并入1—2月累计",
			},
			{
				Period: "202602", YTDPeriod: "202601-202602", Status: "ytd-only",
				YTDValue: value(16546), YTDGrowth: value(6.1),
				YTDSectors: []nea.SectorMetric{
					{Key: "primary", Name: "第一产业", Value: value(223), YoY: value(7.4)},
					{Key: "secondary", Name: "第二产业", Value: value(10279), YoY: value(6.3)},
					{Key: "tertiary", Name: "第三产业", Value: value(3231), YoY: value(8.3)},
					{Key: "residential", Name: "城乡居民生活", Value: value(2813), YoY: value(2.7)},
				},
				Source: "https://www.nea.gov.cn/20260317/9d1ddd561f854bf096f88edc1bbf9a1d/c.html",
				Title:  "2026年1-2月份全社会用电量同比增长6.1%", PublishedDate: "2026-03-17", PublishedAt: &pubFeb, FetchedAt: &fetched,
				Note: "1—2月合并发布，未公布2月单月值",
			},
			{
				Period: "202610", YTDPeriod: "202601-202610", Status: "complete",
				Value: value(8709), YoY: value(1.6), YTDValue: value(89442), YTDGrowth: value(3.7),
				MonthlySectors: []nea.SectorMetric{
					{Key: "primary", Name: "第一产业", Value: value(124), YoY: value(3.3)},
					{Key: "secondary", Name: "第二产业", Value: value(5790), YoY: value(1.8)},
					{Key: "tertiary", Name: "第三产业", Value: value(1714), YoY: value(6.3)},
					{Key: "residential", Name: "城乡居民生活", Value: value(1081), YoY: value(-6.4)},
				},
				YTDSectors: []nea.SectorMetric{
					{Key: "primary", Name: "第一产业", Value: value(1306), YoY: value(3.4)},
					{Key: "secondary", Name: "第二产业", Value: value(56886), YoY: value(3.9)},
					{Key: "tertiary", Name: "第三产业", Value: value(17823), YoY: value(6.8)},
					{Key: "residential", Name: "城乡居民生活", Value: value(13427), YoY: value(-0.8)},
				},
				Source: "https://www.nea.gov.cn/20261123/c7b24ed8e9f84139bfdb5dc4a37325e2/c.html",
				Title:  "2026年1-10月份全社会用电量同比增长3.7%", PublishedDate: "2026-11-23", PublishedAt: &pubOct, FetchedAt: &fetched,
			},
		},
	}
}

func TestElectricityConsumptionStandardExport(t *testing.T) {
	t.Run("headline only", func(t *testing.T) {
		res := neaSampleResult(false)
		d, err := ElectricityConsumption(res)
		require.NoError(t, err)
		require.Len(t, d.Series, 4)
		require.Len(t, d.Observations, 12)
		for _, s := range d.Series {
			require.Equal(t, "electricity-consumption", s.Indicator)
			require.Equal(t, publisherNEA, s.Publisher)
			require.Equal(t, copyrightNEA, s.Copyright)
			require.Equal(t, "https://www.nea.gov.cn/xwfb/index.htm", s.SourceURL)
			require.Equal(t, "not-seasonally-adjusted", s.SeasonalAdjustment)
			require.Equal(t, "not_applicable", s.PriceBasis)
			require.Equal(t, "official", s.ValueOrigin)
			require.NotEmpty(t, s.PublicationBasis)
		}
		require.Equal(t, "cn.electricity-consumption.level", d.Series[0].ID)
		require.Equal(t, "kWh_100_million", d.Series[0].Unit)
		require.Equal(t, "month", d.Series[0].PeriodBasis)
		require.Equal(t, "cn.electricity-consumption.ytd_level", d.Series[2].ID)
		require.Equal(t, "year-to-date", d.Series[2].PeriodBasis)

		// 1月缺失：report_not_found
		require.Nil(t, d.Observations[0].Value)
		require.Equal(t, "missing", d.Observations[0].Status)
		require.Equal(t, "report_not_found", *d.Observations[0].MissingReason)
		require.Contains(t, d.Observations[0].Note, "1月不单独发布")

		// 2月合并：单月为空且标明原因，累计有值且带公布时间
		require.Nil(t, d.Observations[4].Value)
		require.Equal(t, "source_value_missing", *d.Observations[4].MissingReason)
		require.Contains(t, d.Observations[4].Note, "1—2月合并")
		require.Equal(t, 16546.0, *d.Observations[6].Value)
		require.Equal(t, "202601", d.Observations[6].PeriodBegin)
		require.Equal(t, "202602", d.Observations[6].PeriodEnd)
		require.Equal(t, PublishedReported, d.Observations[6].PublishedDateStatus)
		require.Equal(t, "2026-03-17", *d.Observations[6].PublishedDate)

		// 10月完整
		require.Equal(t, 8709.0, *d.Observations[8].Value)
		require.Equal(t, 1.6, *d.Observations[9].Value)
		require.Equal(t, 89442.0, *d.Observations[10].Value)
		require.Equal(t, 3.7, *d.Observations[11].Value)

		var orig nea.ElectricityResult
		require.NoError(t, json.Unmarshal(d.Original, &orig))
		require.Len(t, orig.Observations, 3)
	})

	t.Run("with sectors", func(t *testing.T) {
		res := neaSampleResult(true)
		d, err := ElectricityConsumption(res)
		require.NoError(t, err)
		// 4 总量 + 4 产业 × 4 指标 = 20 条序列
		require.Len(t, d.Series, 20)
		byID := seriesByID(d)
		require.Contains(t, byID, "cn.electricity-consumption.primary.level")
		require.Contains(t, byID, "cn.electricity-consumption.residential.ytd_yoy_percent")
		require.Equal(t, "electricity-consumption.residential", byID["cn.electricity-consumption.residential.ytd_yoy_percent"].Indicator)
		require.NotEmpty(t, byID["cn.electricity-consumption.residential.ytd_yoy_percent"].PublicationBasis)
	})
}

func TestElectricityConsumptionRejectsInvalidData(t *testing.T) {
	_, err := ElectricityConsumption(nil)
	require.Error(t, err)

	bad := neaSampleResult(false)
	bad.Unit = "万千瓦时"
	_, err = ElectricityConsumption(bad)
	require.ErrorContains(t, err, "统计口径")

	missingSource := neaSampleResult(false)
	missingSource.Observations[2].Source = ""
	_, err = ElectricityConsumption(missingSource)
	require.ErrorContains(t, err, "来源")

	badMissing := neaSampleResult(false)
	badMissing.Observations[0].Value = value(100)
	_, err = ElectricityConsumption(badMissing)
	require.ErrorContains(t, err, "未发布月份")
}

func TestElectricityConsumptionStalenessAcrossWinterSpring(t *testing.T) {
	fetched := time.Date(2027, 4, 5, 5, 0, 0, 0, time.UTC)
	res := &nea.ElectricityResult{
		Region: "CN", Frequency: "monthly", Measurement: "electricity-consumption",
		Unit: "亿千瓦时", GrowthUnit: "%", PriceBasis: "not_applicable", DataVersion: "current-visible-release",
		Begin: "202611", End: "202702",
		Observations: []nea.ElectricityObservation{
			{Period: "202611", YTDPeriod: "202601-202611", Status: "complete", Value: value(8500), YoY: value(4.0), YTDValue: value(98000), YTDGrowth: value(3.8), Source: "https://www.nea.gov.cn/20261220/a/c.html", PublishedDate: "2026-12-20", FetchedAt: &fetched},
			{Period: "202612", YTDPeriod: "202601-202612", Status: "ytd-only", YTDValue: value(107000), YTDGrowth: value(4.1), Source: "https://www.nea.gov.cn/20270120/b/c.html", PublishedDate: "2027-01-20", FetchedAt: &fetched, Note: "年度发布稿仅公布全年累计值，未公布12月单月值"},
			{Period: "202701", YTDPeriod: "202701-202701", Status: "missing-release", Note: "1月不单独发布，1月数据并入1—2月累计"},
			{Period: "202702", YTDPeriod: "202701-202702", Status: "ytd-only", YTDValue: value(17200), YTDGrowth: value(5.0), Source: "https://www.nea.gov.cn/20270318/c/c.html", PublishedDate: "2027-03-18", FetchedAt: &fetched, Note: "1—2月合并发布，未公布2月单月值"},
		},
	}
	d, err := ElectricityConsumption(res)
	require.NoError(t, err)

	// 2027-02-15：累计序列预期 202612，单月序列因 12 月无单月值预期 202611，均不应误报过期。
	d.EvaluateStaleness(time.Date(2027, 2, 15, 4, 0, 0, 0, time.UTC))
	require.False(t, d.Stale)
	byID := seriesByID(d)
	require.Equal(t, "202611", byID["cn.electricity-consumption.level"].ExpectedLatestPeriod)
	require.Equal(t, "202612", byID["cn.electricity-consumption.ytd_level"].ExpectedLatestPeriod)

	// 2027-04-05：累计序列预期 202702，单月序列因 1—2 月合并期无单月值预期 202611，均不应误报过期。
	d.EvaluateStaleness(time.Date(2027, 4, 5, 4, 0, 0, 0, time.UTC))
	require.False(t, d.Stale)
	byID = seriesByID(d)
	require.Equal(t, "202611", byID["cn.electricity-consumption.level"].ExpectedLatestPeriod)
	require.Equal(t, "202702", byID["cn.electricity-consumption.ytd_level"].ExpectedLatestPeriod)

	// 若 202702 累计实际缺失，则累计序列与顶层仍会准确检出过期。
	resMissingFeb := *res
	resMissingFeb.Observations = append([]nea.ElectricityObservation(nil), res.Observations[:3]...)
	resMissingFeb.Observations = append(resMissingFeb.Observations, nea.ElectricityObservation{Period: "202702", YTDPeriod: "202701-202702", Status: "missing-release"})
	dMissing, err := ElectricityConsumption(&resMissingFeb)
	require.NoError(t, err)
	dMissing.EvaluateStaleness(time.Date(2027, 4, 5, 4, 0, 0, 0, time.UTC))
	require.True(t, dMissing.Stale)
	require.True(t, seriesByID(dMissing)["cn.electricity-consumption.ytd_level"].Stale)
}
