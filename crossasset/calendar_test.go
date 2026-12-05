package crossasset

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func day(t *testing.T, m Market, date string) time.Time {
	t.Helper()
	d, err := m.Day(date)
	require.NoError(t, err)
	return d
}

func market(t *testing.T, id string) Market {
	t.Helper()
	m, err := FindMarket(id)
	require.NoError(t, err)
	return m
}

func TestNYSEHolidaysByRule(t *testing.T) {
	us := market(t, MarketUS)
	for _, date := range []string{
		"2026-01-01", "2026-01-19", "2026-02-16", "2026-04-03", // 元旦、马丁·路德·金日、总统日、耶稣受难日
		"2026-05-25", "2026-06-19", "2026-07-03", "2026-09-07", "2026-11-26", "2026-12-25", // 7 月 4 日是周六，提前到 7 月 3 日
		"2025-01-09", // 卡特国丧临时休市
		"2027-12-24", // 2027 年圣诞节是周六，提前到周五
	} {
		open, coverage := us.IsTradingDay(day(t, us, date))
		require.False(t, open, date)
		require.Equal(t, CoverageRule, coverage)
	}
	// 2022 年元旦是周六：纽交所不在 2021-12-31 补休。
	open, _ := us.IsTradingDay(day(t, us, "2021-12-31"))
	require.True(t, open)
	// 哥伦布日、退伍军人节股市照常交易。
	for _, date := range []string{"2026-10-12", "2026-11-11"} {
		open, _ := us.IsTradingDay(day(t, us, date))
		require.True(t, open, date)
	}
}

func TestFederalAndBondCalendars(t *testing.T) {
	fx := market(t, MarketUSFXNoon)
	bond := market(t, MarketUSBond)
	for _, date := range []string{"2026-10-12", "2026-11-11", "2026-01-19"} {
		open, _ := fx.IsTradingDay(day(t, fx, date))
		require.False(t, open, date)
		open, _ = bond.IsTradingDay(day(t, bond, date))
		require.False(t, open, date)
	}
	// 耶稣受难日美联储照常营业，债券市场休市。
	open, _ := fx.IsTradingDay(day(t, fx, "2026-04-03"))
	require.True(t, open)
	open, _ = bond.IsTradingDay(day(t, bond, "2026-04-03"))
	require.False(t, open)
	// 2026 年 7 月 4 日是周六：美联储前一周五照常营业。
	open, _ = fx.IsTradingDay(day(t, fx, "2026-07-03"))
	require.True(t, open)
}

func TestTableCalendarsAndFallback(t *testing.T) {
	cn := market(t, MarketCN)
	hk := market(t, MarketHK)
	sge := market(t, MarketSGE)
	// 2026 年春节：沪深 2 月 16 日至 23 日休市，24 日开市；上海金交所相同。
	require.Equal(t, "2026-02-24", cn.NextTradingDay(day(t, cn, "2026-02-13")).Format(time.DateOnly))
	require.Equal(t, "2026-02-24", sge.NextTradingDay(day(t, sge, "2026-02-13")).Format(time.DateOnly))
	// 港股 2026 年农历新年 2 月 17 日至 19 日休市，16 日、20 日开市。
	open, coverage := hk.IsTradingDay(day(t, hk, "2026-02-16"))
	require.True(t, open)
	require.Equal(t, CoverageTable, coverage)
	require.Equal(t, "2026-02-20", hk.NextTradingDay(day(t, hk, "2026-02-16")).Format(time.DateOnly))
	// 国庆：沪深休市，港股只休 10 月 1 日。
	open, _ = cn.IsTradingDay(day(t, cn, "2026-10-05"))
	require.False(t, open)
	open, _ = hk.IsTradingDay(day(t, hk, "2026-10-05"))
	require.True(t, open)
	// 调休上班的周末不开市。
	open, _ = cn.IsTradingDay(day(t, cn, "2026-02-28"))
	require.False(t, open)
	// 表外年份只按周末判断，并标记覆盖方式。
	open, coverage = cn.IsTradingDay(day(t, cn, "2023-10-02"))
	require.True(t, open)
	require.Equal(t, CoverageWeekday, coverage)
	require.Equal(t, []int{2024, 2025, 2026}, TableYears(MarketCN))
}

func TestEffectiveAcrossTimeZones(t *testing.T) {
	cn := market(t, MarketCN)
	us := market(t, MarketUS)
	cases := []struct {
		name      string
		at        time.Time
		m         Market
		session   string
		effective string
	}{
		// 美东 8:30（夏令时）是北京时间 20:30，晚于 A 股收盘，下一 A 股交易日生效；对美股是盘前，当日生效。
		{"us_release_dst_cn", time.Date(2026, 3, 11, 8, 30, 0, 0, newYork), cn, SessionAfterClose, "2026-03-12"},
		{"us_release_dst_us", time.Date(2026, 3, 11, 8, 30, 0, 0, newYork), us, SessionPreOpen, "2026-03-11"},
		// 冬令时同理（北京时间 21:30）。
		{"us_release_winter_cn", time.Date(2026, 1, 13, 8, 30, 0, 0, newYork), cn, SessionAfterClose, "2026-01-14"},
		// 美联储 14:00 声明是北京时间次日 3:00，A 股盘前，次日生效。
		{"fomc_cn", time.Date(2026, 1, 28, 14, 0, 0, 0, newYork), cn, SessionPreOpen, "2026-01-29"},
		// 国家统计局北京时间周一 10:00 发布，美东还是周日晚上：非交易日，周一美股收盘前可用。
		{"nbs_us_sunday", time.Date(2026, 3, 16, 10, 0, 0, 0, shanghai), us, SessionNonTradingDay, "2026-03-16"},
		// 北京时间 10:00 对 A 股是盘中，当日收盘前可用。
		{"nbs_cn_intraday", time.Date(2026, 3, 16, 10, 0, 0, 0, shanghai), cn, SessionIntraday, "2026-03-16"},
		// 恰好在收盘时刻公开视为来不及使用。
		{"exact_close", time.Date(2026, 3, 16, 15, 0, 0, 0, shanghai), cn, SessionAfterClose, "2026-03-17"},
		// 春节前最后一个交易日收盘后公开，节后第一个交易日生效。
		{"spring_festival", time.Date(2026, 2, 13, 23, 59, 59, 0, shanghai), cn, SessionAfterClose, "2026-02-24"},
		// 耶稣受难日前一天收盘后公开，下周一生效。
		{"good_friday", time.Date(2026, 4, 2, 18, 0, 0, 0, newYork), us, SessionAfterClose, "2026-04-06"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			session, effective := c.m.Effective(c.at)
			require.Equal(t, c.session, session)
			require.Equal(t, c.effective, effective.Format(time.DateOnly))
		})
	}
}
