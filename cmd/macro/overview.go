package macro

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/alwqx/sec/provider/macrodata"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
)

// overviewExport 便于测试替换；为 nil 时运行指标命令的 --standard-json --summary（直接赋值 Export 会形成初始化环）。
var overviewExport func(context.Context, ExportQuery) ([]byte, error)

// overviewNow 便于测试固定日期。
var overviewNow = func() time.Time { return time.Now().In(time.FixedZone("CST", 8*60*60)) }

// OverviewItem 是总览中一个指标的摘要；查询失败时 Error 非空，不影响其他指标。
type OverviewItem struct {
	Region   string                    `json:"region"`
	Command  string                    `json:"command"`
	Title    string                    `json:"title"`
	Category string                    `json:"category"`
	Begin    string                    `json:"begin"`
	End      string                    `json:"end,omitempty"`
	Error    string                    `json:"error,omitempty"`
	Series   []OverviewSeries          `json:"series,omitempty"`
	Summary  []macrodata.SeriesSummary `json:"summary,omitempty"`
}

// OverviewSeries 是摘要对应序列的最少口径，完整口径见指标命令的 --standard-json。
type OverviewSeries struct {
	ID          string `json:"id"`
	Measure     string `json:"measure"`
	Unit        string `json:"unit"`
	Definition  string `json:"definition"`
	PeriodBasis string `json:"period_basis"`
	Stale       bool   `json:"stale,omitempty"`
}

func newOverviewCLI(region string) *cobra.Command {
	name := map[string]string{"cn": "中国", "us": "美国"}[region]
	command := &cobra.Command{
		Use:   "overview",
		Short: name + "宏观总览：按分类列出各指标最新值、前值和近期变化",
		Long: name + `宏观总览：逐个运行指标命令的 --standard-json --summary，按分类汇总各序列最新值、前值和近期变化。
近期窗口按序列频率换算：月度 3 期、季度 1 期、周度 13 周、日度约 3 个月，事件型取最近两次之间。
年初累计、跨不可比断点、基期缺失时不给变化量并说明原因；中国 1—2 月合并期按一期计。
需要联网，逐个指标查询，耗时较长；单个指标失败不影响其他指标。`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error { return overview(cmd, region) },
	}
	command.Flags().StringP("category", "c", "", "只看一个分类："+categoryIDs())
	command.Flags().Int("max-series", 4, "表格中每个指标最多显示的序列数，0 表示全部；--json 不受限制")
	command.Flags().Bool("json", false, "输出各指标的摘要 JSON")
	command.Flags().Bool("refresh", false, "重新采集并更新缓存")
	return command
}

func categoryIDs() string {
	ids := []string{}
	for _, category := range categories {
		ids = append(ids, category.ID)
	}
	return strings.Join(ids, "、")
}

// overviewRange 给出能覆盖近期窗口的查询区间；空 end 表示用命令默认的截至期。
func overviewRange(indicator Indicator, now time.Time) (string, string) {
	begin, end := "", indicator.LatestEnd
	ref := now
	if end != "" {
		if t, err := time.Parse("20060102", end); err == nil {
			ref = t
		}
	}
	switch indicator.Period {
	case "month":
		// 3 期窗口加 1—2 月合并期和发布滞后。
		begin = time.Date(ref.Year(), ref.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -9, 0).Format("200601")
	case "quarter":
		begin = fmt.Sprintf("%dQ%d", ref.Year()-2, (int(ref.Month())-1)/3+1)
	default:
		policy, _ := macrodata.CatalogStalenessPolicy(indicator.Region, indicator.Command)
		begin = summaryDateBegin(indicator, ref)
		if policy.Frequency == "event" && indicator.DefaultBegin != "" {
			begin = indicator.DefaultBegin
		}
	}
	if begin < indicator.EarliestBegin {
		begin = indicator.EarliestBegin
	}
	return begin, end
}

// Overview 逐个查询一个地区的指标摘要，按分类和目录顺序返回；category 为空时返回全部分类。
func Overview(ctx context.Context, region, category string, refresh bool) ([]OverviewItem, error) {
	known := category == ""
	for _, item := range categories {
		known = known || item.ID == category
	}
	if !known {
		return nil, fmt.Errorf("%w: 未知分类 %s，可选：%s", ErrInvalidQuery, category, categoryIDs())
	}
	now := overviewNow()
	items := []OverviewItem{}
	for _, cat := range categories {
		if category != "" && cat.ID != category {
			continue
		}
		for _, indicator := range indicators {
			if indicator.Region != region || indicator.Category != cat.ID {
				continue
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			begin, end := overviewRange(indicator, now)
			item := OverviewItem{Region: region, Command: indicator.Command, Title: indicator.Title, Category: cat.Title, Begin: begin, End: end}
			export := overviewExport
			if export == nil {
				export = Export
			}
			raw, err := export(ctx, ExportQuery{Region: region, Command: indicator.Command, Begin: begin, End: end, Refresh: refresh, Summary: true})
			var dataset macrodata.Dataset
			if err == nil {
				err = json.Unmarshal(raw, &dataset)
			}
			if err != nil {
				item.Error = err.Error()
			} else {
				item.End = dataset.End
				item.Summary = dataset.Summary
				for _, s := range dataset.Series {
					item.Series = append(item.Series, OverviewSeries{ID: s.ID, Measure: s.Measure, Unit: s.Unit, Definition: s.Definition, PeriodBasis: s.PeriodBasis, Stale: s.Stale})
				}
			}
			items = append(items, item)
		}
	}
	return items, nil
}

func overview(cmd *cobra.Command, region string) error {
	category, _ := cmd.Flags().GetString("category")
	refresh, _ := cmd.Flags().GetBool("refresh")
	limit, _ := cmd.Flags().GetInt("max-series")
	if limit < 0 {
		return fmt.Errorf("--max-series 不能为负数")
	}
	items, err := Overview(cmd.Context(), region, category, refresh)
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
	table.SetHeader([]string{"分类", "指标", "序列", "单位", "所属期", "最新值", "前值", "较前值", "近期变化", "说明"})
	table.SetBorder(false)
	table.SetAutoWrapText(false)
	for _, item := range items {
		if item.Error != "" {
			table.Append([]string{item.Category, item.Title, "—", "", "", "", "", "", "", "查询失败：" + item.Error})
			continue
		}
		units := map[string]OverviewSeries{}
		for _, s := range item.Series {
			units[s.ID] = s
		}
		shown := 0
		for _, summary := range item.Summary {
			if summary.Latest == nil && summary.Previous.Reason == macrodata.ReasonNoObservation {
				continue
			}
			if limit > 0 && shown == limit {
				break
			}
			shown++
			s := units[summary.SeriesID]
			notes := []string{}
			if s.Stale {
				notes = append(notes, "数据可能滞后")
			}
			notes = append(notes, summaryNotes(summary)...)
			table.Append([]string{item.Category, item.Title, summary.SeriesID, s.Unit, latestPeriod(summary), pointValue(summary.Latest), pointValue(summary.Previous.Base),
				changeText(summary.Previous), windowText(summary), strings.Join(notes, "；")})
		}
		if shown == 0 {
			table.Append([]string{item.Category, item.Title, "—", "", "", "", "", "", "", fmt.Sprintf("%s 至 %s 区间内没有观测", item.Begin, item.End)})
		}
		if hidden := countWithData(item.Summary) - shown; hidden > 0 {
			table.Append([]string{item.Category, item.Title, fmt.Sprintf("另有 %d 个序列", hidden), "", "", "", "", "", "", fmt.Sprintf("见 sec macro %s %s --standard-json --summary", region, item.Command)})
		}
	}
	table.Render()
	_, err = fmt.Fprintln(out, "近期窗口：月度 3 期、季度 1 期、周度 13 周、日度约 3 个月、事件型为最近两次之间。利率、增速、百分比类变化为百分点（括号内为基点），水平值括号内为涨跌幅，指数为点数。（初）表示涉及初步值。")
	return err
}

func countWithData(summaries []macrodata.SeriesSummary) int {
	n := 0
	for _, s := range summaries {
		if !(s.Latest == nil && s.Previous.Reason == macrodata.ReasonNoObservation) {
			n++
		}
	}
	return n
}

func latestPeriod(s macrodata.SeriesSummary) string {
	if s.Latest == nil {
		return "—"
	}
	return s.Latest.Period
}

func formatNumber(v float64, sign bool) string {
	text := strconv.FormatFloat(math.Round(v*1e4)/1e4, 'f', -1, 64)
	if sign && v > 0 {
		text = "+" + text
	}
	return text
}

func pointValue(p *macrodata.SummaryPoint) string {
	if p == nil || p.Value == nil {
		return "—"
	}
	text := formatNumber(*p.Value, false)
	if (p.Preliminary != nil && *p.Preliminary) || (p.DerivedFromPreliminary != nil && *p.DerivedFromPreliminary) {
		text += "（初）"
	}
	return text
}

// changeText 把变化量格式化为表格文字；不计算时显示原因。
func changeText(c macrodata.SummaryChange) string {
	if c.Change == nil {
		return "不计算：" + c.ReasonText
	}
	text := formatNumber(*c.Change, true)
	switch c.ChangeUnit {
	case "percentage_points":
		text += " 百分点"
		if c.BasisPoints != nil {
			text += "（" + formatNumber(*c.BasisPoints, true) + "bp）"
		}
	case "basis_points":
		text += "bp"
	case "index_points":
		text += " 点"
	default:
		if c.Percent != nil {
			text += "（" + formatNumber(*c.Percent, true) + "%）"
		}
	}
	if c.DerivedFromPreliminary {
		text += "（初）"
	}
	return text
}

func windowText(s macrodata.SeriesSummary) string {
	text := changeText(s.Recent)
	if s.Recent.Change != nil && s.Recent.Base != nil {
		text = s.WindowLabel + " " + text + "（较 " + s.Recent.Base.Period + "）"
	}
	return text
}

func summaryNotes(s macrodata.SeriesSummary) []string {
	notes := append([]string{}, s.Notes...)
	for _, note := range []string{s.Previous.Note, s.Recent.Note} {
		if note != "" && !slices.Contains(notes, note) {
			notes = append(notes, note)
		}
	}
	return notes
}
