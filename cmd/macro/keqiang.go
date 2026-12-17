package macro

import (
	"fmt"
	"io"
	"strconv"

	"github.com/alwqx/sec/keqiang"
	"github.com/alwqx/sec/macroservice"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
)

func newKeqiangCLI() *cobra.Command {
	command := newIndicatorCLI(indicatorCommand[*keqiang.Result]{
		use: "keqiang", short: "克强指数：中长期贷款、用电量、铁路货运量同比按市场惯例权重合成",
		long: `克强指数合成视图：中长期贷款余额同比 × 40% + 用电量同比 × 25% + 铁路货运量同比 × 35%。
权重是市场常用惯例，不是官方定义。

- 铁路货运量：国家统计局单月同比；
- 用电量：默认国家能源局全社会用电量单月同比，--power-proxy generation 改用国家统计局规模以上工业发电量；
- 中长期贷款：人民银行年度《金融机构人民币信贷收支表》住户中长期 + 企（事）业单位中长期贷款余额（仅读余额表，不抓逐月金融统计报告），同比由本月与上年同月余额计算（不是官方公布的同比）。

任一分项缺失（1 月、1—2 月合并发布、全社会用电量 12 月只发布全年累计等）时合成值为空并说明原因，不插值。
默认从最早可算月份 ` + keqiang.EarliestMonth + ` 起到上个月；全社会用电量口径首次查询需抓取较多国家能源局发布稿（之后读缓存），只看近期建议显式传 --begin。`,
		standardUsage: "按统一宏观序列格式输出JSON：三项分项同比与合成值四条序列，权重标注为市场惯例",
		fetch: func(cmd *cobra.Command, common macroservice.Common) (*macroservice.Result[*keqiang.Result], error) {
			return macroservice.CNKeqiang(cmd.Context(), macroservice.KeqiangQuery{Common: common, PowerProxy: flagString(cmd, "power-proxy")})
		},
		print: printTo(printKeqiang),
	})
	command.Flags().String("power-proxy", keqiang.PowerConsumption, "用电量口径：consumption（国家能源局全社会用电量）或 generation（国家统计局规上工业发电量）")
	command.Flags().Lookup("begin").Usage = "开始月份 YYYYMM，默认且最早 " + keqiang.EarliestMonth
	return command
}

func printKeqiang(out io.Writer, result *keqiang.Result) error {
	format := func(n *float64) string {
		if n == nil {
			return "—"
		}
		return strconv.FormatFloat(*n, 'f', 2, 64)
	}
	table := tablewriter.NewWriter(out)
	table.SetBorder(false)
	table.SetHeader([]string{"月份", "克强指数（%）", "中长期贷款同比（%）", result.PowerTitle + "同比（%）", "铁路货运量同比（%）", "说明"})
	for _, o := range result.Observations {
		table.Append([]string{o.Period, format(o.Index), format(o.Loans.YoY), format(o.Power.YoY), format(o.Rail.YoY), o.Note})
	}
	table.Render()
	source := "国家能源局（全社会用电量）"
	if result.PowerProxy == keqiang.PowerGeneration {
		source = "国家统计局（规上工业发电量）"
	}
	_, err := fmt.Fprintf(out, "公式：中长期贷款同比 × 40%% + %s同比 × 25%% + 铁路货运量同比 × 35%%。%s。\n来源：人民银行金融机构人民币信贷收支表（中长期贷款同比由住户与企（事）业单位中长期贷款余额计算，非官方同比）、%s、国家统计局（铁路货运量）。未季调，空值为 —。\n",
		result.PowerTitle, keqiang.WeightsNote, source)
	return err
}
