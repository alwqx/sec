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

func newUSHousingCLI() *cobra.Command    { return housingCommand(false) }
func newUSHousePriceCLI() *cobra.Command { return housingCommand(true) }

func housingCommand(price bool) *cobra.Command {
	use, short := "housing", "美国月度新房和成屋销售（分别为千套、套，季调折年）"
	if price {
		use, short = "house-price", "美国季度FHFA全交易房价指数（1980Q1=100，未季调）"
	}
	command := newIndicatorCLI(indicatorCommand[*fred.HousingResult]{
		use: use, short: short, standardUsage: "按统一宏观序列格式输出JSON，分开新房、成屋和房价指数的单位与季调口径",
		fetch: func(cmd *cobra.Command, common macroservice.Common) (*macroservice.Result[*fred.HousingResult], error) {
			if price {
				return macroservice.USHousePrice(cmd.Context(), common)
			}
			return macroservice.USHousing(cmd.Context(), macroservice.ComponentQuery{Common: common, Component: flagString(cmd, "component")})
		},
		print: printTo(housingPrint),
	})
	command.Flags().Lookup("begin").Usage = "开始月份 YYYYMM，默认截至月份前11个月；最早196301，成屋仅当前公开快照可见范围"
	command.Flags().Lookup("end").Usage = "截至月份 YYYYMM，默认UTC上个月"
	if price {
		command.Flags().Lookup("begin").Usage = "开始季度 YYYYQ1至YYYYQ4，默认截至季度前7季；最早1975Q1"
		command.Flags().Lookup("end").Usage = "截至季度 YYYYQ1至YYYYQ4，默认UTC上一完整季度"
	} else {
		command.Flags().String("component", "all", "住宅销售分类：all、new-sales（新房）、existing-sales（成屋）")
	}
	return command
}

func housingPrint(out io.Writer, result *fred.HousingResult) error {
	format := func(value *float64) string {
		if value == nil {
			return "—"
		}
		return strconv.FormatFloat(*value, 'f', 2, 64)
	}
	period, growth := "月份", "月环比（%）"
	if result.Frequency == "quarterly" {
		period, growth = "季度", "未季调季环比（%）"
	}
	table := tablewriter.NewWriter(out)
	table.SetBorder(false)
	table.SetHeader([]string{period, "指标", "水平", "单位及口径", "同比（%）", growth, "说明"})
	for _, item := range result.Observations {
		date := item.Period
		if result.Frequency == "monthly" {
			if parsed, err := time.Parse("200601", date); err == nil {
				date = parsed.Format("2006-01")
			}
		}
		name := map[string]string{"new-sales": "新建单户住宅销售", "existing-sales": "成屋销售", "house-price": "FHFA全交易房价指数"}[item.Component]
		unit := item.Unit + "（季调折年）"
		if result.Frequency == "quarterly" {
			unit = "1980Q1=100，未季调"
		}
		table.Append([]string{date, name, format(item.Value), unit, format(item.YoY), format(item.PreviousPeriodGrowth), item.Note})
	}
	table.Render()
	if _, err := fmt.Fprintln(out, "来源：各官方机构，经FRED转接。"+result.Note+" 空值为 —；JSON保留原始水平、严格基期、版权归属和各系列当前有效覆盖。"); err != nil {
		return err
	}
	for _, series := range result.Series {
		if _, err := fmt.Fprintf(out, "%s：%s；当前快照有效覆盖 %s 至 %s。\n", series.Name, series.Producer, series.FirstPeriod, series.LastPeriod); err != nil {
			return err
		}
		if series.Component == "existing-sales" {
			if _, err := fmt.Fprintln(out, "成屋版权归 National Association of Realtors；引用：NAR Existing Home Sales [EXHOSLUSM495S]，经FRED转接。"); err != nil {
				return err
			}
		}
	}
	return nil
}
