package utils

import (
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"sync"
	"time"
)

// DefaultBodyLimit 是没有特别约定时响应体的最大字节数，远大于正常行情、公告接口的响应，
// 只用来防止上游异常（如错误页、无限流）把进程内存撑满。
const DefaultBodyLimit int64 = 32 << 20

// ErrBodyTooLarge 表示响应体超过 ReadBody 的上限。
var ErrBodyTooLarge = errors.New("响应超过大小上限")

// ReadBody 最多读取 limit 字节；超过时返回 ErrBodyTooLarge，而不是把截断的内容交给调用方解析。
// limit <= 0 时使用 DefaultBodyLimit。
func ReadBody(r io.Reader, limit int64) ([]byte, error) {
	if limit <= 0 {
		limit = DefaultBodyLimit
	}
	if limit == math.MaxInt64 {
		// limit+1 会溢出成负数，LimitReader 会立即返回 EOF；不限制时直接全部读取。
		return io.ReadAll(r)
	}
	body, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("%w（%s）", ErrBodyTooLarge, HumanByte(float64(limit)))
	}
	return body, nil
}

// clients 按超时时间复用 http.Client。Transport 留空，请求时才取 http.DefaultTransport，
// 连接池全局共享，测试里替换 DefaultTransport（如 gock）也照样生效。
var clients sync.Map // time.Duration -> *http.Client

func clientFor(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = defaultHttpTimeout
	}
	if c, ok := clients.Load(timeout); ok {
		return c.(*http.Client)
	}
	c, _ := clients.LoadOrStore(timeout, &http.Client{Timeout: timeout})
	return c.(*http.Client)
}
