package cninfo

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

// countReads 统计证券列表缓存文件的读盘次数。
func countReads(t *testing.T) *atomic.Int32 {
	t.Helper()
	var n atomic.Int32
	old := readStockListFile
	readStockListFile = func(name string) ([]byte, error) {
		n.Add(1)
		return old(name)
	}
	t.Cleanup(func() { readStockListFile = old })
	return &n
}

// replaceCache 模拟其他进程原子替换缓存文件（写临时文件再改名），修改时间设为 age 之前。
func (e *stockListEnv) replaceCache(t *testing.T, body string, age time.Duration) {
	t.Helper()
	tmp := e.path + ".tmp"
	require.NoError(t, os.WriteFile(tmp, []byte(body), 0644))
	mt := e.now.Add(-age)
	require.NoError(t, os.Chtimes(tmp, mt, mt))
	require.NoError(t, os.Rename(tmp, e.path))
}

func TestLookupOrgIDReusesParsedList(t *testing.T) {
	env := setupStockList(t)
	env.writeCache(t, newStockList, time.Hour)
	reads := countReads(t)

	for i := 0; i < 5; i++ {
		org, _, err := LookupOrgID(context.Background(), "600036")
		require.NoError(t, err)
		require.Equal(t, "gssh0600036", org)
		org, _, err = LookupOrgID(context.Background(), "688999")
		require.NoError(t, err)
		require.Equal(t, "gssh0688999", org)
	}
	first, err := GetStockList(context.Background())
	require.NoError(t, err)
	second, err := GetStockList(context.Background())
	require.NoError(t, err)
	require.Same(t, &first[0], &second[0], "复用同一份解析结果")
	require.EqualValues(t, 1, reads.Load(), "同一进程内只读盘、解析一次")
	require.False(t, gock.HasUnmatchedRequest())
}

func TestLookupOrgIDSeesCacheUpdatedByOtherProcess(t *testing.T) {
	env := setupStockList(t)
	env.writeCache(t, oldStockList, time.Hour)
	reads := countReads(t)

	_, _, err := LookupOrgID(context.Background(), "600036")
	require.NoError(t, err)

	// 原子替换：修改时间和原来相同也能识别出是新文件。
	env.replaceCache(t, newStockList, time.Hour)
	org, _, err := LookupOrgID(context.Background(), "688999")
	require.NoError(t, err)
	require.Equal(t, "gssh0688999", org)
	require.EqualValues(t, 2, reads.Load())

	// 原地改写并更新修改时间。
	env.writeCache(t, strings.Replace(newStockList, "新股", "新股B", 1), 30*time.Minute)
	_, name, err := LookupOrgID(context.Background(), "688999")
	require.NoError(t, err)
	require.Equal(t, "新股B", name)
	require.EqualValues(t, 3, reads.Load())
	require.False(t, gock.HasUnmatchedRequest())
}

func TestLookupOrgIDParsedListExpiresWithTTL(t *testing.T) {
	env := setupStockList(t)
	env.writeCache(t, oldStockList, time.Hour)
	_, _, err := LookupOrgID(context.Background(), "600036")
	require.NoError(t, err)

	// 文件没变，但过了 TTL：重新下载。
	env.now = env.now.Add(stockListTTL)
	mockStockList().Reply(200).BodyString(newStockList)
	org, _, err := LookupOrgID(context.Background(), "688999")
	require.NoError(t, err)
	require.Equal(t, "gssh0688999", org)
	require.True(t, gock.IsDone())
}

// TestLookupOrgIDDownloadedListNotReread 是下载后写入的缓存文件不用再读回来解析。
func TestLookupOrgIDDownloadedListNotReread(t *testing.T) {
	env := setupStockList(t)
	mockStockList().Reply(200).BodyString(newStockList)
	reads := countReads(t)

	for _, code := range []string{"600036", "688999", "600036"} {
		_, _, err := LookupOrgID(context.Background(), code)
		require.NoError(t, err)
	}
	require.True(t, gock.IsDone())
	require.Zero(t, reads.Load())
	require.JSONEq(t, newStockList, env.readCache(t))
}

// TestLookupOrgIDUnwritableCacheKeepsMemory 是缓存目录不可写时，下载的列表在 TTL 内保存在进程内，不重复下载。
func TestLookupOrgIDUnwritableCacheKeepsMemory(t *testing.T) {
	env := setupStockList(t)
	env.path = filepath.Join(t.TempDir(), "missing-dir", "cninfo_stocks.json")
	mockStockList().Reply(200).BodyString(newStockList)

	for _, code := range []string{"600036", "688999"} {
		_, _, err := LookupOrgID(context.Background(), code)
		require.NoError(t, err)
	}
	_, _, err := LookupOrgID(context.Background(), "999999")
	require.ErrorIs(t, err, ErrStockNotFound)
	require.True(t, gock.IsDone())
	require.False(t, gock.HasUnmatchedRequest())

	// TTL 过后重新下载。
	env.now = env.now.Add(stockListTTL + time.Second)
	mockStockList().Reply(200).BodyString(newStockList)
	_, _, err = LookupOrgID(context.Background(), "600036")
	require.NoError(t, err)
	require.True(t, gock.IsDone())
}

// benchStockList 生成和真实列表规模相近（约 6000 条）的缓存文件。
func benchStockList(b *testing.B) string {
	b.Helper()
	var sb strings.Builder
	sb.WriteString(`{"stockList":[`)
	for i := 0; i < 6271; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		fmt.Fprintf(&sb, `{"code":"%06d","orgId":"gssz%07d","zwjc":"股票%d","category":"A股","pinyin":"gp%d"}`, i, i, i, i)
	}
	sb.WriteString(`]}`)
	path := filepath.Join(b.TempDir(), "cninfo_stocks.json")
	require.NoError(b, os.WriteFile(path, []byte(sb.String()), 0644))
	return path
}

// BenchmarkLookupOrgID 对比进程内缓存命中与每次读盘解析（旧行为）。
func BenchmarkLookupOrgID(b *testing.B) {
	path := benchStockList(b)
	l := newStockListSource(stockListURL, "unused")
	l.cacheFile = func() string { return path }
	ctx := context.Background()

	b.Run("cached", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if _, _, err := l.lookup(ctx, "006000"); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("reparse", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			l.remember(nil)
			if _, _, err := l.lookup(ctx, "006000"); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// TestLookupOrgIDConcurrentColdStartParsesOnce 是冷启动时并发查询只读盘、解析一次。
func TestLookupOrgIDConcurrentColdStartParsesOnce(t *testing.T) {
	env := setupStockList(t)
	env.writeCache(t, newStockList, time.Hour)
	reads := countReads(t)

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			org, _, err := LookupOrgID(context.Background(), "688999")
			require.NoError(t, err)
			require.Equal(t, "gssh0688999", org)
		}()
	}
	wg.Wait()
	require.EqualValues(t, 1, reads.Load())
}

// TestLoadCacheDoesNotOverwriteNewerList 是读盘期间下载存入的新列表不会被读到的旧文件覆盖。
func TestLoadCacheDoesNotOverwriteNewerList(t *testing.T) {
	env := setupStockList(t)
	env.writeCache(t, oldStockList, time.Hour)
	aShareStocks.fetch = func(context.Context) ([]*StockInfo, error) {
		return parseStockList([]byte(newStockList))
	}
	old := readStockListFile
	readStockListFile = func(name string) ([]byte, error) {
		// 模拟读盘期间另一个调用下载了新列表。
		_, err := aShareStocks.fetchList(context.Background())
		require.NoError(t, err)
		return old(name)
	}
	t.Cleanup(func() { readStockListFile = old })

	list, _, ok := aShareStocks.loadCache(context.Background())
	require.True(t, ok)
	require.Nil(t, list.find("688999"), "本次返回读到的文件内容")
	require.NotNil(t, aShareStocks.memory().find("688999"), "进程内保留下载的新列表")
}
