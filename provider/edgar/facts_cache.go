package edgar

import (
	"context"
	"sync"
	"time"

	"github.com/alwqx/sec/internal/memcache"
)

const (
	factsCacheTTL        = 10 * time.Minute
	factsCacheMaxEntries = 20
)

// FactsCache 按 CIK 缓存 CompanyFacts 10 分钟，切换报表、年度和季度或者先查财报再查估值时不用重新下载（大公司有几 MB）。
// 最多 20 家公司，零值可用，可以并发使用。Desktop 和 sec mcp 各用一个。同一家公司同时只下载一次：问答同一轮同时
// 查财报和估值时，后来的调用等前一个下载完成。
// 返回的 *Facts 和它 Build 出的报表被所有调用方共用，只能读，不能修改。
type FactsCache struct {
	once  sync.Once
	cache *memcache.Cache[int, *Facts]
	// now 是测试替换的时钟，为空时用 time.Now；只在第一次使用前设置。
	now func() time.Time
}

func (c *FactsCache) entries() *memcache.Cache[int, *Facts] {
	c.once.Do(func() {
		c.cache = memcache.New[int, *Facts](memcache.Options{TTL: factsCacheTTL, MaxEntries: factsCacheMaxEntries, Now: c.now})
	})
	return c.cache
}

// Facts 先查缓存，没有或过期时用 client 下载并写入缓存；同一家公司正在下载时等它完成。下载失败不缓存。
// 下载的调用方取消时，还在等待的调用方自己重新下载。
func (c *FactsCache) Facts(ctx context.Context, client *Client, cik int) (*Facts, error) {
	return c.entries().Do(ctx, cik, func(ctx context.Context) (*Facts, error) {
		return client.CompanyFacts(ctx, cik)
	})
}

// Loader 返回用 client 下载、先查缓存的 XBRL 读取函数，供 valuation.AnalyzeUS、usstock.LoadDividends 等接受读取函数的调用方使用。
func (c *FactsCache) Loader(client *Client) func(context.Context, int) (*Facts, error) {
	return func(ctx context.Context, cik int) (*Facts, error) { return c.Facts(ctx, client, cik) }
}
