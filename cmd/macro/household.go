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

func newHouseholdCLI() *cobra.Command {
	command := newIndicatorCLI(indicatorCommand[*nbs.HouseholdResult]{
		use: "household", short: "全国居民人均累计收入、消费支出及实际同比",
		standardUsage: "按统一宏观序列格式输出JSON，保留年初累计范围和全年自产自用口径",
		fetch: func(cmd *cobra.Command, common macroservice.Common) (*macroservice.Result[*nbs.HouseholdResult], error) {
			return macroservice.CNHousehold(cmd.Context(), common)
		},
		print: printTo(printHousehold),
	})
	command.Flags().Lookup("begin").Usage = "开始季度 YYYYQ1至YYYYQ4，默认截至季度前7季；最早2013Q1"
	command.Flags().Lookup("end").Usage = "截至季度 YYYYQ1至YYYYQ4，默认北京时间上一完整季度"
	return command
}

func printHousehold(out io.Writer, result *nbs.HouseholdResult) error {
	if _, err := fmt.Fprintln(out, "全国居民人均收支：现价累计金额与官方累计实际同比，未季调、未年化。"); err != nil {
		return err
	}
	table := tablewriter.NewWriter(out)
	table.SetBorder(false)
	table.SetHeader([]string{"所属期", "收入（元/人）", "实际同比（%）", "消费（元/人）", "实际同比（%）"})
	format := func(n *float64, digits int) string {
		if n == nil {
			return "—"
		}
		return strconv.FormatFloat(*n, 'f', digits, 64)
	}
	for _, item := range result.Observations {
		period := item.Period[:4] + map[byte]string{'1': "一季度", '2': "上半年", '3': "前三季度", '4': "全年"}[item.Period[5]]
		table.Append([]string{period, format(item.IncomeYTD, 0), format(item.IncomeRealYTDYoY, 1), format(item.ConsumptionYTD, 0), format(item.ConsumptionRealYTDYoY, 1)})
	}
	table.Render()
	_, err := fmt.Fprintln(out, "来源：国家统计局；全年含自产自用，季度不含，不拆分单季。— 表示缺失；详细口径及原值见 --json 和 docs/cn-household.md。")
	return err
}
