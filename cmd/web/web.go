// Package web 实现 sec web：在本机起 HTTP 服务，用浏览器使用和 Desktop 一样的研究工作台。
// 接口、鉴权和前端都来自 desktop/app 与 desktop/ui，设计见 docs/web.md。
package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/alwqx/sec/desktop/app"
	"github.com/alwqx/sec/desktop/ui"
	"github.com/alwqx/sec/utils"
	"github.com/spf13/cobra"
)

// DefaultPort 是 sec web 的默认端口，固定端口便于收藏页面。
const DefaultPort = 8686

func NewWebCLI() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "web",
		Short: "Serve the SEC research workbench (same as sec Desktop) in your browser",
		Long: "Serve the SEC research workbench on 127.0.0.1 and open it in the default browser.\n" +
			"The pages and features are the same as sec Desktop. Only this computer can access it. Press Ctrl+C to stop.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			started := time.Now()
			level := slog.LevelInfo
			if debug, _ := cmd.Flags().GetBool("debug"); debug {
				level = slog.LevelDebug
			}
			slog.SetDefault(slog.New(slog.NewTextHandler(cmd.ErrOrStderr(), &slog.HandlerOptions{Level: level})))
			port, _ := cmd.Flags().GetInt("port")
			if port < 0 || port > 65535 {
				return fmt.Errorf("端口 %d 无效，应在 0-65535 之间（0 表示随机端口）", port)
			}
			if err := checkUI(); err != nil {
				return err
			}
			ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
			if err != nil {
				return fmt.Errorf("监听端口 %d 失败，可能已被占用，可用 --port 换一个端口：%w", port, err)
			}
			dir, err := webDir()
			if err != nil {
				_ = ln.Close()
				return err
			}
			token, err := loadToken(dir)
			if err != nil {
				_ = ln.Close()
				return err
			}
			var open func(string) error
			if browser, _ := cmd.Flags().GetBool("open"); browser {
				open = func(url string) error { return openViaFile(dir, url) }
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			backend := app.New(app.Options{Web: true, Token: token})
			backend.RecordLaunch(time.Since(started))
			return serve(ctx, ln, backend, cmd.OutOrStdout(), open)
		},
	}
	cmd.Flags().IntP("port", "p", DefaultPort, "Port to listen on 127.0.0.1 (0 picks a random free port)")
	cmd.Flags().Bool("open", true, "Open the workbench in the default browser")
	cmd.Flags().BoolP("debug", "D", false, "Write debug logs to stderr")
	return cmd
}

// uiFS 返回内嵌的前端，测试中替换。
var uiFS = ui.FS

// checkUI 确认二进制内嵌了前端。go install 或未执行 npm run build 的构建只有占位文件。
func checkUI() error {
	fsys, err := uiFS()
	if err == nil {
		_, err = fs.Stat(fsys, "index.html")
	}
	if err != nil {
		return errors.New("当前 sec 未内嵌网页界面：请使用 GitHub Release 发布的二进制，或先在 desktop/ui 执行 npm ci && npm run build 再编译")
	}
	return nil
}

// serve 在 ln 上提供工作台，打印访问地址和一次性启动链接，按需打开浏览器，ctx 结束后优雅退出。
// 浏览器和终端各用一个启动凭据，互不影响。
func serve(ctx context.Context, ln net.Listener, backend *app.Server, out io.Writer, open func(string) error) error {
	url := fmt.Sprintf("http://127.0.0.1:%d/", ln.Addr().(*net.TCPAddr).Port)
	srv := &http.Server{Handler: backend.Handler(), ReadHeaderTimeout: 10 * time.Second}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	telemetryCtx, stopTelemetry := context.WithCancel(ctx)
	defer stopTelemetry()
	go backend.RunTelemetry(telemetryCtx)
	// 退出前冲刷埋点，最多等待 1.5 秒，不卡住关闭。
	defer backend.FlushTelemetry(app.TelemetryExitFlushTimeout)

	fmt.Fprintf(out, "SEC 研究工作台已启动：%s\n", url)
	fmt.Fprintf(out, "在其他浏览器首次打开请访问（只能用一次）：%s\n", backend.LaunchURL(url))
	fmt.Fprintln(out, "仅本机可访问，按 Ctrl+C 退出。")
	if open != nil {
		if err := open(backend.LaunchURL(url)); err != nil {
			fmt.Fprintln(out, err)
		}
	}

	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	// AI 流式回答等长连接可能超过等待时间，超时后直接关闭。
	if err := srv.Shutdown(shutdownCtx); err != nil {
		_ = srv.Close()
	}
	fmt.Fprintln(out, "SEC 研究工作台已退出。")
	return nil
}

// webDir 返回 sec web 的私有目录 ~/.sec/web（0700），存放 token 和启动页。
func webDir() (string, error) {
	dir, err := utils.SecDir("web")
	if err != nil {
		return "", fmt.Errorf("创建 ~/.sec/web 失败：%w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return "", fmt.Errorf("设置 ~/.sec/web 权限失败：%w", err)
	}
	return dir, nil
}

// tokenPattern 是 token 文件的合法内容：32 位十六进制。
var tokenPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// loadToken 读取 ~/.sec/web/token；不存在或内容无效时生成新的并以 0600 写入。
// token 跨重启不变，浏览器 cookie 才能在重启后继续有效；删除这个文件即可让所有浏览器的登录失效。
func loadToken(dir string) (string, error) {
	path := filepath.Join(dir, "token")
	if data, err := os.ReadFile(path); err == nil {
		if token := strings.TrimSpace(string(data)); tokenPattern.MatchString(token) {
			_ = os.Chmod(path, 0o600)
			return token, nil
		}
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("生成访问 token 失败：%w", err)
	}
	token := hex.EncodeToString(b)
	if err := writePrivate(path, []byte(token+"\n")); err != nil {
		return "", fmt.Errorf("保存访问 token 失败：%w", err)
	}
	return token, nil
}

// openViaFile 把启动链接写进 0600 的本地跳转页，再让浏览器打开这个文件。
// 启动凭据不出现在 xdg-open、open 等子进程的参数里，其他账户无法从进程列表读到。
func openViaFile(dir, url string) error {
	path, err := writeOpenPage(dir, url)
	if err != nil {
		return fmt.Errorf("写入启动页失败，请手动访问上面的链接：%w", err)
	}
	return app.OpenBrowser(path)
}

// writeOpenPage 写入跳转到 url 的启动页，返回文件路径。
func writeOpenPage(dir, url string) (string, error) {
	path := filepath.Join(dir, "open.html")
	escaped := html.EscapeString(url)
	page := `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta http-equiv="refresh" content="0;url=` + escaped +
		`"><title>SEC · 研究工作台</title></head><body><p>正在打开 SEC 研究工作台…</p></body></html>` + "\n"
	return path, writePrivate(path, []byte(page))
}

// writePrivate 以 0600 权限写文件：先写同目录临时文件再改名，已有文件的宽松权限不会沿用。
func writePrivate(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
