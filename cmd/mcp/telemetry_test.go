package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alwqx/sec/telemetry"
	"github.com/stretchr/testify/require"
)

func enableTelemetry(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("DO_NOT_TRACK", "")
	t.Setenv("SEC_TELEMETRY", "")
	t.Setenv("CI", "")
	_, err := telemetry.SetEnabled(context.Background(), true)
	require.NoError(t, err)
}

// TestCommandTelemetryKeepsStdoutClean 开启统计后通过 stdio 调用工具：协议输出流中只有 JSON-RPC 消息，
// 进程真实 stdout 零字节，且记录一条不含参数与原始错误文本的 mcp_tool 事件。
func TestCommandTelemetryKeepsStdoutClean(t *testing.T) {
	enableTelemetry(t)

	var flushCalls atomic.Int32
	origFlush := flushIfDue
	flushIfDue = func(context.Context) (telemetry.FlushResult, error) {
		flushCalls.Add(1)
		return telemetry.FlushResult{}, nil
	}
	t.Cleanup(func() { flushIfDue = origFlush })

	// 截获进程真实 stdout，确认埋点路径没有任何直接写 os.Stdout 的行为。
	origStdout := os.Stdout
	stdoutR, stdoutW, err := os.Pipe()
	require.NoError(t, err)
	os.Stdout = stdoutW
	captured := make(chan []byte, 1)
	go func() {
		data, _ := io.ReadAll(stdoutR)
		captured <- data
	}()
	defer func() { os.Stdout = origStdout }()

	inReader, inWriter := io.Pipe()
	outReader, outWriter := io.Pipe()
	var errOut bytes.Buffer
	cmd := NewMCPCLI()
	cmd.SetIn(inReader)
	cmd.SetOut(outWriter)
	cmd.SetErr(&errOut)
	cmd.SetArgs([]string{})
	done := make(chan error, 1)
	go func() {
		done <- cmd.ExecuteContext(context.Background())
		outWriter.Close()
	}()

	lines := bufio.NewScanner(outReader)
	var protocolLines []string
	request := func(line string) string {
		t.Helper()
		_, err := io.WriteString(inWriter, line+"\n")
		require.NoError(t, err)
		require.True(t, lines.Scan(), "没有收到响应")
		protocolLines = append(protocolLines, lines.Text())
		return lines.Text()
	}
	request(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`)
	_, err = io.WriteString(inWriter, `{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n")
	require.NoError(t, err)
	resp := request(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_quote","arguments":{"code":"SH600036"}}}`)
	require.Contains(t, resp, `"isError":true`)

	require.NoError(t, inWriter.Close())
	require.NoError(t, <-done)
	for lines.Scan() {
		protocolLines = append(protocolLines, lines.Text())
	}
	for _, line := range protocolLines {
		var msg map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &msg), "协议输出中混入非 JSON 内容：%q", line)
		require.Equal(t, "2.0", msg["jsonrpc"])
	}
	require.NoError(t, stdoutW.Close())
	require.Empty(t, <-captured, "sec mcp 不得向进程 stdout 写任何字节")
	require.Empty(t, errOut.String())

	events, err := telemetry.Inspect(context.Background())
	require.NoError(t, err)
	require.Len(t, events, 1)
	ev := events[0]
	require.Equal(t, telemetry.EventMCPTool, ev.Event)
	require.Equal(t, telemetry.SurfaceMCP, ev.Surface)
	require.False(t, ev.IsTTY)
	require.Equal(t, "get_quote", ev.Props["tool"])
	require.Equal(t, false, ev.Props["ok"])
	require.NotEmpty(t, ev.Props["error_kind"])
	raw, _ := json.Marshal(ev)
	require.NotContains(t, string(raw), "SH600036", "工具参数绝不入队")

	require.Eventually(t, func() bool { return flushCalls.Load() >= 1 }, 2*time.Second, 10*time.Millisecond, "工具调用后应在后台检查上报")
}

func TestRecordToolCallDisabled(t *testing.T) {
	enableTelemetry(t)
	_, err := telemetry.SetEnabled(context.Background(), false)
	require.NoError(t, err)
	origFlush := flushIfDue
	flushIfDue = func(context.Context) (telemetry.FlushResult, error) { return telemetry.FlushResult{}, nil }
	t.Cleanup(func() { flushIfDue = origFlush })

	recordToolCall("get_quote", time.Millisecond, nil)
	events, err := telemetry.Inspect(context.Background())
	require.NoError(t, err)
	require.Empty(t, events)
}
