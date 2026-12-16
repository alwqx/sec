package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sectelemetry "github.com/alwqx/sec/telemetry"
	"github.com/stretchr/testify/require"
)

func isolateEnv(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("DO_NOT_TRACK", "")
	t.Setenv("SEC_TELEMETRY", "")
	t.Setenv("CI", "")
	return home
}

func runTelemetryCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := NewTelemetryCLI()
	cmd.SilenceUsage = true
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestTelemetryInspectResetClear(t *testing.T) {
	home := isolateEnv(t)
	ctx := context.Background()

	// 空队列 inspect（文本与 JSON）。
	out, err := runTelemetryCmd(t, "inspect")
	require.NoError(t, err)
	require.Contains(t, out, "本地待发队列为空")

	jsonOut, err := runTelemetryCmd(t, "inspect", "--json")
	require.NoError(t, err)
	var inspectResp struct {
		QueuePath string               `json:"queue_path"`
		Count     int                  `json:"count"`
		Events    []sectelemetry.Event `json:"events"`
	}
	require.NoError(t, json.Unmarshal([]byte(jsonOut), &inspectResp))
	require.Equal(t, 0, inspectResp.Count)
	require.NotNil(t, inspectResp.Events)
	require.Empty(t, inspectResp.Events)

	// 开启后记录 2 条事件，并追加 1 条 10 天前的过期事件。
	firstState, err := sectelemetry.SetEnabled(ctx, true)
	require.NoError(t, err)
	require.NoError(t, sectelemetry.Record(ctx, sectelemetry.Event{
		Event:   sectelemetry.EventCLICommand,
		Surface: sectelemetry.SurfaceCLI,
		Props:   map[string]any{"command": "quote", "duration_ms": 42, "ok": true},
	}))
	require.NoError(t, sectelemetry.Record(ctx, sectelemetry.Event{
		Event:   sectelemetry.EventMCPTool,
		Surface: sectelemetry.SurfaceMCP,
		Props:   map[string]any{"tool": "get_quality", "duration_ms": 88, "ok": true},
	}))

	queuePath := filepath.Join(home, ".sec", "telemetry", "queue.jsonl")
	expiredLine := `{"event_id":"11111111-1111-4111-8111-111111111111","timestamp":"` +
		time.Now().UTC().Add(-10*24*time.Hour).Format(time.RFC3339) +
		`","event":"cli_command","surface":"cli","app_version":"dev","os":"linux","arch":"amd64","is_tty":false,"props":{"command":"bond"}}` + "\n"
	tamperedLine := `{"event_id":"22222222-2222-4222-8222-222222222222","timestamp":"` +
		time.Now().UTC().Format(time.RFC3339) +
		`","event":"evil","surface":"cli","app_version":"dev","os":"linux","arch":"amd64","email":"leak@example.com","props":{"code":"SH600036"}}` + "\n"
	f, err := os.OpenFile(queuePath, os.O_APPEND|os.O_WRONLY, 0600)
	require.NoError(t, err)
	_, err = f.WriteString(expiredLine + tamperedLine)
	require.NoError(t, err)
	require.NoError(t, f.Close())

	// 文本 inspect 展示 2 条未过期且合规的事件，不展示过期或篡改行。
	out, err = runTelemetryCmd(t, "inspect")
	require.NoError(t, err)
	require.Contains(t, out, "本地待发事件共 2 条")
	require.Contains(t, out, `"command":"quote"`)
	require.Contains(t, out, `"tool":"get_quality"`)
	require.NotContains(t, out, `"command":"bond"`)
	require.NotContains(t, out, `leak@example.com`)
	require.NotContains(t, out, `SH600036`)

	// JSON inspect 返回结构化数组。
	jsonOut, err = runTelemetryCmd(t, "inspect", "--json")
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal([]byte(jsonOut), &inspectResp))
	require.Equal(t, 2, inspectResp.Count)
	require.Len(t, inspectResp.Events, 2)

	// reset-id 生成新随机 UUID v4。
	resetJSON, err := runTelemetryCmd(t, "reset-id", "--json")
	require.NoError(t, err)
	var resetResp struct {
		InstallID string `json:"install_id"`
		Enabled   bool   `json:"enabled"`
	}
	require.NoError(t, json.Unmarshal([]byte(resetJSON), &resetResp))
	require.True(t, resetResp.Enabled)
	require.NotEmpty(t, resetResp.InstallID)
	require.NotEqual(t, firstState.InstallID, resetResp.InstallID)

	resetText, err := runTelemetryCmd(t, "reset-id")
	require.NoError(t, err)
	require.Contains(t, resetText, "已重置随机安装标识")
	require.NotContains(t, resetText, resetResp.InstallID)

	// clear 清空队列。
	clearOut, err := runTelemetryCmd(t, "clear")
	require.NoError(t, err)
	require.Contains(t, clearOut, "已清空本地待发队列")

	out, err = runTelemetryCmd(t, "inspect")
	require.NoError(t, err)
	require.True(t, strings.Contains(out, "本地待发队列为空"))
}

// TestTelemetryFlushHiddenAndSilent 校验隐藏子命令 flush 不出现在帮助中，且在未注入 Endpoint 时静默跳过、不改动队列、以 0 退出。
func TestTelemetryFlushHiddenAndSilent(t *testing.T) {
	isolateEnv(t)
	ctx := context.Background()
	_, err := sectelemetry.SetEnabled(ctx, true)
	require.NoError(t, err)
	require.NoError(t, sectelemetry.Record(ctx, sectelemetry.Event{
		Event:   sectelemetry.EventCLICommand,
		Surface: sectelemetry.SurfaceCLI,
		Props:   map[string]any{"command": "quote", "ok": true},
	}))

	help, err := runTelemetryCmd(t, "--help")
	require.NoError(t, err)
	require.NotContains(t, help, "flush")

	cmd := NewTelemetryCLI()
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs([]string{"flush"})
	require.NoError(t, cmd.Execute())
	require.Empty(t, out.String())
	require.Empty(t, errOut.String())

	events, err := sectelemetry.Inspect(ctx)
	require.NoError(t, err)
	require.Len(t, events, 1, "未注入 Endpoint 时不发包也不截断队列")
}
