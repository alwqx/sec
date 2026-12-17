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

func newUSMoneyCLI() *cobra.Command {
	command := newIndicatorCLI(indicatorCommand[*fred.MoneyResult]{
		use: "money", aliases: []string{"m2"}, short: "美国M2名义货币余额及同比、月环比（月平均、季调）",
		standardUsage: "按统一宏观序列格式输出JSON，包含统计口径、来源和缺失状态",
		fetch: func(cmd *cobra.Command, common macroservice.Common) (*macroservice.Result[*fred.MoneyResult], error) {
			return macroservice.USMoney(cmd.Context(), common)
		},
		print: printTo(printUSMoney),
	})
	command.Flags().Lookup("begin").Usage = "开始月份 YYYYMM，默认截至月份前11个月；最早195901"
	command.Flags().Lookup("end").Usage = "截至月份 YYYYMM，默认UTC上个月"
	return command
}

func printUSMoney(out io.Writer, result *fred.MoneyResult) error {
	table := tablewriter.NewWriter(out)
	table.SetBorder(false)
	table.SetHeader([]string{"月份", "M2余额（十亿美元）", "同比（%）", "月环比（%）", "说明"})
	format := func(value *float64, digits int) string {
		if value == nil {
			return "—"
		}
		return strconv.FormatFloat(*value, 'f', digits, 64)
	}
	for _, item := range result.Observations {
		date, _ := time.Parse("200601", item.Period)
		table.Append([]string{date.Format("2006-01"), format(item.Level, 1), format(item.YoY, 2), format(item.MoM, 2), item.Note})
	}
	table.Render()
	_, err := fmt.Fprintln(out, "来源：美国联邦储备委员会H.6，经FRED转接（M2SL）；单位十亿美元，月平均名义余额、季调，水平不折年；同比和月环比为计算值、增速未年化。缺口不补，JSON保留严格基期和原值。使用当前可见重算历史：2020年M1重分类不令M2断点，2026-07-28的IRA/Keogh扣除方法变化已追溯调整；不提供完整历史版本或逐期实际公布时间。")
	return err
}
