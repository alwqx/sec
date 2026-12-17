package macro

import (
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/alwqx/sec/macroservice"
	"github.com/alwqx/sec/provider/mofcom"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
)

func newCNServicesCLI() *cobra.Command {
	command := newIndicatorCLI(indicatorCommand[*mofcom.ServicesResult]{
		use: "services-trade", short: "中国服务贸易月度进出口与差额（人民币及美元）",
		standardUsage: "按统一宏观序列格式输出JSON，人民币和美元各成序列，保留官方总额和差额",
		fetch: func(cmd *cobra.Command, common macroservice.Common) (*macroservice.Result[*mofcom.ServicesResult], error) {
			return macroservice.CNServicesTrade(cmd.Context(), common)
		},
		print: printTo(printCNServices),
	})
	command.Flags().Lookup("begin").Usage = "开始月份 YYYYMM，最早201601；默认截至月份前11个月"
	command.Flags().Lookup("end").Usage = "截至月份 YYYYMM，默认北京时间上个月"
	return command
}

func printCNServices(out io.Writer, result *mofcom.ServicesResult) error {
	table := tablewriter.NewWriter(out)
	table.SetBorder(false)
	table.SetHeader([]string{"月份", "人民币出口", "人民币进口", "人民币差额", "美元出口", "美元进口", "美元差额"})
	format := func(v *float64) string {
		if v == nil {
			return "—"
		}
		return strconv.FormatFloat(*v, 'f', 2, 64)
	}
	for _, item := range result.Observations {
		date, _ := time.Parse("200601", item.Period)
		cny, usd := item.CNY, item.USD
		if cny == nil {
			cny = &mofcom.ServicesValues{}
		}
		if usd == nil {
			usd = &mofcom.ServicesValues{}
		}
		table.Append([]string{date.Format("2006-01"), format(cny.Exports), format(cny.Imports), format(cny.Balance), format(usd.Exports), format(usd.Imports), format(usd.Balance)})
	}
	table.Render()
	_, err := fmt.Fprintln(out, "来源：商务部服务进出口月度统计；人民币单位亿元、美元单位亿美元。未季调、不折年，差额为官方值。— 表示来源缺失；不从累计值推算单月，与海关货物贸易分开。完整总额、原值及版本说明见 --json。")
	return err
}
