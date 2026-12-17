package macro

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/alwqx/sec/macroservice"
	"github.com/alwqx/sec/provider/bls"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
)

func newUSLaborForceCLI(indicator string) *cobra.Command {
	short := "美国总体失业率（CPS、季调）"
	if indicator == "participation" {
		short = "美国劳动参与率（CPS、季调）"
	}
	command := newIndicatorCLI(indicatorCommand[*bls.LaborForceResult]{
		use: indicator, short: short, standardUsage: "按统一宏观序列格式输出JSON，保留调查总体、比率分母和百分点变化",
		fetch: func(cmd *cobra.Command, common macroservice.Common) (*macroservice.Result[*bls.LaborForceResult], error) {
			return macroservice.USLaborForce(cmd.Context(), macroservice.IndicatorQuery{Common: common, Indicator: indicator})
		},
		print: printTo(printUSLaborForce),
	})
	command.Flags().Lookup("end").Usage = "截至月份 YYYYMM，默认UTC上个月"
	return command
}

func printUSLaborForce(out io.Writer, result *bls.LaborForceResult) error {
	label := "失业率"
	if result.Indicator == "participation" {
		label = "劳动参与率"
	}
	table := tablewriter.NewWriter(out)
	table.SetBorder(false)
	table.SetHeader([]string{"月份", label + "（%）", "较上月（百分点）", "较上年同月（百分点）", "来源脚注", "说明"})
	format := func(value *float64) string {
		if value == nil {
			return "—"
		}
		return strconv.FormatFloat(*value, 'f', 1, 64)
	}
	codes := func(value bls.LaborForceValue) string {
		notes := []string{}
		for _, note := range value.Footnotes {
			if note.Code != "" {
				notes = append(notes, note.Code)
			} else if note.Text != "" {
				notes = append(notes, "文字脚注")
			}
		}
		return strings.Join(notes, ",")
	}
	for _, item := range result.Observations {
		date, _ := time.Parse("200601", item.Period)
		footnotes := []string{}
		for _, point := range []struct {
			label string
			value bls.LaborForceValue
		}{{"当月", item.LaborForceValue}, {"上月", item.MoMBase}, {"上年同月", item.YoYBase}} {
			if text := codes(point.value); text != "" {
				footnotes = append(footnotes, point.label+":"+text)
			}
		}
		table.Append([]string{date.Format("2006-01"), format(item.Rate), format(item.MoMChange), format(item.YoYChange), strings.Join(footnotes, "；"), item.Note})
	}
	table.Render()
	_, err := fmt.Fprintln(out, "来源：美国劳工统计局（BLS）CPS住户调查，16岁及以上非机构平民人口，季调。失业率的分母为平民劳动力，劳动参与率的分母为非机构平民人口。变化单位为百分点，按同一响应内的严格基期相减，缺口不补。人口控制更新可能影响跨期可比性，季调历史可能修订；来源脚注原文及基期见JSON。历史为当前可见版本，未提供官方历次发布快照。")
	return err
}
