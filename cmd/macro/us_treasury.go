package macro

import (
	"fmt"
	"io"
	"strconv"

	"github.com/alwqx/sec/macroservice"
	"github.com/alwqx/sec/provider/bond"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
)

func newUSTreasuryCLI() *cobra.Command {
	command := newIndicatorCLI(indicatorCommand[*bond.QueryBondResp]{
		use: "treasury", short: "美国国债平价收益率曲线（1个月至30年期）",
		standardUsage: "按统一宏观序列格式输出JSON，每个期限各成一条序列，缺失期限不补值",
		fetch: func(cmd *cobra.Command, common macroservice.Common) (*macroservice.Result[*bond.QueryBondResp], error) {
			return macroservice.USTreasury(cmd.Context(), common)
		},
		print: printTo(printUSTreasury),
		// --json 按日期输出各期限收益率，未公布的期限为 null。
		json: func(result *bond.QueryBondResp) any { return bond.CurveDays(result.Data) },
	})
	command.Flags().Lookup("begin").Usage = "开始日期 YYYYMMDD，默认截至日前29天，最早19900102"
	command.Flags().Lookup("end").Usage = "截至日期 YYYYMMDD，默认UTC今天"
	command.Flags().Lookup("json").Usage = "输出各期限收益率 JSON，未公布的期限为 null"
	return command
}

func printUSTreasury(out io.Writer, result *bond.QueryBondResp) error {
	if len(result.Data) == 0 {
		_, err := fmt.Fprintln(out, "所选日期区间未返回美国国债收益率数据，周末及节假日不补值")
		return err
	}
	table := tablewriter.NewWriter(out)
	table.SetBorder(false)
	table.SetHeader([]string{"日期", "1个月", "3个月", "6个月", "1年", "2年", "3年", "5年", "7年", "10年", "20年", "30年"})
	for _, item := range result.Data {
		row := []string{item.Date}
		for _, tenor := range []struct {
			id    string
			value float64
		}{{"1m", item.BC1Month}, {"3m", item.BC3Month}, {"6m", item.BC6Month}, {"1y", item.BC1Year}, {"2y", item.BC2Year}, {"3y", item.BC3Year}, {"5y", item.BC5Year}, {"7y", item.BC7Year}, {"10y", item.BC10Year}, {"20y", item.BC20Year}, {"30y", item.BC30Year}} {
			cell := "—"
			if !item.MissingTenors[tenor.id] {
				cell = strconv.FormatFloat(tenor.value, 'f', 2, 64)
			}
			row = append(row, cell)
		}
		table.Append(row)
	}
	table.Render()
	_, err := fmt.Fprintln(out, "来源：美国财政部每日国债平价收益率曲线；单位：%。空值为 —，不补值；周末、节假日无记录。")
	return err
}
