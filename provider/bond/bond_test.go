package bond

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func TestParseMissingAndZeroYields(t *testing.T) {
	data := []byte(`<feed xmlns="http://www.w3.org/2005/Atom"><entry><content><m:properties xmlns:m="http://schemas.microsoft.com/ado/2007/08/dataservices/metadata" xmlns:d="http://schemas.microsoft.com/ado/2007/08/dataservices"><d:NEW_DATE>2026-01-02T00:00:00</d:NEW_DATE><d:BC_1MONTH m:null="true"/><d:BC_3MONTH>0.00</d:BC_3MONTH><d:BC_6MONTH></d:BC_6MONTH><d:BC_10YEAR>4.25</d:BC_10YEAR></m:properties></content></entry></feed>`)
	items, err := parseAtomFeed(data)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.True(t, items[0].MissingTenors["1m"])
	require.True(t, items[0].MissingTenors["6m"])
	require.True(t, items[0].MissingTenors["30y"])
	require.False(t, items[0].MissingTenors["3m"])
	require.Equal(t, 0.0, items[0].BC3Month)
	require.False(t, items[0].MissingTenors["10y"])
	require.Equal(t, 4.25, items[0].BC10Year)
}

func TestParseFeedStrictOnlyAffectsStrictCallers(t *testing.T) {
	data := []byte(`<feed xmlns="http://www.w3.org/2005/Atom"><entry><content><m:properties xmlns:m="m" xmlns:d="d"><d:NEW_DATE>2026-01-02T00:00:00</d:NEW_DATE><d:BC_10YEAR>N/A</d:BC_10YEAR></m:properties></content></entry><entry><content><m:properties xmlns:m="m" xmlns:d="d"><d:NEW_DATE>bad</d:NEW_DATE></m:properties></content></entry></feed>`)
	items, err := parseAtomFeed(data)
	require.NoError(t, err, "bond、bond-history 的解析行为不变")
	require.Len(t, items, 1)
	require.True(t, items[0].MissingTenors["10y"])
	_, err = parseFeed(data, true)
	require.Error(t, err)
}

func TestCurveDays(t *testing.T) {
	days := CurveDays([]*BondYieldItem{{Date: "2026-01-02", BC3Month: 0, BC10Year: 4.25, MissingTenors: map[string]bool{"1m": true}}})
	require.Len(t, days, 1)
	require.Nil(t, days[0].Month1)
	require.Equal(t, 0.0, *days[0].Month3, "真实0%不是缺失")
	require.Equal(t, 4.25, *days[0].Year10)
}

func TestQueryBondCacheRawTenorsAndNoSilentYearSkip(t *testing.T) {
	defer gock.Off()
	cacheDir := t.TempDir()
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	feed2025 := `<feed xmlns="http://www.w3.org/2005/Atom"><entry><content><m:properties xmlns:m="m" xmlns:d="d"><d:NEW_DATE>2025-12-31T00:00:00</d:NEW_DATE><d:BC_10YEAR> 4.58 </d:BC_10YEAR></m:properties></content></entry></feed>`
	feed2026 := `<feed xmlns="http://www.w3.org/2005/Atom"><entry><content><m:properties xmlns:m="m" xmlns:d="d"><d:NEW_DATE>2026-01-02T00:00:00</d:NEW_DATE><d:BC_3MONTH>0.00</d:BC_3MONTH><d:BC_10YEAR>4.60</d:BC_10YEAR></m:properties></content></entry></feed>`

	gock.New("https://home.treasury.gov").Get("/resource-center/data-chart-center/interest-rates/pages/xml").MatchParam("field_tdr_date_value", "2025").Reply(200).BodyString(feed2025)
	gock.New("https://home.treasury.gov").Get("/resource-center/data-chart-center/interest-rates/pages/xml").MatchParam("field_tdr_date_value", "2026").Reply(200).BodyString(feed2026)

	resp, err := QueryBond(context.Background(), &QueryBondReq{
		Start:    "2025-12-30",
		End:      "2026-01-05",
		Strict:   true,
		CacheDir: cacheDir,
		Now:      func() time.Time { return now },
	})
	require.NoError(t, err)
	require.Len(t, resp.Data, 2)
	require.Equal(t, " 4.58 ", resp.Data[0].RawTenors["10y"])
	require.Equal(t, "0.00", resp.Data[1].RawTenors["3m"])
	require.Empty(t, resp.Data[1].RawTenors["1m"])
	require.Equal(t, now, resp.Data[0].FetchedAt)
	require.Equal(t, feed2025, resp.YearRaw[2025])

	// 10天后：2025年属于已封账历史年份（30天长TTL）直接命中缓存；2026年属于当年（6小时常规TTL）重新请求，各自保留真实抓取时间。
	later := now.Add(10 * 24 * time.Hour)
	gock.New("https://home.treasury.gov").Get("/resource-center/data-chart-center/interest-rates/pages/xml").MatchParam("field_tdr_date_value", "2026").Reply(200).BodyString(feed2026)
	resp2, err := QueryBond(context.Background(), &QueryBondReq{
		Start:    "2025-12-30",
		End:      "2026-01-05",
		Strict:   true,
		CacheDir: cacheDir,
		Now:      func() time.Time { return later },
	})
	require.NoError(t, err)
	require.Equal(t, now, resp2.Data[0].FetchedAt, "2025年命中长TTL缓存，保留首次抓取时间")
	require.Equal(t, later, resp2.Data[1].FetchedAt, "2026年缓存过期重新拉取，更新为最新抓取时间")
	require.Equal(t, later, resp2.FetchedAt)

	// 非严格模式（Strict=false，如 bond / bond-history）跨年查询时，任一年份抓取失败也必须返回错误，不能静默跳过。
	gock.New("https://home.treasury.gov").Get("/resource-center/data-chart-center/interest-rates/pages/xml").MatchParam("field_tdr_date_value", "2024").Reply(503)
	_, err = QueryBond(context.Background(), &QueryBondReq{
		Start:    "2024-12-30",
		End:      "2025-01-05",
		Strict:   false,
		CacheDir: cacheDir,
		Now:      func() time.Time { return later },
	})
	require.ErrorContains(t, err, "2024")
	require.ErrorContains(t, err, "503")

	// 缓存目录不可写时仅记录告警，不让已成功抓取并校验通过的美债数据报错。
	blockerFile := filepath.Join(t.TempDir(), "not-a-dir")
	require.NoError(t, os.WriteFile(blockerFile, []byte("x"), 0644))
	gock.New("https://home.treasury.gov").Get("/resource-center/data-chart-center/interest-rates/pages/xml").MatchParam("field_tdr_date_value", "2026").Reply(200).BodyString(feed2026)
	roResp, err := QueryBond(context.Background(), &QueryBondReq{
		Start:    "2026-01-01",
		End:      "2026-01-05",
		Strict:   true,
		CacheDir: filepath.Join(blockerFile, "bond"),
		Now:      func() time.Time { return later },
	})
	require.NoError(t, err, "缓存写入失败不应阻断美债数据返回")
	require.Len(t, roResp.Data, 1)
	require.True(t, gock.IsDone())
}
