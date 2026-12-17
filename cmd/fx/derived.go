package fx

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/alwqx/sec/fxservice"
	"github.com/alwqx/sec/provider/forex"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
)

func derivationFlags(cmd *cobra.Command) {
	cmd.Flags().Bool("json", false, "Output JSON with formulas, original inputs and alignment details")
	cmd.Flags().Bool("refresh", false, "Fetch fresh source data and update the cache")
	cmd.Flags().Bool("no-cache", false, "Disable reading and writing the cache")
	cmd.Flags().BoolP("debug", "D", false, "Show debug logs")
	cmd.Flags().Duration("max-skew", 0, "Maximum time difference for Sina quotes (0s to 60s); nonzero values explicitly permit approximate alignment")
	cmd.Flags().Duration("max-age", 15*time.Minute, "Maximum age of Sina input quotes (greater than 0s, at most 24h)")
}

func newCrossCLI() *cobra.Command {
	cmd := &cobra.Command{Use: "cross", Short: "Derive cross rates from a single source with explicit time alignment", Args: cobra.NoArgs, RunE: runCross}
	derivationFlags(cmd)
	cmd.Flags().String("source", "fred", "Input source: fred (New York noon), cfets (fixed reference time), or sina (latest quotes)")
	cmd.Flags().StringSlice("pairs", []string{"HKD/CNY"}, "Derived currency pairs; CNH is available only with Sina quotes")
	cmd.Flags().StringP("begin", "b", "", "Start date YYYYMMDD for daily inputs; defaults to one year before the end date")
	cmd.Flags().StringP("end", "e", "", "End date YYYYMMDD for daily inputs; defaults to today in Beijing time")
	cmd.Flags().String("at", "16:00", "CFETS reference time in Beijing: 10:00, 11:00, 14:00, 15:00 or 16:00")
	return cmd
}

// quotePolicy 只传递用户显式设置的报价对齐参数，未设置的由服务层取默认值。
func quotePolicy(cmd *cobra.Command) fxservice.QuotePolicy {
	var policy fxservice.QuotePolicy
	if cmd.Flags().Changed("max-skew") {
		skew, _ := cmd.Flags().GetDuration("max-skew")
		policy.MaxSkew = &skew
	}
	if cmd.Flags().Changed("max-age") {
		age, _ := cmd.Flags().GetDuration("max-age")
		policy.MaxAge = &age
	}
	return policy
}

func runCross(cmd *cobra.Command, _ []string) error {
	query := fxservice.CrossQuery{Common: common(cmd), QuotePolicy: quotePolicy(cmd), At: changed(cmd, "at")}
	query.Source = explicit(cmd, "source")
	query.Pairs, _ = cmd.Flags().GetStringSlice("pairs")
	if query.Pairs == nil {
		// 显式传入空列表时保持迁移前的“至少一个货币对”报错，nil 会被服务层当作默认值。
		query.Pairs = []string{}
	}
	query.Begin, _ = cmd.Flags().GetString("begin")
	query.End, _ = cmd.Flags().GetString("end")
	if query.Source == "sina" {
		// 新浪交叉汇率不接受日期，显式传入的空日期同样报错；日度来源的空日期按默认值处理。
		query.Begin, query.End = changed(cmd, "begin"), changed(cmd, "end")
	}
	result, err := fxservice.Cross(cmd.Context(), query)
	if err != nil {
		return err
	}
	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		return writeJSON(cmd.OutOrStdout(), result)
	}
	return printRates(cmd.OutOrStdout(), result)
}

func newSpreadCLI() *cobra.Command {
	cmd := &cobra.Command{Use: "spread", Short: "Derive the CNY/CNH quote spread with explicit timestamp and age checks", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		result, err := fxservice.Spread(cmd.Context(), fxservice.SpreadQuery{Common: common(cmd), QuotePolicy: quotePolicy(cmd)})
		if err != nil {
			return err
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return writeJSON(cmd.OutOrStdout(), result)
		}
		return printSpread(cmd.OutOrStdout(), result)
	}}
	derivationFlags(cmd)
	return cmd
}

func alignmentLabel(a *forex.Alignment) string {
	if a == nil {
		return "未核验"
	}
	labels := map[string]string{"same-fixed-time": "同一固定时点", "synchronized": "同一报价时点", "within-tolerance": "近似对齐", "timestamp-mismatch": "时点不一致", "missing-timestamp": "缺少时间", "stale-input": "报价过期", "future-timestamp": "时间异常", "missing-input": "缺少输入", "missing-value": "输入缺失", "unknown-timezone": "时区未知"}
	label := labels[a.Status]
	if label == "" {
		label = "无法对齐"
	}
	if a.Status == "within-tolerance" && a.SkewSeconds != nil {
		label += fmt.Sprintf("（差%.0f秒）", *a.SkewSeconds)
	}
	return label
}

func printSpread(out io.Writer, result *forex.SpreadResult) error {
	format := func(v *float64) string {
		if v == nil {
			return "—"
		}
		return strings.TrimRight(strings.TrimRight(strconv.FormatFloat(*v, 'f', 6, 64), "0"), ".")
	}
	table := tablewriter.NewWriter(out)
	table.SetBorder(false)
	table.SetHeader([]string{"输入货币对", "报价时间（北京时间）", "参考报价"})
	for _, item := range result.Inputs {
		table.Append([]string{item.Pair, formatQuoteTime(item.ObservedAt), format(item.Value)})
	}
	table.Render()
	metrics := tablewriter.NewWriter(out)
	metrics.SetBorder(false)
	metrics.SetHeader([]string{"价差（人民币/美元）", "点差", "相对差（%）", "相对差（基点）", "隐含CNH/CNY", "对齐状态"})
	metrics.Append([]string{format(result.Difference), format(result.Pips), format(result.RelativePercent), format(result.RelativeBPS), format(result.ImpliedCNHCNY), alignmentLabel(&result.Alignment)})
	metrics.Render()
	if _, err := fmt.Fprintf(out, "来源：新浪财经；结果为推导值。允许时间差：%.0f秒；最大报价年龄：%.0f秒。\n", result.MaxSkewSeconds, result.MaxAgeSeconds); err != nil {
		return err
	}
	for _, note := range append(append([]string{}, result.Notes...), result.Alignment.Note) {
		if note != "" {
			if _, err := fmt.Fprintln(out, note); err != nil {
				return err
			}
		}
	}
	return nil
}
