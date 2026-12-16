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

	// 初始状态：默认关闭，且 sec config 概览展示 telemetry 行但不破坏 --json 契约。
	out, err := run(t)
	require.NoError(t, err)
	require.Contains(t, out, "telemetry = 未启用")

	jsonOut, err := run(t, "--json")
	require.NoError(t, err)
	var cfgMap map[string]any
	require.NoError(t, json.Unmarshal([]byte(jsonOut), &cfgMap))
	_, hasTelemetry := cfgMap["telemetry"]
	require.False(t, hasTelemetry, "sec config --json 契约不得写入或暴露 telemetry 字段")

	// status --json 默认关闭。
	statusJSON, err := run(t, "telemetry", "status", "--json")
	require.NoError(t, err)
	var st telemetry.StatusInfo
	require.NoError(t, json.Unmarshal([]byte(statusJSON), &st))
	require.False(t, st.Enabled)
	require.False(t, st.ConfigEnabled)
	require.Equal(t, telemetry.ReasonStateMissing, st.DisabledReason)
	require.Equal(t, 0, st.QueueCount)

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
}
