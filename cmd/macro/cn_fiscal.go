package macro

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/alwqx/sec/macroservice"
	"github.com/alwqx/sec/provider/mof"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
)

func newCNFiscalCLI() *cobra.Command {
	command := newIndicatorCLI(indicatorCommand[*mof.FiscalResult]{
		use: "fiscal", short: "全国一般公共预算、政府性基金累计收支与官方同比",
		standardUsage: "按统一宏观序列格式输出JSON，保留累计范围，分开主同比、同口径和调整后同比",
		fetch: func(cmd *cobra.Command, common macroservice.Common) (*macroservice.Result[*mof.FiscalResult], error) {
			return macroservice.CNFiscal(cmd.Context(), macroservice.FiscalQuery{Common: common, Budget: flagString(cmd, "budget")})
		},
		print: printTo(printCNFiscal),
	})
	command.Flags().String("budget", "all", "预算类型：all、general（一般公共预算）、fund（政府性基金）")
	command.Flags().Lookup("begin").Usage = "开始月份 YYYYMM，最早201501；默认截至月份前11个月"
	return command
}

func printCNFiscal(out io.Writer, result *mof.FiscalResult) error {
	if _, err := fmt.Fprintln(out, "全国财政收支：当年累计，名义金额；未季调、未年化。"); err != nil {
		return err
	}
	format := func(n *float64, digits int) string {
		if n == nil {
			return "—"
		}
		return strconv.FormatFloat(*n, 'f', digits, 64)
	}
	table := tablewriter.NewWriter(out)
	table.SetBorder(false)
	table.SetHeader([]string{"累计所属期", "指标", "累计（亿元）", "官方同比（%）"})
	adjusted := false
	for _, item := range result.Observations {
		period := item.Period[:4] + "年1—" + strings.TrimLeft(item.Period[4:], "0") + "月"
		for _, m := range item.Metrics {
			growth := format(m.YTDYoY, 1)
			if m.ComparableYTDYoY != nil || m.TaxRefundAdjustedYTDYoY != nil {
				growth += "*"
				adjusted = true
			}
			table.Append([]string{period, m.Name, format(m.YTDAmount, 0), growth})
		}
	}
	table.Render()
	note := "来源：财政部；1—2月不拆分，空值为 —；收支差额不等于官方赤字。"
	if adjusted {
		note += "* 另有同口径或扣除留抵退税因素后的同比，见 --json。"
	}
	_, err := fmt.Fprintln(out, note+"详细来源、公布时间及口径见 --json 或 docs/cn-fiscal.md。")
	return err
}
