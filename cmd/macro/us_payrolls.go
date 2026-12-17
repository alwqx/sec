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

func newUSPayrollsCLI() *cobra.Command {
	command := newIndicatorCLI(indicatorCommand[*bls.PayrollResult]{
		use: "payrolls", aliases: []string{"nonfarm", "nfp"}, short: "美国非农就业岗位总数及月度变化",
		standardUsage: "按统一宏观序列格式输出JSON，保留岗位水平、严格相邻月差额和初步标记",
		fetch: func(cmd *cobra.Command, common macroservice.Common) (*macroservice.Result[*bls.PayrollResult], error) {
			return macroservice.USPayrolls(cmd.Context(), macroservice.PayrollsQuery{Common: common, Releases: flagBool(cmd, "releases")})
		},
		print: printTo(printUSPayrolls),
	})
	command.Flags().Bool("releases", false, "附带官方首次、第二次、第三次新增公布值（费城联储RTDSM整理，1964-11起）")
	command.Flags().Lookup("begin").Usage = "开始月份 YYYYMM，默认最近 12 个月"
	command.Flags().Lookup("end").Usage = "截至月份 YYYYMM，默认 UTC 上个月"
	command.Flags().Lookup("no-cache").Usage = "不读写磁盘缓存及本机观测版本档案"
	return command
}

func printUSPayrolls(out io.Writer, result *bls.PayrollResult) error {
	table := tablewriter.NewWriter(out)
	table.SetBorder(false)
	header := []string{"月份", "非农岗位（千个）", "当月新增（千个）", "估计标记", "本机版本数"}
	if result.ReleasesRequested {
		header = append(header, "首次公布", "第二次", "第三次")
	}
	table.SetHeader(append(header, "说明"))
	format := func(value *float64) string {
		if value == nil {
			return "—"
		}
		return strconv.FormatFloat(*value, 'f', 0, 64)
	}
	for _, item := range result.Observations {
		date := item.Period
		if parsed, err := time.Parse("200601", date); err == nil {
			date = parsed.Format("2006-01")
		}
		estimate := "未标初步"
		if item.Preliminary {
			estimate = "初步（P）"
		}
		versions := "—"
		if len(item.ObservedVersions) > 0 {
			versions = strconv.Itoa(len(item.ObservedVersions))
		}
		row := []string{date, format(item.Employment), format(item.Change), estimate, versions}
		if result.ReleasesRequested {
			releases := bls.PayrollReleases{}
			if item.OfficialReleases != nil {
				releases = *item.OfficialReleases
			}
			row = append(row, format(releases.First), format(releases.Second), format(releases.Third))
		}
		table.Append(append(row, item.Note))
	}
	table.Render()
	if result.ReleasesRequested {
		if _, err := fmt.Fprintf(out, "公布值来源：费城联储实时数据集（RTDSM）整理的BLS非农新增首次/第二次/第三次公布值，覆盖%s至%s，档案更新于%s。—表示档案未收录：尚未公布，或停摆期受影响的公布被档案标为缺失（如2025年8月至10月），不补值。\n", result.ReleasesFirstPeriod, result.ReleasesLastPeriod, result.ReleasesUpdated); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintln(out, "来源：美国劳工统计局（BLS）CES，季调非农工资岗位，单位为千个岗位；岗位数不等于去重就业人数。当月新增由相邻月份当前可用水平相减，历史季调和基准修订可能改变结果。P表示初步估计；未标P不代表最终值。本机版本数是本机实际观测记录，不是官方首次/第二次/第三次估计次数。BLS官方岗位水平历史版本档案尚未接入；无缓存运行不会保存本机观测版本。")
	return err
}
