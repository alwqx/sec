package main

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/alwqx/sec/cmd"
	"github.com/alwqx/sec/telemetry"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func main() {
	cobra.CheckErr(run(context.Background(), cmd.NewCLI(), isTTY()))
}

// run 执行 CLI，并在打印错误、退出之前统一记录一条 cli_command 埋点事件（仅在用户开启统计时落盘），
// 然后按阈值/间隔以脱离进程组方式拉起后台上报，主命令零等待退出。
func run(ctx context.Context, root *cobra.Command, tty bool) error {
	start := time.Now()
	executed, err := root.ExecuteContextC(ctx)
	if recordCLICommand(ctx, executed, time.Since(start), err, tty) && !noSpawnAfter(executed) {
		telemetry.SpawnFlushIfNeeded(ctx)
	}
	return err
}

// excludedTelemetryCommands 是不记录 cli_command 的顶层命令：常驻会话（web、mcp）的时长不是命令耗时，
// telemetry 管理命令（含后台 flush）避免重复计数与递归上报。
var excludedTelemetryCommands = map[string]bool{
	"web":       true,
	"mcp":       true,
	"telemetry": true,
}

// noSpawnAfterCommands 是只记录、不拉起后台上报的命令：Windows 上 sec upgrade 会启动脚本循环删除并替换当前 exe，
// 此时再从同一路径拉起 telemetry flush 子进程会占用旧 exe，推迟替换。
var noSpawnAfterCommands = map[string]bool{
	"upgrade": true,
}

func noSpawnAfter(executed *cobra.Command) bool {
	command := strings.TrimPrefix(executed.CommandPath(), executed.Root().Name()+" ")
	top, _, _ := strings.Cut(command, " ")
	return noSpawnAfterCommands[top]
}

// recordCLICommand 构造只含命令路径枚举、耗时、成败、错误分类与安全布尔标志的事件，绝不包含位置参数或原始错误文本。
// 返回 true 表示该命令参与统计（无论是否实际落盘），调用方据此决定是否检查后台上报。
func recordCLICommand(ctx context.Context, executed *cobra.Command, d time.Duration, err error, tty bool) bool {
	if executed == nil || !executed.HasParent() {
		return false
	}
	command := strings.TrimPrefix(executed.CommandPath(), executed.Root().Name()+" ")
	if top, _, _ := strings.Cut(command, " "); excludedTelemetryCommands[top] {
		return false
	}
	props := map[string]any{
		"command":      command,
		"duration_ms":  d.Milliseconds(),
		"ok":           err == nil,
		"has_json":     boolFlag(executed, "json"),
		"has_explain":  boolFlag(executed, "explain"),
		"has_backtest": boolFlag(executed, "backtest"),
	}
	if err != nil {
		props["error_kind"] = telemetry.ClassifyError(err)
	}
	_ = telemetry.Record(ctx, telemetry.Event{
		Event:   telemetry.EventCLICommand,
		Surface: telemetry.SurfaceCLI,
		IsTTY:   tty,
		Props:   props,
	})
	return true
}

// boolFlag 仅读取布尔型标志的取值，其他类型或不存在时返回 false。
func boolFlag(c *cobra.Command, name string) bool {
	f := c.Flags().Lookup(name)
	if f == nil || f.Value.Type() != "bool" {
		return false
	}
	return f.Value.String() == "true"
}

func isTTY() bool {
	return term.IsTerminal(int(os.Stdout.Fd())) && term.IsTerminal(int(os.Stdin.Fd()))
}
