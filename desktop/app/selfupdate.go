package app

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alwqx/sec/release"
	"github.com/alwqx/sec/version"
)

// Desktop 自动更新：下载当前平台的官方安装包，校验 sha256 后原地替换，再由窗口重启到新版本。
//   - macOS：挂载 DMG，把其中的 sec.app 复制到当前 .app 旁边并校验签名，再整体替换当前 .app。
//   - Windows：从 ZIP 取出 sec-desktop.exe，运行中的 exe 可以改名不能覆盖，先把旧文件改名为 .old 再放入新文件。
//
// 替换只在同一目录内改名完成，任何一步失败都会回滚，当前程序保持可用。
// 平台差异用 updateGOOS 分支处理而不用构建标签，Linux CI 上也能编译和测试。

var (
	// updateGOOS、updateExecutable、runUpdateCommand 可在测试中替换。
	updateGOOS       = runtime.GOOS
	updateExecutable = func() (string, error) {
		exe, err := os.Executable()
		if err != nil {
			return "", err
		}
		return filepath.EvalSymlinks(exe)
	}
	runUpdateCommand = func(ctx context.Context, name string, args ...string) error {
		output, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("%s 执行失败：%w：%s", filepath.Base(name), err, strings.TrimSpace(string(output)))
		}
		return nil
	}
)

const (
	macOldBundlePrefix = ".sec-desktop-old-"
	macNewBundlePrefix = ".sec-desktop-new-"
	windowsExeName     = "sec-desktop.exe"
	maxDesktopExeSize  = 500 * 1024 * 1024
)

// selfUpdate 记录自动更新状态：同一时间只安装一次，安装后等待重启。
type selfUpdate struct {
	mu         sync.Mutex
	installing bool
	installed  string // 已安装、等待重启生效的版本
}

var errUpdateBusy = errors.New("正在安装更新，请稍候")

func (u *selfUpdate) begin() (installed string, err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.installed != "" {
		return u.installed, nil
	}
	if u.installing {
		return "", errUpdateBusy
	}
	u.installing = true
	return "", nil
}

func (u *selfUpdate) finish(installed string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.installing = false
	if installed != "" {
		u.installed = installed
	}
}

func (u *selfUpdate) pending() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.installed
}

// autoUpdateSupported 表示当前形态能否自动更新：只有 macOS、Windows 上的 Desktop 窗口可以。
func (s *desktopServer) autoUpdateSupported() bool {
	return !s.web && !s.dev && (updateGOOS == "darwin" || updateGOOS == "windows")
}

// handleUpdateInstall 下载并安装最新正式版本，成功后返回需要重启的版本号。
func (s *desktopServer) handleUpdateInstall(w http.ResponseWriter, r *http.Request) {
	if s.web {
		writeError(w, http.StatusBadRequest, "Web 版随 sec 命令行发布，请在终端运行 sec upgrade 升级")
		return
	}
	if !s.autoUpdateSupported() {
		writeError(w, http.StatusBadRequest, "当前环境不支持自动更新，请在 Release 页面下载安装包")
		return
	}
	installed, err := s.updates.begin()
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if installed != "" {
		writeJSON(w, map[string]any{"version": installed, "restart_required": true})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Minute)
	defer cancel()
	tag, status, err := installLatest(ctx)
	if err != nil {
		s.updates.finish("")
		slog.ErrorContext(ctx, "Desktop 自动更新失败", "error", err)
		writeError(w, status, err.Error())
		return
	}
	s.updates.finish(tag)
	slog.InfoContext(ctx, "Desktop 已安装新版本，等待重启", "version", tag)
	writeJSON(w, map[string]any{"version": tag, "restart_required": true})
}

// installLatest 查询最新正式版本并安装，返回版本号；失败时返回给前端的 HTTP 状态码和说明。
func installLatest(ctx context.Context) (string, int, error) {
	info, err := release.FetchLatest(ctx)
	if err != nil {
		return "", http.StatusBadGateway, errors.New("检查更新失败，可能是网络异常或 GitHub 请求限额，请稍后重试或直接查看 Release")
	}
	// 只升不降：开发版本、无法比较或已是最新时不自动替换，和 sec upgrade 不带 --force 时一致。
	if order, known := release.Compare(version.Version, info.TagName); !known || order >= 0 {
		return "", http.StatusConflict, fmt.Errorf("当前版本 %q 不低于最新正式版本 %s 或无法比较，不自动安装", version.Version, info.TagName)
	}
	asset := release.DesktopAsset(info, updateGOOS, runtime.GOARCH)
	if asset == nil {
		return "", http.StatusNotFound, fmt.Errorf("%s 未提供当前平台的 Desktop 安装包，请在 Release 页面查看可用文件", info.TagName)
	}
	exe, err := updateExecutable()
	if err != nil {
		return "", http.StatusInternalServerError, fmt.Errorf("无法确定当前程序位置：%w", err)
	}
	// 先确认安装位置可以替换，再花时间下载。
	installDir := filepath.Dir(exe)
	if updateGOOS == "darwin" {
		bundle, err := macBundle(exe)
		if err != nil {
			return "", http.StatusConflict, err
		}
		installDir = filepath.Dir(bundle)
	}
	if err = checkInstallDir(installDir); err != nil {
		return "", http.StatusConflict, err
	}
	tmp, err := os.MkdirTemp("", "sec-desktop-update-*")
	if err != nil {
		return "", http.StatusInternalServerError, err
	}
	defer os.RemoveAll(tmp)
	downloaded, err := release.DownloadAsset(ctx, asset, tmp)
	if err != nil {
		return "", http.StatusBadGateway, fmt.Errorf("下载安装包失败：%w", err)
	}
	if updateGOOS == "darwin" {
		err = installMac(ctx, downloaded, exe, tmp)
	} else {
		err = installWindows(downloaded, exe)
	}
	if err != nil {
		return "", http.StatusInternalServerError, fmt.Errorf("安装失败，当前版本没有改动：%w", err)
	}
	return info.TagName, 0, nil
}

// macBundle 从可执行文件路径（sec.app/Contents/MacOS/sec-desktop）得到所在的 .app，并检查能否原地替换。
func macBundle(exe string) (string, error) {
	macOS := filepath.Dir(exe)
	contents := filepath.Dir(macOS)
	bundle := filepath.Dir(contents)
	if filepath.Base(macOS) != "MacOS" || filepath.Base(contents) != "Contents" || !strings.HasSuffix(bundle, ".app") {
		return "", errors.New("当前程序不在 .app 应用包中运行，无法自动更新，请下载安装包手动安装")
	}
	// 从「下载」等目录直接打开时，系统会把应用放到只读的隔离位置（App Translocation）运行。
	// 直接从 DMG 运行由 checkInstallDir 发现：挂载的镜像只读；外接磁盘等 /Volumes/ 下的可写位置照常更新。
	if strings.Contains(filepath.ToSlash(bundle), "/AppTranslocation/") {
		return "", errors.New(moveToApplications)
	}
	return bundle, nil
}

const moveToApplications = "请先把 sec.app 拖到「应用程序」文件夹并从那里打开，再使用自动更新"

// checkInstallDir 在下载前试着在安装目录建一个临时目录，确认之后能在这里放入新版本。
func checkInstallDir(dir string) error {
	probe, err := os.MkdirTemp(dir, ".sec-desktop-check-*")
	if err != nil {
		if updateGOOS == "darwin" && strings.HasPrefix(filepath.ToSlash(dir), "/Volumes/") {
			return fmt.Errorf("%s 不可写，可能是直接从安装镜像运行；%s", dir, moveToApplications)
		}
		return fmt.Errorf("没有写入 %s 的权限，请把程序放到可写目录或下载安装包手动安装：%w", dir, err)
	}
	return os.Remove(probe)
}

// installMac 挂载 DMG，把新 sec.app 复制到当前 .app 所在目录并校验签名，然后替换当前 .app。
func installMac(ctx context.Context, dmg, exe, tmp string) error {
	bundle, err := macBundle(exe)
	if err != nil {
		return err
	}
	mount := filepath.Join(tmp, "mnt")
	if err = os.Mkdir(mount, 0o700); err != nil {
		return err
	}
	if err = runUpdateCommand(ctx, "/usr/bin/hdiutil", "attach", dmg, "-mountpoint", mount, "-readonly", "-nobrowse", "-noautoopen"); err != nil {
		return err
	}
	defer func() {
		// 超时或取消后仍要卸载镜像。
		detachCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := runUpdateCommand(detachCtx, "/usr/bin/hdiutil", "detach", mount, "-force"); err != nil {
			slog.Warn("卸载更新镜像失败", "error", err)
		}
	}()
	source := filepath.Join(mount, "sec.app")
	if info, err := os.Lstat(filepath.Join(source, "Contents", "MacOS", "sec-desktop")); err != nil || !info.Mode().IsRegular() {
		return errors.New("安装包中没有 sec.app")
	}
	parent := filepath.Dir(bundle)
	staged, err := os.MkdirTemp(parent, macNewBundlePrefix+"*")
	if err != nil {
		return fmt.Errorf("没有写入 %s 的权限，请下载安装包手动安装：%w", parent, err)
	}
	defer os.RemoveAll(staged)
	newBundle := filepath.Join(staged, "sec.app")
	if err = runUpdateCommand(ctx, "/usr/bin/ditto", source, newBundle); err != nil {
		return err
	}
	if err = runUpdateCommand(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", newBundle); err != nil {
		return err
	}
	return swapPath(bundle, newBundle, filepath.Join(parent, macOldBundlePrefix+strconv.FormatInt(time.Now().UnixNano(), 36)+".app"))
}

// installWindows 从 ZIP 中取出 sec-desktop.exe 写到当前程序旁边，再替换当前程序。
func installWindows(archive, exe string) error {
	reader, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer reader.Close()
	var entry *zip.File
	for _, file := range reader.File {
		if file.Name == windowsExeName && file.Mode().IsRegular() {
			entry = file
			break
		}
	}
	if entry == nil {
		return errors.New("安装包中没有 " + windowsExeName)
	}
	if entry.UncompressedSize64 == 0 || entry.UncompressedSize64 > maxDesktopExeSize {
		return fmt.Errorf("安装包中的程序大小异常：%d 字节", entry.UncompressedSize64)
	}
	newPath := exe + ".new"
	_ = os.Remove(newPath)
	if err = extractZipFile(entry, newPath); err != nil {
		_ = os.Remove(newPath)
		return fmt.Errorf("没有写入 %s 的权限，请把程序放到可写目录或下载安装包手动安装：%w", filepath.Dir(exe), err)
	}
	// 上次更新留下的旧程序；仍在运行时删不掉，换个名字。
	old := exe + ".old"
	if err = os.Remove(old); err != nil && !errors.Is(err, os.ErrNotExist) {
		old = exe + "." + strconv.FormatInt(time.Now().UnixNano(), 36) + ".old"
	}
	if err = swapPath(exe, newPath, old); err != nil {
		_ = os.Remove(newPath)
		return err
	}
	return nil
}

func extractZipFile(entry *zip.File, target string) error {
	source, err := entry.Open()
	if err != nil {
		return err
	}
	defer source.Close()
	file, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
	if err != nil {
		return err
	}
	written, err := io.Copy(file, io.LimitReader(source, maxDesktopExeSize+1))
	if err == nil && uint64(written) != entry.UncompressedSize64 {
		err = errors.New("解压结果大小与安装包记录不一致")
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}

// swapPath 用 replacement 替换 current：current 先改名为 backup，再把 replacement 改名为 current，失败时还原。
// 三个路径在同一目录下，改名是原子的；运行中的程序（macOS 的 .app、Windows 的 exe）都允许改名。
func swapPath(current, replacement, backup string) error {
	if err := os.Rename(current, backup); err != nil {
		return fmt.Errorf("无法移走当前版本，请确认有写入权限：%w", err)
	}
	if err := os.Rename(replacement, current); err != nil {
		if restoreErr := os.Rename(backup, current); restoreErr != nil {
			return fmt.Errorf("放入新版本失败（%v），且无法还原旧版本：%w；旧版本在 %s", err, restoreErr, backup)
		}
		return fmt.Errorf("放入新版本失败：%w", err)
	}
	return nil
}

// RestartForUpdate 在安装更新后启动新版本：调用方随后关闭当前窗口。没有已安装的更新时返回错误。
// macOS 由 shell 等待当前进程退出后用 open 打开新的 .app；Windows 直接启动新的 exe。两者都带上 -wait-pid，
// 新进程等旧进程退出后再打开窗口，并清理更新留下的文件。detach 由各平台入口提供，让子进程脱离当前进程（可为 nil）。
func (s *Server) RestartForUpdate(detach func(*exec.Cmd)) error {
	if s.s.updates.pending() == "" {
		return errors.New("没有待重启的更新")
	}
	exe, err := updateExecutable()
	if err != nil {
		return err
	}
	pid := strconv.Itoa(os.Getpid())
	var command *exec.Cmd
	switch updateGOOS {
	case "darwin":
		bundle, err := macBundle(exe)
		if err != nil {
			return err
		}
		command = exec.Command("/bin/sh", "-c", `while kill -0 "$1" 2>/dev/null; do sleep 0.2; done; exec /usr/bin/open "$2" --args -wait-pid "$1"`, "sh", pid, bundle)
	case "windows":
		command = exec.Command(exe, "-wait-pid", pid)
	default:
		return errors.New("当前系统不支持自动重启")
	}
	if detach != nil {
		detach(command)
	}
	// 新版本启动前冲刷埋点，最多等待 1.5 秒。
	s.FlushTelemetry(TelemetryExitFlushTimeout)
	if err = command.Start(); err != nil {
		return fmt.Errorf("启动新版本失败，请手动重新打开应用：%w", err)
	}
	return command.Process.Release()
}

// WaitForExit 等待更新前的旧进程退出（最多 timeout），避免新旧两个窗口同时运行。
// Windows 可以等待任意进程；其他系统等待非子进程会立即返回错误，这里直接忽略。
func WaitForExit(pid int, timeout time.Duration) {
	if pid <= 0 || pid == os.Getpid() {
		return
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		return
	}
	done := make(chan struct{})
	go func() {
		_, _ = process.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
	}
}

// CleanupUpdateLeftovers 删除上次自动更新留下的旧版本，启动时调用；旧进程还没退出时删不掉，下次再删。
// 正在安装的新版本（.sec-desktop-new-*、.exe.new）只在 afterUpdate（更新后重启，带 -wait-pid）时清理，
// 避免更新进行中另开的窗口删掉安装中途的文件。
func CleanupUpdateLeftovers(afterUpdate bool) {
	exe, err := updateExecutable()
	if err != nil {
		return
	}
	var leftovers []string
	switch updateGOOS {
	case "darwin":
		bundle, err := macBundle(exe)
		if err != nil {
			return
		}
		prefixes := []string{macOldBundlePrefix}
		if afterUpdate {
			prefixes = append(prefixes, macNewBundlePrefix)
		}
		for _, prefix := range prefixes {
			matches, _ := filepath.Glob(filepath.Join(filepath.Dir(bundle), prefix+"*"))
			leftovers = append(leftovers, matches...)
		}
	case "windows":
		leftovers, _ = filepath.Glob(exe + ".*old")
		if afterUpdate {
			leftovers = append(leftovers, exe+".new")
		}
	}
	for _, path := range leftovers {
		if err := os.RemoveAll(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Debug("清理旧版本失败", "path", path, "error", err)
		}
	}
}
