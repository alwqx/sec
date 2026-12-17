package macro

import (
	"fmt"
	"io"
	"strconv"

	"github.com/alwqx/sec/macroservice"
	"github.com/alwqx/sec/provider/nbs"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
)

type volumeCommand struct {
	short, title, unit, footer string
}

var volumeCommands = map[string]volumeCommand{
	"rail-freight": {
		short: "铁路货运量：当月、同比、累计和累计同比（克强指数分项）", title: "铁路货运量", unit: "万吨",
		footer: "来源：国家统计局（数据由中国国家铁路集团有限公司提供）；全国铁路货运量，不含公路、水运、民航。",
	},
	"power-generation": {
		short: "发电量：当月、同比、累计和累计同比（规模以上工业，克强指数用电量的替代指标）", title: "发电量", unit: "亿千瓦时",
		footer: "来源：国家统计局；规模以上工业发电量，不是全社会用电量。",
	},
}

func newVolumeCLI(indicator string) *cobra.Command {
	spec := volumeCommands[indicator]
	return newIndicatorCLI(indicatorCommand[[]nbs.VolumeObservation]{
		use: indicator, short: spec.short, standardUsage: "按统一宏观序列格式输出JSON，区分单月与累计所属期，1—2月合并期不拆分",
		fetch: func(cmd *cobra.Command, common macroservice.Common) (*macroservice.Result[[]nbs.VolumeObservation], error) {
			return macroservice.CNVolume(cmd.Context(), macroservice.IndicatorQuery{Common: common, Indicator: indicator})
		},
		print: func(cmd *cobra.Command, items []nbs.VolumeObservation) error {
			return printVolume(cmd.OutOrStdout(), spec, items)
		},
	})
}

func printVolume(out io.Writer, spec volumeCommand, items []nbs.VolumeObservation) error {
	if len(items) == 0 {
		_, err := fmt.Fprintf(out, "所选月份暂无%s数据\n", spec.title)
		return err
	}
	table := tablewriter.NewWriter(out)
	table.SetBorder(false)
	table.SetHeader([]string{"月份", "当月（" + spec.unit + "）", "同比（%）", "累计（" + spec.unit + "）", "累计同比（%）", "累计所属期", "说明"})
	format := func(n *float64) string {
		if n == nil {
			return "—"
		}
		return strconv.FormatFloat(*n, 'f', -1, 64)
	}
	for _, item := range items {
		table.Append([]string{item.Period, format(item.Value), format(item.YoY), format(item.YTDValue), format(item.YTDGrowth), item.YTDPeriod, item.Note})
	}
	table.Render()
	_, err := fmt.Fprintln(out, spec.footer+"未季调。1、2 月合并发布时不拆成单月值，不插值、不用累计值推算缺失值。空值为 —。")
	return err
}
