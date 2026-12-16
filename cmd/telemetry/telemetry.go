// Package telemetry 实现 sec telemetry：透明审计本地待发队列、重置随机 install_id 与清空队列。
package telemetry

import (
	"encoding/json"
	"fmt"

	"github.com/alwqx/sec/telemetry"
	"github.com/alwqx/sec/utils"
	"github.com/spf13/cobra"
)

func NewTelemetryCLI() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "telemetry",
		Short: "Inspect and manage local telemetry queue and install ID",
		Long: "Inspect queued telemetry events in ~/.sec/telemetry/queue.jsonl, reset the random install_id, " +
			"or clear the local queue. Enable or disable telemetry with `sec config telemetry on|off|status`.",
		Args: cobra.NoArgs,
	}
	cmd.AddCommand(
		newInspectCLI(),
		newResetIDCLI(),
		newClearCLI(),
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
		Short: "Generate a new random install_id (UUID v4) in ~/.sec/telemetry/state.json",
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
			fmt.Fprintf(cmd.OutOrStdout(), "已重置随机安装标识：%s（保存于 %s）。\n", st.InstallID, statePath)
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
