package macrodata

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// 每条过期策略里的指标（含细分 Series.Indicator）都必须有公布日规则，规则要么能给出公布日，要么写明未知原因。
func TestPublicationPolicyCoversEveryIndicator(t *testing.T) {
	for key := range indicatorStalenessPolicies {
		policy, ok := indicatorPublicationPolicies[key]
		require.True(t, ok, "%s 缺少公布日规则", key)
		requireValidPublicationPolicy(t, key, policy)
	}
	for key, policy := range indicatorPublicationPolicies {
		_, ok := indicatorStalenessPolicies[key]
		require.True(t, ok, "%s 不是已知指标", key)
		requireValidPublicationPolicy(t, key, policy)
	}
}

func requireValidPublicationPolicy(t *testing.T, key string, policy PublicationPolicy) {
	t.Helper()
	require.Contains(t, []string{RuleSource, RuleSameDay, RuleNextObservation, RuleAuctionDate, RuleAsOfDate}, policy.Rule, key)
	require.NotEmpty(t, policy.Basis, "%s 必须写明公布日依据", key)
	require.NotEmpty(t, policy.Zone, "%s 必须声明发布机构时区", key)
	if policy.Rule != RuleSameDay {
		require.NotEmpty(t, policy.UnknownReason, "%s 可能无法确定公布日，必须写明未知原因", key)
	}
	if policy.ReleaseTime != "" {
		_, err := time.Parse("15:04", policy.ReleaseTime)
		require.NoError(t, err, "%s 的惯例发布时刻必须是 HH:MM", key)
	}
}

func newPublicationDataset(t *testing.T, region, begin, end, frequency string, series ...Series) *Dataset {
	t.Helper()
	d, err := newDatasetFrequency(region, begin, end, frequency, map[string]any{})
	require.NoError(t, err)
	d.Series = series
	return d
}

func num(v float64) *float64 { return &v }

func TestResolvePublicationSourceDates(t *testing.T) {
	// 中国 1—2 月合并发布：2 月累计取 3 月合并发布稿日期；1 月无数值，不参与对齐。
	t.Run("cn_jan_feb_combined", func(t *testing.T) {
		published := time.Date(2026, 3, 16, 2, 0, 0, 0, time.UTC) // 北京时间 10:00
		d := newPublicationDataset(t, "CN", "202601", "202603", "monthly", Series{ID: "cn.investment.total.ytd_yoy_percent", Indicator: "investment.total"})
		d.Observations = []Observation{
			{SeriesID: "cn.investment.total.ytd_yoy_percent", Period: "202601"},
			{SeriesID: "cn.investment.total.ytd_yoy_percent", Period: "202602", Value: num(4.1), PublishedAt: &published},
			{SeriesID: "cn.investment.total.ytd_yoy_percent", Period: "202603", Value: num(4.2)},
		}
		d.ResolvePublication()
		require.Equal(t, calendarRule{calendar: nbsActivityCalendar, revision: revisionLatest}.basis(true), d.Series[0].PublicationBasis)
		jan, feb, mar := d.Observations[0], d.Observations[1], d.Observations[2]
		require.Equal(t, PublishedNotApplicable, jan.PublishedDateStatus)
		require.Nil(t, jan.PublishedDate)
		require.NotNil(t, jan.PublishedDateNote)
		require.Equal(t, PublishedReported, feb.PublishedDateStatus)
		require.Equal(t, "2026-03-16", *feb.PublishedDate)
		// 固定资产投资会修订：没有取数时间就无法判断 3 月数值是否仍是首次公布值。
		require.Equal(t, PublishedUnknown, mar.PublishedDateStatus)
		require.Nil(t, mar.PublishedDate)
		require.Contains(t, *mar.PublishedDateNote, "缺少取数时间")
	})

	// published_at 按发布机构所在时区换算日期：北京时间次日凌晨发布的稿件不能记为 UTC 前一日。
	t.Run("published_at_local_zone", func(t *testing.T) {
		published := time.Date(2026, 10, 14, 17, 30, 0, 0, time.UTC)
		d := newPublicationDataset(t, "CN", "202609", "202609", "monthly", Series{ID: "cn.m2.pbc-m2.level", Indicator: "m2"})
		d.Observations = []Observation{
			{SeriesID: "cn.m2.pbc-m2.level", Period: "202609", Value: num(1), PublishedAt: &published},
			{SeriesID: "cn.m2.pbc-m2.level", Period: "202609", Value: num(1), PublishedDate: text("2026-10-14 16:00:00")},
			{SeriesID: "cn.m2.pbc-m2.level", Period: "202609", Value: num(1), PublishedDate: text("bad")},
		}
		d.ResolvePublication()
		require.Equal(t, "2026-10-15", *d.Observations[0].PublishedDate)
		require.Equal(t, "2026-10-14", *d.Observations[1].PublishedDate)
		require.Equal(t, PublishedReported, d.Observations[1].PublishedDateStatus)
		require.Equal(t, PublishedUnknown, d.Observations[2].PublishedDateStatus)
		require.Equal(t, reasonPBCReport, *d.Observations[2].PublishedDateNote)
	})

	// 季度数据：来源有公布时间的取美东日期；未接入发布日历的 FRED 当前可见修订值没有公布日，显式标记未知。
	t.Run("quarterly", func(t *testing.T) {
		published := time.Date(2026, 10, 30, 12, 30, 0, 0, time.UTC)
		d := newPublicationDataset(t, "US", "2026Q2", "2026Q3", "quarterly", Series{ID: "us.debt-service.rate", Indicator: "debt-service"}, Series{ID: "cn.gdp.yoy", Indicator: "unknown-indicator"})
		d.Observations = []Observation{
			{SeriesID: "us.debt-service.rate", Period: "2026Q2", Value: num(1)},
			{SeriesID: "us.debt-service.rate", Period: "2026Q3", Value: num(1), PublishedAt: &published},
			{SeriesID: "cn.gdp.yoy", Period: "2026Q3", Value: num(1)},
		}
		d.ResolvePublication()
		require.Equal(t, PublishedUnknown, d.Observations[0].PublishedDateStatus)
		require.Equal(t, reasonFRED, *d.Observations[0].PublishedDateNote)
		require.Equal(t, "2026-10-30", *d.Observations[1].PublishedDate)
		require.Equal(t, PublishedUnknown, d.Observations[2].PublishedDateStatus, "未配置规则的序列不估算")
		require.Empty(t, d.Series[1].PublicationBasis)
	})

	// 事件型数据：公告日期取自来源，不按生效日推定。
	t.Run("event", func(t *testing.T) {
		d := newPublicationDataset(t, "CN", "20250101", "20251231", "event", Series{ID: "cn.rrr.cut", Indicator: "rrr"})
		d.Observations = []Observation{
			{SeriesID: "cn.rrr.cut", Period: "20250515", Value: num(0.5), PublishedDate: text("2025-05-07")},
			{SeriesID: "cn.rrr.cut", Period: "20250901", Value: num(0.5)},
		}
		d.ResolvePublication()
		require.Equal(t, "2025-05-07", *d.Observations[0].PublishedDate)
		require.Equal(t, PublishedReported, d.Observations[0].PublishedDateStatus)
		require.Equal(t, PublishedUnknown, d.Observations[1].PublishedDateStatus)
		require.Nil(t, d.Observations[1].PublishedDate)
	})
}

func TestResolvePublicationConventions(t *testing.T) {
	t.Run("same_day_curve", func(t *testing.T) {
		d := newPublicationDataset(t, "US", "20260901", "20260930", "daily", Series{ID: "us.treasury.10y.yield", Indicator: "treasury.10y"})
		d.Observations = []Observation{{SeriesID: "us.treasury.10y.yield", Period: "20260904", Value: num(4.1)}}
		d.ResolvePublication()
		o := d.Observations[0]
		require.Equal(t, PublishedConvention, o.PublishedDateStatus)
		require.Equal(t, "2026-09-04", *o.PublishedDate)
		require.Equal(t, d.Series[0].PublicationBasis, *o.PublishedDateNote)
	})

	// EFFR 与 DTS 在下一营业日发布：取查询结果中下一所属日（跨周末、节假日），最后一天未知。
	t.Run("next_observation", func(t *testing.T) {
		d := newPublicationDataset(t, "US", "20250101", "20250110", "daily", Series{ID: "us.effr.rate", Indicator: "effr"}, Series{ID: "us.effr.change", Indicator: "effr"})
		d.Observations = []Observation{
			{SeriesID: "us.effr.rate", Period: "20250102", Value: num(4.33)},
			{SeriesID: "us.effr.change", Period: "20250102"},
			{SeriesID: "us.effr.rate", Period: "20250103", Value: num(4.33)},
			{SeriesID: "us.effr.rate", Period: "20250106", Value: num(4.33)},
		}
		d.ResolvePublication()
		require.Equal(t, "2025-01-03", *d.Observations[0].PublishedDate)
		require.Equal(t, PublishedConvention, d.Observations[0].PublishedDateStatus)
		require.Equal(t, PublishedNotApplicable, d.Observations[1].PublishedDateStatus)
		require.Equal(t, "2025-01-06", *d.Observations[2].PublishedDate)
		require.Equal(t, PublishedUnknown, d.Observations[3].PublishedDateStatus)
		require.Equal(t, reasonNextMissing, *d.Observations[3].PublishedDateNote)
	})

	t.Run("auction_date", func(t *testing.T) {
		d := newPublicationDataset(t, "US", "20260801", "20260831", "event", Series{ID: "us.auctions.high-yield", Indicator: "treasury-auctions"})
		d.Events = []Event{{ID: "a", AuctionDate: "2026-08-11", IssueDate: "2026-08-15"}}
		d.Observations = []Observation{
			{SeriesID: "us.auctions.high-yield", EventID: "a", Period: "20260815", Value: num(4)},
			{SeriesID: "us.auctions.high-yield", EventID: "missing", Period: "20260815", Value: num(4)},
		}
		d.ResolvePublication()
		require.Equal(t, "2026-08-11", *d.Observations[0].PublishedDate)
		require.Equal(t, PublishedConvention, d.Observations[0].PublishedDateStatus)
		require.Equal(t, PublishedUnknown, d.Observations[1].PublishedDateStatus)
	})
}

// 对已解析的数据集（如反序列化后的导出结果）再次解析，推定日期不能升级为来源日期。
func TestResolvePublicationIdempotent(t *testing.T) {
	d := newPublicationDataset(t, "US", "20250101", "20250110", "daily", Series{ID: "us.effr.rate", Indicator: "effr"})
	d.Observations = []Observation{
		{SeriesID: "us.effr.rate", Period: "20250102", Value: num(4.33)},
		{SeriesID: "us.effr.rate", Period: "20250103", Value: num(4.33), PublishedDate: text("2025-01-06")},
	}
	d.ResolvePublication()
	first := append([]Observation(nil), d.Observations...)
	d.ResolvePublication()
	require.Equal(t, first, d.Observations)
	require.Equal(t, PublishedConvention, d.Observations[0].PublishedDateStatus)
	require.Equal(t, PublishedReported, d.Observations[1].PublishedDateStatus)
}

// 非农发布档案：第 N 次公布值取该期第 N 次发布日；当前可见修订值没有取数时间时无法判断是否已修订。
func TestPayrollReleaseArchivePolicy(t *testing.T) {
	d := newPublicationDataset(t, "US", "202601", "202601", "monthly",
		Series{ID: "us.payrolls.monthly_change_first_release", Indicator: "payrolls", Measure: "monthly_change_first_release"},
		Series{ID: "us.payrolls.monthly_change", Indicator: "payrolls", Measure: "monthly_change"})
	d.Observations = []Observation{
		{SeriesID: "us.payrolls.monthly_change_first_release", Period: "202601", Value: num(100)},
		{SeriesID: "us.payrolls.monthly_change", Period: "202601", Value: num(100)},
	}
	d.ResolvePublication()
	require.Contains(t, d.Series[0].PublicationBasis, "第 1 次公布值")
	require.Equal(t, PublishedReported, d.Observations[0].PublishedDateStatus)
	require.Equal(t, "2026-02-11", *d.Observations[0].PublishedDate)
	require.Equal(t, PublishedUnknown, d.Observations[1].PublishedDateStatus)
	require.Contains(t, *d.Observations[1].PublishedDateNote, "缺少取数时间")
}

// available_at 给出公布当日的可得时刻：来源时刻优先，惯例公布日用惯例发布时刻，只有日期时按当地当日结束计。
func TestResolvePublicationAvailableAt(t *testing.T) {
	newYork, err := time.LoadLocation("America/New_York")
	require.NoError(t, err)
	cst := time.FixedZone("CST", 8*3600)
	t.Run("convention_release_time", func(t *testing.T) {
		d := newPublicationDataset(t, "US", "20260309", "20260312", "daily", Series{ID: "us.effr.rate", Indicator: "effr"}, Series{ID: "us.treasury.10y.yield", Indicator: "treasury"})
		d.Observations = []Observation{
			{SeriesID: "us.effr.rate", Period: "20260309", Value: num(3.63)},
			{SeriesID: "us.effr.rate", Period: "20260310", Value: num(3.63)},
			{SeriesID: "us.treasury.10y.yield", Period: "20260310", Value: num(4.1)},
		}
		d.ResolvePublication()
		effr := d.Observations[0]
		require.Equal(t, AvailableReleaseTime, effr.AvailableAtBasis)
		require.True(t, effr.AvailableAt.Equal(time.Date(2026, 3, 10, 9, 0, 0, 0, newYork)), effr.AvailableAt.String())
		// 窗口最后一天公布日未知，也就没有可得时刻。
		require.Nil(t, d.Observations[1].AvailableAt)
		require.Empty(t, d.Observations[1].AvailableAtBasis)
		curve := d.Observations[2]
		require.True(t, curve.AvailableAt.Equal(time.Date(2026, 3, 10, 18, 0, 0, 0, newYork)))
	})
	t.Run("reported_date_only_and_time", func(t *testing.T) {
		published := time.Date(2026, 1, 28, 19, 0, 0, 0, time.UTC) // 美东 14:00
		d := newPublicationDataset(t, "CN", "202601", "202602", "monthly", Series{ID: "cn.m2.pbc-m2.yoy_percent", Indicator: "m2"})
		d.Observations = []Observation{
			{SeriesID: "cn.m2.pbc-m2.yoy_percent", Period: "202601", Value: num(9.0), PublishedDate: text("2026-02-13")},
			{SeriesID: "cn.m2.pbc-m2.yoy_percent", Period: "202602", Value: num(9.1), PublishedAt: &published},
			// published_date 与 published_at 的当地日期不一致时不信任时刻，只按日期保守计。
			{SeriesID: "cn.m2.pbc-m2.yoy_percent", Period: "202603", Value: num(9.2), PublishedDate: text("2026-04-14"), PublishedAt: &published},
		}
		d.ResolvePublication()
		dateOnly := d.Observations[0]
		require.Equal(t, AvailableEndOfDay, dateOnly.AvailableAtBasis)
		require.True(t, dateOnly.AvailableAt.Equal(time.Date(2026, 2, 13, 23, 59, 59, 0, cst)))
		withTime := d.Observations[1]
		require.Equal(t, AvailablePublishedAt, withTime.AvailableAtBasis)
		require.True(t, withTime.AvailableAt.Equal(published))
		require.Equal(t, "2026-01-29", *withTime.PublishedDate, "按发布机构所在时区换算日期")
		require.Equal(t, AvailableEndOfDay, d.Observations[2].AvailableAtBasis)
	})
	t.Run("unknown_has_no_available_at", func(t *testing.T) {
		// 早于发布日历收录范围的期次仍为未知。
		d := newPublicationDataset(t, "CN", "202201", "202201", "monthly", Series{ID: "cn.cpi.yoy_percent", Indicator: "cpi"})
		d.Observations = []Observation{{SeriesID: "cn.cpi.yoy_percent", Period: "202201", Value: num(0.5)}}
		d.ResolvePublication()
		require.Equal(t, PublishedUnknown, d.Observations[0].PublishedDateStatus)
		require.Nil(t, d.Observations[0].AvailableAt)
	})
}
