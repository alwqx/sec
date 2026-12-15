package app

import (
	"context"
	"net/http"
	"runtime"
	"time"

	"github.com/alwqx/sec/release"
	"github.com/alwqx/sec/version"
)

func (s *desktopServer) handleVersion(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]string{"mode": s.mode(), "version": version.Version, "build_time": version.BuildTime, "git_commit": version.GitCommit, "os": runtime.GOOS, "arch": runtime.GOARCH, "release_url": release.LatestURL})
}

func (s *desktopServer) handleUpdates(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	info, err := release.FetchLatest(ctx)
	if err != nil {
		writeError(w, 502, "检查更新失败，可能是网络异常或 GitHub 请求限额，请稍后重试或直接查看 Release")
		return
	}
	status := "unknown"
	if order, known := release.Compare(version.Version, info.TagName); known {
		if order < 0 {
			status = "available"
		} else if order == 0 {
			status = "current"
		} else {
			status = "ahead"
		}
	}
	// Web 版随 CLI 发布，用 sec upgrade 升级，不提供 Desktop 安装包。
	var asset *release.Asset
	if !s.web {
		asset = release.DesktopAsset(info, updateGOOS, runtime.GOARCH)
	}
	// auto_update：Desktop 能否在应用内下载并替换为新版本；pending_restart：已安装、等待重启的版本。
	autoUpdate := status == "available" && asset != nil && s.autoUpdateSupported()
	writeJSON(w, map[string]any{"latest_version": info.TagName, "status": status, "release_url": release.PageURL(info.TagName), "asset": asset, "auto_update": autoUpdate, "pending_restart": s.updates.pending()})
}

// mode 返回前端运行形态：desktop 或 web。
func (s *desktopServer) mode() string {
	if s.web {
		return "web"
	}
	return "desktop"
}
