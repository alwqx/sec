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

func newUSCorporateProfitsCLI() *cobra.Command    { return usEnterpriseCommand("profit") }
func newUSBusinessInventoriesCLI() *cobra.Command { return usEnterpriseCommand("inventory") }
func newUSNewOrdersCLI() *cobra.Command           { return usEnterpriseCommand("new-orders") }

func usEnterpriseCommand(metric string) *cobra.Command {
	use, short, earliest := "business-inventories", "美国商业库存（月末余额，季调、未折年）", "199201"
	switch metric {
	case "profit":
		use, short, earliest = "corporate-profits", "美国企业税前利润（含IVA和CCAdj，季度季调折年）", "1947Q1"
	case "new-orders":
		use, short, earliest = "new-orders", "美国制造业新订单（月度流量，季调、未折年）", "199202"
	}
	command := newIndicatorCLI(indicatorCommand[*fred.EnterpriseResult]{
		use: use, short: short, standardUsage: "按统一宏观序列格式输出JSON，区分利润流量、库存余额和新订单",
		fetch: func(cmd *cobra.Command, common macroservice.Common) (*macroservice.Result[*fred.EnterpriseResult], error) {
			return macroservice.USEnterprise(cmd.Context(), macroservice.IndicatorQuery{Common: common, Indicator: use})
		},
		print: printTo(printUSEnterprise),
	})
	command.Flags().Lookup("begin").Usage = "开始月份 YYYYMM，默认截至月份前11个月；最早" + earliest
	command.Flags().Lookup("end").Usage = "截至月份 YYYYMM，默认UTC上个月"
	if metric == "profit" {
		command.Flags().Lookup("begin").Usage = "开始季度 YYYYQ1至YYYYQ4，默认截至季度前7季；最早1947Q1"
		command.Flags().Lookup("end").Usage = "截至季度 YYYYQ1至YYYYQ4，默认UTC上一完整季度"
	}
	return command
}

func printUSEnterprise(out io.Writer, result *fred.EnterpriseResult) error {
	basis, period, growth, digits := "季调、未折年", "月份", "月环比（%）", 0
	if result.LevelAnnualized {
		basis, period, growth, digits = "季调折年", "季度", "季环比（%）", 3
	}
	if _, err := fmt.Fprintf(out, "美国%s（%s）：%s，单位%s。\n", result.Name, result.SeriesID, basis, result.Unit); err != nil {
		return err
	}
	format := func(v *float64, digits int) string {
		if v == nil {
			return "—"
		}
		return strconv.FormatFloat(*v, 'f', digits, 64)
	}
	table := tablewriter.NewWriter(out)
	table.SetBorder(false)
	table.SetHeader([]string{period, "水平（" + result.Unit + "）", "同比（%）", growth})
	for _, item := range result.Observations {
		date := item.Period
		if result.Frequency == "monthly" {
			if parsed, err := time.Parse("200601", date); err == nil {
				date = parsed.Format("2006-01")
			}
		}
		table.Append([]string{date, format(item.Level, digits), format(item.YoY, 2), format(item.PreviousGrowth, 2)})
	}
	table.Render()
	_, err := fmt.Fprintf(out, "来源：%s，经FRED转接；当前快照有效范围%s至%s。\n增速未年化，严格基期缺失或非正时为空；— 表示缺失，不等于尚未发布。\n完整定义、原值、基期及逐条说明请使用 --json 查看，详见 docs/us-enterprise.md。\n", result.Producer, result.FirstPeriod, result.LastPeriod)
	return err
}
