package macro

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/alwqx/sec/keqiang"
	"github.com/alwqx/sec/provider/macrodata"
	"github.com/alwqx/sec/provider/nbs"
	"github.com/alwqx/sec/provider/nea"
	"github.com/alwqx/sec/provider/pbc"
	"github.com/alwqx/sec/utils"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
)

// keqiangInputs 是合成所需的三项原始数据。
type keqiangInputs struct {
	rail, power []keqiang.Point
	loans       []pbc.LoanObservation
}

// keqiangFetch 取三项分项数据；测试替换为固定数据。
var keqiangFetch = fetchKeqiangInputs

func fetchKeqiangInputs(ctx context.Context, cmd *cobra.Command, begin, end, proxy string) (*keqiangInputs, error) {
	stats, err := queryClient(cmd)
	if err != nil {
		return nil, err
	}
	noCache, _ := cmd.Flags().GetBool("no-cache")
	refresh, _ := cmd.Flags().GetBool("refresh")
	cacheDir := func(name string) (string, error) {
		if noCache {
			return "", nil
		}
		return utils.SecDir("cache", name)
	}
	in := &keqiangInputs{}
	rail, err := stats.RailFreight(ctx, nbs.VolumeRequest{Begin: begin, End: end})
	if err != nil {
		return nil, fmt.Errorf("铁路货运量: %w", err)
	}
	in.rail = keqiang.FromVolume(rail)
	if proxy == keqiang.PowerGeneration {
		power, err := stats.PowerGeneration(ctx, nbs.VolumeRequest{Begin: begin, End: end})
		if err != nil {
			return nil, fmt.Errorf("发电量: %w", err)
		}
		in.power = keqiang.FromVolume(power)
	} else {
		dir, err := cacheDir("nea")
		if err != nil {
			return nil, err
		}
		client := nea.NewClient(dir)
		client.Refresh = refresh
		result, err := client.ElectricityConsumption(ctx, &nea.ElectricityRequest{Begin: begin, End: end})
		if err != nil {
			return nil, fmt.Errorf("全社会用电量: %w", err)
		}
		in.power = keqiang.FromElectricity(result)
	}
	dir, err := cacheDir("pbc")
	if err != nil {
		return nil, err
	}
	client := pbc.NewClient(dir)
	client.Refresh = refresh
	in.loans, err = client.RMBLoanBalances(ctx, pbc.LoanRequest{Begin: keqiang.LoansBegin(begin), End: end})
	if err != nil {
		return nil, fmt.Errorf("人民币贷款: %w", err)
	}
	return in, nil
}

func newKeqiangCLI() *cobra.Command {
	command := &cobra.Command{
		Use:   "keqiang",
		Short: "克强指数：中长期贷款、用电量、铁路货运量同比按市场惯例权重合成",
		Long: `克强指数合成视图：中长期贷款余额同比 × 40% + 用电量同比 × 25% + 铁路货运量同比 × 35%。
权重是市场常用惯例，不是官方定义。

- 铁路货运量：国家统计局单月同比；
- 用电量：默认国家能源局全社会用电量单月同比，--power-proxy generation 改用国家统计局规模以上工业发电量；
- 中长期贷款：人民银行年度《金融机构人民币信贷收支表》住户中长期 + 企（事）业单位中长期贷款余额（仅读余额表，不抓逐月金融统计报告），同比由本月与上年同月余额计算（不是官方公布的同比）。

任一分项缺失（1 月、1—2 月合并发布、全社会用电量 12 月只发布全年累计等）时合成值为空并说明原因，不插值。
默认从最早可算月份 ` + keqiang.EarliestMonth + ` 起到上个月；全社会用电量口径首次查询需抓取较多国家能源局发布稿（之后读缓存），只看近期建议显式传 --begin。`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			begin, end, err := keqiangMonths(cmd, time.Now())
			if err != nil {
				return err
			}
			proxy, _ := cmd.Flags().GetString("power-proxy")
			if err := keqiang.ValidateProxy(proxy); err != nil {
				return err
			}
			in, err := keqiangFetch(cmd.Context(), cmd, begin, end, proxy)
			if err != nil {
				return err
			}
			result, err := keqiang.Compute(begin, end, proxy, in.rail, in.power, in.loans)
			if err != nil {
				return err
			}
			if standard, _ := cmd.Flags().GetBool("standard-json"); standard {
				dataset, err := macrodata.Keqiang(result)
				return writeDataset(cmd, dataset, err)
			}
			if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
				encoder := json.NewEncoder(cmd.OutOrStdout())
				encoder.SetIndent("", "  ")
				return encoder.Encode(result)
			}
			return printKeqiang(cmd.OutOrStdout(), result)
		},
	}
	addQueryFlags(command)
	addStandardJSONFlag(command, "按统一宏观序列格式输出JSON：三项分项同比与合成值四条序列，权重标注为市场惯例")
	command.Flags().String("power-proxy", keqiang.PowerConsumption, "用电量口径：consumption（国家能源局全社会用电量）或 generation（国家统计局规上工业发电量）")
	command.Flags().Lookup("begin").Usage = "开始月份 YYYYMM，默认且最早 " + keqiang.EarliestMonth
	return command
}

// keqiangMonths 默认窗口从最早可算月份到北京时间上个月；只给 --end 时也从最早月份开始。
func keqiangMonths(cmd *cobra.Command, now time.Time) (string, string, error) {
	begin, _ := cmd.Flags().GetString("begin")
	end, _ := cmd.Flags().GetString("end")
	if end == "" {
		now = now.In(time.FixedZone("CST", 8*3600))
		end = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).AddDate(0, -1, 0).Format("200601")
	}
	if begin == "" {
		begin = keqiang.EarliestMonth
	}
	if err := keqiang.ValidateMonths(begin, end); err != nil {
		return "", "", err
	}
	return begin, end, nil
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
