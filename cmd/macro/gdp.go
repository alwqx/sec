package macro

import (
	"fmt"
	"io"
	"strconv"

	"github.com/alwqx/sec/macroservice"
	"github.com/alwqx/sec/provider/nbs"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
)

func newGDPCLI() *cobra.Command {
	command := newIndicatorCLI(indicatorCommand[*nbs.GDPResult]{
		use: "gdp", short: "实际GDP季度同比、季调环比及不变价金额",
		standardUsage: "按统一宏观序列格式输出JSON，区分不变价金额、官方指数、计算同比和季调环比",
		fetch: func(cmd *cobra.Command, common macroservice.Common) (*macroservice.Result[*nbs.GDPResult], error) {
			return macroservice.CNGDP(cmd.Context(), common)
		},
		print: printTo(printGDP),
	})
	command.Flags().Lookup("begin").Usage = "开始季度 YYYYQ1至YYYYQ4，默认截至季度前7个季度；最早1992Q1"
	command.Flags().Lookup("end").Usage = "截至季度 YYYYQ1至YYYYQ4，默认上一个已结束季度"
	return command
}

func printGDP(out io.Writer, result *nbs.GDPResult) error {
	table := tablewriter.NewWriter(out)
	table.SetBorder(false)
	table.SetHeader([]string{"季度", "实际同比（%）", "累计实际同比（%）", "季调环比（%）", "不变价当季（亿元）", "不变价累计（亿元）"})
	format := func(n *float64) string {
		if n == nil {
			return "—"
		}
		return strconv.FormatFloat(*n, 'f', 1, 64)
	}
	for _, item := range result.Observations {
		table.Append([]string{item.Period, format(item.YoY), format(item.YTDYoY), format(item.QoQ), format(item.RealValue), format(item.RealYTDValue)})
	}
	table.Render()
	_, err := fmt.Fprintln(out, "来源：国家统计局季度发布库。同比=官方上年同期指数−100；环比已季调、未年化。不变价金额按不同基期分段计算，不跨基期比较。当前可见修订版本，逐期基期与实际公布时间不可得；空值为 —。")
	return err
}
