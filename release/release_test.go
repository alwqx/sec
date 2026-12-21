package release

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func TestFetchLatestAndDesktopAsset(t *testing.T) {
	defer gock.Off()
	gock.New("https://api.github.com").Get("/repos/alwqx/sec/releases/latest").Reply(200).JSON(map[string]any{
		"tag_name": "v0.3.20", "assets": []Asset{
			{Name: "sec-v0.3.20-darwin-arm64.tar.gz", BrowserDownloadURL: "https://github.com/alwqx/sec/releases/download/v0.3.20/cli.tar.gz"},
			{Name: "sec-v0.3.20-desktop-darwin-arm64.dmg", BrowserDownloadURL: "https://github.com/alwqx/sec/releases/download/v0.3.20/sec-v0.3.20-desktop-darwin-arm64.dmg", Size: 1024},
			{Name: "sec-v0.3.20-windows-amd64.zip", BrowserDownloadURL: "https://github.com/alwqx/sec/releases/download/v0.3.20/sec-v0.3.20-windows-amd64.zip"},
			{Name: "sec-v0.3.20-desktop-windows-amd64.zip", BrowserDownloadURL: "https://github.com/alwqx/sec/releases/download/v0.3.20/sec-v0.3.20-desktop-windows-amd64.zip", Size: 2048},
			{Name: "sec-v0.3.20-linux-amd64.tar.gz", BrowserDownloadURL: "https://github.com/alwqx/sec/releases/download/v0.3.20/sec-v0.3.20-linux-amd64.tar.gz"},
			{Name: "sec-v0.3.20-desktop-linux-amd64.tar.gz", BrowserDownloadURL: "https://github.com/alwqx/sec/releases/download/v0.3.20/sec-v0.3.20-desktop-linux-amd64.tar.gz", Size: 4096},
		}})
	info, err := FetchLatest(context.Background())
	require.NoError(t, err)
	require.Equal(t, "v0.3.20", info.TagName)
	require.NotNil(t, DesktopAsset(info, "darwin", "arm64"))
	require.Nil(t, DesktopAsset(info, "darwin", "amd64"))
	require.Nil(t, DesktopAsset(info, "windows", "arm64"))
	linux := DesktopAsset(info, "linux", "amd64")
	require.NotNil(t, linux)
	require.Equal(t, "sec-v0.3.20-desktop-linux-amd64.tar.gz", linux.Name, "不能把 CLI 压缩包当作 Desktop 安装包")
	require.Nil(t, DesktopAsset(info, "linux", "arm64"), "该版本没有 arm64 包")
	infoWithArm64 := *info
	infoWithArm64.Assets = append(append([]Asset(nil), info.Assets...), Asset{
		Name:               "sec-v0.3.20-desktop-linux-arm64.tar.gz",
		BrowserDownloadURL: "https://github.com/alwqx/sec/releases/download/v0.3.20/sec-v0.3.20-desktop-linux-arm64.tar.gz",
		Size:               4096,
	})
	linuxArm64 := DesktopAsset(&infoWithArm64, "linux", "arm64")
	require.NotNil(t, linuxArm64)
	require.Equal(t, "sec-v0.3.20-desktop-linux-arm64.tar.gz", linuxArm64.Name)
	require.Nil(t, DesktopAsset(info, "linux", "386"))
	windows := DesktopAsset(info, "windows", "amd64")
	require.NotNil(t, windows)
	require.Equal(t, "sec-v0.3.20-desktop-windows-amd64.zip", windows.Name, "不能把 CLI 压缩包当作 Desktop 安装包")
	info.Assets[3].BrowserDownloadURL = "https://example.com/install.zip"
	require.Nil(t, DesktopAsset(info, "windows", "amd64"))
	info.Assets[1].BrowserDownloadURL = "https://example.com/install.dmg"
	require.Nil(t, DesktopAsset(info, "darwin", "arm64"))
}

func TestReleaseFailures(t *testing.T) {
	defer gock.Off()
	for _, tc := range []struct {
		status int
		body   string
	}{{403, `{}`}, {500, `{}`}, {200, `broken`}, {200, `{"tag_name":""}`}} {
		gock.New("https://api.github.com").Get("/repos/alwqx/sec/releases/latest").Reply(tc.status).BodyString(tc.body)
		_, err := FetchLatest(context.Background())
		require.Error(t, err)
	}
}

func TestVersionComparison(t *testing.T) {
	for _, tc := range []struct {
		current, latest string
		order           int
		known           bool
	}{
		{"v0.3.9", "v0.3.10", -1, true}, {"0.3.10", "v0.3.10", 0, true}, {"v0.4.0", "v0.3.10", 1, true},
		{"v1.0.0-rc.2", "v1.0.0-rc.10", -1, true}, {"v1.0.0-rc.1", "v1.0.0", -1, true}, {"v1.0.0+build1", "v1.0.0+build2", 0, true},
		{"", "v1.0.0", 0, false}, {"abcdef1", "v1.0.0", 0, false}, {"v1.0.0-01", "v1.0.0", 0, false},
	} {
		order, known := Compare(tc.current, tc.latest)
		require.Equal(t, tc.known, known, tc)
		require.Equal(t, tc.order, order, tc)
	}
}

func TestReleaseURLValidation(t *testing.T) {
	for _, raw := range []string{LatestURL, PageURL("v0.3.20"), "https://github.com/alwqx/sec/releases/download/v0.3.20/app.dmg"} {
		require.NoError(t, ValidateURL(raw))
	}
	for _, raw := range []string{"http://github.com/alwqx/sec/releases/latest", "https://github.com@evil.example/alwqx/sec/releases/latest", "https://github.com/other/repo/releases/latest", LatestURL + "?redirect=evil", "https://github.com/alwqx/sec/releases/tag/../../other", "javascript:alert(1)"} {
		require.Error(t, ValidateURL(raw))
	}
}

func TestDownloadAsset(t *testing.T) {
	defer gock.Off()
	payload := []byte("desktop installer")
	sum := sha256.Sum256(payload)
	good := &Asset{Name: "sec.dmg", BrowserDownloadURL: "https://github.com/alwqx/sec/releases/download/v1.0.0/sec.dmg", Size: int64(len(payload)), Digest: "sha256:" + hex.EncodeToString(sum[:])}
	dir := t.TempDir()

	gock.New("https://github.com").Get("/alwqx/sec/releases/download/v1.0.0/sec.dmg").Reply(200).Body(bytes.NewReader(payload))
	path, err := DownloadAsset(context.Background(), good, dir)
	require.NoError(t, err)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, payload, data)
	require.NoError(t, os.Remove(path))

	bad := *good
	bad.Digest = "sha256:00"
	gock.New("https://github.com").Get("/alwqx/sec/releases/download/v1.0.0/sec.dmg").Reply(200).Body(bytes.NewReader(payload))
	_, err = DownloadAsset(context.Background(), &bad, dir)
	require.ErrorContains(t, err, "校验失败")
	entries, _ := os.ReadDir(dir)
	require.Empty(t, entries, "校验失败不留下文件")

	for _, asset := range []Asset{
		{Name: "sec.dmg", BrowserDownloadURL: "https://example.com/alwqx/sec/releases/download/v1.0.0/sec.dmg"},
		{Name: "sec.dmg", BrowserDownloadURL: "https://github.com/alwqx/sec/releases/latest"},
		{Name: "../sec.dmg", BrowserDownloadURL: good.BrowserDownloadURL},
	} {
		_, err = DownloadAsset(context.Background(), &asset, dir)
		require.Error(t, err, asset)
	}
}
