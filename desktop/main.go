//go:build windows || darwin

package main

import (
	"context"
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

	"github.com/alwqx/sec/desktop/app"
	"github.com/webview/webview_go"
)

func main() {
	started := time.Now()
	dev := flag.Bool("dev", false, "开发模式：加载 Vite dev server（5173）并打开 CORS")
	debug := flag.Bool("debug", false, "开启 debug 日志与 WebView 调试工具")
	waitPID := flag.Int("wait-pid", 0, "自动更新后重启时使用：等待旧版本进程退出再打开窗口")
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

	// 自动更新重启时先等旧版本退出，再清理它留下的旧文件。
	app.WaitForExit(*waitPID, 15*time.Second)
	app.CleanupUpdateLeftovers(*waitPID > 0)
	if *waitPID > 0 {
		// 启动耗时不计入等待旧版本退出的时间。
		started = time.Now()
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

	backend := app.New(app.Options{Dev: *dev})
	srv := &http.Server{Handler: backend.Handler()}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("http server", "error", err)
		}
	}()

	backend.RecordLaunch(time.Since(started))
	telemetryCtx, stopTelemetry := context.WithCancel(context.Background())
	defer stopTelemetry()
	go backend.RunTelemetry(telemetryCtx)

	// 窗口在进程内打开启动链接，凭据不经过命令行或其他进程。
	url := backend.LaunchURL(fmt.Sprintf("http://127.0.0.1:%d/", port))
	if *dev {
		url = "http://localhost:5173/"
	}

	// webview 必须在主线程创建与运行（webview_go 的 init 会 LockOSThread）。
	w := webview.New(*debug)
	defer w.Destroy()
	w.SetTitle("SEC · 研究工作台")
	w.SetSize(1180, 780, webview.HintNone)
	if err := w.Bind("secOpenDisclosure", app.OpenDisclosure); err != nil {
		slog.Error("绑定原文浏览器入口失败", "error", err)
	}
	if err := w.Bind("secOpenDownloadFolder", backend.OpenDownloadFolder); err != nil {
		slog.Error("绑定下载目录入口失败", "error", err)
	}
	if err := w.Bind("secOpenShare", app.OpenShare); err != nil {
		slog.Error("绑定分享入口失败", "error", err)
	}
	if err := w.Bind("secOpenRelease", app.OpenRelease); err != nil {
		slog.Error("绑定 Release 入口失败", "error", err)
	}
	// 自动更新安装完成后由前端调用：启动新版本，再关闭当前窗口退出。
	if err := w.Bind("secRestartForUpdate", func() error {
		if err := backend.RestartForUpdate(detachProcess); err != nil {
			return err
		}
		w.Dispatch(w.Terminate)
		return nil
	}); err != nil {
		slog.Error("绑定更新重启入口失败", "error", err)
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
	// 窗口关闭后冲刷埋点，最多等待 1.5 秒，不卡住退出。
	backend.FlushTelemetry(app.TelemetryExitFlushTimeout)
}
