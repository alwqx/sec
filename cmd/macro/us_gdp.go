package macro

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/alwqx/sec/macroservice"
	"github.com/alwqx/sec/provider/fred"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
)

func newUSGDPCLI() *cobra.Command {
	command := &cobra.Command{Use: "gdp", Short: "美国实际GDP季度水平、同比与官方环比年化增速", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		vintages, _ := cmd.Flags().GetBool("vintages")
		result, err := macroservice.USGDP(cmd.Context(), macroservice.USGDPQuery{Common: serviceCommon(cmd), Vintages: vintages})
		if err != nil {
			return err
		}
		return renderResult(cmd, result, printUSGDP)
	}}
	addQueryFlags(command)
	addStandardJSONFlag(command, "按统一宏观序列格式输出JSON，区分折年水平、年化及未年化增速")
	command.Flags().Lookup("begin").Usage = "开始季度 YYYYQ1至YYYYQ4，默认截至季度前7个季度；最早1947Q1"
	command.Flags().Lookup("end").Usage = "截至季度 YYYYQ1至YYYYQ4，默认UTC上一个已结束季度"
	command.Flags().Bool("vintages", false, "附带BEA官方发布版本档案（2002Q1起的各版实际增速及发布日期）")
	return command
}

func printUSGDP(out io.Writer, result *fred.GDPResult) error {
	format := func(value *float64, precision int) string {
		if value == nil {
			return "—"
		}
		return strconv.FormatFloat(*value, 'f', precision, 64)
	}
	table := tablewriter.NewWriter(out)
	table.SetBorder(false)
	table.SetHeader([]string{"季度", "实际GDP（十亿美元）", "环比年化（%）", "同比（%）", "环比（%）", "说明"})
	for _, item := range result.Observations {
		table.Append([]string{item.Period, format(item.Level, 3), format(item.QoQAnnualized, 1), format(item.YoY, 2), format(item.QoQ, 2), item.Note})
	}
	table.Render()
	if _, err := fmt.Fprintln(out, "来源：BEA，经FRED转接；2017年链式美元，季调折年水平，并非季度实际金额。环比年化为官方发布值；同比与环比由当前可见修订水平计算，未年化、不跨缺口。空值为 —。"); err != nil {
		return err
	}
	if result.VintagesRequested {
		versions := tablewriter.NewWriter(out)
		versions.SetBorder(false)
		versions.SetHeader([]string{"季度", "官方版本名称", "发布日期", "实际环比年化（%）", "发布说明"})
		for _, item := range result.Observations {
			for _, version := range item.Vintages {
				versions.Append([]string{item.Period, gdpEstimateLabel(version.Estimate), version.ReleaseDate, format(version.QoQAnnualized, 1), gdpReleaseNote(version.Note)})
			}
		}
		versions.Render()
		_, err := fmt.Fprintf(out, "版本档案来源：BEA Vintage History，覆盖%s至%s。保留官方版本名称，未将当前水平当作初值；档案不含历史实际GDP水平，real_level=null。发布日期无具体时分；部分档案行注明GDP未修订。原始名称与说明可通过--json查看。\n", result.VintagesFirstPeriod, result.VintagesLastPeriod)
		return err
	}
	return nil
}

func gdpEstimateLabel(estimate string) string {
	labels := map[string]string{"Advance": "初值", "Second": "二次估计", "Third": "三次估计", "Revised": "修订值", "Initial": "首次估计", "Updated": "更新值", "Preliminary": "初步值", "Final": "终值"}
	if label, ok := labels[estimate]; ok {
		return label + "（" + estimate + "）"
	}
	return "其他版本（原名见JSON）"
}

func gdpReleaseNote(note string) string {
	if note == "" {
		return ""
	}
	var parts []string
	if strings.Contains(note, "GDI not published") {
		parts = append(parts, "未发布GDI")
	}
	if strings.Contains(note, "GDI percent change not published") {
		parts = append(parts, "未发布GDI增速")
	}
	if strings.Contains(note, "GDP not open for revision") || strings.Contains(note, "GDP not revised") {
		parts = append(parts, "GDP未修订")
	}
	if len(parts) == 0 {
		return "其他发布说明（原文见JSON）"
	}
	return strings.Join(parts, "；")
}
