package web

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/alwqx/sec/desktop/app"
	"github.com/stretchr/testify/require"
)

func TestServeWorkbench(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	var out bytes.Buffer
	opened := make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, ln, app.New(app.Options{Web: true, Token: strings.Repeat("ab", 16)}), &out, func(url string) error { opened <- url; return nil })
	}()
	var launch string
	select {
	case launch = <-opened:
	case <-time.After(5 * time.Second):
		t.Fatal("没有打开浏览器")
	}
	base := "http://127.0.0.1:" + strings.TrimPrefix(ln.Addr().String(), "127.0.0.1:") + "/"
	require.True(t, strings.HasPrefix(launch, base+"?launch="), launch)

	newClient := func() *http.Client {
		jar, err := cookiejar.New(nil)
		require.NoError(t, err)
		return &http.Client{Jar: jar, Timeout: 5 * time.Second}
	}
	get := func(client *http.Client, url string) (int, string) {
		response, err := client.Get(url)
		require.NoError(t, err)
		defer response.Body.Close()
		body, _ := io.ReadAll(response.Body)
		return response.StatusCode, string(body)
	}
	// 本机其他进程直接访问端口：首页不下发 token，接口拒绝。
	other := newClient()
	status, body := get(other, base)
	require.Equal(t, http.StatusForbidden, status)
	require.Contains(t, body, "启动链接")
	status, _ = get(other, base+"api/v1/version")
	require.Equal(t, http.StatusForbidden, status)

	// 浏览器打开启动链接后拿到 cookie，凭据随即作废。
	browser := newClient()
	status, _ = get(browser, launch)
	require.NotEqual(t, http.StatusForbidden, status)
	status, body = get(browser, base+"api/v1/version")
	require.Equal(t, http.StatusOK, status)
	require.Contains(t, body, `"mode":"web"`)
	status, _ = get(other, launch)
	require.Equal(t, http.StatusForbidden, status, "启动链接只能用一次")
	status, _ = get(other, base+"api/v1/version")
	require.Equal(t, http.StatusForbidden, status)

	cancel()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("没有退出")
	}
	// 终端打印的链接和打开浏览器用的是不同的凭据。
	printed := regexp.MustCompile(`只能用一次）：(\S+)`).FindStringSubmatch(out.String())
	require.Len(t, printed, 2)
	require.NotEqual(t, launch, printed[1])
	require.Contains(t, out.String(), "SEC 研究工作台已启动："+base)
	require.Contains(t, out.String(), "已退出")
}

func TestLoadTokenPersists(t *testing.T) {
	dir := t.TempDir()
	token, err := loadToken(dir)
	require.NoError(t, err)
	require.Regexp(t, `^[0-9a-f]{32}$`, token)
	again, err := loadToken(dir)
	require.NoError(t, err)
	require.Equal(t, token, again, "重启后 token 不变，浏览器 cookie 继续有效")
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, "token"))
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}
	// 内容被改坏时重新生成。
	require.NoError(t, os.WriteFile(filepath.Join(dir, "token"), []byte("short"), 0o644))
	fresh, err := loadToken(dir)
	require.NoError(t, err)
	require.Regexp(t, `^[0-9a-f]{32}$`, fresh)
	require.NotEqual(t, token, fresh)
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, "token"))
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "改名覆盖，不沿用旧文件的宽松权限")
	}
}

func TestWriteOpenPage(t *testing.T) {
	dir := t.TempDir()
	path, err := writeOpenPage(dir, "http://127.0.0.1:8686/?launch=abc&x=<y>")
	require.NoError(t, err)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(data), `content="0;url=http://127.0.0.1:8686/?launch=abc&amp;x=&lt;y&gt;"`)
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "启动页含一次性凭据，只有本人可读")
	}
}

func TestWebRejectsInvalidPort(t *testing.T) {
	cmd := NewWebCLI()
	cmd.SetArgs([]string{"--port", "70000", "--open=false"})
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	require.ErrorContains(t, cmd.Execute(), "端口 70000 无效")
}

func TestWebReportsBusyPort(t *testing.T) {
	withUI(t, fstest.MapFS{"index.html": {Data: []byte("<html></html>")}})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()
	cmd := NewWebCLI()
	cmd.SetArgs([]string{"--port", strings.TrimPrefix(ln.Addr().String(), "127.0.0.1:"), "--open=false"})
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	require.ErrorContains(t, cmd.Execute(), "可能已被占用")
}

func TestWebRequiresBuiltUI(t *testing.T) {
	// go install 得到的二进制只有占位文件，要提示怎样拿到带界面的版本，而不是起一个打不开的服务。
	withUI(t, fstest.MapFS{"placeholder.txt": {Data: []byte("x")}})
	cmd := NewWebCLI()
	cmd.SetArgs([]string{"--port", "0", "--open=false"})
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	require.ErrorContains(t, cmd.Execute(), "未内嵌网页界面")
}

func withUI(t *testing.T, fsys fs.FS) {
	previous := uiFS
	uiFS = func() (fs.FS, error) { return fsys, nil }
	t.Cleanup(func() { uiFS = previous })
}
