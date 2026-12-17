// Package fx 提供独立的汇率查询命令。
package fx

import (
	"encoding/json"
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

func NewFXCLI() *cobra.Command {
	root := &cobra.Command{Use: "fx", Short: "Query foreign exchange (FX) rates for CNY, CNH, USD and HKD"}
	for _, kind := range []string{"quote", "history", "fixing", "reference"} {
		kind := kind
		command := &cobra.Command{Use: kind, Short: map[string]string{"quote": "Show the latest indicative exchange rates from Sina", "history": "Query daily exchange rate history by data source", "fixing": "Query RMB central parity rates from CFETS", "reference": "Query onshore reference rates at a specified time from CFETS"}[kind], Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error { return run(cmd, kind) }}
		command.Flags().StringSlice("pairs", nil, "Comma-separated pairs, e.g. USD/CNY,USD/CNH; quote currency units per one base currency unit")
		command.Flags().Bool("json", false, "Output JSON with raw fields, sources and observation time definitions")
		command.Flags().Bool("refresh", false, "Fetch fresh data and update the cache")
		command.Flags().Bool("no-cache", false, "Disable reading and writing the cache")
		command.Flags().BoolP("debug", "D", false, "Show debug logs")
		if kind != "quote" {
			command.Flags().StringP("begin", "b", "", "Start date YYYYMMDD; defaults to one year before the end date")
			command.Flags().StringP("end", "e", "", "End date YYYYMMDD; defaults to today in Beijing time")
		}
		if kind == "history" {
			command.Flags().String("source", "sina", "Data source: sina, fred or hkma; each retains its own price and time definitions")
		}
		if kind == "reference" {
			command.Flags().String("at", "16:00", "Observation time in Beijing: 10:00, 11:00, 14:00, 15:00 or 16:00")
		}
		root.AddCommand(command)
	}
	root.AddCommand(newCrossCLI(), newSpreadCLI())
	return root
}

// common 读取各子命令共用的缓存参数。
func common(cmd *cobra.Command) fxservice.Common {
	refresh, _ := cmd.Flags().GetBool("refresh")
	noCache, _ := cmd.Flags().GetBool("no-cache")
	return fxservice.Common{Refresh: refresh, NoCache: noCache}
}

// unset 是传给服务层的无效占位值：服务层把空字符串当作“取默认值”，
// 而迁移前命令对显式传入的空值报错，用它保持原有报错。
const unset = "-"

// explicit 读取字符串 flag；用户显式传入空字符串时返回 unset。
func explicit(cmd *cobra.Command, name string) string {
	value, _ := cmd.Flags().GetString(name)
	if value == "" && cmd.Flags().Changed(name) {
		return unset
	}
	return value
}

// changed 返回用户显式设置的字符串 flag（空值为 unset），未设置时为空，由服务层补默认值。
func changed(cmd *cobra.Command, name string) string {
	if !cmd.Flags().Changed(name) {
		return ""
	}
	return explicit(cmd, name)
}

func writeJSON(out io.Writer, value any) error {
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

func run(cmd *cobra.Command, kind string) error {
	query := fxservice.RatesQuery{Common: common(cmd), Kind: kind}
	query.Pairs, _ = cmd.Flags().GetStringSlice("pairs")
	if kind != "quote" {
		query.Begin, _ = cmd.Flags().GetString("begin")
		query.End, _ = cmd.Flags().GetString("end")
	}
	if kind == "history" {
		query.Source = explicit(cmd, "source")
	}
	if kind == "reference" {
		query.At = explicit(cmd, "at")
	}
	result, err := fxservice.Rates(cmd.Context(), query)
	if err != nil {
		return err
	}
	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		return writeJSON(cmd.OutOrStdout(), result)
	}
	return printRates(cmd.OutOrStdout(), result)
}

func printRates(out io.Writer, result *forex.Result) error {
	format := func(v *float64) string {
		if v == nil {
			return "—"
		}
		return strings.TrimRight(strings.TrimRight(strconv.FormatFloat(*v, 'f', 6, 64), "0"), ".")
	}
	if len(result.Observations) == 0 {
		if _, err := fmt.Fprintln(out, "所选区间内来源未提供汇率记录；不代表汇率为零"); err != nil {
			return err
		}
	} else {
		table := tablewriter.NewWriter(out)
		table.SetBorder(false)
		switch result.PriceType {
		case "indicative-quote":
			table.SetHeader([]string{"货币对", "观测时间（北京时间）", "参考报价", "买入报价", "卖出报价"})
		case "provider-daily-bar":
			table.SetHeader([]string{"来源交易日", "货币对", "开盘", "最高", "最低", "收盘"})
		case "derived-cross-rate":
			table.SetHeader([]string{"日期", "货币对", "推导汇率", "对齐状态"})
		default:
			table.SetHeader([]string{"日期", "货币对", "汇率"})
		}
		for _, item := range result.Observations {
			switch result.PriceType {
			case "indicative-quote":
				table.Append([]string{item.Pair, formatQuoteTime(item.ObservedAt), format(item.Value), format(item.Bid), format(item.Ask)})
			case "provider-daily-bar":
				table.Append([]string{item.Date, item.Pair, format(item.Open), format(item.High), format(item.Low), format(item.Close)})
			case "derived-cross-rate":
				table.Append([]string{item.Date, item.Pair, format(item.Value), alignmentLabel(item.Alignment)})
			default:
				table.Append([]string{item.Date, item.Pair, format(item.Value)})
			}
		}
		table.Render()
	}
	label := map[string]string{"central-parity": "人民币中间价", "onshore-reference": "在岸市场参考汇率", "indicative-quote": "参考行情", "provider-daily-bar": "来源日线", "noon-buying-rate": "纽约中午买入汇率", "closing-middle-rate": "收市中间价", "derived-cross-rate": "交叉汇率（推导值）"}[result.PriceType]
	provider := map[string]string{"CFETS": "中国外汇交易中心", "Sina": "新浪财经", "Federal Reserve via FRED": "美联储（经 FRED）", "HKMA": "香港金融管理局"}[result.Provider]
	if provider == "" {
		provider = result.Provider
	}
	at := result.ObservationTime
	if at == "" {
		at = "来源未提供固定时点"
		if result.PriceType == "indicative-quote" {
			at = "见逐条报价时间"
		}
		if result.PriceType == "central-parity" {
			at = "仅保留公布日"
		}
	}
	zone := result.Timezone
	if zone == "unspecified" {
		zone = "来源未注明"
	}
	if _, err := fmt.Fprintf(out, "来源：%s；价格口径：%s；时点：%s；时区：%s。USD/CNY 表示1美元兑换的在岸人民币，USD/CNH 为离岸人民币。终端最多显示6位小数，JSON保留原始精度。\n", provider, label, at, zone); err != nil {
		return err
	}
	if result.Derivation != nil && result.Frequency == "snapshot" {
		if _, err := fmt.Fprintf(out, "报价推导允许时间差：%.0f秒；最大报价年龄：%.0f秒。\n", result.Derivation.MaxSkewSeconds, result.Derivation.MaxAgeSeconds); err != nil {
			return err
		}
	}
	for _, note := range result.Notes {
		if _, err := fmt.Fprintln(out, note); err != nil {
			return err
		}
	}
	seen := map[string]bool{}
	for _, item := range result.Observations {
		if item.Note != "" && !seen[item.Note] {
			seen[item.Note] = true
			if _, err := fmt.Fprintln(out, item.Note); err != nil {
				return err
			}
		}
	}
	return nil
}

func formatQuoteTime(stamp string) string {
	if stamp == "" {
		return "—"
	}
	if parsed, err := time.Parse(time.RFC3339, stamp); err == nil {
		return parsed.In(forex.Beijing).Format("2006-01-02 15:04:05")
	}
	return stamp
}
