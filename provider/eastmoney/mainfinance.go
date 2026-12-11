package eastmoney

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// reportMainFinance 是东方财富 F10 的主要财务指标表，一次请求可取回一只 A 股历年年报的 ROE、毛利率、净利率、现金流与收入利润。
const reportMainFinance = "RPT_F10_FINANCE_MAINFINADATA"

const mainFinanceColumns = "SECUCODE,SECURITY_NAME_ABBR,ORG_TYPE,REPORT_DATE,NOTICE_DATE,ROEJQ,XSMLL,XSJLL,NCO_NETPROFIT,NETCASH_OPERATE_PK,OPERATE_INCOME_PK,TOTALOPERATEREVE,PARENTNETPROFIT,BPS,TOTAL_SHARE"

// MainFinance 是一家公司一期年报的主要财务指标，用于同行业质量分位比较。
type MainFinance struct {
	ExCode        string   // SH600519
	Name          string   // 证券简称
	OrgType       string   // 通用、银行、证券、保险
	ReportDate    string   // YYYY-MM-DD
	NoticeDate    string   // 首次披露日 YYYY-MM-DD
	ROE           *float64 // 加权平均净资产收益率（%），即 ROEJQ
	GrossMargin   *float64 // 毛利率（%），即 XSMLL，金融企业为 nil
	NetMarginRate *float64 // 销售净利率（%），即 XSJLL = 净利润 ÷ 营业收入 × 100
	CashToProfit  *float64 // 经营现金流 ÷ 净利润，即 NCO_NETPROFIT，净利润不为正时为 nil
	OperatingCash *float64 // 经营活动现金流净额（元）
	OperateIncome *float64 // 营业收入（元）
	TotalRevenue  *float64 // 营业总收入（元）
	ParentProfit  *float64 // 归母净利润（元）
	BPS           *float64 // 每股净资产（元）
	TotalShares   *float64 // 总股数（股）
}

// GetMainFinance 返回一只沪深北 A 股的历年年报主要财务指标，按报告期降序（最多 limit 期，limit <= 0 时取 15 期）。
// 遇到瞬时网络错误时重试一次；上游没有数据时返回空列表。
func GetMainFinance(ctx context.Context, exCode string, limit int) ([]*MainFinance, error) {
	filter, err := secuFilter(exCode)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 15
	}
	filter += `(REPORT_TYPE="年报")`
	var (
		rows    []map[string]any
		lastErr error
	)
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(500 * time.Millisecond):
			}
		}
		rows, lastErr = datacenterRows(ctx, reportMainFinance, mainFinanceColumns, filter, "REPORT_DATE", limit)
		if lastErr == nil {
			break
		}
		slog.WarnContext(ctx, "主要财务指标请求失败", "code", exCode, "attempt", attempt+1, "error", lastErr)
	}
	if lastErr != nil {
		return nil, fmt.Errorf("获取主要财务指标失败: %w", lastErr)
	}
	normalized := strings.ToUpper(strings.TrimSpace(exCode))
	out := make([]*MainFinance, 0, len(rows))
	for _, row := range rows {
		reportDate := rowDate(row, "REPORT_DATE")
		if reportDate == "" {
			continue
		}
		code := normalized
		if secu, _ := row["SECUCODE"].(string); secu != "" {
			if num, ex, ok := strings.Cut(secu, "."); ok && num != "" && ex != "" {
				code = ex + num
			}
		}
		item := &MainFinance{
			ExCode:        code,
			ReportDate:    reportDate,
			NoticeDate:    rowDate(row, "NOTICE_DATE"),
			ROE:           RowNumber(row, "ROEJQ"),
			GrossMargin:   RowNumber(row, "XSMLL"),
			NetMarginRate: RowNumber(row, "XSJLL"),
			CashToProfit:  RowNumber(row, "NCO_NETPROFIT"),
			OperatingCash: RowNumber(row, "NETCASH_OPERATE_PK"),
			OperateIncome: RowNumber(row, "OPERATE_INCOME_PK"),
			TotalRevenue:  RowNumber(row, "TOTALOPERATEREVE"),
			ParentProfit:  RowNumber(row, "PARENTNETPROFIT"),
			BPS:           RowNumber(row, "BPS"),
			TotalShares:   RowNumber(row, "TOTAL_SHARE"),
		}
		item.Name, _ = row["SECURITY_NAME_ABBR"].(string)
		item.OrgType, _ = row["ORG_TYPE"].(string)
		out = append(out, item)
	}
	return out, nil
}
