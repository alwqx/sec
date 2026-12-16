package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/alwqx/sec/cmd"
	"github.com/alwqx/sec/telemetry"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func main() {
	tty := isTTY()
	var notice io.Writer
	if tty && term.IsTerminal(int(os.Stderr.Fd())) {
		notice = os.Stderr
	}
	cobra.CheckErr(run(context.Background(), cmd.NewCLI(), tty, notice))
}

// telemetryFirstRunNotice 是默认开启（Opt-out）下首次初始化 state.json 时的一次性透明提示，只写 stderr。
const telemetryFirstRunNotice = "提示：sec 默认收集匿名使用与性能统计（不含证券代码、自选/持仓与 AI 对话），" +
	"可随时运行 `sec config telemetry off` 关闭，详见 docs/telemetry.md\n"

// run 执行 CLI，并在打印错误、退出之前统一记录一条 cli_command 埋点事件（统计开启时落盘，默认开启），
// 然后按阈值/间隔以脱离进程组方式拉起后台上报，主命令零等待退出。
// notice 仅在交互终端（stdin/stdout/stderr 均为 TTY）时非 nil：本次运行首次初始化 state.json 时向其打印一次提示，
// 绝不写 stdout，因此不影响 --json 输出与管道；sec mcp、脚本等非交互场景传 nil 不输出。
func run(ctx context.Context, root *cobra.Command, tty bool, notice io.Writer) error {
	start := time.Now()
	executed, err := root.ExecuteContextC(ctx)
	counted, initialized := recordCLICommand(ctx, executed, time.Since(start), err, tty)
	if initialized && notice != nil {
		_, _ = fmt.Fprint(notice, telemetryFirstRunNotice)
	}
	if counted && !noSpawnAfter(executed) {
		telemetry.SpawnFlushIfNeeded(ctx)
	}
	return err
}

// excludedTelemetryCommands 是不记录 cli_command 的顶层命令：常驻会话（web、mcp）的时长不是命令耗时，
// telemetry 管理命令（含后台 flush）避免重复计数与递归上报。sec config telemetry 子树与 --help 另见 recordCLICommand。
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
// counted=true 表示该命令参与统计（无论是否实际落盘），调用方据此决定是否检查后台上报；
// initialized=true 表示本次记录首次初始化了 state.json（默认开启），调用方据此打印一次性提示。
func recordCLICommand(ctx context.Context, executed *cobra.Command, d time.Duration, err error, tty bool) (counted, initialized bool) {
	if executed == nil || !executed.HasParent() {
		return false, false
	}
	command := strings.TrimPrefix(executed.CommandPath(), executed.Root().Name()+" ")
	if top, _, _ := strings.Cut(command, " "); excludedTelemetryCommands[top] {
		return false, false
	}
	// 统计开关管理命令（sec config telemetry 及其子命令）与 --help 调用一律不记录：
	// 新用户先查看状态或关闭方法时，不得因此生成 install_id、初始化 state.json 或入队事件。
	if command == "config telemetry" || strings.HasPrefix(command, "config telemetry ") {
		return false, false
	}
	if help, _ := executed.Flags().GetBool("help"); help {
		return false, false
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
	initialized, _ = telemetry.RecordWithInit(ctx, telemetry.Event{
		Event:   telemetry.EventCLICommand,
		Surface: telemetry.SurfaceCLI,
		IsTTY:   tty,
		Props:   props,
	})
	return true, initialized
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
