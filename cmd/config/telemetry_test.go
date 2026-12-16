package config

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/alwqx/sec/telemetry"
	"github.com/stretchr/testify/require"
)

func isolateHomeAndEnv(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("DO_NOT_TRACK", "")
	t.Setenv("SEC_TELEMETRY", "")
	t.Setenv("CI", "")
	return home
}

func TestConfigTelemetryCommands(t *testing.T) {
	home := isolateHomeAndEnv(t)

	// 初始状态：默认开启（Opt-out），且 sec config 概览展示 telemetry 行但不破坏 --json 契约。
	out, err := run(t)
	require.NoError(t, err)
	require.Contains(t, out, "telemetry = 已启用（默认开启）")
	require.Contains(t, out, "sec config telemetry off")

	jsonOut, err := run(t, "--json")
	require.NoError(t, err)
	var cfgMap map[string]any
	require.NoError(t, json.Unmarshal([]byte(jsonOut), &cfgMap))
	_, hasTelemetry := cfgMap["telemetry"]
	require.False(t, hasTelemetry, "sec config --json 契约不得写入或暴露 telemetry 字段")

	// status --json 默认开启，且只读查询不创建 state.json。
	statusJSON, err := run(t, "telemetry", "status", "--json")
	require.NoError(t, err)
	var st telemetry.StatusInfo
	require.NoError(t, json.Unmarshal([]byte(statusJSON), &st))
	require.True(t, st.Enabled)
	require.True(t, st.ConfigEnabled)
	require.False(t, st.StateExists)
	require.Empty(t, st.DisabledReason)
	require.Equal(t, 0, st.QueueCount)
	_, err = os.Stat(filepath.Join(home, ".sec", "telemetry"))
	require.True(t, os.IsNotExist(err), "status 只读不写盘")

	statusText, err := run(t, "telemetry", "status")
	require.NoError(t, err)
	require.Contains(t, statusText, "生效状态：已开启")
	require.Contains(t, statusText, "配置开关：默认开启（尚未生成状态文件")
	require.Contains(t, statusText, "关闭方式：sec config telemetry off")

	// 开启 telemetry。
	onOut, err := run(t, "telemetry", "on")
	require.NoError(t, err)
	require.Contains(t, onOut, "已开启使用统计配置")
	require.Contains(t, onOut, "隐私红线")
	require.Contains(t, onOut, "sec config telemetry off")

	// 开启不应创建 ~/.sec/config.json。
	_, err = os.Stat(filepath.Join(home, ".sec", "config.json"))
	require.True(t, os.IsNotExist(err))

	// 记录一条事件后，status 与 config 概览反映队列条数。
	require.NoError(t, telemetry.Record(context.Background(), telemetry.Event{
		Event:   telemetry.EventCLICommand,
		Surface: telemetry.SurfaceCLI,
		Props:   map[string]any{"command": "quote", "ok": true, "duration_ms": 12},
	}))

	statusOut, err := run(t, "telemetry", "status")
	require.NoError(t, err)
	require.Contains(t, statusOut, "生效状态：已开启")
	require.Contains(t, statusOut, "待发队列：1 条")

	overviewOut, err := run(t)
	require.NoError(t, err)
	require.Contains(t, overviewOut, "telemetry = 已启用（本地队列 1 条）")

	// 环境变量 DO_NOT_TRACK=1 覆盖时，on 与 status 均明确提示禁用原因。
	t.Setenv("DO_NOT_TRACK", "1")
	onWithEnv, err := run(t, "telemetry", "on")
	require.NoError(t, err)
	require.Contains(t, onWithEnv, "DO_NOT_TRACK")

	statusJSON, err = run(t, "telemetry", "status", "--json")
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal([]byte(statusJSON), &st))
	require.False(t, st.Enabled)
	require.True(t, st.ConfigEnabled)
	require.Equal(t, telemetry.EnvDoNotTrack, st.DisabledByEnv)
	require.Equal(t, telemetry.ReasonEnvDoNotTrack, st.DisabledReason)

	// 关闭 telemetry 时提示待发队列可用 sec telemetry clear 清理。
	t.Setenv("DO_NOT_TRACK", "")
	offOut, err := run(t, "telemetry", "off")
	require.NoError(t, err)
	require.Contains(t, offOut, "已关闭使用统计")
	require.Contains(t, offOut, "sec telemetry clear")

	// 显式关闭后持久保持关闭，记录不再落盘。
	offStatus, err := run(t, "telemetry", "status")
	require.NoError(t, err)
	require.Contains(t, offStatus, "配置开关：已手动关闭")
	require.Contains(t, offStatus, "禁用原因：已手动关闭")
	overviewOff, err := run(t)
	require.NoError(t, err)
	require.Contains(t, overviewOff, "telemetry = 已手动关闭")

	// 状态文件损坏时 Fail-Closed 并明确提示。
	require.NoError(t, os.WriteFile(filepath.Join(home, ".sec", "telemetry", "state.json"), []byte("{broken"), 0600))
	brokenStatus, err := run(t, "telemetry", "status")
	require.NoError(t, err)
	require.Contains(t, brokenStatus, "生效状态：已关闭")
	require.Contains(t, brokenStatus, "状态文件异常（Fail-Closed）")
	overviewBroken, err := run(t)
	require.NoError(t, err)
	require.Contains(t, overviewBroken, "Fail-Closed")
}
