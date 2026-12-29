package edgar

import (
	"os"
	"testing"
	"time"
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
	old := minInterval
	minInterval = d
	t.Cleanup(func() { minInterval = old })
}
