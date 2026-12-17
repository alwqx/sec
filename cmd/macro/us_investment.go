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

func newUSInvestmentCLI() *cobra.Command          { return investmentCommand(false) }
func newUSEquipmentInvestmentCLI() *cobra.Command { return investmentCommand(true) }

func investmentCommand(quarterly bool) *cobra.Command {
	use, short, aliases := "housing-starts", "美国住宅开工和建筑许可住房套数（月度、季调折年）", []string{"investment"}
	if quarterly {
		use, short, aliases = "equipment-investment", "美国私人非住宅设备投资（季度、季调折年，默认实际口径）", nil
	}
	command := newIndicatorCLI(indicatorCommand[*fred.InvestmentResult]{
		use: use, aliases: aliases, short: short, standardUsage: "按统一宏观序列格式输出JSON，区分住宅建设套数与名义／实际设备投资",
		fetch: func(cmd *cobra.Command, common macroservice.Common) (*macroservice.Result[*fred.InvestmentResult], error) {
			if quarterly {
				return macroservice.USEquipmentInvestment(cmd.Context(), macroservice.PriceBasisQuery{Common: common, PriceBasis: flagString(cmd, "price-basis")})
			}
			return macroservice.USHousingStarts(cmd.Context(), macroservice.ComponentQuery{Common: common, Component: flagString(cmd, "component")})
		},
		print: printTo(investmentPrint),
	})
	if quarterly {
		command.Flags().String("price-basis", "real", "价格口径：real（实际，2017年链式美元）或nominal（名义，当期美元）")
		command.Flags().Lookup("begin").Usage = "开始季度 YYYYQ1至YYYYQ4，默认截至季度前7季；实际最早2007Q1，名义最早1947Q1"
		command.Flags().Lookup("end").Usage = "截至季度 YYYYQ1至YYYYQ4，默认UTC上一完整季度"
	} else {
		command.Flags().String("component", "housing-starts", "分类：housing-starts（住宅开工）或building-permits（建筑许可住房套数）")
		command.Flags().Lookup("begin").Usage = "开始月份 YYYYMM，默认截至月份前11个月；开工最早195901，许可最早196001"
		command.Flags().Lookup("end").Usage = "截至月份 YYYYMM，默认UTC上个月"
	}
	return command
}

func investmentPrint(out io.Writer, result *fred.InvestmentResult) error {
	label := map[string]string{"housing-starts": "住宅开工", "building-permits": "建筑许可住房套数", "equipment": "私人非住宅设备投资"}[result.Component]
	if _, err := fmt.Fprintf(out, "美国%s（%s）：单位%s，覆盖%s至%s。\n", label, result.SeriesID, result.Unit, result.FirstPeriod, result.LastPeriod); err != nil {
		return err
	}
	period, growth := "月份", "月环比（%）"
	if result.Frequency == "quarterly" {
		period, growth = "季度", "季环比（%）"
	}
	format := func(value *float64, digits int) string {
		if value == nil {
			return "—"
		}
		return strconv.FormatFloat(*value, 'f', digits, 64)
	}
	digits := 0
	if result.Component == "equipment" {
		digits = 3
	}
	table := tablewriter.NewWriter(out)
	table.SetBorder(false)
	table.SetHeader([]string{period, "季调折年水平", "同比（%）", growth, "说明"})
	for _, item := range result.Observations {
		date := item.Period
		if result.Frequency == "monthly" {
			if parsed, err := time.Parse("200601", date); err == nil {
				date = parsed.Format("2006-01")
			}
		}
		table.Append([]string{date, format(item.Level, digits), format(item.YoY, 2), format(item.PreviousGrowth, 2), item.Note})
	}
	table.Render()
	if _, err := fmt.Fprintln(out, "来源："+result.Producer+"，经FRED转接。"+result.Note+" 空值为 —；JSON保留原值、严格基期与溯源信息。"); err != nil {
		return err
	}
	for _, note := range result.MethodologyNotes {
		if _, err := fmt.Fprintln(out, note); err != nil {
			return err
		}
	}
	return nil
}
