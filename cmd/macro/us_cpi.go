package macro

import (
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/alwqx/sec/macroservice"
	"github.com/alwqx/sec/provider/bls"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
)

func newUSCPICLI(indicator string) *cobra.Command {
	short := "美国CPI-U：季调/非季调指数、同比及季调环比"
	if indicator == "core-cpi" {
		short = "美国核心CPI-U（剔除食品和能源）：季调/非季调指数及增速"
	}
	command := newIndicatorCLI(indicatorCommand[*bls.CPIResult]{
		use: indicator, short: short, standardUsage: "按统一宏观序列格式输出JSON，区分季调、非季调与指数计算基期",
		fetch: func(cmd *cobra.Command, common macroservice.Common) (*macroservice.Result[*bls.CPIResult], error) {
			return macroservice.USCPI(cmd.Context(), macroservice.IndicatorQuery{Common: common, Indicator: indicator})
		},
		print: printTo(printUSCPI),
	})
	command.Flags().Lookup("end").Usage = "截至月份 YYYYMM，默认UTC上个月"
	return command
}

func printUSCPI(out io.Writer, result *bls.CPIResult) error {
	table := tablewriter.NewWriter(out)
	table.SetBorder(false)
	table.SetHeader([]string{"月份", "非季调指数", "季调指数", "同比（非季调，%）", "环比（季调，%）", "说明"})
	format := func(value *float64, precision int) string {
		if value == nil {
			return "—"
		}
		return strconv.FormatFloat(*value, 'f', precision, 64)
	}
	index := func(value *bls.CPIValue) *float64 {
		if value == nil {
			return nil
		}
		return value.Index
	}
	for _, item := range result.Observations {
		date := item.Period
		if parsed, err := time.Parse("200601", date); err == nil {
			date = parsed.Format("2006-01")
		}
		table.Append([]string{date, format(index(item.NSA), 3), format(index(item.SA), 3), format(item.YoY, 2), format(item.MoM, 2), item.Note})
	}
	table.Render()
	label := "CPI-U"
	if result.Indicator == "core-cpi" {
		label = "核心CPI-U（剔除食品和能源）"
	}
	_, err := fmt.Fprintf(out, "来源：美国劳工统计局（BLS）；%s，美国城市平均，1982—1984=100。同比使用非季调指数，月环比使用季调指数，均为计算值；不跨缺口、不年化。季调历史可能修订；空值为 —，JSON保留脚注与基期指数。\n", label)
	return err
}
