package app

import (
	"errors"
	"github.com/alwqx/sec/provider/edgar"
	"github.com/alwqx/sec/release"
	"net/url"
	"os"
	"os/exec"
	"runtime"
)

func validateDisclosureURL(raw string) error {
	u, err := url.Parse(raw)
	if edgar.IsDocumentURL(raw) {
		return nil
	}
	cninfo := u != nil && (u.Host == "www.cninfo.com.cn" || u.Host == "static.cninfo.com.cn")
	if err != nil || u.Scheme != "https" || u.User != nil || !cninfo {
		return errors.New("仅支持打开巨潮资讯和 SEC EDGAR 原文链接")
	}
	return nil
}

// openDisclosure 由用户点击原文后调用，交给系统浏览器，避免替换研究工作台。
func openDisclosure(raw string) error {
	if err := validateDisclosureURL(raw); err != nil {
		return err
	}
	command := systemOpenCommand(runtime.GOOS, raw)
	if err := command.Start(); err != nil {
		return errors.New("打开原文失败，请复制链接到浏览器")
	}
	go func() { _ = command.Wait() }()
	return nil
}

// openDownloadFolder 打开工作台设置中的下载目录，不接收前端传入的路径。
func (s *desktopServer) openDownloadFolder() error {
	directory, err := s.downloadDirectory()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(directory, 0700); err != nil {
		return err
	}
	command := systemOpenFolderCommand(runtime.GOOS, directory)
	if err := command.Start(); err != nil {
		return err
	}
	go func() { _ = command.Wait() }()
	return nil
}

// openRelease 在系统浏览器打开官方发布页面或 Desktop 安装包。
func openRelease(raw string) error {
	if err := release.ValidateURL(raw); err != nil {
		return err
	}
	command := systemOpenCommand(runtime.GOOS, raw)
	if err := command.Start(); err != nil {
		return errors.New("打开 Release 失败，请在浏览器访问 GitHub SEC 发布页面")
	}
	go func() { _ = command.Wait() }()
	return nil
}

// shareQueryKeys 是 X 发帖页允许携带的查询参数。
var shareQueryKeys = map[string]bool{"text": true, "hashtags": true}

// validateShareURL 只接受 https://x.com/intent/post，并用白名单参数重新编码出干净的 URL。
func validateShareURL(raw string) (string, error) {
	invalid := errors.New("仅支持打开 X 发帖页面")
	if len(raw) > 2048 {
		return "", invalid
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Host != "x.com" || u.Path != "/intent/post" || u.Fragment != "" || u.Opaque != "" {
		return "", invalid
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(query) == 0 {
		return "", invalid
	}
	clean := url.Values{}
	for key, values := range query {
		if !shareQueryKeys[key] || len(values) != 1 {
			return "", invalid
		}
		clean.Set(key, values[0])
	}
	return (&url.URL{Scheme: "https", Host: "x.com", Path: "/intent/post", RawQuery: clean.Encode()}).String(), nil
}

// openShare 由用户在分享弹层点击后调用，交给已登录 X 的系统浏览器。
func openShare(raw string) error {
	clean, err := validateShareURL(raw)
	if err != nil {
		return err
	}
	command := systemOpenCommand(runtime.GOOS, clean)
	if err := command.Start(); err != nil {
		return errors.New("打开 X 失败，请在浏览器中访问 x.com 发帖")
	}
	go func() { _ = command.Wait() }()
	return nil
}

// systemOpenCommand 返回用系统默认程序打开链接的命令：macOS open、Windows rundll32、Linux 等其他平台 xdg-open。
func systemOpenCommand(goos, target string) *exec.Cmd {
	switch goos {
	case "darwin":
		return exec.Command("open", target)
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	default:
		return exec.Command("xdg-open", target)
	}
}

// systemOpenFolderCommand 返回用系统文件管理器打开目录的命令；Windows 用 explorer，其余同 systemOpenCommand。
func systemOpenFolderCommand(goos, directory string) *exec.Cmd {
	if goos == "windows" {
		return exec.Command("explorer", directory)
	}
	return systemOpenCommand(goos, directory)
}
