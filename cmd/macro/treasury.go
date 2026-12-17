package macro

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/alwqx/sec/macroservice"
	"github.com/alwqx/sec/provider/chinabond"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
)

func newTreasuryCLI() *cobra.Command {
	command := newIndicatorCLI(indicatorCommand[*chinabond.GetChinaBondResp]{
		use: "treasury", short: "中债国债到期收益率曲线（3个月、6个月及1、2、5、10年期）",
		standardUsage: "按统一宏观序列格式输出JSON，保留全部关键期限和原文",
		fetch: func(cmd *cobra.Command, common macroservice.Common) (*macroservice.Result[*chinabond.GetChinaBondResp], error) {
			return macroservice.CNTreasury(cmd.Context(), common)
		},
		// 表格和 --json 要求关键期限齐全；统一数据集保留缺失期限。
		prepare: func(_ *cobra.Command, result *chinabond.GetChinaBondResp) (*chinabond.GetChinaBondResp, error) {
			return result, chinabond.ValidateTableYields(result)
		},
		print: printTo(printTreasury),
	})
	command.Flags().Lookup("begin").Usage = "开始日期 YYYYMMDD，默认截至日前29天，最早20060301"
	command.Flags().Lookup("end").Usage = "截至日期 YYYYMMDD，默认北京时间今天；单次区间小于一年"
	command.Flags().Lookup("json").Usage = "输出中债原始字段 JSON"
	return command
}

func printTreasury(out io.Writer, result *chinabond.GetChinaBondResp) error {
	if len(result.HeList) == 0 {
		_, err := fmt.Fprintln(out, "所选日期区间未返回国债收益率数据（不代表收益率为零；未区分休市、尚未发布或上游缺口）")
		return err
	}
	items := append([]*chinabond.ChinaBondItem(nil), result.HeList...)
	sort.Slice(items, func(i, j int) bool { return items[i].Date < items[j].Date })
	table := tablewriter.NewWriter(out)
	table.SetBorder(false)
	table.SetHeader([]string{"日期", "3个月（%）", "6个月（%）", "1年期（%）", "2年期（%）", "5年期（%）", "10年期（%）", "状态"})
	for _, item := range items {
		row := []string{item.Date}
		status := "完整"
		for _, text := range []string{item.ThreeMonth, item.SixMonth, item.OneYear, item.TwoYear, item.FiveYear, item.TenYear} {
			text = strings.TrimSpace(text)
			if text == "" {
				text = "—"
				status = "期限缺失"
			}
			row = append(row, text)
		}
		table.Append(append(row, status))
	}
	table.Render()
	_, err := fmt.Fprintln(out, "来源：中央国债登记结算有限责任公司；中债国债到期收益率曲线（CNY）。空值为 —，不补值；整天无记录不自动判为休市。JSON输出接口字段，逐日公布时间与历史修订版本不可得。")
	return err
}
