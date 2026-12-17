package macro

import (
	"fmt"
	"io"
	"strconv"

	"github.com/alwqx/sec/macroservice"
	"github.com/alwqx/sec/provider/fiscaldata"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
)

func newUSDebtCLI() *cobra.Command {
	command := newIndicatorCLI(indicatorCommand[*fiscaldata.DebtResult]{
		use: "debt", short: "美国国债每日记账发行、赎回及计算净额（DTS）",
		standardUsage: "按统一宏观序列格式输出JSON，分开官方明细、累计值和计算汇总",
		fetch: func(cmd *cobra.Command, common macroservice.Common) (*macroservice.Result[*fiscaldata.DebtResult], error) {
			return macroservice.USDebt(cmd.Context(), common)
		},
		print: printTo(printUSDebt),
	})
	command.Flags().Lookup("begin").Usage = "开始日期YYYYMMDD，最早20051003；默认截至日前6天"
	command.Flags().Lookup("end").Usage = "截至日期YYYYMMDD，默认UTC今天；未发布日不补"
	return command
}
func printUSDebt(out io.Writer, result *fiscaldata.DebtResult) error {
	table := tablewriter.NewWriter(out)
	table.SetBorder(false)
	table.SetHeader([]string{"记录日期", "市场", "记账发行≈", "赎回≈", "净记账发行≈"})
	format := func(v *float64) string {
		if v == nil {
			return "—"
		}
		return strconv.FormatFloat(*v, 'f', 0, 64)
	}
	for _, r := range result.Summaries {
		market := map[string]string{"Marketable": "可流通", "Nonmarketable": "非流通"}[r.Market]
		table.Append([]string{r.Date, market, format(r.Issues), format(r.Redemptions), format(r.Net)})
	}
	table.Render()
	if len(result.Summaries) == 0 {
		if _, err := fmt.Fprintln(out, "所选日期区间没有DTS交易记录；不代表发行或赎回为零。"); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintln(out, "来源：美国财政部DTS；单位百万美元。≈ 为明细日值汇总／差额计算，包含利息、通胀及更正调整，不等于拍卖募集额或公众净融资。负数保留，— 表示缺失。月累计、财年累计、原始分类及口径见 --json 和 docs/us-debt.md。")
	return err
}
