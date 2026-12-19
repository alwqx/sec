// Package app 是 sec 研究工作台的后端：本地 HTTP JSON API 加内嵌的 React 前端。
//
// Desktop（desktop/main.go，用系统 WebView 打开）和 sec web（cmd/web，用浏览器打开）共用这里的
// 接口、鉴权和页面，界面与功能保持一致。本包不带构建标签，Linux CI 上照常编译和测试。
package app

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"runtime"
	"time"

	"github.com/alwqx/sec/provider/metal"
	"github.com/alwqx/sec/telemetry"
)

// Options 配置工作台服务。
type Options struct {
	// Dev 开发模式：跳过鉴权并打开 CORS，供 Vite dev server（5173）直连。
	Dev bool
	// Web 表示由 sec web 在浏览器中提供：检查更新时不返回 Desktop 安装包，前端按 Web 版展示版本信息。
	Web bool
	// Token 是固定的访问 token（sec web 存在 ~/.sec/web/token），浏览器的 cookie 保留 30 天、跨重启有效。
	// 留空时每次启动随机生成，用会话 cookie（Desktop）。
	Token string
}

// Server 是工作台后端。接口和页面都要求 token cookie；cookie 只通过 LaunchURL 生成的一次性启动链接下发。
type Server struct {
	s *desktopServer
}

// New 创建工作台后端。
func New(opts Options) *Server {
	// 上海黄金交易所的频率限制很低，切换贵金属品种和区间时复用 10 分钟内的数据。
	metal.CacheTTL = 10 * time.Minute
	token := opts.Token
	if token == "" {
		token = newToken()
	}
	surface := telemetry.SurfaceDesktop
	if opts.Web {
		surface = telemetry.SurfaceWeb
	}
	return &Server{s: &desktopServer{token: token, dev: opts.Dev, web: opts.Web, persistentToken: opts.Token != "", telemetry: newTelemetryRecorder(surface)}}
}

// LaunchURL 返回带一次性凭据的启动链接，base 是首页地址（如 http://127.0.0.1:8686/）。
// 每次调用生成新的凭据，用一次后作废。
func (s *Server) LaunchURL(base string) string {
	return base + "?" + launchParam + "=" + s.s.launches.issue()
}

// Handler 返回对外服务的 handler：只接受本机 Host，接口需 token cookie。
func (s *Server) Handler() http.Handler {
	return s.s.publicHandler()
}

// OpenDownloadFolder 用系统文件管理器打开设置中的下载目录，供 Desktop 绑定到前端。
func (s *Server) OpenDownloadFolder() error {
	return s.s.openDownloadFolder()
}

// OpenDisclosure 校验后用系统浏览器打开巨潮资讯或 SEC EDGAR 原文。
func OpenDisclosure(raw string) error { return openDisclosure(raw) }

// OpenShare 校验后用系统浏览器打开 X 发帖页（x.com/intent/post），文案已预填。
func OpenShare(raw string) error { return openShare(raw) }

// OpenRelease 校验后用系统浏览器打开官方 Release 页面或安装包。
func OpenRelease(raw string) error { return openRelease(raw) }

// OpenBrowser 用系统默认浏览器打开 url，供 sec web 启动后自动打开页面。
func OpenBrowser(url string) error {
	var command *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		command = exec.Command("open", url)
	case "windows":
		command = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		command = exec.Command("xdg-open", url)
	}
	if err := command.Start(); err != nil {
		return errors.New("打开浏览器失败，请手动访问 " + url)
	}
	go func() { _ = command.Wait() }()
	return nil
}

// newToken 生成随机鉴权 token。
func newToken() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}
