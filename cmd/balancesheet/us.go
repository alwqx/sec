package balancesheet

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/alwqx/sec/cmd/internal/termtable"
	"github.com/alwqx/sec/config"
	"github.com/alwqx/sec/financials"
	"github.com/alwqx/sec/provider/edgar"
	"github.com/alwqx/sec/utils"
	"github.com/spf13/cobra"
)

// usFinancials 是美股 sec financials 的 JSON：报表来自 SEC XBRL，金额用公司的列报币种（每张报表的 currency）。
type usFinancials struct {
	ExCode     string          `json:"ex_code"`
	Ticker     string          `json:"ticker"`
	Name       string          `json:"name"`
	CIK        int             `json:"cik"`
	Standard   edgar.Standard  `json:"standard"` // 会计准则：US GAAP 或 IFRS
	Quarterly  bool            `json:"quarterly"`
	HalfYear   bool            `json:"half_year,omitempty"` // 半年度报表（H1、H2），只用于在 6-K 里提交中报的 IFRS 公司
	Statements []*edgar.Report `json:"statements"`
}

// usStatements 解析 --type。留空时三张报表都输出；美股不用 A 股的报表类型名之外的写法。
func usStatements(typeText string) ([]edgar.Statement, error) {
	switch strings.ToLower(strings.TrimSpace(typeText)) {
	case "":
		return edgar.Statements, nil
	case "income":
		return []edgar.Statement{edgar.Income}, nil
	case "balance":
		return []edgar.Statement{edgar.Balance}, nil
	case "cashflow":
		return []edgar.Statement{edgar.CashFlow}, nil
	}
	return nil, fmt.Errorf("invalid report type: %s (use: balance, income, cashflow)", typeText)
}

// usFinancialsHandler 输出美股财报：SEC XBRL 公司数据整理成利润表、资产负债表、现金流量表的主要项目。
func usFinancialsHandler(cmd *cobra.Command, exCode string) error {
	typeText, _ := cmd.Flags().GetString("type")
	statements, err := usStatements(typeText)
	if err != nil {
		return err
	}
	periodText, _ := cmd.Flags().GetString("period")
	quarterly, half := false, false
	switch strings.ToLower(periodText) {
	case "", "annual":
	case "quarter", "quarterly", "q":
		quarterly = true
	case "halfyear", "half", "h":
		half = true
	default:
		return fmt.Errorf("美股的 --period 须为 annual、quarter 或 halfyear：%s", periodText)
	}
	output, _ := cmd.Flags().GetString("output")
	if output != "" && strings.ToLower(filepath.Ext(output)) != ".json" {
		return fmt.Errorf("美股财报暂只支持导出 .json：%s", output)
	}
	asJSON, _ := cmd.Flags().GetBool("json")

	cfg, err := config.LoadOrWarn(cmd.Context(), cmd.ErrOrStderr())
	if err != nil {
		return err
	}
	client := &edgar.Client{Email: cfg.SECEmail}
	company, err := client.Lookup(cmd.Context(), exCode)
	if err != nil {
		return err
	}
	facts, err := client.CompanyFacts(cmd.Context(), company.CIK)
	if err != nil {
		return err
	}
	result := usFinancials{ExCode: exCode, Ticker: company.Ticker, Name: facts.Name, CIK: company.CIK, Standard: facts.Standard, Quarterly: quarterly, HalfYear: half}
	limit := 5
	if quarterly {
		limit = 8
	}
	if half {
		limit = 6
	}
	for _, statement := range statements {
		// JSON 和导出给出全部报告期，表格只显示最近几期。
		all := 0
		if !asJSON && output == "" {
			all = limit
		}
		if half {
			result.Statements = append(result.Statements, facts.BuildHalfYear(statement, all))
			continue
		}
		result.Statements = append(result.Statements, facts.Build(statement, quarterly, all))
	}
	if output != "" {
		data, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(output, append(data, '\n'), 0644); err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "已导出 %s\n", output)
		return nil
	}
	if asJSON {
		return utils.PrintJSON(cmd.OutOrStdout(), result)
	}
	printUSFinancials(cmd.OutOrStdout(), result)
	return nil
}

func printUSFinancials(out io.Writer, result usFinancials) {
	fmt.Fprintf(out, "%s（%s，CIK %d）\n", result.Name, result.Ticker, result.CIK)
	derived := false
	var transition *edgar.Transition
	for _, report := range result.Statements {
		fmt.Fprintf(out, "\n【%s】", report.Statement.Name())
		if len(report.Periods) == 0 {
			if report.HalfYear {
				fmt.Fprintf(out, "\n没有半年度数据；%s。\n", halfYearNote(report.Standard))
			} else if report.Quarterly && report.Standard == edgar.IFRS {
				fmt.Fprintln(out, "\n没有季度数据；按 IFRS 申报的外国公司在 SEC 只提交 20-F 年报，部分公司在 6-K 里提交半年报，可查看半年度报表（--period halfyear）。")
			} else if report.Quarterly {
				fmt.Fprintln(out, "\n没有季度数据；部分外国公司只披露年报，不提交 10-Q 季报。")
			} else {
				fmt.Fprintln(out, "\n没有数据。")
			}
			continue
		}
		headers := []string{"项目"}
		for _, p := range report.Periods {
			label := fmt.Sprintf("FY%d", p.FiscalYear)
			if report.Quarterly || report.HalfYear {
				label += p.FiscalPeriod
			}
			// 拼接的转用 IFRS 之前的 US GAAP 年报标 †，和 IFRS 期间的口径不同。
			if report.Transition != nil && p.Standard == report.Transition.From {
				label += "†"
				transition = report.Transition
			}
			headers = append(headers, label+" "+p.End[5:])
		}
		fmt.Fprintln(out)
		table := termtable.New(out, headers, termtable.LeftHeader, termtable.NoWrap)
		for _, line := range report.Lines {
			row := []string{line.Label + unitLabel(line.Unit, report.Currency, report.CurrencyName)}
			has := false
			for _, p := range report.Periods {
				value := p.Values[line.Key]
				if value == nil {
					row = append(row, "-")
					continue
				}
				has = true
				text := format(*value, line.Unit)
				for _, key := range p.Derived {
					if key == line.Key {
						text += "*"
						derived = true
					}
				}
				row = append(row, text)
			}
			if has {
				table.Append(row)
			}
		}
		table.Render()
	}
	fmt.Fprintf(out, "\n数据来自 SEC EDGAR 的 XBRL 财务数据（%s），金额用公司的列报币种，同一报告期有重述时用最新申报的数值；财年按截止日所在年份标注。\n", result.Standard)
	if transition != nil {
		fmt.Fprintf(out, "† %s 年报：%s。\n", transition.From, financials.TransitionNote(transition))
	}
	if derived && result.HalfYear {
		fmt.Fprintln(out, "* 推算值：公司没有直接申报下半年数时，H2 = 全年 - H1；自由现金流 = 经营活动现金流 - 资本支出。")
	} else if derived {
		fmt.Fprintln(out, "* 推算值：没有单季数时用年初累计数相减（第四季度 = 全年 - 前三季度），自由现金流 = 经营活动现金流 - 资本支出，没有申报归母股东权益时 = 股东权益合计 - 少数股东权益。")
	}
}

// halfYearNote 说明公司为什么没有半年度报表。
func halfYearNote(standard edgar.Standard) string {
	if standard != edgar.IFRS {
		return "半年度报表只用于按 IFRS 申报、在 6-K 里提交中报的外国公司，按 US GAAP 申报的公司请查看季度报表（--period quarter）"
	}
	return "这家公司没有在 6-K 里提交完整的半年度 XBRL 财报（利润表、资产负债表、现金流量表的关键行），只有 20-F 年报，请查看年度报表"
}

// unitLabel 返回行名后的单位，比如（亿美元）、（人民币）、（亿股）。
func unitLabel(unit, currency, name string) string {
	switch unit {
	case currency:
		return "（亿" + name + "）"
	case currency + "/shares":
		return "（" + name + "）"
	case "shares":
		return "（亿股）"
	}
	return ""
}

// format 按单位显示：金额和股数用亿，每股收益保留两位小数。
func format(value float64, unit string) string {
	if strings.HasSuffix(unit, "/shares") {
		return fmt.Sprintf("%.2f", value)
	}
	return fmt.Sprintf("%.2f", value/1e8)
}
