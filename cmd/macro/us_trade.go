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

func newUSTradeCLI() *cobra.Command     { return newUSTradeCommand(false) }
func newUSRealTradeCLI() *cobra.Command { return newUSTradeCommand(true) }

func newUSTradeCommand(real bool) *cobra.Command {
	use, short := "trade", "美国月度名义进出口与贸易差额（国际收支口径、季调）"
	fetch := macroservice.USTrade
	if real {
		use, short, fetch = "real-trade", "美国季度实际进出口与净出口（2017年链式美元、季调折年）", macroservice.USRealTrade
	}
	command := newIndicatorCLI(indicatorCommand[*fred.TradeResult]{
		use: use, short: short, standardUsage: "按统一宏观序列格式输出JSON，分开出口、进口和官方差额，差额变化保留原单位",
		fetch: func(cmd *cobra.Command, common macroservice.Common) (*macroservice.Result[*fred.TradeResult], error) {
			return fetch(cmd.Context(), macroservice.ComponentQuery{Common: common, Component: flagString(cmd, "component")})
		},
		print: printTo(printUSTrade),
	})
	command.Flags().String("component", "total", "贸易分类：total（合计）、goods（商品）、services（服务）")
	command.Flags().Lookup("begin").Usage = "开始月份 YYYYMM，默认截至月份前11个月；最早199201"
	command.Flags().Lookup("end").Usage = "截至月份 YYYYMM，默认UTC上个月"
	if real {
		command.Flags().Lookup("begin").Usage = "开始季度 YYYYQ1至YYYYQ4，默认截至季度前7季；合计自1947Q1，分项与净额自1970Q1"
		command.Flags().Lookup("end").Usage = "截至季度 YYYYQ1至YYYYQ4，默认UTC上一完整季度"
	}
	return command
}

func printUSTrade(out io.Writer, result *fred.TradeResult) error {
	format := func(value *float64) string {
		if value == nil {
			return "—"
		}
		return strconv.FormatFloat(*value, 'f', 2, 64)
	}
	component := map[string]string{"total": "商品与服务合计", "goods": "商品", "services": "服务"}[result.Component]
	if _, err := fmt.Fprintf(out, "美国贸易：%s；单位：%s。\n", component, result.Unit); err != nil {
		return err
	}
	period, growth, balance := "月份", "月环比", "差额"
	if result.Frequency == "quarterly" {
		period, growth, balance = "季度", "季环比", "实际净出口"
	}
	table := tablewriter.NewWriter(out)
	table.SetBorder(false)
	table.SetHeader([]string{period, "出口", "进口", balance, "出口同比%", "进口同比%", "出口" + growth + "%", "进口" + growth + "%", "余额较上期变化", "说明"})
	for _, item := range result.Observations {
		date := item.Period
		if result.Frequency == "monthly" {
			if parsed, err := time.Parse("200601", date); err == nil {
				date = parsed.Format("2006-01")
			}
		}
		table.Append([]string{date, format(item.Exports), format(item.Imports), format(item.Balance), format(item.ExportsYoY), format(item.ImportsYoY), format(item.ExportsPreviousGrowth), format(item.ImportsPreviousGrowth), format(item.BalancePreviousChange), item.Note})
	}
	table.Render()
	_, err := fmt.Fprintln(out, "来源："+result.Producer+"，经FRED转接。"+result.Note+" 空值为 —；JSON保留原值、官方序列、严格基期与余额同比金额变化。")
	return err
}
