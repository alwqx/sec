package bond

import (
	"github.com/alwqx/sec/bondservice"
	"github.com/alwqx/sec/provider/bond"
	"github.com/alwqx/sec/utils"
	"github.com/spf13/cobra"
)

// yieldRow 是 --json 输出，上游缺失的期限是 null，真实的 0% 保留为 0。
type yieldRow struct {
	Date   string              `json:"date"`
	Yields map[string]*float64 `json:"yields"` // 键是期限，如 1m、10y，单位 %
}

func printYieldJSON(cmd *cobra.Command, items []*bond.BondYieldItem) error {
	rows := make([]yieldRow, 0, len(items))
	for _, item := range items {
		rows = append(rows, yieldRow{item.Date, bondservice.Yields(item)})
	}
	return utils.PrintJSON(cmd.OutOrStdout(), map[string]any{"results": rows})
}
