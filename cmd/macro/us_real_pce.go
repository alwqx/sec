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

func newUSRealPCECLI() *cobra.Command {
	command := newIndicatorCLI(indicatorCommand[*fred.RealPCEResult]{
		use: "real-pce", short: "美国实际个人消费支出及商品/服务分项（季调折年水平）",
		standardUsage: "按统一宏观序列格式输出JSON，保留折年水平与分项不可加口径",
		fetch: func(cmd *cobra.Command, common macroservice.Common) (*macroservice.Result[*fred.RealPCEResult], error) {
			return macroservice.USRealPCE(cmd.Context(), macroservice.ComponentQuery{Common: common, Component: flagString(cmd, "component")})
		},
		print: printTo(printUSRealPCE),
	})
	command.Flags().Lookup("begin").Usage = "开始月份 YYYYMM，默认截至月份前11个月；最早200701"
	command.Flags().Lookup("end").Usage = "截至月份 YYYYMM，默认UTC上个月"
	command.Flags().String("component", "total", "分项：total（总量）、goods（商品）、durable-goods（耐用品）、nondurable-goods（非耐用品）、services（服务）")
	return command
}

func printUSRealPCE(out io.Writer, result *fred.RealPCEResult) error {
	label := map[string]string{"total": "总量", "goods": "商品", "durable-goods": "耐用品", "nondurable-goods": "非耐用品", "services": "服务"}[result.Component]
	table := tablewriter.NewWriter(out)
	table.SetBorder(false)
	table.SetHeader([]string{"月份", "实际消费水平（十亿美元，SAAR）", "同比（%）", "月环比（%）", "说明"})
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
	_, err := fmt.Fprintf(out, "来源：BEA，经FRED转接；实际个人消费支出（%s），单位为十亿美元（2017年链式美元）。月度水平采用季调折年率（SAAR），同比和月环比为计算值、增速未年化；水平不等于当月实际发生额。链式分项不能简单相加，商品及总量直接取官方系列；不构造分项贡献度。当前可见修订版本，缺口不补，JSON保留严格基期。\n", label)
	return err
}
