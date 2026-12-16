// Package telemetry 实现 sec telemetry：透明审计本地待发队列、重置随机 install_id 与清空队列。
package telemetry

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/alwqx/sec/telemetry"
	"github.com/alwqx/sec/utils"
	"github.com/spf13/cobra"
)

func NewTelemetryCLI() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "telemetry",
		Short: "Inspect and manage local telemetry queue and install ID",
		Long: "Inspect queued telemetry events in ~/.sec/telemetry/queue.jsonl, reset the random install_id, " +
			"or clear the local queue. Telemetry is enabled by default (opt-out); disable it at any time with " +
			"`sec config telemetry off`, or check it with `sec config telemetry status`.",
		Args: cobra.NoArgs,
	}
	cmd.AddCommand(
		newInspectCLI(),
		newResetIDCLI(),
		newClearCLI(),
		newFlushCLI(),
	)
	return cmd
}

func newInspectCLI() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "inspect",
		Short: "Print queued telemetry events in ~/.sec/telemetry/queue.jsonl",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			events, err := telemetry.Inspect(cmd.Context())
			if err != nil {
				return fmt.Errorf("读取本地埋点队列失败: %w", err)
			}
			queuePath, _ := telemetry.QueuePath()
			if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
				if events == nil {
					events = []telemetry.Event{}
				}
				return utils.PrintJSON(cmd.OutOrStdout(), map[string]any{
					"queue_path": queuePath,
					"count":      len(events),
					"events":     events,
				})
			}
			out := cmd.OutOrStdout()
			if len(events) == 0 {
				fmt.Fprintf(out, "本地待发队列为空（%s）。\n", queuePath)
				return nil
			}
			fmt.Fprintf(out, "本地待发事件共 %d 条（%s）：\n", len(events), queuePath)
			enc := json.NewEncoder(out)
			enc.SetEscapeHTML(false)
			for _, ev := range events {
				if err := enc.Encode(ev); err != nil {
					return err
				}
			}
			return nil
		},
	}
	cmd.Flags().Bool("json", false, "Output JSON")
	return cmd
}

func newResetIDCLI() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "reset-id",
		Short: "Generate a new random install_id (UUID v4) and drop events queued under the old one",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			st, err := telemetry.ResetInstallID(cmd.Context())
			if err != nil {
				return err
			}
			statePath, _ := telemetry.StatePath()
			if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
				return utils.PrintJSON(cmd.OutOrStdout(), map[string]any{
					"install_id": st.InstallID,
					"enabled":    st.Enabled,
					"updated_at": st.UpdatedAt,
					"state_path": statePath,
				})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "已重置随机安装标识：%s（保存于 %s），并已清空旧标识下尚未发送的本地队列。\n", st.InstallID, statePath)
			return nil
		},
	}
	cmd.Flags().Bool("json", false, "Output JSON")
	return cmd
}

func newClearCLI() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "clear",
		Short: "Clear all queued telemetry events in ~/.sec/telemetry/queue.jsonl",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := telemetry.Clear(cmd.Context()); err != nil {
				return fmt.Errorf("清空本地埋点队列失败: %w", err)
			}
			queuePath, _ := telemetry.QueuePath()
			if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
				return utils.PrintJSON(cmd.OutOrStdout(), map[string]any{
					"cleared":    true,
					"queue_path": queuePath,
				})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "已清空本地待发队列（%s）。\n", queuePath)
			return nil
		},
	}
	cmd.Flags().Bool("json", false, "Output JSON")
	return cmd
}

// newFlushCLI 是由 telemetry.SpawnFlushIfNeeded 以脱离进程组方式拉起的隐藏子命令：
// 把本地队列批量上报到构建时注入的 Endpoint。全程静默，不向 stdout/stderr 输出（仅 --debug 时输出 slog.Debug），
// 失败一律保留队列下次补发，且始终以 0 退出。
func newFlushCLI() *cobra.Command {
	cmd := &cobra.Command{
		Use:    "flush",
		Short:  "Upload queued telemetry events in the background (internal)",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			level := slog.LevelWarn + 100 // 默认完全静默
			if debug, _ := cmd.Flags().GetBool("debug"); debug {
				level = slog.LevelDebug
			}
			logger := slog.New(slog.NewTextHandler(cmd.ErrOrStderr(), &slog.HandlerOptions{Level: level}))
			slog.SetDefault(logger)
			ctx, cancel := context.WithTimeout(cmd.Context(), flushTimeout)
			defer cancel()
			res, err := telemetry.Flush(ctx)
			logger.DebugContext(ctx, "telemetry flush finished", "sent", res.Sent, "dropped", res.Dropped, "batches", res.Batches, "skipped", res.Skipped, "error", err)
			return nil
		},
	}
	cmd.Flags().BoolP("debug", "D", false, "Write debug logs to stderr")
	return cmd
}

// flushTimeout 限制后台上报子进程的最长存活时间。
const flushTimeout = 45 * time.Second
