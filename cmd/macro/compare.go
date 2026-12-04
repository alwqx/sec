package macro

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/alwqx/sec/provider/macrodata"
	"github.com/alwqx/sec/utils"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
)

// compareExport 便于测试替换；为 nil 时运行指标命令的 --standard-json --summary。
var compareExport func(context.Context, ExportQuery) ([]byte, error)

func newCompareCLI() *cobra.Command {
	command := &cobra.Command{
		Use:   "compare",
		Short: "中美宏观指标并排对照，附口径差异说明",
		Long: `中美宏观指标并排对照：按显式配对列出两侧最新值、前值和近期变化（复用 overview 的摘要），并附口径差异说明。
口径不同的配对（如美国 GDP 环比折年率 vs 中国同比、美国实际 PCE vs 中国名义社零）只并排展示，不计算中美差值、不比较高低；
口径可比的配对按同一所属期给出中国减美国的差值，两侧最新期不同时取共同最新所属期并注明。
需要联网，并发查询各指标；单个指标失败或超时只体现在对应序列，不影响其他配对。`,
		Args: cobra.NoArgs,
		RunE: runCompare,
	}
	command.Flags().StringP("pair", "p", "", "只看一组配对："+pairIDs())
	command.Flags().Bool("json", false, "输出对照结果 JSON")
	command.Flags().Bool("refresh", false, "重新采集并更新缓存")
	return command
}

func pairIDs() string {
	ids := []string{}
	for _, pair := range macrodata.ComparisonPairs() {
		ids = append(ids, pair.ID)
	}
	return strings.Join(ids, "、")
}

// compareConcurrency 是同时运行的指标查询数；进程内 Export 每次新建命令树，provider 缓存用临时文件加原子重命名写入，可以并发。
const compareConcurrency = 6

// compareDeadlineMargin 是 ctx 有截止时间时为组装结果预留的时间：到点仍未返回的指标记为超时，其余配对照常返回。
// MCP、sec ask 的单次工具超时是 30 秒，不留余量时整次结果会被丢弃。测试中可调小。
var compareDeadlineMargin = 3 * time.Second

// errCompareTimeout 是查询截止时仍未返回的指标的错误。
var errCompareTimeout = errors.New("查询超时，未在截止时间前返回；可稍后重试或用 --pair 只查一组")

// Compare 查询中美配对的对照结果；pairID 为空时返回全部配对。去重后的指标命令有限并发查询，每个只查一次，供多个配对共用。
// ctx 有截止时间时提前 compareDeadlineMargin 收尾：未返回的指标写进对应序列的 error，已查到的配对照常返回。
// 只有 ctx 被取消（不是超时）时才整体返回错误。
func Compare(ctx context.Context, pairID string, refresh bool) ([]macrodata.Comparison, error) {
	pairs := macrodata.ComparisonPairs()
	if pairID != "" {
		pairs = slices.DeleteFunc(pairs, func(pair macrodata.ComparisonPair) bool { return pair.ID != pairID })
		if len(pairs) == 0 {
			return nil, fmt.Errorf("%w: 未知配对 %s，可选：%s", ErrInvalidQuery, pairID, pairIDs())
		}
	}
	keys := []string{}
	for _, pair := range pairs {
		for _, leg := range append(slices.Clone(pair.CN), pair.US...) {
			if key := leg.Region + "/" + leg.Command; !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
		}
	}
	queryCtx, cancel := context.WithCancel(ctx)
	if deadline, ok := ctx.Deadline(); ok {
		queryCtx, cancel = context.WithDeadline(ctx, deadline.Add(-compareDeadlineMargin))
	}
	defer cancel()
	type result struct {
		key     string
		dataset *macrodata.Dataset
		err     error
	}
	// 缓冲足够大：收尾后仍在运行的查询写入结果不会阻塞，也不会泄漏。
	results := make(chan result, len(keys))
	slots := make(chan struct{}, compareConcurrency)
	now := overviewNow()
	// 在启动查询前取定导出函数，截止后仍在运行的查询不再读包级变量。
	export := compareExport
	if export == nil {
		export = Export
	}
	for _, key := range keys {
		go func() {
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-queryCtx.Done():
				results <- result{key: key, err: errCompareTimeout}
				return
			}
			// 查询跑在新 goroutine 里，外层工具的 recover 管不到；panic 记为该指标的错误，并且照常发送结果，
			// 否则没有截止时间的 CLI 会一直等待。
			var dataset *macrodata.Dataset
			err := utils.Recover(queryCtx, "macro compare "+key, func() error {
				var err error
				dataset, err = compareQuery(queryCtx, export, key, now, refresh)
				return err
			})
			switch {
			case errors.Is(err, utils.ErrPanic):
				dataset, err = nil, fmt.Errorf("查询出错：%w", err)
			case err != nil && queryCtx.Err() != nil:
				err = errCompareTimeout
			}
			results <- result{key: key, dataset: dataset, err: err}
		}()
	}
	done := map[string]result{}
	// 部分上游可能不响应 ctx，截止后不再等待，未返回的指标按超时处理。
collect:
	for len(done) < len(keys) {
		select {
		case r := <-results:
			done[r.key] = r
		case <-queryCtx.Done():
			break collect
		}
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return nil, ctx.Err()
	}
	load := func(region, command string) (*macrodata.Dataset, error) {
		r, ok := done[region+"/"+command]
		if !ok {
			return nil, errCompareTimeout
		}
		return r.dataset, r.err
	}
	out := make([]macrodata.Comparison, 0, len(pairs))
	for _, pair := range pairs {
		out = append(out, macrodata.BuildComparison(pair, load))
	}
	return out, nil
}

// compareQuery 用 overview 的区间运行一个指标的 --standard-json --summary。
func compareQuery(ctx context.Context, export func(context.Context, ExportQuery) ([]byte, error), key string, now time.Time, refresh bool) (*macrodata.Dataset, error) {
	region, command, _ := strings.Cut(key, "/")
	index := slices.IndexFunc(indicators, func(item Indicator) bool { return item.Region == region && item.Command == command })
	if index < 0 {
		return nil, fmt.Errorf("未知指标 %s %s", region, command)
	}
	begin, end := overviewRange(indicators[index], now)
	raw, err := export(ctx, ExportQuery{Region: region, Command: command, Begin: begin, End: end, Refresh: refresh, Summary: true})
	if err != nil {
		return nil, err
	}
	dataset := &macrodata.Dataset{}
	if err := json.Unmarshal(raw, dataset); err != nil {
		return nil, err
	}
	return dataset, nil
}

func runCompare(cmd *cobra.Command, args []string) error {
	pairID, _ := cmd.Flags().GetString("pair")
	refresh, _ := cmd.Flags().GetBool("refresh")
	items, err := Compare(cmd.Context(), pairID, refresh)
	if err != nil {
		return err
	}
	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		encoder := json.NewEncoder(cmd.OutOrStdout())
		encoder.SetIndent("", "  ")
		return encoder.Encode(items)
	}
	out := cmd.OutOrStdout()
	table := tablewriter.NewWriter(out)
	table.SetHeader([]string{"对照", "可比", "地区", "序列", "单位", "所属期", "最新值", "较前值", "近期变化", "中美差值"})
	table.SetBorder(false)
	table.SetAutoWrapText(false)
	for _, item := range items {
		comparable := "否"
		if item.Comparable {
			comparable = "是"
		}
		spreadText := spreadCell(item)
		rows := [][]string{}
		for _, side := range []struct {
			name   string
			values []macrodata.ComparisonValue
		}{{"中国", item.CNValues}, {"美国", item.USValues}} {
			for _, v := range side.values {
				label := v.Label
				if v.Stale {
					label += "（数据可能滞后）"
				}
				if v.Error != "" || v.Summary == nil {
					reason := v.Error
					if reason == "" {
						reason = "没有摘要"
					}
					rows = append(rows, []string{side.name, label, unitLabel(v.Unit), "—", "—", "—", "查询失败：" + reason})
					continue
				}
				s := *v.Summary
				rows = append(rows, []string{side.name, label, unitLabel(v.Unit), latestPeriod(s), pointValue(s.Latest), changeText(s.Previous), windowText(s)})
			}
		}
		for i, row := range rows {
			first, second, last := "", "", ""
			if i == 0 {
				first, second, last = item.Title, comparable, spreadText
			}
			table.Append(append([]string{first, second}, append(row, last)...))
		}
	}
	table.Render()
	fmt.Fprintln(out)
	fmt.Fprintln(out, "口径说明：")
	for _, item := range items {
		fmt.Fprintf(out, "- %s：%s\n", item.Title, item.Methodology)
		if !item.Comparable {
			fmt.Fprintf(out, "  不可直接比较：%s。只并排展示，不计算中美差值、不比较高低。\n", item.NotComparableReason)
		}
	}
	_, err = fmt.Fprintln(out, "中美差值 = 中国最新值 − 美国最新值，只对口径可比、单位相同的配对按同一所属期计算（两侧最新期不同时取共同最新所属期）。（初）表示涉及初步值。")
	return err
}

// spreadCell 显示后端给出的中美差值；不计算时显示原因。
func spreadCell(item macrodata.Comparison) string {
	if item.Spread == nil {
		return "不计算：" + item.SpreadReasonText
	}
	s := item.Spread
	// 差值按 2 位小数展示（bp 1 位），避免两侧精度不同时出现虚假精度；JSON 保留后端原值。
	text := formatRounded(s.CNMinusUS, 2)
	if s.Unit == "percentage_points" {
		text += " 百分点"
		if s.BasisPoints != nil {
			text += "（" + formatRounded(*s.BasisPoints, 1) + "bp）"
		}
	} else {
		text += " " + s.Unit
	}
	text += "（" + s.Period + "，" + map[string]string{"cn": "中国较高", "us": "美国较高", "equal": "基本持平"}[s.Higher] + "）"
	if s.DerivedFromPreliminary {
		text += "（初）"
	}
	if s.Note != "" {
		text += "；" + s.Note
	}
	return text
}

func formatRounded(v float64, digits int) string {
	scale := math.Pow(10, float64(digits))
	r := math.Round(v*scale) / scale
	if r == 0 {
		r = 0 // 归一化 -0
	}
	return formatNumber(r, true)
}

var compareUnitLabels = map[string]string{"percent": "%", "jobs_thousand": "千人", "percentage_points": "百分点", "basis_points": "基点", "index": "指数"}

// unitLabel 把序列单位换成表格里的简称，没有对应时原样显示。
func unitLabel(unit string) string {
	if label, ok := compareUnitLabels[unit]; ok {
		return label
	}
	if unit == "" {
		return "—"
	}
	return unit
}
