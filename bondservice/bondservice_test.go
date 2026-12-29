package bondservice

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/alwqx/sec/provider/bond"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func isolateHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return home
}

func fixture(entries ...string) string {
	body := `<feed xmlns="http://www.w3.org/2005/Atom">`
	for _, entry := range entries {
		body += entry
	}
	return body + `</feed>`
}

func entry(date string, tenYear float64, other string) string {
	return fmt.Sprintf(`<entry><content><m:properties xmlns:m="http://schemas.microsoft.com/ado/2007/08/dataservices/metadata" xmlns:d="http://schemas.microsoft.com/ado/2007/08/dataservices"><d:NEW_DATE>%sT00:00:00</d:NEW_DATE><d:BC_10YEAR>%.2f</d:BC_10YEAR>%s</m:properties></content></entry>`, date, tenYear, other)
}

func mockYear(year int, status int, body string) {
	gock.New("https://home.treasury.gov").
		Get("/resource-center/data-chart-center/interest-rates/pages/xml").
		MatchParam("field_tdr_date_value", fmt.Sprint(year)).
		Reply(status).BodyString(body)
}

// fixedNow 是美东 2026-05-08 中午，各测试只需要 2026 年的数据。
var fixedNow = time.Date(2026, 5, 8, 16, 0, 0, 0, time.UTC)

func TestCacheDir(t *testing.T) {
	home := isolateHome(t)
	require.Empty(t, Common{NoCache: true}.CacheDir(context.Background()))
	require.Equal(t, filepath.Join(home, ".sec", "cache", "bond"), Common{}.CacheDir(context.Background()))
}

func TestLatest(t *testing.T) {
	defer gock.Off()
	isolateHome(t)
	mockYear(2026, 200, fixture(entry("2026-04-20", 4.0, ""), entry("2026-05-06", 4.39, ""), entry("2026-05-07", 4.45, "")))
	item, err := Latest(context.Background(), Common{NoCache: true, Now: fixedNow})
	require.NoError(t, err)
	require.Equal(t, "2026-05-07", item.Date)
	// 前值来自窗口内前一交易日，窗口外的 04-20 不参与。
	require.InDelta(t, 4.39, item.YClose, 1e-9)
	require.InDelta(t, 0.06, item.Change, 1e-9)
	require.True(t, gock.IsDone())
}

func TestLatestEmpty(t *testing.T) {
	defer gock.Off()
	isolateHome(t)
	mockYear(2026, 200, fixture(entry("2026-04-20", 4.0, "")))
	item, err := Latest(context.Background(), Common{NoCache: true, Now: fixedNow})
	require.NoError(t, err)
	require.Nil(t, item)
}

func TestHistory(t *testing.T) {
	defer gock.Off()
	isolateHome(t)
	mockYear(2026, 200, fixture(entry("2026-05-01", 4.0, ""), entry("2026-05-04", 4.1, ""), entry("2026-05-05", 4.2, "")))
	items, err := History(context.Background(), HistoryQuery{Common: Common{NoCache: true}, Start: "2026-05-04", End: "2026-05-05"})
	require.NoError(t, err)
	require.Len(t, items, 2)
	require.Equal(t, "2026-05-04", items[0].Date)
	require.InDelta(t, 4.0, items[0].YClose, 1e-9)

	_, err = History(context.Background(), HistoryQuery{Common: Common{NoCache: true}, Start: "bad", End: "2026-05-05"})
	require.Error(t, err)
}

func TestYields(t *testing.T) {
	item := &bond.BondYieldItem{BC3Month: 0, BC10Year: 4.25, BC30Year: math.NaN(), MissingTenors: map[string]bool{"1m": true}}
	yields := Yields(item)
	require.Len(t, yields, len(Tenors))
	require.Nil(t, yields["1m"])
	require.Equal(t, 0.0, *yields["3m"])
	require.Equal(t, 4.25, *yields["10y"])
	require.Nil(t, yields["30y"])
}

func TestCurveValidation(t *testing.T) {
	for _, tc := range []struct{ begin, end, msg string }{
		{"bad", "", "开始日期格式无效，请使用 YYYY-MM-DD"},
		{"", "2026-02-30", "结束日期格式无效，请使用 YYYY-MM-DD"},
		{"2016-02-01", "2016-01-01", "开始日期不能晚于结束日期"},
		{"1989-01-01", "1990-01-01", "请选择 1990 年至美东今日之间的日期"},
		{"", "2026-05-09", "请选择 1990 年至美东今日之间的日期"},
		{"2000-01-01", "2006-01-01", "单次历史查询范围不能超过 5 年"},
	} {
		_, err := Curve(context.Background(), CurveQuery{Common: Common{NoCache: true, Now: fixedNow}, Begin: tc.begin, End: tc.end})
		require.ErrorIs(t, err, ErrInvalidQuery, tc)
		require.EqualError(t, err, tc.msg)
	}
}

func TestCurveCrossYearAndLatest(t *testing.T) {
	defer gock.Off()
	isolateHome(t)
	// 历史区间 2016-01 读取 2015、2016 两年，最新行情读取 2026 年；2017–2025 不请求。
	mockYear(2015, 200, fixture(entry("2015-12-31", 4.0, "")))
	mockYear(2016, 200, fixture(entry("2016-01-04", 4.03, `<d:BC_1MONTH m:null="true"/><d:BC_3MONTH>0.00</d:BC_3MONTH>`)))
	mockYear(2026, 200, fixture(entry("2026-05-07", 4.1, ""), entry("2026-05-08", 4.12, "")))
	result, err := Curve(context.Background(), CurveQuery{Common: Common{NoCache: true, Now: fixedNow}, Begin: "2016-01-01", End: "2016-01-05"})
	require.NoError(t, err)
	require.True(t, gock.IsDone())
	require.Equal(t, "2016-01-01", result.Begin)
	require.Equal(t, "2016-01-05", result.End)
	require.Len(t, result.Tenors, 11)
	require.Len(t, result.Results, 1)
	day := result.Results[0]
	require.InDelta(t, 4.0, *day.Previous10Y, 1e-9)
	require.InDelta(t, 3.0, *day.ChangeBP, 1e-8)
	require.Nil(t, day.Yields["1m"])
	require.Equal(t, 0.0, *day.Yields["3m"])
	require.Equal(t, "2026-05-08", result.Latest.Date)
	require.InDelta(t, 2.0, *result.Latest.ChangeBP, 1e-8)
}

func TestCurveDefaultsAndGap(t *testing.T) {
	defer gock.Off()
	isolateHome(t)
	// 2026-01-02 与前一条 2025-11-01 间隔超过 35 天，不计算日变动；默认区间为截至日前 30 天。
	mockYear(2025, 200, fixture(entry("2025-11-01", 4.0, "")))
	mockYear(2026, 200, fixture(entry("2026-01-02", 4.2, ""), entry("2026-04-20", 4.3, "")))
	now := time.Date(2026, 1, 20, 16, 0, 0, 0, time.UTC)
	result, err := Curve(context.Background(), CurveQuery{Common: Common{NoCache: true, Now: now}})
	require.NoError(t, err)
	require.Equal(t, "2025-12-21", result.Begin)
	require.Equal(t, "2026-01-20", result.End)
	require.Len(t, result.Results, 1)
	require.Nil(t, result.Results[0].ChangeBP)
	require.Nil(t, result.Results[0].Previous10Y)
	// 晚于美东今天的记录不出现在最新行情中。
	require.Equal(t, "2026-01-02", result.Latest.Date)
}

func TestCurveRejectsPartialYearFailure(t *testing.T) {
	defer gock.Off()
	isolateHome(t)
	mockYear(2015, 200, fixture(entry("2015-12-31", 4.0, "")))
	mockYear(2016, 500, "failed")
	mockYear(2026, 200, fixture(entry("2026-05-08", 4.12, "")))
	_, err := Curve(context.Background(), CurveQuery{Common: Common{NoCache: true, Now: fixedNow}, Begin: "2016-01-01", End: "2016-01-05"})
	require.Error(t, err)
	require.False(t, errors.Is(err, ErrInvalidQuery))
}
