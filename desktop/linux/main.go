//go:build linux

// Command linux 是 sec Desktop 的 Linux 入口：用 Wails v3（GTK4 + WebKitGTK 6.0）打开窗口，
// 加载 desktop/app 提供的本地服务和内嵌前端，与 macOS / Windows 版（desktop/main.go，webview_go）共用后端和页面。
// 放在独立的 Go 模块里，Wails 的依赖不进入 sec 主模块。构建方法见 docs/desktop.md 的「Linux（Wails v3）」。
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
	"time"

	"github.com/alwqx/sec/desktop/app"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func main() {
	started := time.Now()
	debug := flag.Bool("debug", false, "开启 debug 日志与 WebView 调试工具")
	flag.Parse()
	if !hasDisplay(os.Getenv) {
		fmt.Fprintln(os.Stderr, "未检测到图形会话（DISPLAY 与 WAYLAND_DISPLAY 均未设置），无图形环境请改用 sec web")
		os.Exit(1)
	}
	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		slog.Error("监听端口失败", "error", err)
		os.Exit(1)
	}
	port := ln.Addr().(*net.TCPAddr).Port

	backend := app.New(app.Options{})
	secret := newSecret()
	// Linux 暂不提供自动更新，不注入 secRestartForUpdate，前端据此不显示「立即重启」。
	actions := nativeActions{
		"open-disclosure":      app.OpenDisclosure,
		"open-share":           app.OpenShare,
		"open-release":         app.OpenRelease,
		"open-download-folder": func(string) error { return backend.OpenDownloadFolder() },
	}
	srv := &http.Server{Handler: withNative(secret, actions, backend.Handler())}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("http server", "error", err)
		}
	}()

	backend.RecordLaunch(time.Since(started))
	telemetryCtx, stopTelemetry := context.WithCancel(context.Background())
	defer stopTelemetry()
	go backend.RunTelemetry(telemetryCtx)

	wails := application.New(application.Options{
		Name:  "SEC",
		Linux: application.LinuxOptions{ProgramName: "sec-desktop"},
	})
	origin := fmt.Sprintf("http://127.0.0.1:%d", port)
	// 窗口在进程内打开启动链接，凭据不经过命令行或其他进程。
	wails.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:           "SEC · 研究工作台",
		Width:           1180,
		Height:          780,
		URL:             backend.LaunchURL(origin + "/"),
		DevToolsEnabled: *debug,
		JS: bridgeJS(origin, secret, map[string]string{
			"secOpenDisclosure":     "open-disclosure",
			"secOpenShare":          "open-share",
			"secOpenRelease":        "open-release",
			"secOpenDownloadFolder": "open-download-folder",
		}),
	})

	// 复用 Wails v3 内置的 SIGINT/SIGTERM 处理器（触发 Quit 使 Run 返回），避免重复 Quit() 和启动竞态。
	runErr := wails.Run()
	if runErr != nil {
		slog.Error("窗口运行失败", "error", runErr)
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
	// 窗口关闭后冲刷埋点，最多等待 1.5 秒，不卡住退出。
	backend.FlushTelemetry(app.TelemetryExitFlushTimeout)
	if runErr != nil {
		os.Exit(1)
	}
}

// hasDisplay 判断当前环境是否有 X11 或 Wayland 图形会话。
func hasDisplay(getenv func(string) string) bool {
	return getenv("DISPLAY") != "" || getenv("WAYLAND_DISPLAY") != ""
}

// newSecret 生成原生能力接口的随机密钥。
func newSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
