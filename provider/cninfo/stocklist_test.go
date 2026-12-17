package cninfo

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

const (
	oldStockList = `{"stockList":[{"code":"600036","orgId":"gssh0600036","zwjc":"招商银行"}]}`
	newStockList = `{"stockList":[{"code":"600036","orgId":"gssh0600036","zwjc":"招商银行"},{"code":"688999","orgId":"gssh0688999","zwjc":"新股"}]}`
)

// stockListEnv 把缓存路径、时钟换成测试用的，并清空进程内限频状态。
type stockListEnv struct {
	path string
	now  time.Time
}

func setupStockList(t *testing.T) *stockListEnv {
	t.Helper()
	env := &stockListEnv{path: filepath.Join(t.TempDir(), "cninfo_stocks.json"), now: time.Now()}
	oldFile, oldNow, oldAttempt, oldErr, oldFetch := aShareStocks.cacheFile, nowFunc, aShareStocks.lastAttempt, aShareStocks.lastErr, aShareStocks.fetch
	aShareStocks.cacheFile = func() string { return env.path }
	nowFunc = func() time.Time { return env.now }
	aShareStocks.lastAttempt, aShareStocks.lastErr = time.Time{}, nil
	aShareStocks.remember(nil)
	t.Cleanup(func() {
		aShareStocks.cacheFile, nowFunc, aShareStocks.lastAttempt, aShareStocks.lastErr, aShareStocks.fetch = oldFile, oldNow, oldAttempt, oldErr, oldFetch
		aShareStocks.remember(nil)
		gock.Off()
	})
	// 不在 Cleanup 里 EnableNetworking：gock 默认不走真实网络，打开后会让后面的测试发出真实请求。
	gock.DisableNetworking()
	return env
}

// writeCache 写入缓存文件，修改时间设为 age 之前。
func (e *stockListEnv) writeCache(t *testing.T, body string, age time.Duration) {
	t.Helper()
	require.NoError(t, os.WriteFile(e.path, []byte(body), 0644))
	mt := e.now.Add(-age)
	require.NoError(t, os.Chtimes(e.path, mt, mt))
}

func (e *stockListEnv) readCache(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(e.path)
	require.NoError(t, err)
	return string(data)
}

func mockStockList() *gock.Request {
	return gock.New("https://www.cninfo.com.cn").Get("/new/data/szse_stock.json")
}

func TestLookupOrgIDCacheHit(t *testing.T) {
	env := setupStockList(t)
	env.writeCache(t, oldStockList, time.Hour)

	org, name, err := LookupOrgID(context.Background(), "600036")
	require.NoError(t, err)
	require.Equal(t, "gssh0600036", org)
	require.Equal(t, "招商银行", name)
	require.False(t, gock.HasUnmatchedRequest())
}

func TestLookupOrgIDMissRefreshesAndFindsNewStock(t *testing.T) {
	env := setupStockList(t)
	env.writeCache(t, oldStockList, time.Hour)
	mockStockList().Reply(200).BodyString(newStockList)

	org, name, err := LookupOrgID(context.Background(), "688999")
	require.NoError(t, err)
	require.Equal(t, "gssh0688999", org)
	require.Equal(t, "新股", name)
	require.True(t, gock.IsDone())
	require.JSONEq(t, newStockList, env.readCache(t))
}

func TestLookupOrgIDCooldown(t *testing.T) {
	env := setupStockList(t)
	// 缓存文件刚更新：跨进程冷却期内不重新下载。
	env.writeCache(t, oldStockList, time.Minute)
	_, _, err := LookupOrgID(context.Background(), "999999")
	require.ErrorIs(t, err, ErrStockNotFound)
	require.ErrorContains(t, err, "999999")
	require.False(t, gock.HasUnmatchedRequest())

	// 缓存文件已过冷却期：下载一次，仍然没有。
	env.writeCache(t, oldStockList, time.Hour)
	mockStockList().Reply(200).BodyString(oldStockList)
	_, _, err = LookupOrgID(context.Background(), "999999")
	require.ErrorIs(t, err, ErrStockNotFound)
	require.True(t, gock.IsDone())

	// 进程内冷却：即使文件修改时间显示过了冷却期，也不再下载。
	env.writeCache(t, oldStockList, time.Hour)
	_, _, err = LookupOrgID(context.Background(), "999999")
	require.ErrorIs(t, err, ErrStockNotFound)
	require.False(t, gock.HasUnmatchedRequest())

	// 进程内冷却期过后再下载一次。
	env.now = env.now.Add(stockListRefreshCooldown)
	mockStockList().Reply(200).BodyString(newStockList)
	_, _, err = LookupOrgID(context.Background(), "688999")
	require.NoError(t, err)
	require.True(t, gock.IsDone())
}

func TestLookupOrgIDRefreshFailureIsUpstreamError(t *testing.T) {
	env := setupStockList(t)
	env.writeCache(t, oldStockList, time.Hour)
	mockStockList().Reply(503).BodyString("<html>busy</html>")

	_, _, err := LookupOrgID(context.Background(), "688999")
	require.Error(t, err)
	require.False(t, errors.Is(err, ErrStockNotFound))
	require.ErrorContains(t, err, "503")
	require.JSONEq(t, oldStockList, env.readCache(t), "上游失败不覆盖旧缓存")

	// 上游失败没更新文件，进程内限频仍然生效，冷却期内返回上次的上游错误而不是 ErrStockNotFound。
	_, _, err = LookupOrgID(context.Background(), "688999")
	require.Error(t, err)
	require.False(t, errors.Is(err, ErrStockNotFound))
	require.ErrorContains(t, err, "503")
	require.False(t, gock.HasUnmatchedRequest())

	// 冷却期过后重新下载成功。
	env.now = env.now.Add(stockListRefreshCooldown)
	mockStockList().Reply(200).BodyString(newStockList)
	org, _, err := LookupOrgID(context.Background(), "688999")
	require.NoError(t, err)
	require.Equal(t, "gssh0688999", org)
	require.True(t, gock.IsDone())
	require.Nil(t, aShareStocks.lastErr)
}

// TestLookupOrgIDCanceledRefreshKeepsCooldown 是调用方取消时下载失败不占用冷却时间，也不记为上游错误。
func TestLookupOrgIDCanceledRefreshKeepsCooldown(t *testing.T) {
	env := setupStockList(t)
	env.writeCache(t, oldStockList, time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	aShareStocks.fetch = func(ctx context.Context) ([]*StockInfo, error) {
		cancel()
		return nil, ctx.Err()
	}
	_, _, err := LookupOrgID(ctx, "688999")
	require.ErrorIs(t, err, context.Canceled)
	require.True(t, aShareStocks.lastAttempt.IsZero())
	require.Nil(t, aShareStocks.lastErr)

	// 下一次请求立即重新下载。
	aShareStocks.fetch = nil
	mockStockList().Reply(200).BodyString(newStockList)
	org, _, err := LookupOrgID(context.Background(), "688999")
	require.NoError(t, err)
	require.Equal(t, "gssh0688999", org)
	require.True(t, gock.IsDone())
}

// TestLookupOrgIDWaitRespectsContext 是等待其他调用刷新时能响应 ctx 取消，不发请求。
func TestLookupOrgIDWaitRespectsContext(t *testing.T) {
	env := setupStockList(t)
	env.writeCache(t, oldStockList, time.Hour)
	aShareStocks.sem <- struct{}{}
	defer func() { <-aShareStocks.sem }()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, _, err := LookupOrgID(ctx, "688999")
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.False(t, gock.HasUnmatchedRequest())
}

// TestLookupOrgIDNoCacheDownloadsOnce 是没有缓存（例如缓存目录不可写）时，查不存在的代码只下载一次。
func TestLookupOrgIDNoCacheDownloadsOnce(t *testing.T) {
	env := setupStockList(t)
	env.path = filepath.Join(t.TempDir(), "missing-dir", "cninfo_stocks.json")
	mockStockList().Reply(200).BodyString(oldStockList)

	_, _, err := LookupOrgID(context.Background(), "999999")
	require.ErrorIs(t, err, ErrStockNotFound)
	require.True(t, gock.IsDone())
	require.False(t, gock.HasUnmatchedRequest())
}

func TestGetStockListBadUpstreamKeepsCache(t *testing.T) {
	for name, reply := range map[string]func(*gock.Request){
		"status 503":   func(r *gock.Request) { r.Reply(503).BodyString(newStockList) },
		"waf html":     func(r *gock.Request) { r.Reply(200).BodyString("<html>blocked</html>") },
		"empty list":   func(r *gock.Request) { r.Reply(200).BodyString(`{"stockList":[]}`) },
		"missing list": func(r *gock.Request) { r.Reply(200).BodyString(`{}`) },
	} {
		t.Run(name, func(t *testing.T) {
			env := setupStockList(t)
			// 过期缓存会触发下载。
			env.writeCache(t, oldStockList, 2*stockListTTL)
			reply(mockStockList())

			_, err := GetStockList(context.Background())
			require.Error(t, err)
			require.True(t, gock.IsDone())
			require.JSONEq(t, oldStockList, env.readCache(t))
		})
	}
}

func TestGetStockListExpiredCacheRefreshes(t *testing.T) {
	env := setupStockList(t)
	env.writeCache(t, oldStockList, 2*stockListTTL)
	mockStockList().Reply(200).BodyString(newStockList)

	stocks, err := GetStockList(context.Background())
	require.NoError(t, err)
	require.Len(t, stocks, 2)
	require.JSONEq(t, newStockList, env.readCache(t))

	// 刚下载过，查不到的代码不再重新下载。
	_, _, err = LookupOrgID(context.Background(), "999999")
	require.ErrorIs(t, err, ErrStockNotFound)
	require.False(t, gock.HasUnmatchedRequest())
}
