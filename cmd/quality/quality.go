// Package quality 实现 sec quality：一家公司近 10 年的生意质量面板，计算见 quality 包，设计见 docs/quality.md。
package quality

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/alwqx/sec/cmd/internal/termtable"
	"github.com/alwqx/sec/config"
	"github.com/alwqx/sec/provider/edgar"
	"github.com/alwqx/sec/provider/sina"
	shared "github.com/alwqx/sec/quality"
	"github.com/alwqx/sec/utils"
	"github.com/alwqx/sec/valuation"
	"github.com/spf13/cobra"
)

func NewQualityCLI() *cobra.Command {
	cmd := &cobra.Command{
		Use:           "quality <code>",
		Short:         "Show 10-year business quality: ROE and leverage, margins, cash conversion, capital needs and the retained-earnings test",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.ExactArgs(1),
		RunE:          handler,
	}
	cmd.Flags().Bool("json", false, "Output the full quality panel as JSON")
	return cmd
}

// analyze 计算质量面板，测试时替换。
var analyze = shared.Analyze

func handler(cmd *cobra.Command, args []string) error {
	asJSON, _ := cmd.Flags().GetBool("json")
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
	// 美股访问 SEC 需要共享配置里的联系邮箱，只在查询美股时读取。
	us := func(ctx context.Context) (*edgar.Client, func(context.Context, int) (*edgar.Facts, error), error) {
		cfg, err := config.LoadOrWarn(ctx, cmd.ErrOrStderr())
		if err != nil {
			return nil, nil, err
		}
		return &edgar.Client{Email: cfg.SECEmail}, nil, nil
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

// Render 输出质量面板：逐年数值表、各项汇总和留存检验。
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

	if len(r.Notes) > 0 {
		fmt.Fprintln(out, "\n口径说明：")
		for _, note := range r.Notes {
			fmt.Fprintf(out, "- %s\n", note)
		}
	}
	fmt.Fprintf(out, "\n%s\n\n", r.Disclaimer)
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
