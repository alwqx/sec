package cninfo

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// annualFullTitle 匹配年报全文标题末尾的年份与「年度报告 / 年报」。
var annualFullTitle = regexp.MustCompile(`((?:19|20)\d{2})年?(?:年度报告|年报)(?:全文)?$`)

// AnnualReportFiling 是巨潮上一份 A 股年度报告全文公告。
type AnnualReportFiling struct {
	ID     string `json:"id"`
	Code   string `json:"code"`
	Name   string `json:"name"`
	Title  string `json:"title"`
	Date   string `json:"date"`
	Year   int    `json:"year"`
	SizeKB int64  `json:"size_kb,omitempty"`
	URL    string `json:"url"`
}

// AnnualReportYear 判断公告标题是否为中文年度报告全文，并返回报告年度（如 2025）。
// 摘要、英文版、已取消、半年度/季度报告、更正公告或修订说明等非年报全文返回 (0, false)；
// 修订后的年报全文（如「2022年年度报告（修订）」「2024年年度报告（更新后）」）保留识别。
func AnnualReportYear(title string) (int, bool) {
	cleaned := CleanTitle(title)
	if cleaned == "" {
		return 0, false
	}
	lower := strings.ToLower(cleaned)
	for _, skip := range []string{
		"摘要", "英文", "english", "已取消", "取消",
		"半年度", "半年报", "中期报告", "第一季度", "一季度", "一季报", "第三季度", "三季度", "三季报",
		"更正公告", "补充公告", "提示性公告", "说明公告", "修订说明", "延期", "审核意见", "审计报告",
	} {
		if strings.Contains(lower, skip) {
			return 0, false
		}
	}
	// 去掉末尾括号里的版本标记（如「（更新后）」「（修订版）」「（全文）」），再匹配「YYYY年年度报告」。
	base := strings.TrimSpace(titleQualifiers.ReplaceAllString(cleaned, ""))
	compact := strings.Join(strings.Fields(base), "")
	// 「关于2024年年度报告」这类不完整标题不是年报正文。
	if strings.HasPrefix(compact, "关于") {
		return 0, false
	}
	m := annualFullTitle.FindStringSubmatch(compact)
	if len(m) < 2 {
		return 0, false
	}
	year, err := strconv.Atoi(m[1])
	if err != nil || year < 1990 || year > 2100 {
		return 0, false
	}
	return year, true
}

// QueryAnnualReports 查询指定 A 股（stockParam 为 "代码,orgId"）的历年年度报告全文，
// 同一报告年度存在更新/修订全文时取披露时间最新的一份，按报告年度降序返回。
func QueryAnnualReports(ctx context.Context, stockParam string, maxPages int) ([]AnnualReportFiling, error) {
	if maxPages <= 0 {
		maxPages = 3
	}
	byYear := map[int]AnnualReportFiling{}
	for page := 1; page <= maxPages; page++ {
		resp, err := QueryAnnouncements(ctx, &QueryRequest{
			StockCode: stockParam,
			Category:  CategoryAnnual,
			PageNum:   page,
			PageSize:  30,
		})
		if err != nil {
			return nil, err
		}
		if resp == nil || len(resp.Data) == 0 {
			break
		}
		for _, a := range resp.Data {
			if a == nil || a.ExistFlag != 0 || a.InvalidationFlag != 0 {
				continue
			}
			year, ok := AnnualReportYear(a.Title)
			if !ok {
				continue
			}
			link := AnnouncementURL(a)
			doc, err := DocumentURL(link)
			if err != nil {
				continue
			}
			filing := AnnualReportFiling{
				ID:     doc.ID,
				Code:   a.SecCode,
				Name:   CleanTitle(a.SecName),
				Title:  CleanTitle(a.Title),
				Date:   a.DateText(),
				Year:   year,
				SizeKB: a.AdjunctSize,
				URL:    doc.URL,
			}
			// 巨潮按披露时间从新到旧返回；同一年份保留最新一份全文（含更新后/修订版全文）。
			if prev, exists := byYear[year]; !exists || filing.Date > prev.Date {
				byYear[year] = filing
			}
		}
		if !resp.HasMore && page >= resp.TotalPages {
			break
		}
	}
	out := make([]AnnualReportFiling, 0, len(byYear))
	for _, f := range byYear {
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b AnnualReportFiling) int { return b.Year - a.Year })
	return out, nil
}
