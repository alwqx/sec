package utils

import (
	"bytes"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestReadBody 验证上限内完整读取，恰好等于上限也算合法，超过上限报 ErrBodyTooLarge 而不是返回截断内容。
func TestReadBody(t *testing.T) {
	body, err := ReadBody(strings.NewReader("hello"), 5)
	require.NoError(t, err)
	require.Equal(t, "hello", string(body))

	_, err = ReadBody(strings.NewReader("hello!"), 5)
	require.ErrorIs(t, err, ErrBodyTooLarge)

	// limit <= 0 使用默认上限。
	big := bytes.Repeat([]byte("a"), 1<<20)
	body, err = ReadBody(bytes.NewReader(big), 0)
	require.NoError(t, err)
	require.Len(t, body, len(big))

	// math.MaxInt64 不能因为 limit+1 溢出而静默返回空内容。
	body, err = ReadBody(strings.NewReader("hello"), math.MaxInt64)
	require.NoError(t, err)
	require.Equal(t, "hello", string(body))
}

// TestClientForReuse 验证相同超时复用同一个 client，0 与默认超时等价，不同超时互不影响。
func TestClientForReuse(t *testing.T) {
	require.Same(t, clientFor(0), clientFor(defaultHttpTimeout))
	require.Same(t, clientFor(3*time.Second), clientFor(3*time.Second))
	require.NotSame(t, clientFor(3*time.Second), clientFor(0))
	require.Equal(t, 3*time.Second, clientFor(3*time.Second).Timeout)
	require.Nil(t, clientFor(0).Transport, "Transport 留空才能在请求时使用 http.DefaultTransport")
}
