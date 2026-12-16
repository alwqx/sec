package config

import (
	"fmt"
	"io"

	"github.com/alwqx/sec/telemetry"
	"github.com/alwqx/sec/utils"
	"github.com/spf13/cobra"
)

// newTelemetryCLI 返回 sec config telemetry：管理 ~/.sec/telemetry/state.json 中的埋点开关，
// 不修改 ~/.sec/config.json。
func newTelemetryCLI() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "telemetry",
		Short: "Manage local usage telemetry settings (~/.sec/telemetry/state.json)",
		Long: "Manage usage telemetry preferences stored independently in ~/.sec/telemetry/state.json.\n" +
			"Anonymous usage and performance telemetry is enabled by default (opt-out): turn it off at any time with\n" +
			"`sec config telemetry off`; DO_NOT_TRACK=1, SEC_TELEMETRY=0, or CI=true always force it off. See docs/telemetry.md.",
		Args: cobra.NoArgs,
		RunE: runTelemetryStatus,
	}
	cmd.Flags().Bool("json", false, "Output JSON")
	cmd.AddCommand(
		newTelemetryStatusCLI(),
		newTelemetryToggleCLI(true),
		newTelemetryToggleCLI(false),
	)
	return cmd
}

func newTelemetryStatusCLI() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show effective telemetry status, env overrides, install_id, and pending queue count",
		Args:  cobra.NoArgs,
		RunE:  runTelemetryStatus,
	}
	cmd.Flags().Bool("json", false, "Output JSON")
	return cmd
}

func runTelemetryStatus(cmd *cobra.Command, _ []string) error {
	status := telemetry.Status(cmd.Context())
	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		return utils.PrintJSON(cmd.OutOrStdout(), status)
	}
	printTelemetryStatus(cmd.OutOrStdout(), status)
	return nil
}

func newTelemetryToggleCLI(enable bool) *cobra.Command {
	use, short := "off", "Disable usage telemetry"
	if enable {
		use, short = "on", "Re-enable usage telemetry (enabled by default)"
	}
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if _, err := telemetry.SetEnabled(cmd.Context(), enable); err != nil {
				return err
			}
			status := telemetry.Status(cmd.Context())
			out := cmd.OutOrStdout()
			if enable {
				fmt.Fprintf(out, "已开启使用统计配置（保存于 %s，不修改 ~/.sec/config.json）。\n", status.StatePath)
				fmt.Fprintln(out, "采集范围：仅记录命令路径/页面与工具枚举、端到端耗时、错误分类枚举及基础环境（版本、系统、架构、TTY）。")
				fmt.Fprintln(out, "隐私红线：绝不收集证券代码、搜索词、自选/持仓、AI 对话、API Key、SEC 邮箱、本地路径或原始错误文本。")
				fmt.Fprintln(out, "审计与关闭：随时可用 sec telemetry inspect 查看本地队列，用 sec config telemetry off 或设置 DO_NOT_TRACK=1 / SEC_TELEMETRY=0 关闭。")
				if status.DisabledByEnv != "" {
					fmt.Fprintf(out, "提示：当前环境检测到 %s，本次运行环境中统计仍处于禁用状态（取消该环境变量后生效）。\n", status.DisabledByEnv)
				}
				return nil
			}
			fmt.Fprintf(out, "已关闭使用统计（保存于 %s）。\n", status.StatePath)
			if status.QueueError != "" {
				fmt.Fprintf(out, "提示：%s；如需清理本地队列，可执行 sec telemetry clear。\n", status.QueueError)
			} else if status.QueueCount > 0 {
				fmt.Fprintf(out, "本地队列中仍有 %d 条待发记录，可用 sec telemetry clear 清空。\n", status.QueueCount)
			} else {
				fmt.Fprintln(out, "如需清理本地队列文件，可执行 sec telemetry clear。")
			}
			return nil
		},
	}
}

func printTelemetryStatus(out io.Writer, status telemetry.StatusInfo) {
	effectiveText := "已关闭"
	if status.Enabled {
		effectiveText = "已开启"
	}
	configText := "已手动关闭"
	switch {
	case status.StateError != "":
		configText = "状态文件异常（Fail-Closed）"
	case !status.StateExists:
		configText = "默认开启（尚未生成状态文件，首次记录时自动创建）"
	case status.ConfigEnabled:
		configText = "已开启"
	}
	installID := status.InstallID
	if installID == "" {
		installID = "未生成"
	}
	fmt.Fprintf(out, "生效状态：%s\n", effectiveText)
	fmt.Fprintf(out, "配置开关：%s\n", configText)
	if status.DisabledByEnv != "" {
		fmt.Fprintf(out, "禁用原因：环境变量 %s 强制关闭\n", status.DisabledByEnv)
	} else if status.StateError != "" {
		fmt.Fprintf(out, "禁用原因：%s\n", status.StateError)
	} else if !status.Enabled {
		fmt.Fprintln(out, "禁用原因：已手动关闭（可用 sec config telemetry on 重新开启）")
	}
	if status.Enabled {
		fmt.Fprintln(out, "关闭方式：sec config telemetry off，或设置 DO_NOT_TRACK=1 / SEC_TELEMETRY=0")
	}
	fmt.Fprintf(out, "状态文件：%s\n", status.StatePath)
	fmt.Fprintf(out, "安装标识：%s（随机 UUID v4，可用 sec telemetry reset-id 重置）\n", installID)
	if status.QueueError != "" {
		fmt.Fprintf(out, "待发队列：读取失败（%s，%s）\n", status.QueueError, status.QueuePath)
	} else {
		fmt.Fprintf(out, "待发队列：%d 条（%s）\n", status.QueueCount, status.QueuePath)
	}
	fmt.Fprintln(out, "审计命令：sec telemetry inspect / sec telemetry clear / sec telemetry reset-id（说明见 docs/telemetry.md）")
}

// telemetrySummary 是 sec config 概览里 telemetry 的一行摘要。
func telemetrySummary(status telemetry.StatusInfo) string {
	if status.Enabled {
		prefix := "已启用"
		if !status.StateExists {
			prefix = "已启用（默认开启）"
		}
		if status.QueueError != "" {
			return prefix + "（本地队列读取失败）；可用 sec config telemetry off 关闭"
		}
		return fmt.Sprintf("%s（本地队列 %d 条）；可用 sec config telemetry off 关闭", prefix, status.QueueCount)
	}
	if status.DisabledByEnv != "" {
		return fmt.Sprintf("已关闭（被环境变量 %s 禁用）；详情用 sec config telemetry status", status.DisabledByEnv)
	}
	if status.StateError != "" {
		return "已关闭（状态文件异常，Fail-Closed）；详情用 sec config telemetry status"
	}
	return "已手动关闭；用 sec config telemetry on 重新开启，详情用 sec config telemetry status"
}
