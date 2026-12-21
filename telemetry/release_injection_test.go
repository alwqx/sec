package telemetry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	endpointLdflag  = "github.com/alwqx/sec/telemetry.Endpoint="
	defaultEndpoint = "https://telemetry.alwq.xyz/v1/events"
)

// releaseJob 截取 release.yml 中某个 job 的文本块（两空格缩进的 job 键到下一个 job 键）。
func releaseJob(t *testing.T, workflow, job string) string {
	t.Helper()
	start := strings.Index(workflow, "\n  "+job+":\n")
	require.GreaterOrEqual(t, start, 0, "release.yml 缺少 job %s", job)
	rest := workflow[start+1:]
	lines := strings.Split(rest, "\n")
	var out []string
	for i, line := range lines {
		if i > 0 && strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "   ") && strings.HasSuffix(strings.TrimSpace(line), ":") {
			break
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// TestReleaseBuildsInjectEndpoint 防止 CLI、macOS Desktop、Windows Desktop、Linux Desktop 任一 Release 构建漏注入
// telemetry.Endpoint 导致该平台静默无数据；在每次 CI 的 go test 中执行。
func TestReleaseBuildsInjectEndpoint(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", ".github", "workflows", "release.yml"))
	require.NoError(t, err)
	workflow := string(data)

	require.Contains(t, workflow, "SEC_TELEMETRY_ENDPOINT: ${{ vars.SEC_TELEMETRY_ENDPOINT || '"+defaultEndpoint+"' }}",
		"release.yml 需在顶层 env 定义 SEC_TELEMETRY_ENDPOINT 并默认使用确认的端点")

	injected := endpointLdflag + "${{ env.SEC_TELEMETRY_ENDPOINT }}"
	cli := releaseJob(t, workflow, "build-go-binary")
	require.Contains(t, cli, "ldflags:")
	require.Contains(t, cli, injected, "CLI 构建矩阵必须注入 telemetry.Endpoint")

	mac := releaseJob(t, workflow, "build-macos-desktop")
	require.Contains(t, mac, injected, "macOS Desktop 构建必须注入 telemetry.Endpoint")
	require.Contains(t, mac, `go version -m sec-desktop | grep -F "telemetry.Endpoint=${SEC_TELEMETRY_ENDPOINT}"`, "macOS Desktop 构建后需校验注入")

	win := releaseJob(t, workflow, "build-windows-desktop")
	require.Contains(t, win, "bash desktop/build-windows.sh", "Windows Desktop 通过 build-windows.sh 构建")
	require.Contains(t, win, `grep -F "telemetry.Endpoint=${SEC_TELEMETRY_ENDPOINT}"`, "Windows Desktop 构建后需校验注入")

	linux := releaseJob(t, workflow, "build-linux-desktop")
	require.Contains(t, linux, injected, "Linux Desktop 构建必须注入 telemetry.Endpoint")
	require.Contains(t, linux, `go version -m sec-desktop | grep -F "telemetry.Endpoint=${SEC_TELEMETRY_ENDPOINT}"`, "Linux Desktop 构建后需校验注入")

	script, err := os.ReadFile(filepath.Join("..", "desktop", "build-windows.sh"))
	require.NoError(t, err)
	require.Contains(t, string(script), `-X `+endpointLdflag+`${SEC_TELEMETRY_ENDPOINT}`, "build-windows.sh 必须注入 telemetry.Endpoint")
}
