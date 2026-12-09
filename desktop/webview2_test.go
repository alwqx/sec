package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWebView2Usable(t *testing.T) {
	for value, want := range map[string]bool{
		`C:\Program Files (x86)\Microsoft\EdgeWebView\Application\131.0.2903.70`:   true,
		`C:\Program Files (x86)\Microsoft\EdgeWebView\Application\86.0.1150.0`:     true,
		`C:\Users\me\AppData\Local\Microsoft\EdgeWebView\Application\95.0.1020.53`: false, // 低于 1150
		`C:\Program Files (x86)\Microsoft\EdgeWebView\Application\`:                false,
		`C:\Program Files (x86)\Microsoft\EdgeWebView\Application\131.0`:           false,
		`131.0.2903.70`: false, // 没有路径分隔符，加载器同样找不到
		``:              false,
		`C:\EdgeWebView\Application\131.0.2903abc.1`: true,
		`C:\EdgeWebView\Application\131.0.abc.1`:     false,
	} {
		require.Equal(t, want, webView2Usable(value), value)
	}
}
