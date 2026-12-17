package macro

import (
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/alwqx/sec/macroservice"
	"github.com/alwqx/sec/provider/fred"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
)

func newUSFiscalCLI() *cobra.Command {
	command := newIndicatorCLI(indicatorCommand[*fred.FiscalResult]{
		use: "fiscal", short: "美国联邦月度财政收入、支出与赤字（未季调）",
		standardUsage: "按统一宏观序列格式输出JSON，保留赤字符号和财年累计口径",
		fetch: func(cmd *cobra.Command, common macroservice.Common) (*macroservice.Result[*fred.FiscalResult], error) {
			return macroservice.USFiscal(cmd.Context(), common)
		},
		print: printTo(printUSFiscal),
	})
	command.Flags().Lookup("begin").Usage = "开始月份 YYYYMM，默认截至月份前11个月；最早198010"
	command.Flags().Lookup("end").Usage = "截至月份 YYYYMM，默认UTC上个月"
	return command
}

func printUSFiscal(out io.Writer, result *fred.FiscalResult) error {
	if _, err := fmt.Fprintln(out, "美国联邦月度财政收支：现价、未季调、未折年，单位百万美元。"); err != nil {
		return err
	}
	table := tablewriter.NewWriter(out)
	table.SetBorder(false)
	table.SetHeader([]string{"月份", "收入", "支出", "赤字（负为盈余）"})
	format := func(v *float64) string {
		if v == nil {
			return "—"
		}
		return strconv.FormatFloat(*v, 'f', 2, 64)
	}
	for _, item := range result.Observations {
		date, _ := time.Parse("200601", item.Period)
		table.Append([]string{date.Format("2006-01"), format(item.Receipts), format(item.Outlays), format(item.Deficit)})
	}
	table.Render()
	_, err := fmt.Fprintln(out, "来源：美国财政部MTS，经FRED转接；列示自然月流量。财年10月开始；严格财年累计、官方盈余正/赤字负原值及口径见 --json 和 docs/us-fiscal.md。— 表示缺失。")
	return err
}
