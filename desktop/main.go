//go:build windows || darwin

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/alwqx/sec/provider/metal"
	"github.com/webview/webview_go"
)

func main() {
	dev := flag.Bool("dev", false, "开发模式：加载 Vite dev server（5173）并打开 CORS")
	debug := flag.Bool("debug", false, "开启 debug 日志与 WebView 调试工具")
	flag.Parse()

	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))

	// Windows 缺少 WebView2 运行时时 webview 只会打开空白窗口，先检查并提示安装。
	if !ensureWebViewRuntime() {
		os.Exit(1)
	}

	// 监听随机端口；dev 模式固定 3001，便于 Vite 代理。
	addr := "127.0.0.1:0"
	if *dev {
		addr = "127.0.0.1:3001"
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		slog.Error("监听端口失败", "error", err)
		os.Exit(1)
	}
	port := ln.Addr().(*net.TCPAddr).Port

	// 上海黄金交易所的频率限制很低，切换贵金属品种和区间时复用 10 分钟内的数据。
	metal.CacheTTL = 10 * time.Minute
	backend := &desktopServer{token: newToken(), dev: *dev}
	srv := &http.Server{Handler: backend.publicHandler()}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("http server", "error", err)
		}
	}()

	url := fmt.Sprintf("http://127.0.0.1:%d/", port)
	if *dev {
		url = "http://localhost:5173/"
	}

	// webview 必须在主线程创建与运行（webview_go 的 init 会 LockOSThread）。
	w := webview.New(*debug)
	defer w.Destroy()
	w.SetTitle("SEC · 研究工作台")
	w.SetSize(1180, 780, webview.HintNone)
	if err := w.Bind("secOpenDisclosure", openDisclosure); err != nil {
		slog.Error("绑定原文浏览器入口失败", "error", err)
	}
	if err := w.Bind("secOpenDownloadFolder", backend.openDownloadFolder); err != nil {
		slog.Error("绑定下载目录入口失败", "error", err)
	}
	if err := w.Bind("secOpenRelease", openRelease); err != nil {
		slog.Error("绑定 Release 入口失败", "error", err)
	}
	w.Navigate(url)

	// 信号处理：优雅关闭 HTTP server 并退出 WebView 主循环。
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		w.Terminate()
	}()

	w.Run()
}

// newToken 生成随机鉴权 token。
func newToken() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}
