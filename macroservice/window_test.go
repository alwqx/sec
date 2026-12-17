package macroservice

import (
	"testing"
	"time"

	"github.com/alwqx/sec/keqiang"
	"github.com/alwqx/sec/provider/cnexchange"
	"github.com/alwqx/sec/provider/fred"
	"github.com/stretchr/testify/require"
)

// 各指标默认窗口与覆盖起点的单测，原先位于 cmd/macro 各命令测试中，随窗口逻辑迁入服务层。

func TestCNWindows(t *testing.T) {
	// 财政：北京时间已到 2026 年 1 月，截至 202512；截至月份即起点时不早于 201501。
	begin, end, err := cstMonths("", "", time.Date(2025, 12, 31, 16, 0, 0, 0, time.UTC), "201501")
	require.NoError(t, err)
	require.Equal(t, []string{"202501", "202512"}, []string{begin, end})
	begin, end, err = cstMonths("", "201502", time.Now(), "201501")
	require.NoError(t, err)
	require.Equal(t, []string{"201501", "201502"}, []string{begin, end})

	// 商务部贸易：按北京时间取上个月。
	begin, end, err = cnTradeMonths("", "", time.Date(2026, 1, 1, 2, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.Equal(t, []string{"202501", "202512"}, []string{begin, end})

	// 住户存款：北京时间跨月边界。
	for _, test := range []struct {
		now time.Time
		end string
	}{
		{time.Date(2026, 1, 31, 0, 0, 0, 0, time.UTC), "202512"},
		{time.Date(2025, 12, 31, 16, 0, 0, 0, time.UTC), "202512"},
		{time.Date(2025, 12, 31, 15, 59, 59, 0, time.UTC), "202511"},
	} {
		_, end, err := depositMonths(Common{Now: test.now})
		require.NoError(t, err)
		require.Equal(t, test.end, end)
	}
	begin, end, err = depositMonths(Common{End: "202101"})
	require.NoError(t, err)
	require.Equal(t, []string{"202101", "202101"}, []string{begin, end})

	// GDP：UTC3月31日晚已是北京时间4月1日，应使用刚结束的一季度。
	begin, end, err = cnGDPQuarters(Common{Now: time.Date(2026, 3, 31, 18, 0, 0, 0, time.UTC)})
	require.NoError(t, err)
	require.Equal(t, []string{"2024Q2", "2026Q1"}, []string{begin, end})
	begin, end, err = cnGDPQuarters(Common{End: "1992Q2"})
	require.NoError(t, err)
	require.Equal(t, []string{"1992Q1", "1992Q2"}, []string{begin, end})

	// 居民收支：北京时间季度边界，默认起点不早于2013Q1。
	for _, test := range []struct {
		now time.Time
		end string
	}{
		{time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), "2025Q4"},
		{time.Date(2025, 12, 31, 16, 0, 0, 0, time.UTC), "2025Q4"},
		{time.Date(2025, 12, 31, 15, 59, 59, 0, time.UTC), "2025Q3"},
	} {
		begin, end, err := householdQuarters(Common{Now: test.now})
		require.NoError(t, err)
		require.Equal(t, test.end, end)
		require.NotEmpty(t, begin)
	}
	begin, end, err = householdQuarters(Common{End: "2013Q1"})
	require.NoError(t, err)
	require.Equal(t, []string{"2013Q1", "2013Q1"}, []string{begin, end})

	// 克强指数：默认从最早可算月份起；北京时间已到 1 月 1 日，上个月是 12 月。
	begin, end, err = keqiangMonths("", "", time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.Equal(t, []string{keqiang.EarliestMonth, "202611"}, []string{begin, end})
	begin, end, err = keqiangMonths("", "", time.Date(2026, 12, 31, 17, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.Equal(t, []string{"202101", "202612"}, []string{begin, end})

	// 中债国债：北京时间今天，默认往前29天，不早于20060301。
	begin, end, err = cnTreasuryDates("", "", time.Date(2025, 1, 1, 20, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.Equal(t, []string{"20241204", "20250102"}, []string{begin, end})
	begin, end, err = cnTreasuryDates("", "20060307", time.Now())
	require.NoError(t, err)
	require.Equal(t, []string{"20060301", "20060307"}, []string{begin, end})
}

func TestMarketCapGDPWindows(t *testing.T) {
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.FixedZone("CST", 8*60*60))
	begin, end, err := marketCapGDPMonths("", "", now)
	require.NoError(t, err)
	require.Equal(t, []string{"202512", "202611"}, []string{begin, end})
	begin, _, err = marketCapGDPMonths("", "200805", now)
	require.NoError(t, err)
	require.Equal(t, cnexchange.EarliestMonth, begin, "默认开始月份不早于最早可得月份")
	for _, args := range [][2]string{{"", "202612"}, {"200712", ""}, {"202611", "202610"}} {
		_, _, err := marketCapGDPMonths(args[0], args[1], now)
		require.Error(t, err, "%v", args)
	}

	begin, end, err = marketCapGDPQuarters("", "", now)
	require.NoError(t, err)
	require.Equal(t, []string{"2024Q4", "2026Q3"}, []string{begin, end})
	begin, _, err = marketCapGDPQuarters("", "1948Q1", now)
	require.NoError(t, err)
	require.Equal(t, "1947Q4", begin)
	for _, args := range [][2]string{{"", "2026Q4"}, {"1947Q3", "1948Q1"}, {"2026Q2", "2026Q1"}, {"", "2026-3"}} {
		_, _, err := marketCapGDPQuarters(args[0], args[1], now)
		require.Error(t, err, "%v", args)
	}
}

func TestUSMonthWindows(t *testing.T) {
	begin, end, err := usMonths("", "", time.Date(2026, 1, 1, 0, 30, 0, 0, time.UTC), "191301")
	require.NoError(t, err)
	require.Equal(t, []string{"202501", "202512"}, []string{begin, end})
	begin, end, err = usMonths("", "", time.Date(2026, 10, 28, 0, 0, 0, 0, time.UTC), "195901")
	require.NoError(t, err)
	require.Equal(t, []string{"202510", "202609"}, []string{begin, end})
	// 截至月份就是系列起点时，默认开始月份截断到起点。
	for _, earliest := range []string{"191301", "193901", "194701", "194801", "195901", "196001", "198010", "199201", "199202", "200603", "200701"} {
		begin, end, err := usMonths("", earliest, time.Now(), earliest)
		require.NoError(t, err)
		require.Equal(t, []string{earliest, earliest}, []string{begin, end})
	}
	for _, test := range []struct{ indicator, sector, start string }{
		{"industrial-production", "total", "191901"},
		{"industrial-production", "manufacturing", "197201"},
		{"capacity-utilization", "total", "196701"},
		{"capacity-utilization", "manufacturing", "197201"},
	} {
		start, err := (&fred.ProductionRequest{Indicator: test.indicator, Sector: test.sector}).EarliestMonth()
		require.NoError(t, err)
		begin, end, err := usMonths("", test.start, time.Now(), start)
		require.NoError(t, err)
		require.Equal(t, []string{test.start, test.start}, []string{begin, end})
	}
}

func TestUSQuarterWindows(t *testing.T) {
	newYear := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	// 洛杉矶仍是 2025-12-31，但 UTC 已是 2026 年，截至季度按 UTC 取 2025Q4。
	pst := time.Date(2025, 12, 31, 20, 0, 0, 0, time.FixedZone("PST", -8*3600))
	validators := map[string]struct {
		earliest string
		validate func(begin, end string) error
	}{
		"profit": {"1947Q1", func(b, e string) error {
			return (&fred.EnterpriseRequest{Begin: b, End: e, Metric: "profit"}).Validate()
		}},
		"standards": {"1990Q2", func(b, e string) error {
			return (&fred.CreditRequest{Begin: b, End: e, Metric: "standards"}).Validate()
		}},
		"debt-service": {"2005Q1", func(b, e string) error {
			return (&fred.CreditRequest{Begin: b, End: e, Metric: "debt-service"}).Validate()
		}},
		"house-price": {"1975Q1", func(b, e string) error { return (&fred.HousePriceRequest{Begin: b, End: e}).Validate() }},
		"equipment-real": {"2007Q1", func(b, e string) error {
			return (&fred.EquipmentInvestmentRequest{Begin: b, End: e, PriceBasis: "real"}).Validate()
		}},
		"equipment-nominal": {"1947Q1", func(b, e string) error {
			return (&fred.EquipmentInvestmentRequest{Begin: b, End: e, PriceBasis: "nominal"}).Validate()
		}},
		"real-trade": {"1947Q1", func(b, e string) error { return (&fred.RealTradeRequest{Begin: b, End: e}).Validate() }},
	}
	for name, v := range validators {
		t.Run(name, func(t *testing.T) {
			begin, end, err := quarters("", "", newYear.UTC(), v.earliest, v.validate)
			require.NoError(t, err)
			if v.earliest < "2024Q1" {
				require.Equal(t, "2024Q1", begin)
			}
			require.Equal(t, "2025Q4", end)
			_, end, err = quarters("", "", pst.UTC(), v.earliest, v.validate)
			require.NoError(t, err)
			require.Equal(t, "2025Q4", end)
			begin, end, err = quarters("", v.earliest, time.Now().UTC(), v.earliest, v.validate)
			require.NoError(t, err)
			require.Equal(t, []string{v.earliest, v.earliest}, []string{begin, end})
		})
	}
}

func TestUSDayWindows(t *testing.T) {
	// UTC+14 已是 1 月 1 日，UTC 仍是 12 月 31 日。
	kiribati := time.Date(2026, 1, 1, 0, 1, 0, 0, time.FixedZone("UTC+14", 14*3600))
	for _, earliest := range []string{"20000703", "20081216"} {
		begin, end, err := usDays("", "", kiribati, earliest)
		require.NoError(t, err)
		require.Equal(t, []string{"20251202", "20251231"}, []string{begin, end})
		begin, end, err = usDays("", earliest, time.Now(), earliest)
		require.NoError(t, err)
		require.Equal(t, []string{earliest, earliest}, []string{begin, end})
	}

	// 周度：截至日期前最近12个周六，不早于19670107。
	begin, end, err := usWeeks("", "", time.Date(2026, 1, 4, 0, 1, 0, 0, time.FixedZone("UTC+14", 14*60*60)))
	require.NoError(t, err)
	require.Equal(t, []string{"20251018", "20260103"}, []string{begin, end})
	begin, end, err = usWeeks("", "19670107", time.Now())
	require.NoError(t, err)
	require.Equal(t, []string{"19670107", "19670107"}, []string{begin, end})

	// 美债收益率曲线。
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	begin, end, err = usTreasuryDates("", "", now)
	require.NoError(t, err)
	require.Equal(t, []string{"20261003", "20261101"}, []string{begin, end})
	begin, _, err = usTreasuryDates("", "19900110", now)
	require.NoError(t, err)
	require.Equal(t, USTreasuryCoverageStart, begin, "默认起点不早于覆盖起点")
	for _, test := range []struct{ begin, end, message string }{
		{"", "2026-01-01", "无效截至日期"},
		{"", "19891231", "支持自19900102起"},
		{"20260230", "20260301", "无效开始日期"},
		{"20260102", "20260101", "不能晚于截至日期"},
		{"19891231", "20260101", "支持自19900102起"},
		{"20261101", "20261102", "不能晚于UTC今天"},
	} {
		_, _, err := usTreasuryDates(test.begin, test.end, now)
		require.ErrorContains(t, err, test.message)
	}
}
