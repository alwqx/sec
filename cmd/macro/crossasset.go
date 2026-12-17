package macro

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/alwqx/sec/crossasset"
	"github.com/alwqx/sec/macroservice"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
)

// AssetKinds 是可参与对齐的资产类型和写法，定义在 macroservice。
var AssetKinds = macroservice.AssetKinds

// CrossAssetQuery 是一次联合观察查询，定义在 macroservice。
type CrossAssetQuery = macroservice.CrossAssetQuery

// CrossAsset 取数并按可得时刻对齐，委托给 macroservice.CrossAsset。
func CrossAsset(ctx context.Context, q CrossAssetQuery) (*crossasset.Result, error) {
	return macroservice.CrossAsset(ctx, q)
}

func newCrossAssetCLI() *cobra.Command {
	command := &cobra.Command{
		Use:   "cross-asset",
		Short: "跨资产联合观察：宏观按公布时点对齐到股票、汇率、黄金、美债的交易日",
		Long: `把宏观数据和汇率、股票、黄金、美债日序列对齐到同一条时间轴：第一个资产是锚，每行是它的一个交易日，
所有值都取锚市场当日收盘（或定盘）时刻已经知道的最新值。跨时区按绝对时刻比较，例如纽约 12:00 汇率是北京时间次日 0:00，
晚于当日 A 股收盘，A 股当日行取前一天的定盘价。

宏观数据按公布时点（available_at）而不是所属期对齐：公布当日收盘前不可得的，从下一交易日生效；
只知道公布日不知道时刻的，保守按公布日当地 23:59:59 计；公布日未知的观测不参与对齐并写明原因。
宏观数值是当前可见修订值，不是公布当时的版本（point_in_time=false）。

资产写法：` + strings.Join(macroservice.AssetKinds, "；") + `
宏观写法：region/command[:series_id]，series_id 省略时取第一条序列；指标见 sec macro list。`,
		Example: `  sec macro cross-asset --asset stock:SH510300 --asset fx:USD/CNY --macro cn/money:cn.m2.pbc-m2.yoy_percent --begin 20260101
  sec macro cross-asset --asset bond:10y --asset gold:Au99.99 --macro us/effr --macro us/target-rate --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			q := macroservice.CrossAssetQuery{}
			q.Assets, _ = cmd.Flags().GetStringArray("asset")
			q.Macros, _ = cmd.Flags().GetStringArray("macro")
			q.Begin, _ = cmd.Flags().GetString("begin")
			q.End, _ = cmd.Flags().GetString("end")
			q.Refresh, _ = cmd.Flags().GetBool("refresh")
			result, err := macroservice.CrossAsset(cmd.Context(), q)
			if err != nil {
				return err
			}
			if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
				encoder := json.NewEncoder(cmd.OutOrStdout())
				encoder.SetIndent("", "  ")
				return encoder.Encode(result)
			}
			printCrossAsset(cmd.OutOrStdout(), result)
			return nil
		},
	}
	command.Flags().StringArray("asset", nil, "资产，可重复，第一个是锚（最多 4 个）")
	command.Flags().StringArray("macro", nil, "宏观序列，可重复（最多 4 条）")
	command.Flags().StringP("begin", "b", "", "开始日期 YYYYMMDD，默认结束日期前一年")
	command.Flags().StringP("end", "e", "", "结束日期 YYYYMMDD，默认北京时间今天")
	command.Flags().Bool("json", false, "输出对齐结果 JSON（含每期宏观公布时点、生效日和排除原因）")
	command.Flags().Bool("refresh", false, "重新采集并更新缓存")
	return command
}

func crossNumber(v *float64) string {
	if v == nil {
		return "—"
	}
	return formatNumber(*v, false)
}

func printCrossAsset(out io.Writer, r *crossasset.Result) {
	header := []string{"日期"}
	for _, a := range r.Assets {
		header = append(header, a.Label)
	}
	for _, m := range r.Macros {
		header = append(header, m.ID)
	}
	table := tablewriter.NewWriter(out)
	table.SetAutoFormatHeaders(false)
	table.SetHeader(header)
	for _, row := range r.Rows {
		line := []string{row.Date}
		for _, cell := range row.Assets {
			text := crossNumber(cell.Value)
			if cell.Value != nil && cell.Date != row.Date {
				text += "（" + cell.Date + "）"
			}
			line = append(line, text)
		}
		for _, cell := range row.Macros {
			text := crossNumber(cell.Value)
			if cell.Value != nil {
				text += "（" + periodText(cell.Period) + "）"
			}
			line = append(line, text)
		}
		table.Append(line)
	}
	table.Render()
	for _, m := range r.Macros {
		fmt.Fprintf(out, "\n%s：%d 期按公布时点对齐，%d 期未参与\n", m.ID, m.AlignedCount, m.ExcludedCount)
		if m.PublicationBasis != "" {
			fmt.Fprintf(out, "  公布日依据：%s\n", m.PublicationBasis)
		}
		for _, reason := range m.ExcludedReasons {
			fmt.Fprintf(out, "  未参与：%s\n", reason)
		}
	}
	fmt.Fprintln(out, "\n说明：")
	for _, note := range r.Notes {
		fmt.Fprintf(out, "- %s\n", note)
	}
	for _, a := range r.Assets {
		if a.Note != "" {
			fmt.Fprintf(out, "- %s：%s\n", a.Label, a.Note)
		}
	}
}

func periodText(period string) string {
	if len(period) == 6 && period[4] != 'Q' {
		return period[:4] + "-" + period[4:]
	}
	if len(period) == 8 {
		return period[:4] + "-" + period[4:6] + "-" + period[6:]
	}
	return period
}
