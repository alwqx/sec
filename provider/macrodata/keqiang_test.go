package macrodata

import (
	"testing"
	"time"

	"github.com/alwqx/sec/keqiang"
	"github.com/alwqx/sec/provider/pbc"
	"github.com/stretchr/testify/require"
)

func keqiangSample(t *testing.T, proxy string) *keqiang.Result {
	t.Helper()
	v := func(x float64) *float64 { return &x }
	fetched := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	published := time.Date(2026, 11, 23, 8, 55, 30, 0, time.UTC)
	loan := func(period string, h, e float64) pbc.LoanObservation {
		return pbc.LoanObservation{Period: period, BalanceSource: "https://www.pbc.gov.cn/" + period[:4], BalanceFetchedAt: fetched, Components: []pbc.LoanComponent{{Key: "households-long", Balance: v(h)}, {Key: "enterprises-long", Balance: v(e)}}}
	}
	rail := []keqiang.Point{{Period: "202609", YoY: v(2), Source: "https://data.stats.gov.cn/rail", FetchedAt: &fetched}, {Period: "202610", YoY: v(3.1), Source: "https://data.stats.gov.cn/rail", FetchedAt: &fetched}}
	power := []keqiang.Point{{Period: "202610", YoY: v(1.6), Source: "https://www.nea.gov.cn/202610", PublishedAt: &published, FetchedAt: &fetched}}
	loans := []pbc.LoanObservation{loan("202509", 400, 600), loan("202510", 400, 600), loan("202609", 420, 630), loan("202610", 412, 650)}
	result, err := keqiang.Compute("202609", "202610", proxy, rail, power, loans)
	require.NoError(t, err)
	return result
}

func TestKeqiangStandardExport(t *testing.T) {
	d, err := Keqiang(keqiangSample(t, keqiang.PowerConsumption))
	require.NoError(t, err)
	require.Equal(t, "CN", d.Region)
	require.Len(t, d.Series, 4)
	ids := []string{}
	for _, s := range d.Series {
		ids = append(ids, s.ID)
		require.Contains(t, s.Methodology, "不是官方定义")
		require.Contains(t, s.Methodology, "合成值 inputs 依次为中长期贷款、用电量、铁路货运量同比")
		require.Equal(t, "percent", s.Unit)
	}
	require.Equal(t, []string{"cn.keqiang.medium_long_term_loans_yoy_percent", "cn.keqiang.electricity-consumption_yoy_percent", "cn.keqiang.rail_freight_yoy_percent", "cn.keqiang.index_percent"}, ids)
	require.Equal(t, publisherPBC, d.Series[0].Publisher)
	require.Equal(t, "derived", d.Series[0].ValueOrigin)
	require.Equal(t, publisherNEA, d.Series[1].Publisher)
	require.Equal(t, publisherNBS, d.Series[2].Publisher)
	index := d.Series[3]
	require.Equal(t, "中国人民银行、国家能源局、国家统计局", index.Publisher)
	require.Equal(t, keqiang.Formula, *index.Formula)
	require.Contains(t, index.Definition, "市场惯例权重")
	require.Len(t, d.Observations, 8)

	byKey := map[string]Observation{}
	for _, o := range d.Observations {
		byKey[o.SeriesID+"@"+o.Period] = o
	}
	sep := byKey["cn.keqiang.index_percent@202609"]
	require.Nil(t, sep.Value)
	require.Equal(t, "missing", sep.Status)
	require.Equal(t, "calculation_unavailable", *sep.MissingReason)
	require.Equal(t, "全社会用电量同比缺失，合成值为空", sep.Note)
	require.Equal(t, "source_value_missing", *byKey["cn.keqiang.electricity-consumption_yoy_percent@202609"].MissingReason)

	oct := byKey["cn.keqiang.index_percent@202610"]
	// 贷款 (1062/1000-1)*100 = 6.2；0.40*6.2 + 0.25*1.6 + 0.35*3.1 = 3.965 -> 3.97
	require.Equal(t, 3.97, *oct.Value)
	require.Len(t, oct.Inputs, 3)
	require.Equal(t, "cn.keqiang.medium_long_term_loans_yoy_percent", oct.Inputs[0].SeriesID)
	require.Equal(t, "cn.keqiang.electricity-consumption_yoy_percent", oct.Inputs[1].SeriesID)
	require.Equal(t, "cn.keqiang.rail_freight_yoy_percent", oct.Inputs[2].SeriesID)
	require.Equal(t, 6.2, *oct.Inputs[0].Value)
	loans := byKey["cn.keqiang.medium_long_term_loans_yoy_percent@202610"]
	require.Equal(t, "202510", loans.Base.Period)
	require.Equal(t, 1000.0, *loans.Base.Value)
	require.Equal(t, 1062.0, *loans.Inputs[0].Value)
	elec := byKey["cn.keqiang.electricity-consumption_yoy_percent@202610"]
	require.Equal(t, "2026-11-23", *elec.PublishedDate)
}

func TestKeqiangStandardExportGenerationProxy(t *testing.T) {
	d, err := Keqiang(keqiangSample(t, keqiang.PowerGeneration))
	require.NoError(t, err)
	require.Equal(t, "cn.keqiang.power-generation_yoy_percent", d.Series[1].ID)
	require.Equal(t, publisherNBS, d.Series[1].Publisher)
	require.Equal(t, "中国人民银行、国家统计局", d.Series[3].Publisher)
	for _, o := range d.Observations {
		if o.SeriesID == "cn.keqiang.index_percent" && o.Period == "202610" {
			require.Equal(t, "cn.keqiang.power-generation_yoy_percent", o.Inputs[1].SeriesID)
		}
	}
}

func TestKeqiangStandardExportRejectsDrift(t *testing.T) {
	_, err := Keqiang(nil)
	require.Error(t, err)
	r := keqiangSample(t, keqiang.PowerConsumption)
	r.Weights.Loans = 0.5
	_, err = Keqiang(r)
	require.ErrorContains(t, err, "统一导出契约")
	r = keqiangSample(t, keqiang.PowerConsumption)
	r.Observations = append(r.Observations, r.Observations[0])
	_, err = Keqiang(r)
	require.ErrorContains(t, err, "所属期重复")
}

func TestKeqiangStalenessPolicyPerComponent(t *testing.T) {
	policy, ok := seriesStalenessPolicy("CN", Series{Indicator: "keqiang"})
	require.True(t, ok)
	require.True(t, policy.SkipCNDecJanFebSingle)
	require.True(t, policy.SkipCNJanSingle)
	policy, _ = seriesStalenessPolicy("CN", Series{Indicator: "keqiang.medium-long-term-loans"})
	require.False(t, policy.SkipCNDecJanFebSingle)
	require.False(t, policy.SkipCNJanSingle)
	policy, _ = seriesStalenessPolicy("CN", Series{Indicator: "keqiang.rail-freight"})
	require.False(t, policy.SkipCNDecJanFebSingle)
	require.True(t, policy.SkipCNJanSingle)

	// 2 月初（12 月末已满 30 天）且最新观测停在 11 月时：
	// 全社会用电量口径 12 月只发布全年累计，合成值回退至 11 月，不标过期；
	// 发电量口径 12 月三项分项均有单月值，合成值预期最新为 12 月，缺失应标为过期。
	v := func(x float64) *float64 { return &x }
	loan := func(period string, h, e float64) pbc.LoanObservation {
		return pbc.LoanObservation{Period: period, Components: []pbc.LoanComponent{{Key: "households-long", Balance: v(h)}, {Key: "enterprises-long", Balance: v(e)}}}
	}
	rail := []keqiang.Point{{Period: "202611", YoY: v(2.5)}}
	power := []keqiang.Point{{Period: "202611", YoY: v(3.0)}}
	loans := []pbc.LoanObservation{loan("202511", 400, 600), loan("202611", 420, 630)}
	earlyFeb := time.Date(2027, 2, 5, 8, 0, 0, 0, time.UTC)

	resConsumption, err := keqiang.Compute("202611", "202701", keqiang.PowerConsumption, rail, power, loans)
	require.NoError(t, err)
	dsConsumption, err := Keqiang(resConsumption)
	require.NoError(t, err)
	dsConsumption.EvaluateStaleness(earlyFeb)
	require.Equal(t, "202611", dsConsumption.Series[3].ExpectedLatestPeriod)
	require.False(t, dsConsumption.Series[3].Stale)

	resGeneration, err := keqiang.Compute("202611", "202701", keqiang.PowerGeneration, rail, power, loans)
	require.NoError(t, err)
	dsGeneration, err := Keqiang(resGeneration)
	require.NoError(t, err)
	dsGeneration.EvaluateStaleness(earlyFeb)
	require.Equal(t, "202612", dsGeneration.Series[3].ExpectedLatestPeriod)
	require.True(t, dsGeneration.Series[3].Stale, "发电量口径 12 月有单月值，2 月初仍停在 11 月应标为过期")

	// 补齐 12 月后，3 月初（1 月单月合并豁免）仍以 12 月为预期最新期，不误标过期。
	resGenerationDec, err := keqiang.Compute("202611", "202701", keqiang.PowerGeneration,
		append(rail, keqiang.Point{Period: "202612", YoY: v(2.8)}),
		append(power, keqiang.Point{Period: "202612", YoY: v(3.2)}),
		append(loans, loan("202512", 400, 600), loan("202612", 424, 636)),
	)
	require.NoError(t, err)
	dsGenerationDec, err := Keqiang(resGenerationDec)
	require.NoError(t, err)
	dsGenerationDec.EvaluateStaleness(time.Date(2027, 3, 5, 8, 0, 0, 0, time.UTC))
	require.Equal(t, "202612", dsGenerationDec.Series[3].ExpectedLatestPeriod)
	require.False(t, dsGenerationDec.Series[3].Stale)
}
