package macro

import (
	"fmt"
	"io"
	"strconv"

	"github.com/alwqx/sec/macroservice"
	"github.com/alwqx/sec/provider/pbc"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
)

func newCNReverseRepoHistoryCLI() *cobra.Command {
	command := newIndicatorCLI(indicatorCommand[pbc.ReverseRepoHistoryResult]{
		use: "reverse-repo-history", short: "中国人民银行固定利率机制切换前的七天逆回购中标利率历史",
		standardUsage: "按统一宏观序列格式输出JSON，同日多次操作用event_id区分，不受--limit限制",
		fetch: func(cmd *cobra.Command, common macroservice.Common) (*macroservice.Result[pbc.ReverseRepoHistoryResult], error) {
			if limit, _ := cmd.Flags().GetInt("limit"); limit < 0 {
				return nil, fmt.Errorf("--limit 不能小于0")
			}
			return macroservice.CNReverseRepoHistory(cmd.Context(), common)
		},
		// --limit 只裁剪表格和 --json，统一数据集保留区间内全部事件。
		prepare: func(cmd *cobra.Command, result pbc.ReverseRepoHistoryResult) (pbc.ReverseRepoHistoryResult, error) {
			if limit, _ := cmd.Flags().GetInt("limit"); limit > 0 && len(result.Events) > limit {
				result.Events = result.Events[len(result.Events)-limit:]
			}
			return result, nil
		},
		print: printTo(printCNReverseRepoHistory),
	})
	command.Flags().Lookup("begin").Usage = "开始公告公布日期 YYYYMMDD，默认最近12个月可用历史"
	command.Flags().Lookup("end").Usage = "结束公告公布日期 YYYYMMDD，默认20240719"
	command.Flags().Int("limit", 20, "最多显示最近记录数；设为0显示区间内全部结果")
	return command
}

func printCNReverseRepoHistory(out io.Writer, result pbc.ReverseRepoHistoryResult) error {
	if len(result.Events) == 0 {
		if _, err := fmt.Fprintln(out, "所选公布日期区间内没有明确列出7天期中标利率的操作公告"); err != nil {
			return err
		}
	} else {
		table := tablewriter.NewWriter(out)
		table.SetBorder(false)
		table.SetHeader([]string{"公布日", "公告时间（北京时间）", "操作日（正文明确时）", "期限", "中标利率（%）"})
		for _, event := range result.Events {
			operationDate := event.OperationDate
			if operationDate == "" {
				operationDate = "未明示"
			}
			rate := strconv.FormatFloat(event.RatePercent, 'f', -1, 64)
			table.Append([]string{event.PublicationDate, event.PublishedAt, operationDate, event.Term, rate})
		}
		table.Render()
	}
	_, err := fmt.Fprintf(out, "共 %d 条；默认显示最近记录。来源：%s；发布机构为%s，承载站点为%s。覆盖2015-01-22至2024-07-19；2024-07-22起机制切换，后段固定利率政策调整见 reverse-repo 命令。无明确7天中标利率的公告不补值。更新状态：%s。\n", result.TotalEvents, "中国货币网公开市场操作公告目录", "中国人民银行公开市场业务操作室", "中国货币网", result.UpdateStatus)
	return err
}
