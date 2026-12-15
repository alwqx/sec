package app

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"

	"github.com/alwqx/sec/version"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

// fakeUpdatePlatform 把自动更新的平台和程序位置替换为测试值。
func fakeUpdatePlatform(t *testing.T, goos, exe string) {
	t.Helper()
	previousGOOS, previousExe, previousRun := updateGOOS, updateExecutable, runUpdateCommand
	t.Cleanup(func() { updateGOOS, updateExecutable, runUpdateCommand = previousGOOS, previousExe, previousRun })
	updateGOOS = goos
	updateExecutable = func() (string, error) { return exe, nil }
}

func zipBytes(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	file, err := writer.Create(name)
	require.NoError(t, err)
	_, err = file.Write(content)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	return buffer.Bytes()
}

func TestSwapPathRollsBack(t *testing.T) {
	dir := t.TempDir()
	current, replacement, backup := filepath.Join(dir, "a"), filepath.Join(dir, "b"), filepath.Join(dir, "a.old")
	require.NoError(t, os.WriteFile(current, []byte("old"), 0o644))
	// 新文件不存在：放入失败后旧文件应还原。
	require.Error(t, swapPath(current, replacement, backup))
	data, err := os.ReadFile(current)
	require.NoError(t, err)
	require.Equal(t, "old", string(data))
	require.NoFileExists(t, backup)

	require.NoError(t, os.WriteFile(replacement, []byte("new"), 0o644))
	require.NoError(t, swapPath(current, replacement, backup))
	data, _ = os.ReadFile(current)
	require.Equal(t, "new", string(data))
	data, _ = os.ReadFile(backup)
	require.Equal(t, "old", string(data))
}

func TestInstallWindows(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, windowsExeName)
	require.NoError(t, os.WriteFile(exe, []byte("old"), 0o755))
	archive := filepath.Join(t.TempDir(), "update.zip")

	require.NoError(t, os.WriteFile(archive, zipBytes(t, "other.exe", []byte("x")), 0o600))
	require.ErrorContains(t, installWindows(archive, exe), "没有 sec-desktop.exe")

	require.NoError(t, os.WriteFile(archive, zipBytes(t, windowsExeName, []byte("new")), 0o600))
	require.NoError(t, installWindows(archive, exe))
	data, _ := os.ReadFile(exe)
	require.Equal(t, "new", string(data))
	data, _ = os.ReadFile(exe + ".old")
	require.Equal(t, "old", string(data))
	require.NoFileExists(t, exe+".new")

	// 再次更新时覆盖上次留下的 .old，启动清理会删掉它。
	require.NoError(t, installWindows(archive, exe))
	fakeUpdatePlatform(t, "windows", exe)
	require.NoError(t, os.WriteFile(exe+".new", []byte("staging"), 0o755))
	CleanupUpdateLeftovers(false)
	require.NoFileExists(t, exe+".old")
	require.FileExists(t, exe+".new", "普通启动不删安装中途的文件")
	CleanupUpdateLeftovers(true)
	require.NoFileExists(t, exe+".new")
	require.FileExists(t, exe)
}

func TestMacBundle(t *testing.T) {
	bundle, err := macBundle(filepath.FromSlash("/Applications/sec.app/Contents/MacOS/sec-desktop"))
	require.NoError(t, err)
	require.Equal(t, filepath.FromSlash("/Applications/sec.app"), bundle)
	// 外接磁盘上的安装位置可以更新；直接从 DMG 运行由 checkInstallDir 发现目录只读。
	bundle, err = macBundle(filepath.FromSlash("/Volumes/Data/Applications/sec.app/Contents/MacOS/sec-desktop"))
	require.NoError(t, err)
	require.Equal(t, filepath.FromSlash("/Volumes/Data/Applications/sec.app"), bundle)
	for _, exe := range []string{
		"/usr/local/bin/sec-desktop",
		"/private/var/folders/x/T/AppTranslocation/ABC/d/sec.app/Contents/MacOS/sec-desktop",
	} {
		_, err = macBundle(filepath.FromSlash(exe))
		require.Error(t, err, exe)
	}
}

func TestInstallMac(t *testing.T) {
	parent := t.TempDir()
	bundle := filepath.Join(parent, "sec.app")
	exe := filepath.Join(bundle, "Contents", "MacOS", "sec-desktop")
	require.NoError(t, os.MkdirAll(filepath.Dir(exe), 0o755))
	require.NoError(t, os.WriteFile(exe, []byte("old"), 0o755))
	fakeUpdatePlatform(t, "darwin", exe)
	var commands []string
	runUpdateCommand = func(ctx context.Context, name string, args ...string) error {
		commands = append(commands, filepath.Base(name)+" "+args[0])
		switch {
		case name == "/usr/bin/hdiutil" && args[0] == "attach":
			app := filepath.Join(args[3], "sec.app", "Contents", "MacOS")
			require.NoError(t, os.MkdirAll(app, 0o755))
			return os.WriteFile(filepath.Join(app, "sec-desktop"), []byte("new"), 0o755)
		case name == "/usr/bin/ditto":
			return os.CopyFS(args[1], os.DirFS(args[0]))
		}
		return nil
	}
	tmp := t.TempDir()
	require.NoError(t, installMac(context.Background(), filepath.Join(tmp, "sec.dmg"), exe, tmp))
	require.Equal(t, []string{"hdiutil attach", "ditto " + filepath.Join(tmp, "mnt", "sec.app"), "codesign --verify", "hdiutil detach"}, commands)
	data, err := os.ReadFile(exe)
	require.NoError(t, err)
	require.Equal(t, "new", string(data))
	old, _ := filepath.Glob(filepath.Join(parent, macOldBundlePrefix+"*"))
	require.Len(t, old, 1)
	staging := filepath.Join(parent, macNewBundlePrefix+"x")
	require.NoError(t, os.Mkdir(staging, 0o755))
	CleanupUpdateLeftovers(false)
	entries, _ := os.ReadDir(parent)
	require.Len(t, entries, 2, "普通启动只删旧版本，保留安装中途的目录")
	CleanupUpdateLeftovers(true)
	entries, _ = os.ReadDir(parent)
	require.Len(t, entries, 1, "只留下新的 sec.app")
}

func TestHandleUpdateInstall(t *testing.T) {
	defer gock.Off()
	previous := version.Version
	defer func() { version.Version = previous }()
	version.Version = "v0.3.9"
	dir := t.TempDir()
	exe := filepath.Join(dir, windowsExeName)
	require.NoError(t, os.WriteFile(exe, []byte("old"), 0o755))
	fakeUpdatePlatform(t, "windows", exe)

	tag, name := "v0.4.0", "sec-v0.4.0-desktop-windows-"+runtime.GOARCH+".zip"
	payload := zipBytes(t, windowsExeName, []byte("new"))
	sum := sha256.Sum256(payload)
	assetJSON := func(digest string) string {
		return `{"tag_name":"` + tag + `","assets":[{"name":"` + name + `","browser_download_url":"https://github.com/alwqx/sec/releases/download/` + tag + `/` + name + `","size":` + strconv.Itoa(len(payload)) + `,"digest":"` + digest + `"}]}`
	}
	s := &desktopServer{token: "secret"}
	call := func(method, path string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, nil)
		request.AddCookie(&http.Cookie{Name: "sec_token", Value: "secret"})
		response := httptest.NewRecorder()
		s.Handler().ServeHTTP(response, request)
		return response
	}
	if runtime.GOARCH != "amd64" {
		t.Skip("Windows Desktop 安装包只发布 amd64")
	}

	// 检查更新时告诉前端可以自动更新。
	gock.New("https://api.github.com").Get("/repos/alwqx/sec/releases/latest").Reply(200).BodyString(assetJSON("sha256:" + hex.EncodeToString(sum[:])))
	response := call("GET", "/api/v1/updates")
	require.Equal(t, 200, response.Code)
	require.Contains(t, response.Body.String(), `"auto_update":true`)

	// 校验值不符时拒绝安装，当前程序不变。
	gock.New("https://api.github.com").Get("/repos/alwqx/sec/releases/latest").Reply(200).BodyString(assetJSON("sha256:00"))
	gock.New("https://github.com").Get("/alwqx/sec/releases/download/" + tag + "/" + name).Reply(200).Body(bytes.NewReader(payload))
	response = call("POST", "/api/v1/updates/install")
	require.Equal(t, http.StatusBadGateway, response.Code)
	require.Contains(t, response.Body.String(), "sha256")
	data, _ := os.ReadFile(exe)
	require.Equal(t, "old", string(data))

	gock.New("https://api.github.com").Get("/repos/alwqx/sec/releases/latest").Reply(200).BodyString(assetJSON("sha256:" + hex.EncodeToString(sum[:])))
	gock.New("https://github.com").Get("/alwqx/sec/releases/download/" + tag + "/" + name).Reply(200).Body(bytes.NewReader(payload))
	response = call("POST", "/api/v1/updates/install")
	require.Equal(t, 200, response.Code, response.Body.String())
	var result struct {
		Version         string `json:"version"`
		RestartRequired bool   `json:"restart_required"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
	require.Equal(t, tag, result.Version)
	require.True(t, result.RestartRequired)
	data, _ = os.ReadFile(exe)
	require.Equal(t, "new", string(data))
	require.True(t, gock.IsDone())

	// 已安装、等待重启：不再重复下载。
	response = call("POST", "/api/v1/updates/install")
	require.Equal(t, 200, response.Code)
	require.Contains(t, response.Body.String(), tag)
}

func TestHandleUpdateInstallRefusals(t *testing.T) {
	defer gock.Off()
	previous := version.Version
	defer func() { version.Version = previous }()
	fakeUpdatePlatform(t, "windows", filepath.Join(t.TempDir(), windowsExeName))
	post := func(s *desktopServer) *httptest.ResponseRecorder {
		request := httptest.NewRequest("POST", "/api/v1/updates/install", nil)
		request.AddCookie(&http.Cookie{Name: "sec_token", Value: "secret"})
		response := httptest.NewRecorder()
		s.Handler().ServeHTTP(response, request)
		return response
	}
	response := post(&desktopServer{token: "secret", web: true})
	require.Equal(t, 400, response.Code)
	require.Contains(t, response.Body.String(), "sec upgrade")
	require.Equal(t, 403, post(&desktopServer{token: "other"}).Code)

	// 开发版本和已是最新都不自动替换。
	for _, current := range []string{"", "v0.4.0", "v0.5.0"} {
		version.Version = current
		gock.New("https://api.github.com").Get("/repos/alwqx/sec/releases/latest").Reply(200).BodyString(`{"tag_name":"v0.4.0","assets":[]}`)
		require.Equal(t, http.StatusConflict, post(&desktopServer{token: "secret"}).Code, current)
	}
	version.Version = "v0.3.0"
	gock.New("https://api.github.com").Get("/repos/alwqx/sec/releases/latest").Reply(200).BodyString(`{"tag_name":"v0.4.0","assets":[]}`)
	require.Equal(t, http.StatusNotFound, post(&desktopServer{token: "secret"}).Code)

	updateGOOS = "linux"
	require.Equal(t, 400, post(&desktopServer{token: "secret"}).Code)
}

func TestCheckInstallDir(t *testing.T) {
	fakeUpdatePlatform(t, "darwin", "")
	dir := t.TempDir()
	require.NoError(t, checkInstallDir(dir))
	entries, _ := os.ReadDir(dir)
	require.Empty(t, entries, "检查后不留下文件")
	require.ErrorContains(t, checkInstallDir(filepath.Join(dir, "missing")), "没有写入")
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("Windows 和 root 下只读权限不生效")
	}
	readonly := filepath.Join(dir, "readonly")
	require.NoError(t, os.Mkdir(readonly, 0o500))
	t.Cleanup(func() { _ = os.Chmod(readonly, 0o700) })
	require.ErrorContains(t, checkInstallDir(readonly), "没有写入")
}
