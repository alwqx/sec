// Package memcache 提供进程内的有界缓存：条目按 TTL 过期，条数有上限，同一个 key 同时只加载一次。
// 供 Desktop / sec web 这类常驻进程缓存上游数据，避免内存无界增长和同 key 重复请求上游。
package memcache

import (
	"context"
	"errors"
	"sync"
	"time"
)

// ErrInterrupted 是加载没有正常结束（panic）时，等待同一个 key 的调用方得到的错误。
var ErrInterrupted = errors.New("数据加载没有完成")

// Options 是缓存的配置。
type Options struct {
	// TTL 是条目的有效期，写入后超过 TTL 视为过期；0 表示不过期（只按条数淘汰）。
	TTL time.Duration
	// MaxEntries 是最多保留的条目数，超出时淘汰最早写入的条目；0 表示不限。
	MaxEntries int
	// Now 返回当前时间，测试时替换；为空时用 time.Now。
	Now func() time.Time
}

// Cache 是并发安全的进程内缓存，用 New 创建。缓存的值被所有调用方共用，只能读，不能修改。
type Cache[K comparable, V any] struct {
	opts    Options
	mu      sync.Mutex
	entries map[K]entry[V]
	loading map[K]*call[V]
}

type entry[V any] struct {
	at    time.Time
	value V
}

// call 是一个 key 正在进行的加载，done 关闭后 value、err、cancelled 可读。
type call[V any] struct {
	done  chan struct{}
	value V
	err   error
	// cancelled 是加载它的调用方已经取消：等待的调用方自己还没取消时重新加载，不把别人的取消当成自己的失败。
	cancelled bool
}

// New 创建缓存。
func New[K comparable, V any](opts Options) *Cache[K, V] {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Cache[K, V]{opts: opts, entries: map[K]entry[V]{}, loading: map[K]*call[V]{}}
}

// Get 返回未过期的缓存值；过期的条目顺便删除。
func (c *Cache[K, V]) Get(key K) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.getLocked(key, c.opts.Now())
}

func (c *Cache[K, V]) getLocked(key K, now time.Time) (V, bool) {
	e, ok := c.entries[key]
	if !ok {
		var zero V
		return zero, false
	}
	if c.expired(e, now) {
		delete(c.entries, key)
		var zero V
		return zero, false
	}
	return e.value, true
}

func (c *Cache[K, V]) expired(e entry[V], now time.Time) bool {
	return c.opts.TTL > 0 && now.Sub(e.at) >= c.opts.TTL
}

// Set 写入一个值：先清理全部过期条目，再在超出上限时淘汰最早写入的条目。
func (c *Cache[K, V]) Set(key K, value V) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.setLocked(key, value, c.opts.Now())
}

func (c *Cache[K, V]) setLocked(key K, value V, now time.Time) {
	for k, e := range c.entries {
		if c.expired(e, now) {
			delete(c.entries, k)
		}
	}
	c.entries[key] = entry[V]{now, value}
	if c.opts.MaxEntries <= 0 {
		return
	}
	for len(c.entries) > c.opts.MaxEntries {
		oldest, first := key, true
		for k, e := range c.entries {
			if k == key {
				continue
			}
			if first || e.at.Before(c.entries[oldest].at) {
				oldest, first = k, false
			}
		}
		if first {
			return
		}
		delete(c.entries, oldest)
	}
}

// Len 返回当前保存的条目数（可能含尚未清理的过期条目）。
func (c *Cache[K, V]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// Clear 删除全部条目，不影响正在进行的加载。
func (c *Cache[K, V]) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.entries)
}

// Do 先查缓存，没有或过期时调用 load 加载并写入缓存。同一个 key 正在加载时等它完成，共用结果，不重复请求上游。
// 加载失败不缓存。加载的调用方取消（load 返回错误且它的 ctx 已结束）时，等待的调用方自己重新加载；
// 等待的调用方自己的 ctx 结束时立即返回 ctx.Err()，不影响正在进行的加载。
func (c *Cache[K, V]) Do(ctx context.Context, key K, load func(context.Context) (V, error)) (V, error) {
	for {
		c.mu.Lock()
		if value, ok := c.getLocked(key, c.opts.Now()); ok {
			c.mu.Unlock()
			return value, nil
		}
		cl, waiting := c.loading[key]
		if !waiting {
			cl = &call[V]{done: make(chan struct{}), err: ErrInterrupted}
			c.loading[key] = cl
		}
		c.mu.Unlock()
		if !waiting {
			return c.run(ctx, key, cl, load)
		}
		select {
		case <-cl.done:
		case <-ctx.Done():
			var zero V
			return zero, ctx.Err()
		}
		if !cl.cancelled {
			return cl.value, cl.err
		}
	}
}

// run 执行一次加载，成功时写入缓存，最后唤醒等待的调用方；load panic 时等待方得到 ErrInterrupted，panic 继续向上抛。
func (c *Cache[K, V]) run(ctx context.Context, key K, cl *call[V], load func(context.Context) (V, error)) (V, error) {
	defer func() {
		c.mu.Lock()
		delete(c.loading, key)
		c.mu.Unlock()
		close(cl.done)
	}()
	value, err := load(ctx)
	cl.value, cl.err = value, err
	cl.cancelled = err != nil && ctx.Err() != nil
	if err == nil {
		c.mu.Lock()
		c.setLocked(key, value, c.opts.Now())
		c.mu.Unlock()
	}
	return value, err
}
