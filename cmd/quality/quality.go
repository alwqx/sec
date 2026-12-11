// Package quality 实现 sec quality：一家公司近 10 年的生意质量面板，计算见 quality 包，设计见 docs/quality.md。
package quality

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/alwqx/sec/cmd/industry"
	"github.com/alwqx/sec/cmd/internal/termtable"
	"github.com/alwqx/sec/config"
	"github.com/alwqx/sec/provider/edgar"
	"github.com/alwqx/sec/provider/sina"
	shared "github.com/alwqx/sec/quality"
	"github.com/alwqx/sec/utils"
	"github.com/alwqx/sec/valuation"
	"github.com/spf13/cobra"
)

// peerListSize 是文本模式最多展示的同行明细行数（另始终保留本公司），--json 输出全部。
const peerListSize = 10

func NewQualityCLI() *cobra.Command {
	cmd := &cobra.Command{
		Use:           "quality <code>",
		Short:         "Show 10-year business quality: ROE and leverage, margins, cash conversion, capital needs, the retained-earnings test, share count changes, buybacks, and industry peer percentiles",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.ExactArgs(1),
		RunE:          handler,
	}
	cmd.Flags().Bool("json", false, "Output the full quality panel as JSON")
	cmd.Flags().Bool("peers", true, "Include industry peer quality percentiles (申万二级 for A-shares, GICS Level 1 for US stocks; --peers=false to skip)")
	cmd.Flags().String("date", "", "Query date for industry membership and disclosed annual reports (YYYYMMDD or YYYY-MM-DD), defaults to today")
	return cmd
}

// analyze 与 loadPeers 计算质量面板和同行业分位，测试时替换。
var (
	analyze   = shared.Analyze
	loadPeers = shared.LoadPeers
)

func handler(cmd *cobra.Command, args []string) error {
	asJSON, _ := cmd.Flags().GetBool("json")
	withPeers, _ := cmd.Flags().GetBool("peers")
	dateText, _ := cmd.Flags().GetString("date")
	var (
		date string
		err  error
	)
	if strings.TrimSpace(dateText) != "" || withPeers {
		date, err = industry.ParseDate(dateText)
		if err != nil {
			return err
		}
	}
	out := cmd.OutOrStdout()
	secs, err := sina.Resolve(cmd.Context(), args[0])
	if err != nil {
		return fmt.Errorf("搜索证券失败: %w", err)
	}
	if len(secs) == 0 {
		if asJSON {
			return fmt.Errorf("未找到证券: %s", args[0])
		}
		fmt.Fprintf(out, "未找到证券: %s\n", args[0])
		return nil
	}
	// 美股访问 SEC 需要共享配置里的联系邮箱，只在查询美股时读取；复用同一 Client 和 FactsCache 避免同行比较时重复下载本公司数据。
	var (
		usClient *edgar.Client
		usFacts  edgar.FactsCache
	)
	us := func(ctx context.Context) (*edgar.Client, func(context.Context, int) (*edgar.Facts, error), error) {
		if usClient == nil {
			cfg, err := config.LoadOrWarn(ctx, cmd.ErrOrStderr())
			if err != nil {
				return nil, nil, err
			}
			usClient = &edgar.Client{Email: cfg.SECEmail}
		}
		return usClient, usFacts.Loader(usClient), nil
	}
	var noData error
	for _, sec := range valuation.Candidates(secs, args[0]) {
		result, err := analyze(cmd.Context(), sec.ExCode, us)
		if errors.Is(err, shared.ErrNoData) {
			if noData == nil {
				noData = fmt.Errorf("%s %s: %w", sec.ExCode, sec.Name, err)
			}
			continue
		}
		if err != nil {
			return fmt.Errorf("%s %s: %w", sec.ExCode, sec.Name, err)
		}
		if result.Name == "" {
			result.Name = sec.Name
		}
		if withPeers {
			loadPeers(cmd.Context(), result, shared.PeerOptions{Date: date, US: us})
		}
		if asJSON {
			return utils.PrintJSON(out, result)
		}
		Render(out, result)
		return nil
	}
	if asJSON {
		return noData
	}
	fmt.Fprintln(out, noData)
	return nil
}

// Render 输出质量面板：逐年数值表、各项汇总、留存检验、股本回购以及同行业质量分位。
func Render(out io.Writer, r *shared.Result) {
	unit := "元"
	if r.Currency == "USD" {
		unit = "美元"
	}
	fmt.Fprintf(out, "\n证券代码: %s  证券名称: %s", r.Code, r.Name)
	if r.Industry != "" {
		fmt.Fprintf(out, "  行业: %s", r.Industry)
	}
	fmt.Fprintf(out, "\n财年: %s–%s（%d 年）  金额单位: %s  来源: %s\n\n", r.FromYear, r.ToYear, len(r.Years), unit, r.Source)

	fmt.Fprintln(out, "【逐年数据】")
	headers := []string{"财年", "ROE", "ROA", "权益乘数", "资产负债率"}
	if r.Financial {
		headers = append(headers, "成本收入比", "净利率", "归母净利润", "现金分红", "市值")
	} else {
		headers = append(headers, "毛利率", "净利率", "现金/净利", "扣非/归母", "资本支出/净利", "有息负债/净利", "归母净利润", "现金分红", "市值")
	}
	table := termtable.New(out, headers, termtable.Compact)
	for _, y := range r.Years {
		row := []string{y.Year, pct(y.ROE), pct(y.ROA), times(y.EquityMultiplier), pct(y.DebtRatio)}
		if r.Financial {
			row = append(row, pct(y.CostIncomeRatio), pct(y.NetMargin))
		} else {
			row = append(row, pct(y.GrossMargin), pct(y.NetMargin), times(y.CashToProfit), times(y.DeductRatio), times(y.CapexToProfit), times(y.DebtToProfit))
		}
		row = append(row, money(y.ParentNetProfit), money(y.Dividends), money(y.MarketCap))
		table.Append(row)
	}
	table.Render()

	fmt.Fprintln(out, "\n【汇总与规则】")
	table = termtable.New(out, []string{"指标", "均值", "最低", "标准差", "累计", "说明"}, termtable.Compact)
	for _, s := range r.Summaries {
		format := times
		if s.Unit == "%" {
			format = pct
		}
		text := s.Rule
		if s.Note != "" {
			text = strings.TrimPrefix(text+"；"+s.Note, "；")
		}
		table.Append([]string{s.Name, format(s.Mean), format(s.Min), number(s.StdDev), times(s.Cumulative), text})
	}
	table.Render()

	t := r.Retention
	fmt.Fprintln(out, "\n【1 元留存检验】")
	if t.FromYear != "" {
		table = termtable.New(out, []string{"项目", "数值", "说明"}, termtable.Compact)
		table.Append([]string{"累计留存收益", money(t.Retained), fmt.Sprintf("%s–%s 共 %d 年，归母净利润 − 现金分红", t.FromYear, t.ToYear, t.Years)})
		table.Append([]string{"期初市值", money(t.StartMarketCap), fmt.Sprintf("%s 年末，收盘价日期 %s", t.BaseYear, dash(t.StartDate))})
		table.Append([]string{"期末市值", money(t.EndMarketCap), fmt.Sprintf("%s 年末，收盘价日期 %s", t.ToYear, dash(t.EndDate))})
		table.Append([]string{"市值增量", money(t.MarketCapChange), ""})
		table.Append([]string{"每留存 1 元对应市值增加", number(t.PerDollar), "市值增量 ÷ 累计留存收益"})
		table.Append([]string{"增量 ROE", pct(t.IncrementalROE), fmt.Sprintf("（%s − %s 年归母净利润）÷ %s 起至 %s 前一年的累计留存 %s", t.ToYear, t.BaseYear, t.BaseYear, t.ToYear, money(t.IncrementalRetained))})
		table.Render()
	}
	fmt.Fprintf(out, "规则：%s\n", t.Rule)
	if t.Note != "" {
		fmt.Fprintf(out, "说明：%s\n", t.Note)
	}

	renderShares(out, r.Shares, r.Market == "cn")
	renderPeers(out, r.Peers, r.PeersNote)

	if len(r.Notes) > 0 {
		fmt.Fprintln(out, "\n口径说明：")
		for _, note := range r.Notes {
			fmt.Fprintf(out, "- %s\n", note)
		}
	}
	fmt.Fprintf(out, "\n%s\n\n", r.Disclaimer)
}

// renderPeers 输出同行业质量分位比较。
func renderPeers(out io.Writer, p *shared.Peers, note string) {
	if p == nil {
		if note != "" {
			fmt.Fprintln(out, "\n【行业内质量分位】")
			fmt.Fprintf(out, "说明：%s\n", note)
		}
		return
	}
	fmt.Fprintf(out, "\n【行业内质量分位】%s：%s（%s）  归属日期: %s", p.SchemeLabel, p.Industry, p.IndustryCode, dash(p.Date))
	if p.DataDate != "" {
		fmt.Fprintf(out, "（分类更新 %s）", p.DataDate)
	}
	fmt.Fprintf(out, "  数据年份: %s  样本: 共 %d 家（%d 家有该年年报）\n", dash(p.Year), p.Total, p.Available)

	table := termtable.New(out, []string{"指标", "本公司", "行业中位数", "排名(高到低)", "行业分位", "有效样本", "说明"}, termtable.Compact)
	for _, m := range p.Metrics {
		format := times
		if m.Unit == "%" {
			format = pct
		}
		median := format(m.Median)
		if m.Short {
			median = "样本不足"
		}
		rank := "-"
		if m.Rank != nil {
			rank = fmt.Sprintf("%d / %d", *m.Rank, m.Samples)
		}
		text := m.Rule
		if m.Note != "" {
			text = strings.TrimPrefix(text+"；"+m.Note, "；")
		}
		samples := fmt.Sprintf("%d 家（排除 %d 家）", m.Samples, m.Excluded)
		table.Append([]string{m.Name, format(m.Value), median, rank, pct0(m.Percentile), samples, text})
	}
	table.Render()

	if len(p.Items) > 0 {
		shown := make([]shared.PeerItem, 0, min(len(p.Items), peerListSize+1))
		for i, item := range p.Items {
			if i < peerListSize || item.Self {
				shown = append(shown, item)
			}
		}
		if len(p.Items) > len(shown) {
			fmt.Fprintf(out, "同行明细（按 ROE 降序展示前 %d 家及本公司，共 %d 家，--json 查看全部）：\n", peerListSize, len(p.Items))
		}
		detail := termtable.New(out, []string{"代码", "名称", "财年", "ROE", "毛利率", "净利率", "现金/净利", "说明"}, termtable.Compact)
		for _, item := range shown {
			name := item.Name
			if item.Self {
				name = "▶ " + name
			}
			detail.Append([]string{item.Code, dash(name), dash(item.Year), pct(item.ROE), pct(item.GrossMargin), pct(item.NetMargin), times(item.CashToProfit), item.Note})
		}
		detail.Render()
	}
	for _, n := range p.Notes {
		fmt.Fprintf(out, "- %s\n", n)
	}
}

// renderShares 输出股本变化与回购。
func renderShares(out io.Writer, s shared.ShareChange, ashare bool) {
	fmt.Fprintln(out, "\n【股本变化与回购】")
	if len(s.Years) > 0 {
		table := termtable.New(out, []string{"财年", "统计日", "总股数", "调整倍数", "可比股数", "变化", "回购金额", "回购均价", "PE", "PE 分位", "PB", "PB 分位"}, termtable.Compact)
		for _, y := range s.Years {
			change := pctSigned(y.Change)
			switch y.Direction {
			case "diluted":
				change += " 稀释"
			case "shrunk":
				change += " 缩股"
			}
			table.Append([]string{y.Year, dash(y.Date), shares(y.Shares), number(y.Factor), shares(y.Adjusted), change, money(y.Buyback), price(y.BuybackPrice),
				number(y.PE), pct0(y.PEPercentile), number(y.PB), pct0(y.PBPercentile)})
		}
		table.Render()
	}
	if s.Rule != "" {
		fmt.Fprintf(out, "股本：%s\n", s.Rule)
	}
	if s.Note != "" {
		fmt.Fprintf(out, "说明：%s\n", s.Note)
	}
	if s.BuybackRule != "" {
		fmt.Fprintf(out, "回购：%s\n", s.BuybackRule)
	}
	if len(s.Events) > 0 {
		parts := make([]string, 0, len(s.Events))
		for _, e := range s.Events {
			parts = append(parts, fmt.Sprintf("%s %s", e.Date, e.Detail))
		}
		fmt.Fprintf(out, "拆股/送转：%s\n", strings.Join(parts, "；"))
	}
	if ashare && len(s.Programs) > 0 {
		table := termtable.New(out, []string{"首次公告", "回购期间", "进度", "归属财年", "已回购金额", "股数", "均价", "用途"}, termtable.Compact)
		for _, p := range s.Programs {
			table.Append([]string{p.NoticeDate, dash(p.StartDate) + " ~ " + dash(p.EndDate), p.Status, dash(p.FiscalYear), money(p.Amount), shares(p.Shares), price(p.AvgPrice), p.Purpose})
		}
		table.Render()
	}
	for _, note := range s.Notes {
		fmt.Fprintf(out, "- %s\n", note)
	}
}

func pctSigned(v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%+.2f%%", *v)
}

func pct0(v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%.0f%%", *v)
}

func price(v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%.2f", *v)
}

func shares(v *float64) string {
	if v == nil {
		return "-"
	}
	return utils.HumanNum(*v)
}

func pct(v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%.1f%%", *v)
}

func times(v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%.2f", *v)
}

func number(v *float64) string { return times(v) }

func money(v *float64) string {
	if v == nil {
		return "-"
	}
	if *v < 0 {
		return "-" + utils.HumanNum(-*v)
	}
	return utils.HumanNum(*v)
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
