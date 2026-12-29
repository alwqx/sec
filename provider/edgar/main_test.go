package edgar

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestMain 把全局限速间隔调小：mock 请求不需要遵守 SEC 的每秒 10 个限制，
// 否则整个包的测试会在限速上空等几十秒。需要验证限速的测试用 setMinInterval 临时调回。
func TestMain(m *testing.M) {
	minInterval = time.Millisecond
	os.Exit(m.Run())
}

// setMinInterval 在当前测试内临时设置全局限速间隔，结束后恢复。
func setMinInterval(t *testing.T, d time.Duration) {
	t.Helper()
	// wait 在 throttle 锁内读取 minInterval，这里同样加锁，避免和残留或并行的请求竞争。
	throttle.Lock()
	old := minInterval
	minInterval = d
	throttle.Unlock()
	t.Cleanup(func() {
		throttle.Lock()
		minInterval = old
		throttle.Unlock()
	})
}

// TestWaitCanceledContext 验证已取消的 ctx 直接返回取消错误，也不占用限速名额：
// 即使限速间隔很长，下一次正常请求也不必等待。
func TestWaitCanceledContext(t *testing.T) {
	setMinInterval(t, time.Hour)
	throttle.Lock()
	throttle.last = time.Time{}
	throttle.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for range 3 {
		require.ErrorIs(t, wait(ctx), context.Canceled)
	}
	start := time.Now()
	require.NoError(t, wait(context.Background()))
	require.Less(t, time.Since(start), time.Second, "已取消的请求不应推后下一次请求")
}
