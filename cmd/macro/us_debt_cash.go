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

func newUSDebtCashCLI() *cobra.Command {
	command := newIndicatorCLI(indicatorCommand[*fiscaldata.CashResult]{
		use: "debt-cash", short: "美国国债官方现金发行、现金赎回及现金口径调整明细",
		standardUsage: "按统一宏观序列格式输出JSON，分开官方现金总额、计算净额和调整明细",
		fetch: func(cmd *cobra.Command, common macroservice.Common) (*macroservice.Result[*fiscaldata.CashResult], error) {
			return macroservice.USDebtCash(cmd.Context(), common)
		},
		print: printTo(printUSDebtCash),
	})
	command.Flags().Lookup("begin").Usage = "开始日期YYYYMMDD，最早20051003；默认截至日前6天"
	command.Flags().Lookup("end").Usage = "截至日期YYYYMMDD，默认UTC今天；无记录日不补"
	return command
}
func printUSDebtCash(out io.Writer, result *fiscaldata.CashResult) error {
	table := tablewriter.NewWriter(out)
	table.SetBorder(false)
	table.SetHeader([]string{"记录日期", "官方现金发行", "官方现金赎回", "净现金发行≈"})
	format := func(v *float64) string {
		if v == nil {
			return "—"
		}
		return strconv.FormatFloat(*v, 'f', 0, 64)
	}
	for _, r := range result.Observations {
		var issues, redemptions *float64
		if r.Issues != nil {
			issues = r.Issues.Today
		}
		if r.Redemptions != nil {
			redemptions = r.Redemptions.Today
		}
		table.Append([]string{r.Date, format(issues), format(redemptions), format(r.Net.Today)})
	}
	table.Render()
	if len(result.Observations) == 0 {
		if _, e := fmt.Fprintln(out, "所选日期区间没有现金债务记录，不代表现金发行或赎回为零。"); e != nil {
			return e
		}
	}
	if _, e := fmt.Fprintln(out, "来源：美国财政部DTS表II官方现金总额及IIIB调整表；单位百万美元。≈ 为两项官方现金总额的差，不是记账面值或拍卖面值，也不等于财政赤字或剔除SOMA后的公众净融资。月累计、财年累计及原始调整项见 --json 和 docs/us-debt-cash.md。"); e != nil {
		return e
	}
	seen := map[string]bool{}
	for _, r := range result.Observations {
		if r.Note != "" && !seen[r.Note] {
			seen[r.Note] = true
			if _, e := fmt.Fprintln(out, r.Note); e != nil {
				return e
			}
		}
	}
	return nil
}
