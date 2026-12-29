package eastmoney

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/alwqx/sec/utils"
)

var (
	// fundHoldingsURL 是天天基金网页的基金持仓明细接口（type=jjcc），必须带 Referer，否则上游返回 404。
	fundHoldingsURL     = "https://fundf10.eastmoney.com/FundArchivesDatas.aspx"
	fundHoldingsReferer = "https://fundf10.eastmoney.com/"
)

const (
	fundHoldingsTopLine  = 10
	fundHoldingsFullLine = 5000
)

var reportDateRe = regexp.MustCompile(`\d{4}-\d{2}-\d{2}`)

// FundHolding 是天天基金股票持仓明细表的一条记录。
type FundHolding struct {
	Code   string  // 股票代码（如 600519）
	Name   string  // 股票简称
	Weight float64 // 占基金净值比例（%，如 3.56 表示 3.56%）
	Star   bool    // 序号带 *，表示来自上市公司十大流通股东披露而非基金重仓披露
}

// FundHoldingsReport 是基金某一个报告期的股票持仓明细。
type FundHoldingsReport struct {
	Code       string        // 6 位基金代码
	ReportDate string        // 报告期截止日，YYYY-MM-DD（如 2026-06-30）
	Full       bool          // true 表示半年报/年报全部持仓，false 表示季报前十大持仓
	Holdings   []FundHolding // 不含 * 补充项的股票持仓列表
}

type holdingsSection struct {
	reportDate string
	hasMore    bool
	holdings   []FundHolding
}

type holdingsPage struct {
	sections []holdingsSection
	years    []int
	curYear  int
}

// GetFundHoldings 查询基金最新可用的股票持仓明细，code 是 6 位基金代码。
// 优先返回最新一期已披露全部持仓的半年报（06-30）或年报（12-31）：
//   - 若最新报告期本身是 06-30 或 12-31，拉取该期全部持仓；
//   - 若最新报告期是季报（03-31 或 09-30，仅披露前十大），优先取上一季度已发布的半年报/年报全部持仓
//     （指数一般半年调样一次，完整持仓覆盖率通常 95%–100%，避免宽基 ETF 仅用 5%–25% 前十大权重失真）；
//   - 新成立基金尚无半年报/年报全部持仓时，退回最新一期季报前十大持仓。
//
// 基金没有任何股票持仓记录（如债券型、商品型、货币型或刚成立的基金）时返回 nil, nil。
func GetFundHoldings(ctx context.Context, code string) (*FundHoldingsReport, error) {
	code = strings.TrimSpace(code)
	page, err := fetchHoldingsPage(ctx, code, fundHoldingsTopLine, 0, 0)
	if err != nil {
		return nil, err
	}
	if len(page.sections) == 0 && len(page.years) > 0 && page.years[0] != page.curYear {
		page, err = fetchHoldingsPage(ctx, code, fundHoldingsTopLine, page.years[0], 0)
		if err != nil {
			return nil, err
		}
	}
	if len(page.sections) == 0 {
		return nil, nil
	}

	latest := page.sections[0]
	if isFullReportDate(latest.reportDate) {
		if sec, ok := expandFullSection(ctx, code, latest); ok {
			return buildHoldingsReport(code, sec, true), nil
		}
		// 处于二季报/四季报前十大已披露、但半年报/年报全部持仓尚未发布的窗口期时，保留当期前十大并明确标为非全量。
		return buildHoldingsReport(code, latest, false), nil
	}

	// 最新报告期是 03-31 或 09-30（季报前十大）：尝试取紧邻的前一期半年报或年报全部持仓。
	if candYear, candMonth, candDate, ok := prevFullReportTarget(latest.reportDate); ok && hasFullCandidate(page, candYear, candDate) {
		fullPage, err := fetchHoldingsPage(ctx, code, fundHoldingsFullLine, candYear, candMonth)
		if err == nil {
			if sec, found := findSectionByDate(fullPage.sections, candDate); found && isPublishedFullReport(sec) {
				return buildHoldingsReport(code, sec, true), nil
			}
		}
	}

	return buildHoldingsReport(code, latest, false), nil
}

func expandFullSection(ctx context.Context, code string, sec holdingsSection) (holdingsSection, bool) {
	if !sec.hasMore {
		return sec, isPublishedFullReport(sec)
	}
	year, month, ok := parseYearMonth(sec.reportDate)
	if !ok {
		return holdingsSection{}, false
	}
	fullPage, err := fetchHoldingsPage(ctx, code, fundHoldingsFullLine, year, month)
	if err != nil {
		return holdingsSection{}, false
	}
	expanded, found := findSectionByDate(fullPage.sections, sec.reportDate)
	if !found || !isPublishedFullReport(expanded) {
		return holdingsSection{}, false
	}
	return expanded, true
}

func buildHoldingsReport(code string, sec holdingsSection, full bool) *FundHoldingsReport {
	out := make([]FundHolding, 0, len(sec.holdings))
	for _, h := range sec.holdings {
		if h.Star {
			continue
		}
		out = append(out, h)
	}
	if len(out) == 0 {
		return nil
	}
	return &FundHoldingsReport{
		Code:       code,
		ReportDate: sec.reportDate,
		Full:       full,
		Holdings:   out,
	}
}

func isFullReportDate(date string) bool {
	return strings.HasSuffix(date, "-06-30") || strings.HasSuffix(date, "-12-31")
}

func parseYearMonth(date string) (year, month int, ok bool) {
	parts := strings.Split(date, "-")
	if len(parts) != 3 {
		return 0, 0, false
	}
	y, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return y, m, true
}

func prevFullReportTarget(date string) (year, month int, targetDate string, ok bool) {
	y, m, ok := parseYearMonth(date)
	if !ok {
		return 0, 0, "", false
	}
	switch m {
	case 9:
		return y, 6, fmt.Sprintf("%04d-06-30", y), true
	case 3:
		return y - 1, 12, fmt.Sprintf("%04d-12-31", y-1), true
	default:
		return 0, 0, "", false
	}
}

func hasFullCandidate(page holdingsPage, year int, date string) bool {
	if _, found := findSectionByDate(page.sections, date); found {
		return true
	}
	// 当前年度页面已包含本年全部已披露报告期，未出现目标日期说明本年没有该期报告，避免多余请求。
	if year == page.curYear {
		return false
	}
	for _, y := range page.years {
		if y == year {
			return true
		}
	}
	return false
}

func findSectionByDate(sections []holdingsSection, date string) (holdingsSection, bool) {
	for _, s := range sections {
		if s.reportDate == date {
			return s, true
		}
	}
	return holdingsSection{}, false
}

func hasStarHoldings(holdings []FundHolding) bool {
	for _, h := range holdings {
		if h.Star {
			return true
		}
	}
	return false
}

func nonStarPositiveCount(holdings []FundHolding) int {
	n := 0
	for _, h := range holdings {
		if !h.Star && h.Weight > 0 {
			n++
		}
	}
	return n
}

func nonStarWeightSum(holdings []FundHolding) float64 {
	sum := 0.0
	for _, h := range holdings {
		if !h.Star && h.Weight > 0 {
			sum += h.Weight
		}
	}
	return sum
}

// isPublishedFullReport 判断展开后的 06-30 / 12-31 持仓是否已是完整半年报/年报：
//   - 完整半年报/年报不含 * 号补充行；
//   - 正权重持仓超过 10 只直接视为全部持仓；
//   - 若持仓不足或等于 10 只（极少数高集中度基金或尚未发布全文的 Q2/Q4 前十大窗口期），
//     仅在无折叠链接且非星标持仓总权重达到 80% 以上时才视为全部持仓，避免把窗口期前十大误标为全量。
func isPublishedFullReport(sec holdingsSection) bool {
	if hasStarHoldings(sec.holdings) {
		return false
	}
	pos := nonStarPositiveCount(sec.holdings)
	if pos > 10 {
		return true
	}
	return !sec.hasMore && pos > 0 && nonStarWeightSum(sec.holdings) >= 80.0
}

func fetchHoldingsPage(ctx context.Context, code string, topLine, year, month int) (holdingsPage, error) {
	params := url.Values{}
	params.Set("type", "jjcc")
	params.Set("code", code)
	params.Set("topline", strconv.Itoa(topLine))
	if year > 0 {
		params.Set("year", strconv.Itoa(year))
	} else {
		params.Set("year", "")
	}
	if month > 0 {
		params.Set("month", strconv.Itoa(month))
	} else {
		params.Set("month", "")
	}
	headers := http.Header{}
	headers.Set("Referer", fundHoldingsReferer)
	resp, err := utils.MakeRequest(ctx, http.MethodGet, fundHoldingsURL+"?"+params.Encode(), headers, nil, 0)
	if err != nil {
		return holdingsPage{}, err
	}
	defer resp.Body.Close()
	if err := utils.CheckStatus(resp); err != nil {
		return holdingsPage{}, err
	}
	body, err := utils.ReadBody(resp.Body, 0)
	if err != nil {
		return holdingsPage{}, err
	}
	return parseHoldingsPage(body)
}

// parseHoldingsPage 解析 var apidata={ content:"...",arryear:[...],curyear:...}; 响应。
func parseHoldingsPage(body []byte) (holdingsPage, error) {
	text := string(body)
	contentStart := strings.Index(text, `content:"`)
	if contentStart < 0 {
		return holdingsPage{}, fmt.Errorf("unexpected fund holdings response")
	}
	contentStart += len(`content:"`)
	arrMarker := `",arryear:[`
	arrIdx := strings.LastIndex(text, arrMarker)
	if arrIdx < contentStart {
		return holdingsPage{}, fmt.Errorf("unexpected fund holdings metadata")
	}
	htmlContent := text[contentStart:arrIdx]
	meta := text[arrIdx+len(arrMarker):]

	var page holdingsPage
	if endArr := strings.Index(meta, "]"); endArr >= 0 {
		for _, part := range strings.Split(meta[:endArr], ",") {
			if y, err := strconv.Atoi(strings.TrimSpace(part)); err == nil && y > 0 {
				page.years = append(page.years, y)
			}
		}
		rest := meta[endArr:]
		if curIdx := strings.Index(rest, "curyear:"); curIdx >= 0 {
			num := strings.TrimSpace(rest[curIdx+len("curyear:"):])
			num = strings.TrimRight(num, "}; \t\r\n")
			if y, err := strconv.Atoi(num); err == nil {
				page.curYear = y
			}
		}
	}

	if strings.TrimSpace(htmlContent) == "" {
		return page, nil
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader([]byte(htmlContent)))
	if err != nil {
		return holdingsPage{}, fmt.Errorf("parse fund holdings html: %w", err)
	}
	doc.Find("div.boxitem").Each(func(_ int, box *goquery.Selection) {
		sec := parseHoldingsSection(box)
		if sec.reportDate != "" && len(sec.holdings) > 0 {
			page.sections = append(page.sections, sec)
		}
	})
	return page, nil
}

func parseHoldingsSection(box *goquery.Selection) holdingsSection {
	var sec holdingsSection
	headerText := collapse(box.Find("h4").First().Text())
	sec.reportDate = reportDateRe.FindString(headerText)
	if rawHTML, err := box.Html(); err == nil {
		sec.hasMore = strings.Contains(rawHTML, "LoadMore(") || strings.Contains(rawHTML, "显示全部持仓明细")
	}

	table := box.Find("table").First()
	if table.Length() == 0 {
		return sec
	}
	seqIdx, codeIdx, nameIdx, weightIdx := -1, -1, -1, -1
	table.Find("thead th").Each(func(i int, th *goquery.Selection) {
		label := collapse(th.Text())
		switch {
		case strings.Contains(label, "序号"):
			seqIdx = i
		case strings.Contains(label, "股票代码"):
			codeIdx = i
		case strings.Contains(label, "股票名称"):
			nameIdx = i
		case strings.Contains(label, "占净值"):
			weightIdx = i
		}
	})
	if codeIdx < 0 || weightIdx < 0 {
		return sec
	}

	table.Find("tbody tr").Each(func(_ int, tr *goquery.Selection) {
		cells := tr.Find("td")
		if cells.Length() <= codeIdx || cells.Length() <= weightIdx {
			return
		}
		code := strings.TrimSpace(cells.Eq(codeIdx).Text())
		if code == "" {
			return
		}
		weightText := strings.TrimSuffix(strings.TrimSpace(cells.Eq(weightIdx).Text()), "%")
		weight, err := strconv.ParseFloat(strings.TrimSpace(weightText), 64)
		if err != nil {
			return
		}
		name := ""
		if nameIdx >= 0 && cells.Length() > nameIdx {
			name = strings.TrimSpace(cells.Eq(nameIdx).Text())
		}
		star := false
		if seqIdx >= 0 && cells.Length() > seqIdx {
			star = strings.Contains(cells.Eq(seqIdx).Text(), "*")
		}
		sec.holdings = append(sec.holdings, FundHolding{
			Code:   code,
			Name:   name,
			Weight: weight,
			Star:   star,
		})
	})
	return sec
}
