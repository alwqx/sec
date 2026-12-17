package cninfo

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

// setupHKStockList 把港股证券列表的缓存换到临时目录，同时让 A 股列表的缓存也指向临时目录，
// 确认查港股代码时不会读写 A 股缓存。
func setupHKStockList(t *testing.T) (hkPath string, aEnv *stockListEnv) {
	t.Helper()
	aEnv = setupStockList(t)
	hkPath = filepath.Join(t.TempDir(), "cninfo_hk_stocks.json")
	oldFile, oldAttempt, oldErr, oldFetch := hkStocks.cacheFile, hkStocks.lastAttempt, hkStocks.lastErr, hkStocks.fetch
	hkStocks.cacheFile = func() string { return hkPath }
	hkStocks.lastAttempt, hkStocks.lastErr = time.Time{}, nil
	hkStocks.remember(nil)
	t.Cleanup(func() {
		hkStocks.cacheFile, hkStocks.lastAttempt, hkStocks.lastErr, hkStocks.fetch = oldFile, oldAttempt, oldErr, oldFetch
		hkStocks.remember(nil)
	})
	return hkPath, aEnv
}

func TestIsHKCode(t *testing.T) {
	for code, want := range map[string]bool{"00700": true, "09988": true, "600036": false, "0070": false, "HK007": false, "0070a": false, "": false} {
		require.Equal(t, want, IsHKCode(code), code)
	}
}

func TestLookupOrgIDHKUsesHKList(t *testing.T) {
	hkPath, aEnv := setupHKStockList(t)
	aEnv.writeCache(t, oldStockList, time.Hour)
	gock.New("https://www.cninfo.com.cn").Get("/new/data/hke_stock.json").Reply(200).
		BodyString(`{"stockList":[{"code":"00700","orgId":"gshk0000700","zwjc":"腾讯控股","category":"港股"},{"code":"09988","orgId":"9900042435","zwjc":"阿里巴巴-W","category":"港股"}]}`)

	org, name, err := LookupOrgID(context.Background(), "09988")
	require.NoError(t, err)
	require.Equal(t, "9900042435", org, "港股 orgId 不能由代码推出，必须查列表")
	require.Equal(t, "阿里巴巴-W", name)
	require.True(t, gock.IsDone())
	require.FileExists(t, hkPath)
	require.JSONEq(t, oldStockList, aEnv.readCache(t), "港股列表不写入 A 股缓存")

	// 第二次命中港股缓存，不再下载。
	org, _, err = LookupOrgID(context.Background(), "00700")
	require.NoError(t, err)
	require.Equal(t, "gshk0000700", org)
	require.False(t, gock.HasUnmatchedRequest())
}

func TestLookupOrgIDHKNotFound(t *testing.T) {
	setupHKStockList(t)
	// 港股 ETF 不在巨潮的港股列表里。
	gock.New("https://www.cninfo.com.cn").Get("/new/data/hke_stock.json").Reply(200).
		BodyString(`{"stockList":[{"code":"00700","orgId":"gshk0000700","zwjc":"腾讯控股"}]}`)
	_, _, err := LookupOrgID(context.Background(), "02800")
	require.ErrorIs(t, err, ErrStockNotFound)
	require.True(t, gock.IsDone())
}

func TestQueryAnnouncementsHK(t *testing.T) {
	defer gock.Off()
	gock.New("https://www.cninfo.com.cn").Post("/new/hisAnnouncement/query").
		MatchParam("column", "^hke$").MatchParam("stock", "^00700,gshk0000700$").MatchParam("searchkey", "^年报$").
		Reply(200).BodyString(`{"totalAnnouncement":1,"totalpages":1,"announcements":[{"announcementId":"1","announcementTitle":"2025 年报","secCode":"00700","adjunctUrl":"finalpage/2026-04-08/1.PDF"}]}`)
	resp, err := QueryAnnouncements(context.Background(), &QueryRequest{StockCode: "00700,gshk0000700", SearchKey: "年报", PageNum: 1})
	require.NoError(t, err)
	require.Equal(t, 1, resp.Total)
	require.Equal(t, "2025 年报", resp.Data[0].Title)
	require.True(t, gock.IsDone())
}

func TestQueryAnnouncementsRejectsBadStock(t *testing.T) {
	defer gock.Off()
	// gock 默认不走真实网络；这里不能在结束时 EnableNetworking，否则后面测试没有匹配的请求会发到真实的巨潮资讯。
	gock.DisableNetworking()
	// orgId 缺失时巨潮返回全市场公告，不能发出请求。
	for _, stock := range []string{"00700", "00700,", ",gshk0000700", "00700, "} {
		_, err := QueryAnnouncements(context.Background(), &QueryRequest{StockCode: stock})
		require.Error(t, err, stock)
	}
	_, err := QueryAnnouncements(context.Background(), &QueryRequest{StockCode: "00700,gshk0000700", Category: CategoryAnnual})
	require.ErrorIs(t, err, ErrHKCategory)
	require.False(t, gock.HasUnmatchedRequest())
}
