package memcache

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeClock 是测试用的可调时钟。
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func newClock() *fakeClock { return &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)} }

func TestExpiry(t *testing.T) {
	clock := newClock()
	c := New[string, int](Options{TTL: time.Minute, Now: clock.Now})
	c.Set("a", 1)
	got, ok := c.Get("a")
	require.True(t, ok)
	require.Equal(t, 1, got)

	clock.Add(time.Minute)
	_, ok = c.Get("a")
	require.False(t, ok, "到期后不再返回")
	require.Zero(t, c.Len(), "读取时删除过期条目")

	// 写入时清理所有过期条目，不只是被读取的那个。
	c.Set("b", 2)
	c.Set("c", 3)
	clock.Add(30 * time.Second)
	c.Set("d", 4)
	clock.Add(30 * time.Second)
	c.Set("e", 5)
	require.Equal(t, 2, c.Len(), "b、c 过期后在写入 e 时被清理")
	_, ok = c.Get("d")
	require.True(t, ok)

	// Do 也不返回过期值，会重新加载。
	var loads int
	load := func(context.Context) (int, error) { loads++; return loads, nil }
	v, err := c.Do(context.Background(), "x", load)
	require.NoError(t, err)
	require.Equal(t, 1, v)
	v, _ = c.Do(context.Background(), "x", load)
	require.Equal(t, 1, v, "未过期时用缓存")
	clock.Add(time.Minute)
	v, _ = c.Do(context.Background(), "x", load)
	require.Equal(t, 2, v, "过期后重新加载")
}

func TestNoTTL(t *testing.T) {
	clock := newClock()
	c := New[string, int](Options{Now: clock.Now})
	c.Set("a", 1)
	clock.Add(365 * 24 * time.Hour)
	_, ok := c.Get("a")
	require.True(t, ok, "TTL 为 0 时不过期")
}

func TestMaxEntries(t *testing.T) {
	clock := newClock()
	c := New[int, int](Options{TTL: time.Hour, MaxEntries: 3, Now: clock.Now})
	for i := range 5 {
		c.Set(i, i)
		clock.Add(time.Second)
	}
	require.Equal(t, 3, c.Len())
	for i := range 2 {
		_, ok := c.Get(i)
		require.False(t, ok, "淘汰最早写入的 %d", i)
	}
	for i := 2; i < 5; i++ {
		_, ok := c.Get(i)
		require.True(t, ok)
	}

	// 更新已有 key 不淘汰其他条目，并刷新写入时间。
	c.Set(2, 20)
	require.Equal(t, 3, c.Len())
	clock.Add(time.Second)
	c.Set(5, 5)
	_, ok := c.Get(3)
	require.False(t, ok, "2 刚更新过，最早的是 3")
	got, ok := c.Get(2)
	require.True(t, ok)
	require.Equal(t, 20, got)

	// 同一时刻写入时，新写入的 key 不会把自己淘汰。
	c.Clear()
	c.Set(1, 1)
	c.Set(2, 2)
	c.Set(3, 3)
	c.Set(4, 4)
	_, ok = c.Get(4)
	require.True(t, ok)
	require.Equal(t, 3, c.Len())
}

func TestFailureNotCached(t *testing.T) {
	c := New[string, int](Options{TTL: time.Minute})
	boom := errors.New("boom")
	_, err := c.Do(context.Background(), "a", func(context.Context) (int, error) { return 0, boom })
	require.ErrorIs(t, err, boom)
	require.Zero(t, c.Len())
	v, err := c.Do(context.Background(), "a", func(context.Context) (int, error) { return 7, nil })
	require.NoError(t, err)
	require.Equal(t, 7, v)
}

// TestConcurrentSingleLoad 是同一个 key 同时只加载一次，所有调用方共用结果；不同 key 互不等待。
func TestConcurrentSingleLoad(t *testing.T) {
	c := New[string, *int](Options{TTL: time.Minute})
	release := make(chan struct{})
	var loads atomic.Int32
	load := func(context.Context) (*int, error) {
		loads.Add(1)
		<-release
		v := 42
		return &v, nil
	}
	const n = 10
	results := make(chan *int, n)
	for range n {
		go func() {
			v, err := c.Do(context.Background(), "a", load)
			assert.NoError(t, err)
			results <- v
		}()
	}
	require.Eventually(t, func() bool { return loads.Load() == 1 }, time.Second, time.Millisecond)
	// 正在加载 a 时，b 不用等 a。
	b, err := c.Do(context.Background(), "b", func(context.Context) (*int, error) { v := 1; return &v, nil })
	require.NoError(t, err)
	require.Equal(t, 1, *b)
	time.Sleep(20 * time.Millisecond) // 让其余调用开始等待
	close(release)
	first := <-results
	for range n - 1 {
		require.Same(t, first, <-results)
	}
	require.Equal(t, int32(1), loads.Load(), "同 key 并发只请求一次上游")

	// 并发失败也只请求一次，失败结果共用但不缓存。
	boom := errors.New("boom")
	release = make(chan struct{})
	loads.Store(0)
	errs := make(chan error, n)
	for range n {
		go func() {
			_, err := c.Do(context.Background(), "c", func(context.Context) (*int, error) {
				loads.Add(1)
				<-release
				return nil, boom
			})
			errs <- err
		}()
	}
	require.Eventually(t, func() bool { return loads.Load() == 1 }, time.Second, time.Millisecond)
	time.Sleep(20 * time.Millisecond)
	close(release)
	for range n {
		require.ErrorIs(t, <-errs, boom)
	}
	require.Equal(t, int32(1), loads.Load())
	_, ok := c.Get("c")
	require.False(t, ok)
}

// TestLeaderCancelled 是加载的调用方取消时，等待的调用方不受影响，自己重新加载。
func TestLeaderCancelled(t *testing.T) {
	c := New[string, int](Options{TTL: time.Minute})
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	leader := make(chan error, 1)
	go func() {
		_, err := c.Do(ctx, "a", func(ctx context.Context) (int, error) {
			close(started)
			<-ctx.Done()
			return 0, ctx.Err()
		})
		leader <- err
	}()
	<-started
	var loads atomic.Int32
	waiter := make(chan int, 1)
	go func() {
		v, err := c.Do(context.Background(), "a", func(context.Context) (int, error) { loads.Add(1); return 9, nil })
		assert.NoError(t, err)
		waiter <- v
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	require.ErrorIs(t, <-leader, context.Canceled)
	require.Equal(t, 9, <-waiter, "等待的调用方重新加载")
	require.Equal(t, int32(1), loads.Load())
	v, ok := c.Get("a")
	require.True(t, ok)
	require.Equal(t, 9, v)
}

// TestWaiterCancelled 是等待的调用方自己取消时立即返回，不影响正在进行的加载。
func TestWaiterCancelled(t *testing.T) {
	c := New[string, int](Options{TTL: time.Minute})
	release := make(chan struct{})
	started := make(chan struct{})
	leader := make(chan int, 1)
	go func() {
		v, err := c.Do(context.Background(), "a", func(context.Context) (int, error) {
			close(started)
			<-release
			return 3, nil
		})
		assert.NoError(t, err)
		leader <- v
	}()
	<-started
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := c.Do(ctx, "a", func(context.Context) (int, error) { t.Fatal("不应加载"); return 0, nil })
	require.ErrorIs(t, err, context.Canceled)
	close(release)
	require.Equal(t, 3, <-leader)
	v, ok := c.Get("a")
	require.True(t, ok)
	require.Equal(t, 3, v)
}

// TestPanic 是加载 panic 时 panic 继续向上抛，等待的调用方得到 ErrInterrupted，之后可以重新加载。
func TestPanic(t *testing.T) {
	c := New[string, int](Options{TTL: time.Minute})
	release := make(chan struct{})
	started := make(chan struct{})
	panicked := make(chan any, 1)
	go func() {
		defer func() { panicked <- recover() }()
		_, _ = c.Do(context.Background(), "a", func(context.Context) (int, error) {
			close(started)
			<-release
			panic("boom")
		})
	}()
	<-started
	waiter := make(chan error, 1)
	go func() {
		_, err := c.Do(context.Background(), "a", func(context.Context) (int, error) { return 1, nil })
		waiter <- err
	}()
	time.Sleep(20 * time.Millisecond)
	close(release)
	require.Equal(t, "boom", <-panicked)
	require.ErrorIs(t, <-waiter, ErrInterrupted)
	v, err := c.Do(context.Background(), "a", func(context.Context) (int, error) { return 1, nil })
	require.NoError(t, err)
	require.Equal(t, 1, v)
}
