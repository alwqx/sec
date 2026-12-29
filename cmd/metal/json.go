package metal

import (
	"github.com/alwqx/sec/metalservice"
	"github.com/alwqx/sec/provider/metal"
	"github.com/alwqx/sec/utils"
	"github.com/spf13/cobra"
)

// dailyRow 是 --json 输出。没有前一日收盘价时涨跌是 null。
type dailyRow = metalservice.Day

func newDailyRow(item *metal.DailyHQItem) dailyRow { return metalservice.NewDay(item) }

func printDailyJSON(cmd *cobra.Command, inst metal.Instrument, items []*metal.DailyHQItem) error {
	rows := make([]dailyRow, 0, len(items))
	for _, item := range items {
		rows = append(rows, newDailyRow(item))
	}
	return utils.PrintJSON(cmd.OutOrStdout(), map[string]any{"inst": inst.ID, "name": inst.Name, "unit": inst.Unit, "results": rows})
}
