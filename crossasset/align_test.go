package crossasset

import (
	"strings"
	"testing"
	"time"

	"github.com/alwqx/sec/provider/macrodata"
	"github.com/stretchr/testify/require"
)

func ptr[T any](v T) *T { return &v }

func obs(series, period string, value float64, status string, published string, at time.Time, basis string) macrodata.Observation {
	o := macrodata.Observation{SeriesID: series, Period: period, Value: ptr(value), PublishedDateStatus: status, DataVersion: "current_visible_revision"}
	if published != "" {
		o.PublishedDate = ptr(published)
	}
	if !at.IsZero() {
		utc := at.UTC()
		o.AvailableAt, o.AvailableAtBasis = &utc, basis
	}
	return o
}

func points(values map[string]float64) []Point {
	out := []Point{}
	for date, value := range values {
		out = append(out, Point{Date: date, Value: value})
	}
	return out
}

func cellValue(t *testing.T, row Row, macroID string) *MacroCell {
	t.Helper()
	for i := range row.Macros {
		if row.Macros[i].MacroID == macroID {
			return &row.Macros[i]
		}
	}
	t.Fatalf("行 %s 没有宏观列 %s", row.Date, macroID)
	return nil
}

func rowByDate(t *testing.T, result *Result, date string) Row {
	t.Helper()
	for _, row := range result.Rows {
		if row.Date == date {
			return row
		}
	}
	t.Fatalf("没有 %s 行", date)
	return Row{}
}

// 月度数据按公布日（而不是所属期）对齐：1 月 M2 在 2 月 13 日（春节前最后一个交易日）公布、只有日期，
// 保守按当日结束计，节后 2 月 24 日才生效；2 月 13 日这一行仍是 12 月的值。
func TestAlignMonthlyByPublishedDate(t *testing.T) {
	series := macrodata.Series{ID: "cn.m2.yoy_percent", Unit: "percent", Frequency: "monthly", PublicationBasis: "取人民银行发布日期"}
	m := MacroSeries{ID: "cn/money:cn.m2.yoy_percent", Region: "cn", Command: "money", Series: series, Observations: []macrodata.Observation{
		obs(series.ID, "202512", 8.5, macrodata.PublishedReported, "2026-01-14", time.Date(2026, 1, 14, 23, 59, 59, 0, shanghai), macrodata.AvailableEndOfDay),
		obs(series.ID, "202601", 9.0, macrodata.PublishedReported, "2026-02-13", time.Date(2026, 2, 13, 23, 59, 59, 0, shanghai), macrodata.AvailableEndOfDay),
	}}
	stock := Asset{ID: "SH600519", Market: MarketCN, Kind: "stock", Points: points(map[string]float64{"2026-02-12": 1500, "2026-02-13": 1510, "2026-02-24": 1520})}
	result, err := Align(Request{Begin: "2026-02-12", End: "2026-02-24", Assets: []Asset{stock}, Macros: []MacroSeries{m}})
	require.NoError(t, err)
	require.Len(t, result.Rows, 3)
	cell := cellValue(t, rowByDate(t, result, "2026-02-13"), m.ID)
	require.Equal(t, "202512", cell.Period)
	require.Equal(t, 8.5, *cell.Value)
	cell = cellValue(t, rowByDate(t, result, "2026-02-24"), m.ID)
	require.Equal(t, "202601", cell.Period)
	require.Equal(t, "2026-02-13", cell.PublishedDate)
	require.Equal(t, "2026-02-24", cell.EffectiveDate)
	release := result.Macros[0].Releases[1]
	require.Equal(t, SessionAfterClose, release.Session)
	require.Equal(t, "2026-02-24", release.EffectiveDate)
}

// 季度数据：2025Q4 GDP 北京时间 1 月 19 日 10:00 公布，A 股盘中可用，当日生效；按所属期对齐会提前到 12 月 31 日。
// 同一观测对美股锚是美东 1 月 18 日（周日）晚上，美股 1 月 19 日休市（马丁·路德·金日），1 月 20 日生效。
func TestAlignQuarterlyAcrossMarkets(t *testing.T) {
	series := macrodata.Series{ID: "cn.gdp.yoy_percent", Unit: "percent", Frequency: "quarterly"}
	m := MacroSeries{ID: "cn/gdp", Series: series, Observations: []macrodata.Observation{
		obs(series.ID, "2025Q3", 4.8, macrodata.PublishedReported, "2025-10-20", time.Date(2025, 10, 20, 10, 0, 0, 0, shanghai), macrodata.AvailablePublishedAt),
		obs(series.ID, "2025Q4", 4.5, macrodata.PublishedReported, "2026-01-19", time.Date(2026, 1, 19, 10, 0, 0, 0, shanghai), macrodata.AvailablePublishedAt),
	}}
	cnStock := Asset{ID: "SH510300", Market: MarketCN, Points: points(map[string]float64{"2025-12-31": 4.6, "2026-01-16": 4.7, "2026-01-19": 4.8})}
	result, err := Align(Request{Begin: "2025-12-31", End: "2026-01-19", Assets: []Asset{cnStock}, Macros: []MacroSeries{m}})
	require.NoError(t, err)
	require.Equal(t, "2025Q3", cellValue(t, rowByDate(t, result, "2025-12-31"), m.ID).Period)
	require.Equal(t, "2025Q3", cellValue(t, rowByDate(t, result, "2026-01-16"), m.ID).Period)
	require.Equal(t, "2025Q4", cellValue(t, rowByDate(t, result, "2026-01-19"), m.ID).Period)
	require.Equal(t, SessionIntraday, result.Macros[0].Releases[1].Session)

	usStock := Asset{ID: "AAPL", Market: MarketUS, Points: points(map[string]float64{"2026-01-16": 250, "2026-01-20": 252})}
	result, err = Align(Request{Begin: "2026-01-16", End: "2026-01-20", Assets: []Asset{usStock}, Macros: []MacroSeries{m}})
	require.NoError(t, err)
	release := result.Macros[0].Releases[1]
	require.Equal(t, SessionNonTradingDay, release.Session)
	require.Equal(t, "2026-01-20", release.EffectiveDate)
	require.Equal(t, "2025Q4", cellValue(t, rowByDate(t, result, "2026-01-20"), m.ID).Period)
}

// 跨时区资产对齐：A 股锚北京时间 15:00；纽约 12:00 汇率是北京时间次日 0:00，当日行只能取前一天的定盘；
// 美股收盘是北京时间次日清晨，同样取前一交易日；美股假日（感恩节）时延用更早一天并给出 lag_days。
func TestAlignAssetsAcrossTimeZonesAndHolidays(t *testing.T) {
	anchor := Asset{ID: "SH600519", Market: MarketCN, Points: points(map[string]float64{"2026-03-10": 1, "2026-03-11": 2, "2026-11-27": 3})}
	fx := Asset{ID: "USD/CNY", Market: MarketUSFXNoon, Points: points(map[string]float64{"2026-03-09": 7.10, "2026-03-10": 7.11, "2026-03-11": 7.12})}
	us := Asset{ID: "SPY", Market: MarketUS, Points: points(map[string]float64{"2026-03-10": 600, "2026-03-11": 601, "2026-11-25": 650, "2026-11-27": 651})}
	gold := Asset{ID: "Au99.99", Market: MarketSGE, Points: points(map[string]float64{"2026-03-10": 700, "2026-03-11": 701})}
	result, err := Align(Request{Begin: "2026-03-01", End: "2026-11-30", Assets: []Asset{anchor, fx, us, gold}})
	require.NoError(t, err)
	row := rowByDate(t, result, "2026-03-11")
	require.Equal(t, "2026-03-10", row.Assets[1].Date, "纽约 12:00 定盘晚于 A 股收盘")
	require.Equal(t, 7.11, *row.Assets[1].Value)
	require.Equal(t, "2026-03-10", row.Assets[2].Date)
	// 上海金交所日盘 15:30 收盘，晚于 A 股 15:00 收盘：当日行取前一日。
	require.Equal(t, "2026-03-10", row.Assets[3].Date)
	require.Equal(t, 1, row.Assets[3].Lag)
	row = rowByDate(t, result, "2026-11-27")
	require.Equal(t, "2026-11-25", row.Assets[2].Date, "感恩节美股休市")
	require.Equal(t, 2, row.Assets[2].Lag)
	// 第一行之前没有汇率以外的观测时为 null，不以 0 填充。
	row = rowByDate(t, result, "2026-03-10")
	require.Nil(t, row.Assets[2].Value)
	require.Equal(t, 0, len(result.Macros))
}

// 公布日未知的观测不参与对齐并写明原因；修订值标注 point_in_time=false，初步值、修订标记原样传出。
func TestAlignUnknownPublicationAndRevisionLabels(t *testing.T) {
	cpi := macrodata.Series{ID: "us.cpi.nsa.yoy_percent", Unit: "percent", Frequency: "monthly"}
	unknown := obs(cpi.ID, "202601", 2.9, macrodata.PublishedUnknown, "", time.Time{}, "")
	unknown.PublishedDateNote = ptr("BLS Public Data API 只返回当前可见修订值，不返回逐期发布日期")
	effr := macrodata.Series{ID: "us.effr.rate", Unit: "percent", Frequency: "daily"}
	prelim := obs(effr.ID, "20260310", 3.63, macrodata.PublishedConvention, "2026-03-11", time.Date(2026, 3, 11, 9, 0, 0, 0, newYork), macrodata.AvailableReleaseTime)
	prelim.Preliminary = ptr(true)
	prelim.RevisionIndicator = "R"
	noTime := obs(effr.ID, "20260311", 3.64, macrodata.PublishedReported, "2026-03-12", time.Time{}, "")
	anchor := Asset{ID: "SPY", Market: MarketUS, Points: points(map[string]float64{"2026-03-10": 1, "2026-03-11": 2, "2026-03-12": 3})}
	result, err := Align(Request{Begin: "2026-03-10", End: "2026-03-12", Assets: []Asset{anchor}, Macros: []MacroSeries{
		{ID: "us/cpi", Series: cpi, Observations: []macrodata.Observation{unknown}},
		{ID: "us/effr", Series: effr, Observations: []macrodata.Observation{prelim, noTime}},
	}})
	require.NoError(t, err)
	info := result.Macros[0]
	require.Equal(t, 0, info.AlignedCount)
	require.Equal(t, 1, info.ExcludedCount)
	require.False(t, info.Releases[0].Aligned)
	require.Contains(t, info.Releases[0].ExcludedReason, "公布日未知")
	require.Contains(t, info.Releases[0].ExcludedReason, "BLS")
	for _, row := range result.Rows {
		require.Nil(t, cellValue(t, row, "us/cpi").Value)
	}
	require.True(t, containsNote(result.Notes, "us/cpi 的观测全部没有可靠公布日"))

	effrInfo := result.Macros[1]
	require.False(t, effrInfo.PointInTime)
	require.Equal(t, RevisionNote, effrInfo.RevisionNote)
	require.True(t, containsNote(result.Notes, "point-in-time"))
	require.Equal(t, 1, effrInfo.AlignedCount)
	require.Contains(t, effrInfo.Releases[1].ExcludedReason, "available_at")
	release := effrInfo.Releases[0]
	require.True(t, release.Preliminary)
	require.Equal(t, "R", release.RevisionIndicator)
	require.Equal(t, "current_visible_revision", release.DataVersion)
	require.Equal(t, SessionPreOpen, release.Session)
	require.Nil(t, cellValue(t, rowByDate(t, result, "2026-03-10"), "us/effr").Value)
	cell := cellValue(t, rowByDate(t, result, "2026-03-11"), "us/effr")
	require.Equal(t, "20260310", cell.Period)
	require.True(t, cell.Preliminary)
}

func TestAlignValidatesRequest(t *testing.T) {
	_, err := Align(Request{Begin: "2026-01-01", End: "2026-01-02"})
	require.Error(t, err)
	_, err = Align(Request{Begin: "2026-01-02", End: "2026-01-01", Assets: []Asset{{ID: "a", Market: MarketCN}}})
	require.Error(t, err)
	_, err = Align(Request{Begin: "2026-01-01", End: "2026-01-02", Assets: []Asset{{ID: "a", Market: "xx"}}})
	require.Error(t, err)
	_, err = Align(Request{Begin: "2026-01-01", End: "2026-01-02", Assets: []Asset{{ID: "a", Market: MarketCN}, {ID: "a", Market: MarketUS}}})
	require.Error(t, err)
	// 表外年份给出提示。
	result, err := Align(Request{Begin: "2023-06-01", End: "2023-06-02", Assets: []Asset{{ID: "a", Market: MarketCN}}})
	require.NoError(t, err)
	require.Equal(t, []int{2023}, result.Markets[0].FallbackYears)
	require.True(t, containsNote(result.Notes, "2023 年不在休市安排表内"))
}

func containsNote(notes []string, part string) bool {
	for _, note := range notes {
		if strings.Contains(note, part) {
			return true
		}
	}
	return false
}

// 同一所属期多条数值（多个事件或适用范围）不能给出唯一单元格值，直接报错。
func TestAlignRejectsAmbiguousSeries(t *testing.T) {
	series := macrodata.Series{ID: "cn.rrr.change", Unit: "percentage_points", Frequency: "event"}
	at := time.Date(2025, 5, 7, 9, 0, 0, 0, shanghai)
	m := MacroSeries{ID: "cn/rrr", Series: series, Observations: []macrodata.Observation{
		obs(series.ID, "20250515", -0.5, macrodata.PublishedReported, "2025-05-07", at, macrodata.AvailablePublishedAt),
		obs(series.ID, "20250515", -5, macrodata.PublishedReported, "2025-05-07", at, macrodata.AvailablePublishedAt),
	}}
	_, err := Align(Request{Begin: "2025-05-07", End: "2025-05-08", Assets: []Asset{{ID: "a", Market: MarketCN}}, Macros: []MacroSeries{m}})
	require.ErrorIs(t, err, ErrAmbiguousSeries)
}

// 盘中尚未收盘的当日 K 线不当作收盘价；取已公开的最新所属期，旧期取自更晚文档时不退回旧期。
func TestAlignDropsUnfinishedBarsAndPrefersLatestPeriod(t *testing.T) {
	series := macrodata.Series{ID: "cn.m2.yoy_percent", Unit: "percent", Frequency: "monthly"}
	m := MacroSeries{ID: "cn/money", Series: series, Observations: []macrodata.Observation{
		obs(series.ID, "202601", 9.0, macrodata.PublishedReported, "2026-03-05", time.Date(2026, 3, 5, 23, 59, 59, 0, shanghai), macrodata.AvailableEndOfDay),
		obs(series.ID, "202602", 9.2, macrodata.PublishedReported, "2026-03-03", time.Date(2026, 3, 3, 23, 59, 59, 0, shanghai), macrodata.AvailableEndOfDay),
	}}
	anchor := Asset{ID: "SH600519", Market: MarketCN, Points: points(map[string]float64{"2026-03-09": 1, "2026-03-10": 2})}
	now := time.Date(2026, 3, 10, 11, 0, 0, 0, shanghai) // 3 月 10 日盘中
	result, err := Align(Request{Begin: "2026-03-09", End: "2026-03-10", Assets: []Asset{anchor}, Macros: []MacroSeries{m}, Now: now})
	require.NoError(t, err)
	require.Len(t, result.Rows, 1)
	require.Equal(t, "2026-03-09", result.Rows[0].Date)
	require.True(t, containsNote(result.Notes, "尚未到"))
	require.Equal(t, "202602", cellValue(t, result.Rows[0], "cn/money").Period)
}

// 区间内公布、生效日跨到表外年份时提示该年份只按周末判断。
func TestAlignFallbackYearForSpilloverEffectiveDate(t *testing.T) {
	series := macrodata.Series{ID: "us.effr.rate", Unit: "percent", Frequency: "daily"}
	m := MacroSeries{ID: "us/effr", Series: series, Observations: []macrodata.Observation{
		obs(series.ID, "20261230", 3.6, macrodata.PublishedConvention, "2026-12-31", time.Date(2026, 12, 31, 9, 0, 0, 0, newYork), macrodata.AvailableReleaseTime),
	}}
	anchor := Asset{ID: "SH600519", Market: MarketCN, Points: points(map[string]float64{"2026-12-31": 1})}
	result, err := Align(Request{Begin: "2026-12-31", End: "2026-12-31", Assets: []Asset{anchor}, Macros: []MacroSeries{m}})
	require.NoError(t, err)
	require.Equal(t, "2027-01-01", result.Macros[0].Releases[0].EffectiveDate)
	require.Equal(t, []int{2027}, result.Markets[0].FallbackYears)
}

// 历史区间：结束日之后才公开的事件不列入公布记录、不计数，也不带出区间外的表外年份。
func TestAlignTrimsReleasesAfterEnd(t *testing.T) {
	series := macrodata.Series{ID: "us.target-rate.lower", Unit: "percent", Frequency: "event"}
	m := MacroSeries{ID: "us/target-rate", Series: series, Observations: []macrodata.Observation{
		obs(series.ID, "20200316", 0, macrodata.PublishedReported, "2020-03-15", time.Date(2020, 3, 15, 17, 0, 0, 0, newYork), macrodata.AvailablePublishedAt),
		obs(series.ID, "20220317", 0.25, macrodata.PublishedReported, "2022-03-16", time.Date(2022, 3, 16, 14, 0, 0, 0, newYork), macrodata.AvailablePublishedAt),
		obs(series.ID, "20230727", 5.25, macrodata.PublishedReported, "2023-07-26", time.Date(2023, 7, 26, 14, 0, 0, 0, newYork), macrodata.AvailablePublishedAt),
		obs(series.ID, "20230901", 5.5, macrodata.PublishedUnknown, "", time.Time{}, ""),
	}}
	anchor := Asset{ID: "Au99.99", Market: MarketSGE, Points: points(map[string]float64{"2022-03-01": 1, "2022-03-10": 2})}
	result, err := Align(Request{Begin: "2022-03-01", End: "2022-03-10", Assets: []Asset{anchor}, Macros: []MacroSeries{m}})
	require.NoError(t, err)
	info := result.Macros[0]
	require.Len(t, info.Releases, 1)
	require.Equal(t, "20200316", info.Releases[0].Period)
	require.Equal(t, 1, info.AlignedCount)
	require.Equal(t, 0, info.ExcludedCount)
	require.Equal(t, []int{2022}, result.Markets[0].FallbackYears, "只有区间内的年份，不带出 2023")
	require.Equal(t, 0.0, *cellValue(t, result.Rows[1], m.ID).Value)
}
