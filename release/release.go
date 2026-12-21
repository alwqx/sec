// Package release 提供 CLI 与 Desktop 共用的 GitHub Release 查询。
package release

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/alwqx/sec/utils"
)

const LatestURL = "https://github.com/alwqx/sec/releases/latest"

type Asset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
	Digest             string `json:"digest"` // GitHub 计算的校验值，如 sha256:abc...
}
type Info struct {
	TagName string  `json:"tag_name"`
	Name    string  `json:"name"`
	Assets  []Asset `json:"assets"`
}

func FetchLatest(ctx context.Context) (*Info, error) {
	headers := http.Header{}
	headers.Set("Accept", "application/vnd.github+json")
	response, err := utils.MakeRequest(ctx, http.MethodGet, "https://api.github.com/repos/alwqx/sec/releases/latest", headers, nil, 25*time.Second)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return nil, fmt.Errorf("GitHub API 返回状态 %d", response.StatusCode)
	}
	const max = 2 * 1024 * 1024
	body, err := io.ReadAll(io.LimitReader(response.Body, max+1))
	if err != nil {
		return nil, err
	}
	if len(body) > max {
		return nil, fmt.Errorf("发布信息响应过大")
	}
	var result Info
	if err = json.Unmarshal(body, &result); err != nil {
		return nil, err
	}
	if result.TagName == "" || strings.ContainsAny(result.TagName, "\r\n") {
		return nil, fmt.Errorf("发布版本信息无效")
	}
	return &result, nil
}

func PageURL(tag string) string {
	return "https://github.com/alwqx/sec/releases/tag/" + url.PathEscape(tag)
}

func ValidateURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Host != "github.com" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return fmt.Errorf("仅支持 SEC 官方 GitHub Release 链接")
	}
	if path.Clean(parsed.Path) != parsed.Path {
		return fmt.Errorf("无效的 Release 路径")
	}
	if parsed.Path == "/alwqx/sec/releases/latest" || strings.HasPrefix(parsed.Path, "/alwqx/sec/releases/tag/") || strings.HasPrefix(parsed.Path, "/alwqx/sec/releases/download/") {
		return nil
	}
	return fmt.Errorf("仅支持 SEC 官方 GitHub Release 链接")
}

// DesktopAsset 只匹配实际发布的 Desktop 安装包（macOS DMG、Windows ZIP、Linux tar.gz），避免把 CLI 压缩包当作 Desktop 安装包。
func DesktopAsset(info *Info, goos, arch string) *Asset {
	want := desktopAssetName(info.TagName, goos, arch)
	if want == "" {
		return nil
	}
	expected := "https://github.com/alwqx/sec/releases/download/" + url.PathEscape(info.TagName) + "/" + url.PathEscape(want)
	for _, asset := range info.Assets {
		if asset.Name == want && asset.BrowserDownloadURL == expected {
			copy := asset
			return &copy
		}
	}
	return nil
}

// desktopAssetName 返回 Release 中该平台 Desktop 安装包的文件名；未发布的平台返回空字符串。
func desktopAssetName(tag, goos, arch string) string {
	switch {
	case goos == "darwin" && (arch == "arm64" || arch == "amd64"):
		return "sec-" + tag + "-desktop-darwin-" + arch + ".dmg"
	case goos == "windows" && arch == "amd64":
		return "sec-" + tag + "-desktop-windows-amd64.zip"
	case goos == "linux" && (arch == "amd64" || arch == "arm64"):
		return "sec-" + tag + "-desktop-linux-" + arch + ".tar.gz"
	}
	return ""
}

// VerifyDigest 校验下载内容。digest 是 GitHub 对 Release 文件计算的 sha256，没有校验值时拒绝安装。
func VerifyDigest(digest string, sum []byte) error {
	want, ok := strings.CutPrefix(digest, "sha256:")
	if !ok || want == "" {
		return fmt.Errorf("发布文件没有 sha256 校验值（%q），拒绝安装", digest)
	}
	if got := hex.EncodeToString(sum); !strings.EqualFold(got, want) {
		return fmt.Errorf("sha256 校验失败，文件可能已损坏或被篡改：期望 %s，实际 %s", want, got)
	}
	return nil
}

// maxAssetSize 是下载 Release 文件的上限，防止异常响应写满磁盘。
const maxAssetSize = 1 << 30

// DownloadAsset 把官方 Release 文件下载到 dir 下，sha256 校验通过后返回文件路径；失败时不留下文件。
func DownloadAsset(ctx context.Context, a *Asset, dir string) (string, error) {
	if err := ValidateURL(a.BrowserDownloadURL); err != nil || !strings.HasPrefix(a.BrowserDownloadURL, "https://github.com/alwqx/sec/releases/download/") {
		return "", fmt.Errorf("仅支持从 SEC 官方 GitHub Release 下载")
	}
	if a.Name == "" || a.Name != path.Base(a.Name) || strings.ContainsAny(a.Name, `/\`) {
		return "", fmt.Errorf("发布文件名无效：%q", a.Name)
	}
	response, err := utils.MakeRequest(ctx, http.MethodGet, a.BrowserDownloadURL, nil, nil, 10*time.Minute)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载 %s 返回状态 %d", a.Name, response.StatusCode)
	}
	target := filepath.Join(dir, a.Name)
	file, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	written, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(response.Body, maxAssetSize+1))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil && written > maxAssetSize {
		err = fmt.Errorf("发布文件过大")
	}
	if err == nil && a.Size > 0 && written != a.Size {
		err = fmt.Errorf("下载不完整：期望 %d 字节，实际 %d 字节", a.Size, written)
	}
	if err == nil {
		err = VerifyDigest(a.Digest, hash.Sum(nil))
	}
	if err != nil {
		_ = os.Remove(target)
		return "", err
	}
	return target, nil
}
