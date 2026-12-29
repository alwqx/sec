package bond

import (
	"fmt"
	"io"
	"log/slog"

	"github.com/alwqx/sec/bondservice"
	"github.com/alwqx/sec/cmd/internal/termtable"
	"github.com/alwqx/sec/provider/bond"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
)

func NewBondCLI() *cobra.Command {
	rootCmd := &cobra.Command{
		Use:     "bond",
		Aliases: []string{"b"},
		Short:   "Print US Treasury yield curve (1M/3M/6M/5Y/10Y)",
		RunE:    BondHandler,
	}
	rootCmd.Flags().BoolP("debug", "D", false, "Enable debug mode")
	rootCmd.Flags().Bool("json", false, "Output JSON")
	rootCmd.Flags().Bool("refresh", false, "重新采集并更新缓存")
	rootCmd.Flags().Bool("no-cache", false, "不读写磁盘缓存")

	return rootCmd
}

// bondCommon 读取 --refresh、--no-cache；缓存目录不可用时 bondservice 降级为无缓存。
func bondCommon(cmd *cobra.Command) bondservice.Common {
	noCache, _ := cmd.Flags().GetBool("no-cache")
	refresh, _ := cmd.Flags().GetBool("refresh")
	return bondservice.Common{Refresh: refresh, NoCache: noCache}
}

// BondHandler 打印美国国债最新收益率曲线
func BondHandler(cmd *cobra.Command, args []string) error {
	latest, err := bondservice.Latest(cmd.Context(), bondCommon(cmd))
	if err != nil {
		return err
	}
	var items []*bond.BondYieldItem
	if latest != nil {
		items = []*bond.BondYieldItem{latest}
	}
	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		return printYieldJSON(cmd, items)
	}
	if latest == nil {
		slog.Warn("no data")
	} else {
		printBondYield(cmd.OutOrStdout(), items)
	}

	return nil
}

// printBondYield 打印美国国债收益率曲线
func printBondYield(out io.Writer, items []*bond.BondYieldItem) {
	num := len(items)
	if num == 0 {
		return
	}

	headers := []string{"日期", "1个月", "3个月", "6个月", "5年", "10年", "前值", "变动(bp)"}
	columnsStyles := make([][]tablewriter.Colors, 0, len(headers))

	data := make([][]string, 0, num)
	for _, item := range items {
		yCloseStr := "-"
		changeBpStr := "-"
		if item.YClose != -1 {
			yCloseStr = fmt.Sprintf("%.2f%%", item.YClose)
			changeBpStr = fmt.Sprintf("%+.1f", item.Change*100)
		}

		row := []string{
			item.Date,
			fmt.Sprintf("%.2f%%", item.BC1Month),
			fmt.Sprintf("%.2f%%", item.BC3Month),
			fmt.Sprintf("%.2f%%", item.BC6Month),
			fmt.Sprintf("%.2f%%", item.BC5Year),
			fmt.Sprintf("%.2f%%", item.BC10Year),
			yCloseStr,
			changeBpStr,
		}
		data = append(data, row)

		styles := make([]tablewriter.Colors, 0, len(headers))
		for _, title := range headers {
			var itemStyle tablewriter.Colors = tablewriter.Colors{}
			// 10年收益率列着色
			if title == "10年" {
				itemStyle = termtable.Change(item.ChangeRate, true)
			}
			styles = append(styles, itemStyle)
		}
		columnsStyles = append(columnsStyles, styles)
	}

	table := termtable.New(out, headers, termtable.LeftHeader)

	for i, row := range data {
		table.Rich(row, columnsStyles[i])
	}

	table.Render()
}
