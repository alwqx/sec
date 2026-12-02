package balancesheet

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/alwqx/sec/cmd/internal/termtable"
	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/utils"
	"github.com/spf13/cobra"
)

// 港股表格显示最近 5 期，JSON 和导出最多 20 期（资产负债表每期约 55 项，20 期约 1100 行，一次请求取完）。
const (
	hkTextPeriods = 5
	hkJSONPeriods = 20
)

// queryHKFinancials 在测试中替换。
var queryHKFinancials = eastmoney.GetHKFinancials

// hkFinancials 是港股 sec financials 的 JSON：东方财富港股 F10 的原币报表，现金流量表从人民币换回原币。
type hkFinancials struct {
	ExCode string `json:"ex_code"`
	*eastmoney.HKFinancials
}

// hkStatements 解析 --type，留空时三张报表都输出。
func hkStatements(typeText string) ([]eastmoney.HKStatement, error) {
	switch strings.ToLower(strings.TrimSpace(typeText)) {
	case "":
		return eastmoney.HKStatements, nil
	case "income":
		return []eastmoney.HKStatement{eastmoney.HKIncome}, nil
	case "balance":
		return []eastmoney.HKStatement{eastmoney.HKBalance}, nil
	case "cashflow":
		return []eastmoney.HKStatement{eastmoney.HKCashFlow}, nil
	}
	return nil, fmt.Errorf("invalid report type: %s (use: balance, income, cashflow)", typeText)
}

// hkFinancialsHandler 输出港股财报：利润表、资产负债表用原币报表，现金流量表按利润表反推的期末汇率换回原币。
func hkFinancialsHandler(cmd *cobra.Command, exCode string) error {
	typeText, _ := cmd.Flags().GetString("type")
	statements, err := hkStatements(typeText)
	if err != nil {
		return err
	}
	periodText, _ := cmd.Flags().GetString("period")
	period, ok := eastmoney.HKPeriodFilter(periodText)
	if !ok {
		return fmt.Errorf("港股的 --period 须为 annual、halfyear、q1、q3 或 all：%s", periodText)
	}
	output, _ := cmd.Flags().GetString("output")
	if output != "" && strings.ToLower(filepath.Ext(output)) != ".json" {
		return fmt.Errorf("港股财报暂只支持导出 .json：%s", output)
	}
	asJSON, _ := cmd.Flags().GetBool("json")
	limit := hkTextPeriods
	if asJSON || output != "" {
		limit = hkJSONPeriods
	}
	code := strings.ToUpper(exCode)[2:]
	data, err := queryHKFinancials(cmd.Context(), &eastmoney.HKFinancialsReq{Code: code, Statements: statements, Period: period, Limit: limit})
	if errors.Is(err, eastmoney.ErrHKNoFinancials) {
		return fmt.Errorf("%s 没有财务报表：东方财富港股 F10 没有数据，港股 ETF、房地产投资信托等可能没有", exCode)
	}
	if err != nil {
		return fmt.Errorf("港股财报获取失败: %w", err)
	}
	result := hkFinancials{ExCode: strings.ToUpper(exCode), HKFinancials: data}
	if output != "" {
		body, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(output, append(body, '\n'), 0644); err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "已导出 %s\n", output)
		return nil
	}
	if asJSON {
		return utils.PrintJSON(cmd.OutOrStdout(), result)
	}
	printHKFinancials(cmd.OutOrStdout(), result)
	return nil
}

// hkOrgNames 是公司类型的中文名。
var hkOrgNames = map[string]string{"general": "一般企业", "bank": "银行", "insurance": "保险", "financial": "其他金融"}

func printHKFinancials(out io.Writer, result hkFinancials) {
	f := result.HKFinancials
	fmt.Fprintf(out, "%s（%s）· %s · 列报币种：%s · 会计准则：%s · 财年截止：%s\n", f.Name, result.ExCode, hkOrgNames[f.OrgType], f.CurrencyName, f.Standard, f.FiscalYearEnd)
	var cny, fallback bool
	var basis []string
	for _, report := range f.Statements {
		fmt.Fprintf(out, "\n【%s】\n", report.Statement.Name())
		if len(report.Periods) == 0 {
			fmt.Fprintln(out, "所选期间没有数据；多数港股公司只发中报和年报，可以用 --period all 查看全部报告期。")
			continue
		}
		headers := []string{"项目（亿" + f.CurrencyName + "）"}
		ttm := report.TTM
		if ttm != nil {
			fallback = fallback || ttm.Fallback
			if hkTTMShown(report) {
				basis = append(basis, fmt.Sprintf("%s TTM = %s", report.Statement.Name(), ttm.Basis))
			} else {
				// TTM 就是表里的一期年报，不重复列出。
				basis = append(basis, fmt.Sprintf("%s TTM 即 %s，不单独列出", report.Statement.Name(), ttm.Basis))
				ttm = nil
			}
		}
		if ttm != nil {
			headers = append(headers, "TTM "+ttm.End)
		}
		for _, p := range report.Periods {
			header := p.Label + " " + p.ReportDate
			if p.Currency != f.Currency {
				header += "（" + p.CurrencyName + "）"
				cny = cny || p.CNY
			}
			headers = append(headers, header)
		}
		table := termtable.New(out, headers, termtable.LeftHeader, termtable.NoWrap)
		for _, line := range report.Lines {
			label := line.Label
			if line.PerShare {
				label += "（" + f.CurrencyName + "）"
			}
			row := []string{label}
			if ttm != nil {
				row = append(row, hkValue(ttm.Values[line.Key], line.PerShare))
			}
			for _, p := range report.Periods {
				row = append(row, hkValue(p.Values[line.Key], line.PerShare))
			}
			table.Append(row)
		}
		table.Render()
	}
	fmt.Fprintln(out, "\n数据来自东方财富港股 F10 的原币报表，和公司公告一致。利润表、现金流量表是财年内累计数，财年按财年结束的年份标注（如 FY2027 中报）。")
	for _, line := range basis {
		fmt.Fprintln(out, line+"。")
	}
	if fallback {
		fmt.Fprintln(out, "缺少上年同期，TTM 退回最近年报，不拼接不同长度的期间。")
	}
	if f.Statement(eastmoney.HKCashFlow) != nil && f.Currency != "CNY" {
		fmt.Fprintln(out, "现金流量表只有人民币版本，按同一报告期利润表反推的期末汇率换回原币，可能有四舍五入误差。")
	}
	if cny {
		fmt.Fprintln(out, "标（人民币）的报告期没有可比的利润表、无法反推汇率，金额是人民币。")
	}
}

// hkTTMShown 判断要不要单独列出 TTM：最新一期是年报或退回年报时，TTM 就是那一期年报，已经在表里时不重复列出。
func hkTTMShown(report *eastmoney.HKReport) bool {
	for _, p := range report.Periods {
		if p.ReportDate == report.TTM.End && p.FiscalPeriod == "FY" {
			return false
		}
	}
	return true
}

// hkValue 显示金额（亿）或每股金额（最多 4 位小数）。
func hkValue(v *float64, perShare bool) string {
	if v == nil {
		return "-"
	}
	if perShare {
		return strconv.FormatFloat(math.Round(*v*1e4)/1e4, 'f', -1, 64)
	}
	return fmt.Sprintf("%.2f", *v/1e8)
}
