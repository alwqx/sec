package edgar

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func TestFactsCache(t *testing.T) {
	defer gock.Off()
	now := time.Now()
	cache := FactsCache{now: func() time.Time { return now }}
	// 只模拟一次下载：第二次从缓存读取。
	gock.New("https://data.sec.gov").Get("/api/xbrl/companyfacts/CIK0000000001.json").Reply(200).BodyString(testFacts)
	first, err := cache.Facts(context.Background(), client(t), 1)
	require.NoError(t, err)
	second, err := cache.Facts(context.Background(), client(t), 1)
	require.NoError(t, err)
	require.Same(t, first, second)
	require.True(t, gock.IsDone())

	// 下载失败不缓存，下次重新下载。
	gock.New("https://data.sec.gov").Get("/api/xbrl/companyfacts/CIK0000000002.json").Reply(404)
	_, err = cache.Facts(context.Background(), client(t), 2)
	require.Error(t, err)
	_, cached := cache.entries().Get(2)
	require.False(t, cached)

	// 过期后重新下载。
	now = now.Add(factsCacheTTL)
	gock.New("https://data.sec.gov").Get("/api/xbrl/companyfacts/CIK0000000001.json").Reply(200).BodyString(testFacts)
	refreshed, err := cache.Facts(context.Background(), client(t), 1)
	require.NoError(t, err)
	require.NotSame(t, first, refreshed)
	require.True(t, gock.IsDone())
}

// TestFactsCacheConcurrent 是同一家公司同时只下载一次；下载的调用方取消时，等待的调用方自己重新下载。
func TestFactsCacheConcurrent(t *testing.T) {
	defer gock.Off()
	var cache FactsCache
	release := make(chan struct{})
	var requests atomic.Int32
	gock.New("https://data.sec.gov").Get("/api/xbrl/companyfacts/CIK0000000001.json").Times(2).
		AddMatcher(func(*http.Request, *gock.Request) (bool, error) {
			requests.Add(1)
			<-release
			return true, nil
		}).Reply(200).BodyString(testFacts)
	results := make(chan *Facts, 3)
	for range 3 {
		go func() {
			facts, err := cache.Facts(context.Background(), client(t), 1)
			assert.NoError(t, err)
			results <- facts
		}()
	}
	require.Eventually(t, func() bool { return requests.Load() == 1 }, time.Second, time.Millisecond)
	time.Sleep(20 * time.Millisecond) // 让另外两个调用开始等待
	close(release)
	first := <-results
	require.Same(t, first, <-results)
	require.Same(t, first, <-results)
	require.Equal(t, int32(1), requests.Load(), "同时请求只下载一次")

	gock.Off()
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	gock.New("https://data.sec.gov").Get("/api/xbrl/companyfacts/CIK0000000002.json").
		AddMatcher(func(*http.Request, *gock.Request) (bool, error) {
			close(started)
			<-ctx.Done()
			return true, nil
		}).Reply(200).BodyString(testFacts)
	gock.New("https://data.sec.gov").Get("/api/xbrl/companyfacts/CIK0000000002.json").Reply(200).BodyString(testFacts)
	leader := make(chan error, 1)
	go func() {
		_, err := cache.Facts(ctx, client(t), 2)
		leader <- err
	}()
	<-started
	waiter := make(chan error, 1)
	go func() {
		_, err := cache.Facts(context.Background(), client(t), 2)
		waiter <- err
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	require.Error(t, <-leader)
	require.NoError(t, <-waiter, "下载的调用方取消了，等待的调用方重新下载")
	_, cached := cache.entries().Get(2)
	require.True(t, cached)
}

func TestFactsCacheEviction(t *testing.T) {
	now := time.Now()
	cache := FactsCache{now: func() time.Time { return now }}
	for i := 0; i < factsCacheMaxEntries+1; i++ {
		cache.entries().Set(i, &Facts{CIK: i})
		now = now.Add(time.Second)
	}
	require.Equal(t, factsCacheMaxEntries, cache.entries().Len())
	_, ok := cache.entries().Get(0)
	require.False(t, ok, "淘汰最早写入的公司")
	now = now.Add(factsCacheTTL)
	_, ok = cache.entries().Get(factsCacheMaxEntries)
	require.False(t, ok, "过期后不再返回")
}

func TestFactsCacheLoader(t *testing.T) {
	var cache FactsCache
	facts := &Facts{Name: "cached"}
	cache.entries().Set(1, facts)
	got, err := cache.Loader(client(t))(context.Background(), 1)
	require.NoError(t, err)
	require.Same(t, facts, got, "通过缓存读取")
}
