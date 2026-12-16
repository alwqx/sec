package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/alwqx/sec/cmd"
	"github.com/alwqx/sec/telemetry"
	"github.com/spf13/cobra"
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

func queued(t *testing.T) []telemetry.Event {
	t.Helper()
	events, err := telemetry.Inspect(context.Background())
	require.NoError(t, err)
	return events
}

// fakeRoot 构造与真实命令同名的最小命令树，用于验证 run 的捕获逻辑。
func fakeRoot(runErr error) *cobra.Command {
	root := &cobra.Command{Use: "sec", SilenceErrors: true, SilenceUsage: true}
	quote := &cobra.Command{Use: "quote", RunE: func(*cobra.Command, []string) error { return runErr }}
	quote.Flags().Bool("json", false, "")
	mcp := &cobra.Command{Use: "mcp", RunE: func(*cobra.Command, []string) error { return nil }}
	web := &cobra.Command{Use: "web", RunE: func(*cobra.Command, []string) error { return nil }}
	tel := &cobra.Command{Use: "telemetry"}
	tel.AddCommand(&cobra.Command{Use: "flush", RunE: func(*cobra.Command, []string) error { return nil }})
	macro := &cobra.Command{Use: "macro"}
	cn := &cobra.Command{Use: "cn"}
	cn.AddCommand(&cobra.Command{Use: "cpi", RunE: func(*cobra.Command, []string) error { return nil }})
	macro.AddCommand(cn)
	root.AddCommand(quote, mcp, web, tel, macro)
	return root
}

func TestRunRecordsCLICommand(t *testing.T) {
	enableTelemetry(t)
	root := fakeRoot(nil)
	root.SetArgs([]string{"quote", "SH600036", "--json"})
	require.NoError(t, run(context.Background(), root, true))

	events := queued(t)
	require.Len(t, events, 1)
	ev := events[0]
	require.Equal(t, telemetry.EventCLICommand, ev.Event)
	require.Equal(t, telemetry.SurfaceCLI, ev.Surface)
	require.True(t, ev.IsTTY)
	require.Equal(t, "quote", ev.Props["command"])
	require.Equal(t, true, ev.Props["ok"])
	require.Equal(t, true, ev.Props["has_json"])
	require.Equal(t, false, ev.Props["has_explain"])
	require.Equal(t, false, ev.Props["has_backtest"])
	require.NotContains(t, ev.Props, "error_kind")
	require.Contains(t, ev.Props, "duration_ms")

	path, err := telemetry.QueuePath()
	require.NoError(t, err)
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "SH600036", "位置参数绝不入队")
}

func TestRunClassifiesRunEError(t *testing.T) {
	enableTelemetry(t)
	secret := errors.New("查询 SH600036 失败：/Users/alice/.sec/cache 不可读")
	cases := map[string]struct {
		err  error
		kind string
	}{
		"timeout":  {context.DeadlineExceeded, telemetry.ErrorTimeout},
		"canceled": {context.Canceled, telemetry.ErrorCanceled},
		"other":    {secret, telemetry.ClassifyError(secret)},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, telemetry.Clear(context.Background()))
			root := fakeRoot(tc.err)
			root.SetArgs([]string{"quote"})
			err := run(context.Background(), root, false)
			require.ErrorIs(t, err, tc.err, "run 必须原样返回错误交给 cobra.CheckErr")
			events := queued(t)
			require.Len(t, events, 1)
			require.Equal(t, false, events[0].Props["ok"])
			require.Equal(t, tc.kind, events[0].Props["error_kind"])

			path, _ := telemetry.QueuePath()
			raw, _ := os.ReadFile(path)
			require.NotContains(t, string(raw), "SH600036")
			require.NotContains(t, string(raw), "alice")
		})
	}
}

func TestRunNestedCommandPath(t *testing.T) {
	enableTelemetry(t)
	root := fakeRoot(nil)
	root.SetArgs([]string{"macro", "cn", "cpi"})
	require.NoError(t, run(context.Background(), root, false))
	events := queued(t)
	require.Len(t, events, 1)
	require.Equal(t, "macro cn cpi", events[0].Props["command"])
}

func TestRunSkipsExcludedAndUnknownCommands(t *testing.T) {
	enableTelemetry(t)
	for _, args := range [][]string{{"mcp"}, {"web"}, {"telemetry", "flush"}, {}, {"no-such-command"}} {
		root := fakeRoot(nil)
		root.SetArgs(args)
		_ = run(context.Background(), root, false)
	}
	require.Empty(t, queued(t), "常驻与管理命令、根命令及未知命令不记录")
}

func TestRunDisabledRecordsNothing(t *testing.T) {
	enableTelemetry(t)
	_, err := telemetry.SetEnabled(context.Background(), false)
	require.NoError(t, err)
	root := fakeRoot(nil)
	root.SetArgs([]string{"quote"})
	require.NoError(t, run(context.Background(), root, false))
	require.Empty(t, queued(t))
}

func TestRunRealCLIFlagError(t *testing.T) {
	enableTelemetry(t)
	root := cmd.NewCLI()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"config", "telemetry", "status", "--no-such-flag"})
	require.Error(t, run(context.Background(), root, false))
	events := queued(t)
	require.Len(t, events, 1)
	require.Equal(t, "config telemetry status", events[0].Props["command"])
	require.Equal(t, false, events[0].Props["ok"])
	require.NotEmpty(t, events[0].Props["error_kind"])
}

func TestNoSpawnAfterUpgrade(t *testing.T) {
	root := cmd.NewCLI()
	for path, want := range map[string]bool{"upgrade": true, "quote": false, "macro cn cpi": false} {
		c, _, err := root.Find(strings.Fields(path))
		require.NoError(t, err)
		require.Equal(t, want, noSpawnAfter(c), path)
	}
}
