package watch

import (
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/alwqx/sec/cmd/internal/termtable"
	"github.com/alwqx/sec/utils"
	"github.com/alwqx/sec/watchlist"
	"github.com/spf13/cobra"
)

// watchPositionJSON 是 sec watch position 的 --json 输出，没有持仓股数时 shares 为 null。
type watchPositionJSON struct {
	ExCode       string   `json:"ex_code"`
	Name         string   `json:"name"`
	SecurityType string   `json:"security_type"`
	Shares       *float64 `json:"shares"`
	UpdatedAt    string   `json:"updated_at,omitempty"`
}

func newWatchPositionJSON(item WatchItem) watchPositionJSON {
	return watchPositionJSON{ExCode: item.ExCode, Name: item.Name, SecurityType: string(item.SecurityType), Shares: item.Shares, UpdatedAt: item.UpdatedAt}
}

// positionNote 提醒股数是用户维护的快照。
const positionNote = "持仓股数是当前快照：sec 不记录交易流水和成本，拆股、送转或加减仓后请手动更新。"

func newWatchPositionCLI() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "position [code] [shares]",
		Short: "View or set the current number of shares held, used by sec watch earnings",
		Long: "View or set the current number of shares held for watched securities (fractional shares allowed).\n" +
			"Securities without shares stay watch-only. Shares are a user-maintained snapshot: update them after splits, bonus shares or trades.",
		Args: cobra.MaximumNArgs(2),
		RunE: runWatchPosition,
	}
	cmd.Flags().Bool("clear", false, "Clear the number of shares held")
	return cmd
}

// parseShares 解析持仓股数，允许千分位逗号和下划线。
func parseShares(text string) (float64, error) {
	clean := strings.NewReplacer(",", "", "_", "").Replace(strings.TrimSpace(text))
	value, err := strconv.ParseFloat(clean, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value <= 0 {
		return 0, fmt.Errorf("持仓股数须为正数：%q", text)
	}
	return value, nil
}

func runWatchPosition(cmd *cobra.Command, args []string) error {
	asJSON, _ := cmd.Flags().GetBool("json")
	clearMode, _ := cmd.Flags().GetBool("clear")
	store, err := newWatchStore()
	if err != nil {
		return err
	}
	if len(args) == 0 {
		if clearMode {
			return fmt.Errorf("清除持仓股数时请指定自选证券代码")
		}
		items, err := store.List(cmd.Context())
		if err != nil {
			return fmt.Errorf("读取自选列表失败: %w", err)
		}
		positions := []WatchItem{}
		for _, item := range items {
			if item.Shares != nil {
				positions = append(positions, item)
			}
		}
		if asJSON {
			results := make([]watchPositionJSON, 0, len(positions))
			for _, item := range positions {
				results = append(results, newWatchPositionJSON(item))
			}
			return utils.PrintJSON(cmd.OutOrStdout(), map[string]any{"results": results, "watch_only": len(items) - len(positions), "note": positionNote})
		}
		printPositions(cmd.OutOrStdout(), positions, len(items)-len(positions))
		return nil
	}

	var patch watchlist.Patch
	switch {
	case clearMode && len(args) == 2:
		return fmt.Errorf("--clear 不能与持仓股数同时指定")
	case clearMode:
		patch.ClearShares = true
	case len(args) == 2:
		shares, err := parseShares(args[1])
		if err != nil {
			return err
		}
		patch.Shares = &shares
	default:
		items, err := store.List(cmd.Context())
		if err != nil {
			return fmt.Errorf("读取自选列表失败: %w", err)
		}
		index, err := watchlist.FindItem(items, args[0])
		if err != nil {
			return err
		}
		if asJSON {
			return utils.PrintJSON(cmd.OutOrStdout(), newWatchPositionJSON(items[index]))
		}
		printPosition(cmd.OutOrStdout(), items[index])
		return nil
	}
	updated, _, err := store.Update(cmd.Context(), args[0], patch)
	if err != nil {
		return err
	}
	if asJSON {
		return utils.PrintJSON(cmd.OutOrStdout(), newWatchPositionJSON(updated))
	}
	printPosition(cmd.OutOrStdout(), updated)
	return nil
}

// sharesText 显示持仓股数，整数不带小数，零股最多 6 位小数。
func sharesText(shares *float64) string {
	if shares == nil {
		return "—"
	}
	return strconv.FormatFloat(math.Round(*shares*1e6)/1e6, 'f', -1, 64)
}

func printPosition(out io.Writer, item WatchItem) {
	if item.Shares == nil {
		fmt.Fprintf(out, "%s %s：未设置持仓股数（仅观察）\n", item.ExCode, item.Name)
		return
	}
	fmt.Fprintf(out, "%s %s：持仓 %s 股\n", item.ExCode, item.Name, sharesText(item.Shares))
	fmt.Fprintln(out, positionNote)
}

func printPositions(out io.Writer, positions []WatchItem, watchOnly int) {
	if len(positions) == 0 {
		fmt.Fprintln(out, "还没有设置持仓股数。使用 sec watch position <代码> <股数> 设置")
		return
	}
	fmt.Fprintf(out, "\n自选持仓 (%d 只，另有 %d 只仅观察)\n\n", len(positions), watchOnly)
	table := termtable.New(out, []string{"代码", "名称", "持仓股数", "更新日期"}, termtable.LeftHeader)
	for _, item := range positions {
		table.Append([]string{item.ExCode, item.Name, sharesText(item.Shares), dashOrText(item.UpdatedAt)})
	}
	table.Render()
	fmt.Fprintf(out, "\n%s\n", positionNote)
}
