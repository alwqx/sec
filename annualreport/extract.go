// Package annualreport 提取巨潮 A 股年度报告 PDF 中的「管理层讨论与分析 / 经营情况讨论与分析」及
// 「未来发展展望 / 经营计划」章节，并将管理层披露的下一年度量化经营计划与财报实际结果进行确定性对照。
//
// 所有章节定位、目标数字提取和完成度计算均按固定规则确定性执行，只陈述事实和规则说明，不打分，不给买卖建议。
package annualreport

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/alwqx/sec/provider/cninfo"
)

const (
	// ParserVersion 标记章节提取与经营计划解析规则版本，升级后本地缓存自动失效。
	ParserVersion = "cninfo-annual-v2"

	// Disclaimer 是年报章节提取与经营计划对照的免责声明。
	Disclaimer = "年报章节提取与经营计划对照由年报原文和财务报表数据按固定规则机械生成，只陈述事实，不构成投资建议。"

	// minMDABodyRunes 是章节正文的最小字数，避免仅匹配到目录项或一句交叉引用。
	minMDABodyRunes = 30
	// shortMDAWarnRunes 是在完整多页年报里提示章节偏短的阈值。
	shortMDAWarnRunes = 500
)

var (
	// ErrSection 表示 PDF 可读取，但未能提取出有效的管理层讨论与分析章节。
	ErrSection = errors.New("年报章节提取失败")
	// ErrUnsupported 表示非沪深北 A 股上市公司股票（如港股、美股、指数、基金、债券或 B 股）。
	ErrUnsupported = errors.New("A 股年报管理层讨论与经营计划对照暂只支持沪深北 A 股")
	// ErrNotFound 表示巨潮资讯未找到该证券（或指定报告年度）的年度报告全文 PDF。
	ErrNotFound = errors.New("未找到年度报告全文")
	// ErrInvalidCode 表示输入的证券代码格式不合法。
	ErrInvalidCode = errors.New("无效的证券代码")
)

// Section 是提取出的主章节（如「第三节 管理层讨论与分析」）。
type Section struct {
	Title     string   `json:"title"`
	StartPage int      `json:"start_page"`
	EndPage   int      `json:"end_page"`
	RuneCount int      `json:"rune_count"`
	Headings  []string `json:"headings"`
	Text      string   `json:"text,omitempty"`
}

// Subsection 是主章节下的子章节（如「未来发展展望」「经营计划」）。
type Subsection struct {
	Title     string `json:"title"`
	StartPage int    `json:"start_page"`
	EndPage   int    `json:"end_page"`
	RuneCount int    `json:"rune_count"`
	Text      string `json:"text"`
}

// ExtractedReport 是一份 A 股年报 PDF 的确定性章节提取结果。
type ExtractedReport struct {
	DocumentID string                `json:"document_id"`
	SourceURL  string                `json:"source_url"`
	AsOf       string                `json:"as_of"` // 披露日期（来自巨潮 PDF 路径）
	ReportYear int                   `json:"report_year,omitempty"`
	Title      string                `json:"title,omitempty"`
	PageCount  int                   `json:"page_count"`
	MDA        Section               `json:"mda"`
	Outlook    *Subsection           `json:"outlook"`
	Plan       *Subsection           `json:"plan"`
	Targets    []PlanTarget          `json:"targets"`
	Notes      []string              `json:"notes"`
	Disclaimer string                `json:"disclaimer"`
	Pages      []cninfo.DocumentPage `json:"-"` // 供 AI 摘要按物理 PDF 页码分块与核对数字
}

var (
	// chapterHeadingRe 匹配「第三节 管理层讨论与分析」「第三章 管理层讨论与分析」「第四节 经营情况讨论与分析」等一级章标题。
	chapterHeadingRe = regexp.MustCompile(`^第\s*([一二三四五六七八九十百0-9]+)\s*([节章篇])\s*(.+)$`)
	// dividerSplitRe 识别分隔页标题后面跟的配图说明（全角空格或连续多个空格分隔）。
	dividerSplitRe = regexp.MustCompile(`(?:[\x{3000}\x{2003}]+|\s{3,})`)
	// tocDotsRe 匹配目录行中的引导点线和末尾页码。
	tocDotsRe     = regexp.MustCompile(`(?:\.{3,}|…{2,}|·{3,}|．{3,})`)
	tocPageTailRe = regexp.MustCompile(`(?:\.{2,}|…+|\s{2,})\d{1,4}$`)
	tocTitleRe    = regexp.MustCompile(`^目\s*录$`)

	// 页眉页脚模式：页码（如「21 / 143」「- 15 -」「第 12 页」）及每页顶部的「XXXX年年度报告」。
	pageFractionRe  = regexp.MustCompile(`^(?:\d{1,4}\s*/\s*\d{1,4}|-\s*\d{1,4}\s*-|第\s*\d{1,4}\s*页(?:\s*共\s*\d{1,4}\s*页)?)$`)
	reportBannerRe  = regexp.MustCompile(`(?:19|20)\d{2}\s*年?(?:年度报告|年报)(?:全文)?$`)
	coverYearRe     = regexp.MustCompile(`((?:19|20)\d{2})\s*年?(?:年度报告|年报)`)
	summaryCoverRe  = regexp.MustCompile(`(?:年度报告|年报)摘要`)
	checkboxLineRe  = regexp.MustCompile(`^[√☑✓□☐]\s*适用\s*[√☑✓□☐]\s*不适用$`)
	notApplicableRe = regexp.MustCompile(`^[□☐]\s*适用\s*[√☑✓]\s*不适用$`)

	// MD&A 内的一级小节标题：如「一、经营情况讨论与分析」「十一、公司未来发展的展望」「3.7 未来展望」。
	// 小数编号标题要求点后是 1–2 位小节号且标题以汉字、引号或括号开头，避免把表格中的小数（如「4.70 2,983,031」）误判为小节标题。
	cnTopSubRe  = regexp.MustCompile(`^[一二三四五六七八九十]+、\s*\S`)
	decTopSubRe = regexp.MustCompile(`^(\d+)\.([1-9]\d?)\s+[\p{Han}“"「（(]`)

	// 未来发展展望标题。
	outlookHeadingRe = regexp.MustCompile(`^(?:[一二三四五六七八九十]+、\s*|\d+\.\d+\s+|[（(][一二三四五六七八九十0-9]+[)）]\s*)?(?:公司)?(?:关于)?(?:公司)?(?:未来发展的?(?:讨论与分析|展望)|未来展望|前景展望(?:与应对措施)?|发展展望|经营展望)$`)

	// 下一年度经营计划标题（排除「完成情况」「回顾」等回顾性小节）。
	planHeadingRe = regexp.MustCompile(`^(?:[（(][一二三四五六七八九十0-9]+[)）]\s*|\d+[、.]\s*|\d+\.\d+(?:\.\d+)?\s+|[一二三四五六七八九十]+、\s*)?(?:(?:19|20)\d{2}\s*年(?:度)?)?(?:下一年度|下一年|新年度|年度|公司)?(?:主要)?(?:经营计划(?:或目标|及目标)?|经营目标|发展目标|业务发展计划|工作计划)[:：]?$`)

	// 经营计划之后的同级小节标题（风险、不确定性、资金需求等），用于切出经营计划结尾。
	afterPlanHeadingRe = regexp.MustCompile(`^(?:[（(][一二三四五六七八九十0-9]+[)）]\s*|\d+[、.]\s*|\d+\.\d+(?:\.\d+)?\s+|[一二三四五六七八九十]+、\s*)(?:公司)?(?:可能面对的风险|面临的风险|风险因素|主要风险|风险提示|不确定性因素|因维持当前业务.*资金需求|资金需求|其他)[:：]?$`)

	// 无「第X节」编号时的独立一级章节标题回退。
	standaloneMDARe = regexp.MustCompile(`^(?:[一二三四五六七八九十]+、\s*)?(管理层讨论与分析|经营情况讨论与分析|董事会报告)$`)
	standaloneEndRe = regexp.MustCompile(`^(?:[一二三四五六七八九十]+、\s*)?(公司治理|企业管治(?:报告)?|重要事项|重大事件|重大事项|环境[与和]社会责任|监事会报告|财务报告|财务会计报告|审计报告)$`)
)

type pdfLine struct {
	page    int
	lineIdx int
	text    string
	tocPage bool
}

type chapterMark struct {
	idx     int // 在 lines 中的下标
	ordinal int // 章节序号（如 3 表示第三节/第三章；无序号为 -1）
	title   string
	isMDA   bool
}

// Extract 从已解析的年报 PDF 页面中确定性提取「管理层讨论与分析 / 经营情况讨论与分析」章节、
// 「未来发展展望」与「经营计划」子章节，并抽取下一年度量化经营目标。
// reportYear 未知（如直接传 PDF 链接）时传 0，由封面或页眉自动识别。
func Extract(doc *cninfo.Document, reportYear int, title string) (*ExtractedReport, error) {
	if doc == nil || len(doc.Pages) == 0 {
		return nil, fmt.Errorf("%w：PDF 没有可读取的页面", ErrSection)
	}
	if reportYear <= 0 {
		reportYear = inferReportYear(doc.Pages, title)
	}
	tocPages := detectTOCPages(doc.Pages)
	var lines []pdfLine
	for _, p := range doc.Pages {
		for li, raw := range strings.Split(p.Text, "\n") {
			trimmed := strings.TrimSpace(raw)
			if trimmed == "" {
				continue
			}
			lines = append(lines, pdfLine{
				page:    p.Number,
				lineIdx: li,
				text:    trimmed,
				tocPage: tocPages[p.Number],
			})
		}
	}
	if len(lines) == 0 {
		return nil, fmt.Errorf("%w：PDF 未提取到有效文本行", ErrSection)
	}

	startIdx, endIdx, secTitle, secOrd, err := locateMDASpan(doc.Pages, lines)
	if err != nil {
		return nil, err
	}

	mdaPages, cleanLines := buildMDAPages(lines, startIdx, endIdx, secTitle)
	if len(mdaPages) == 0 || len(cleanLines) == 0 {
		return nil, fmt.Errorf("%w：定位到章节标题“%s”，但未提取到正文内容", ErrSection, secTitle)
	}

	var bodyBuilder strings.Builder
	for i, l := range cleanLines {
		if i > 0 {
			bodyBuilder.WriteByte('\n')
		}
		bodyBuilder.WriteString(l.text)
	}
	bodyText := bodyBuilder.String()
	bodyRunes := utf8.RuneCountInString(bodyText)
	if bodyRunes < minMDABodyRunes {
		return nil, fmt.Errorf("%w：定位到章节标题“%s”，但章节正文过短（仅 %d 字），可能仅为目录或引用说明", ErrSection, secTitle, bodyRunes)
	}

	notes := []string{}
	if len(doc.Pages) > 20 && bodyRunes < shortMDAWarnRunes {
		notes = append(notes, fmt.Sprintf("提取到的章节“%s”仅 %d 字，可能不完整，请核对 PDF 原文。", secTitle, bodyRunes))
	}

	startPage := mdaPages[0].Number
	endPage := mdaPages[len(mdaPages)-1].Number
	var failedInMDA []string
	for _, fp := range doc.FailedPages {
		if fp >= startPage && fp <= endPage {
			failedInMDA = append(failedInMDA, strconv.Itoa(fp))
		}
	}
	if len(failedInMDA) > 0 {
		notes = append(notes, fmt.Sprintf("PDF 第 %s 页对象流解析失败，提取章节缺少对应页文本。", strings.Join(failedInMDA, "、")))
	}

	headings := collectMDAHeadings(cleanLines, secOrd)
	outlook, outlookStart, outlookEnd := locateOutlook(cleanLines, secOrd)
	if outlook == nil {
		notes = append(notes, "管理层讨论与分析中未单独检出“未来发展展望”子标题。")
	}

	plan, planNotApplicable := locatePlan(cleanLines, outlookStart, outlookEnd)
	if planNotApplicable {
		notes = append(notes, "年报中“经营计划”小节标注为“不适用”。")
	}

	var targets []PlanTarget
	switch {
	case plan != nil:
		targets = ParsePlanTargets(plan.Text, reportYear)
	case outlook != nil && !planNotApplicable:
		notes = append(notes, "未单独检出“经营计划”子标题，已从“未来发展展望”小节检索下一年度经营目标。")
		targets = ParsePlanTargets(outlook.Text, reportYear)
	}
	if targets == nil {
		targets = []PlanTarget{}
	}

	return &ExtractedReport{
		DocumentID: doc.ID,
		SourceURL:  doc.URL,
		AsOf:       doc.AsOf,
		ReportYear: reportYear,
		Title:      title,
		PageCount:  len(doc.Pages),
		MDA: Section{
			Title:     secTitle,
			StartPage: startPage,
			EndPage:   endPage,
			RuneCount: bodyRunes,
			Headings:  headings,
			Text:      bodyText,
		},
		Outlook:    outlook,
		Plan:       plan,
		Targets:    targets,
		Notes:      notes,
		Disclaimer: Disclaimer,
		Pages:      mdaPages,
	}, nil
}

func inferReportYear(pages []cninfo.DocumentPage, title string) int {
	if y, ok := cninfo.AnnualReportYear(title); ok {
		return y
	}
	if m := coverYearRe.FindStringSubmatch(title); len(m) >= 2 {
		if y, err := strconv.Atoi(m[1]); err == nil {
			return y
		}
	}
	limit := min(4, len(pages))
	for i := 0; i < limit; i++ {
		if m := coverYearRe.FindStringSubmatch(pages[i].Text); len(m) >= 2 {
			if y, err := strconv.Atoi(m[1]); err == nil {
				return y
			}
		}
	}
	return 0
}

// detectTOCPages 识别目录页：包含独立「目录」标题，或同页有至少 3 条带点线页码的目录项。
func detectTOCPages(pages []cninfo.DocumentPage) map[int]bool {
	toc := map[int]bool{}
	limit := min(12, len(pages))
	for i := 0; i < limit; i++ {
		p := pages[i]
		dotLines := 0
		hasTOCHeader := false
		for _, raw := range strings.Split(p.Text, "\n") {
			line := strings.TrimSpace(raw)
			if line == "" {
				continue
			}
			if tocTitleRe.MatchString(line) {
				hasTOCHeader = true
			}
			if tocDotsRe.MatchString(line) || (strings.HasPrefix(line, "第") && tocPageTailRe.MatchString(line)) {
				dotLines++
			}
		}
		if hasTOCHeader || dotLines >= 3 {
			toc[p.Number] = true
		}
	}
	return toc
}

func locateMDASpan(pages []cninfo.DocumentPage, lines []pdfLine) (startIdx, endIdx int, title string, ordinal int, err error) {
	marks := findChapterMarks(lines)
	bestRunes := -1
	bestStart, bestEnd := -1, -1
	bestTitle := ""
	bestOrd := 0

	// 前缀字数和，O(1) 计算任意区间正文长度。
	prefix := make([]int, len(lines)+1)
	for i, l := range lines {
		prefix[i+1] = prefix[i] + utf8.RuneCountInString(l.text)
	}

	for i, m := range marks {
		if !m.isMDA {
			continue
		}
		// 跳过同一章连续重复的页眉（如平安银行每页顶部的「第三章 管理层讨论与分析」）：
		// 如果前一个章节标记也是同一章序号且同为 MD&A，这一条只是页眉，起点已经在前面算过。
		if i > 0 && marks[i-1].isMDA && m.ordinal > 0 && marks[i-1].ordinal == m.ordinal {
			continue
		}
		end := len(lines)
		for j := i + 1; j < len(marks); j++ {
			// 同一章节序号的重复页眉不结束本章；遇到不同章节才结束。
			if m.ordinal > 0 && marks[j].ordinal == m.ordinal {
				continue
			}
			if m.ordinal < 0 && marks[j].title == m.title {
				continue
			}
			end = marks[j].idx
			break
		}
		spanRunes := prefix[end] - prefix[m.idx+1]
		if spanRunes > bestRunes {
			bestRunes = spanRunes
			bestStart, bestEnd = m.idx, end
			bestTitle = m.title
			bestOrd = m.ordinal
		}
	}

	if bestStart >= 0 {
		return bestStart, bestEnd, bestTitle, bestOrd, nil
	}

	// 检查是否为年报摘要 PDF 或内嵌中文字体缺少 Unicode 映射，给出针对性原因。
	for i := 0; i < min(3, len(pages)); i++ {
		if summaryCoverRe.MatchString(pages[i].Text) {
			return 0, 0, "", 0, fmt.Errorf("%w：该文件为年度报告摘要，不含完整的“管理层讨论与分析”章节，请使用年度报告全文 PDF", ErrSection)
		}
	}
	hanCount, nonSpaceCount := 0, 0
	for _, l := range lines {
		for _, r := range l.text {
			if !unicode.IsSpace(r) {
				nonSpaceCount++
			}
			if r >= 0x4e00 && r <= 0x9fff {
				hanCount++
			}
		}
	}
	if hanCount < 100 || (nonSpaceCount >= 2000 && hanCount*20 < nonSpaceCount) {
		return 0, 0, "", 0, fmt.Errorf("%w：PDF 未提取到有效中文文本（共 %d 页仅检出 %d 个汉字，可能是扫描件或内嵌中文字体缺少 Unicode 映射）", ErrSection, len(pages), hanCount)
	}
	return 0, 0, "", 0, fmt.Errorf("%w：未在年报 PDF 中定位到“管理层讨论与分析 / 经营情况讨论与分析”章节（可能版式特殊或章节标题为图片）", ErrSection)
}

func findChapterMarks(lines []pdfLine) []chapterMark {
	var marks []chapterMark
	for i, l := range lines {
		if l.tocPage {
			continue
		}
		mark, ok := parseChapterHeading(l.text)
		if !ok {
			continue
		}
		mark.idx = i
		marks = append(marks, mark)
	}
	if slices.ContainsFunc(marks, func(m chapterMark) bool { return m.isMDA }) {
		return marks
	}
	// 回退：无「第X节/章」编号的年报版式，按独立成行的「管理层讨论与分析」和下一大章标题定位。
	marks = nil
	for i, l := range lines {
		if l.tocPage || tocDotsRe.MatchString(l.text) || tocPageTailRe.MatchString(l.text) {
			continue
		}
		compact := strings.Join(strings.Fields(l.text), " ")
		if standaloneMDARe.MatchString(compact) {
			marks = append(marks, chapterMark{idx: i, ordinal: -1, title: compact, isMDA: true})
		} else if standaloneEndRe.MatchString(compact) {
			marks = append(marks, chapterMark{idx: i, ordinal: -2, title: compact, isMDA: false})
		}
	}
	return marks
}

func parseChapterHeading(text string) (chapterMark, bool) {
	if tocDotsRe.MatchString(text) || tocPageTailRe.MatchString(text) {
		return chapterMark{}, false
	}
	for _, skip := range []string{"详见", "参见", "请见", "载于", "见本报告"} {
		if strings.Contains(text, skip) {
			return chapterMark{}, false
		}
	}
	m := chapterHeadingRe.FindStringSubmatch(text)
	if m == nil {
		return chapterMark{}, false
	}
	ord := parseChineseOrdinal(m[1])
	if ord <= 0 || ord > 30 {
		return chapterMark{}, false
	}
	unit := m[2]
	rest := strings.TrimSpace(m[3])
	// 分隔页常在同一行后面附项目照片图注（如「第三节管理层讨论与分析  渝湘复线高速公路...」）。
	if parts := dividerSplitRe.Split(rest, 2); len(parts) > 1 && utf8.RuneCountInString(strings.TrimSpace(parts[0])) >= 2 {
		rest = strings.TrimSpace(parts[0])
	}
	// 排除正文句子（如「第三节所述的会计政策...。」）。
	if rest == "" || utf8.RuneCountInString(rest) > 26 || strings.ContainsAny(rest, "。！？；：") {
		return chapterMark{}, false
	}
	noSpace := strings.Join(strings.Fields(rest), "")
	isMDA := strings.Contains(noSpace, "管理层讨论与分析") ||
		strings.Contains(noSpace, "经营情况讨论与分析") ||
		noSpace == "董事会报告"
	// 非 MD&A 章节标题用于确定结束边界，校验它像真正的章标题而非表格内编号（如「第三节项目」）。
	if !isMDA && !looksLikeReportChapter(noSpace) {
		return chapterMark{}, false
	}
	title := fmt.Sprintf("第%s%s %s", m[1], unit, rest)
	return chapterMark{ordinal: ord, title: title, isMDA: isMDA}, true
}

func looksLikeReportChapter(noSpace string) bool {
	for _, kw := range []string{
		"重要提示", "释义", "公司简介", "公司概况", "会计数据", "财务指标", "业务概要",
		"公司治理", "企业管治", "环境", "社会责任", "重要事项", "重大事件", "重大事项",
		"股份变动", "普通股", "股东情况", "优先股", "债券", "融资与利润分配",
		"董事", "监事", "高级管理人员", "行业信息", "内部控制", "财务报告", "财务会计报告", "备查文件",
	} {
		if strings.Contains(noSpace, kw) {
			return true
		}
	}
	return false
}

func parseChineseOrdinal(s string) int {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	digits := map[rune]int{'一': 1, '二': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}
	runes := []rune(s)
	switch len(runes) {
	case 1:
		if runes[0] == '十' {
			return 10
		}
		return digits[runes[0]]
	case 2:
		if runes[0] == '十' {
			return 10 + digits[runes[1]]
		}
		if runes[1] == '十' {
			return digits[runes[0]] * 10
		}
	case 3:
		if runes[1] == '十' {
			return digits[runes[0]]*10 + digits[runes[2]]
		}
	}
	return 0
}

// buildMDAPages 生成保留物理页码的 MD&A 页面切片，并清理每页重复页眉页脚。
func buildMDAPages(lines []pdfLine, startIdx, endIdx int, secTitle string) ([]cninfo.DocumentPage, []pdfLine) {
	if startIdx < 0 || startIdx >= endIdx || endIdx > len(lines) {
		return nil, nil
	}
	slice := lines[startIdx:endIdx]
	firstPage := slice[0].page
	compactSecTitle := strings.Join(strings.Fields(secTitle), "")

	// 统计出现在多页首行/末行的年报横幅页眉（如「贵州茅台酒股份有限公司2024年年度报告」）。
	edgeCounts := map[string]int{}
	byPage := map[int][]pdfLine{}
	var pageOrder []int
	for _, l := range slice {
		if _, exists := byPage[l.page]; !exists {
			pageOrder = append(pageOrder, l.page)
		}
		byPage[l.page] = append(byPage[l.page], l)
	}
	for _, pNum := range pageOrder {
		pLines := byPage[pNum]
		if len(pLines) > 0 {
			edgeCounts[pLines[0].text]++
		}
		if len(pLines) > 1 {
			edgeCounts[pLines[len(pLines)-1].text]++
		}
	}

	isHeaderFooter := func(l pdfLine, isEdge, isFirstLineOfChapter bool) bool {
		if isFirstLineOfChapter {
			return false
		}
		if pageFractionRe.MatchString(l.text) {
			return true
		}
		compact := strings.Join(strings.Fields(l.text), "")
		if l.page > firstPage && compact == compactSecTitle {
			return true
		}
		if isEdge && reportBannerRe.MatchString(compact) && (edgeCounts[l.text] >= 2 || utf8.RuneCountInString(compact) <= 32) {
			return true
		}
		return false
	}

	var outPages []cninfo.DocumentPage
	var cleanLines []pdfLine

	firstChapterLineSeen := false
	for _, pNum := range pageOrder {
		pLines := byPage[pNum]
		var kept []string
		for idx, l := range pLines {
			isFirst := !firstChapterLineSeen
			firstChapterLineSeen = true
			isEdge := idx <= 1 || idx >= len(pLines)-2
			if isHeaderFooter(l, isEdge, isFirst) {
				continue
			}
			kept = append(kept, l.text)
			cleanLines = append(cleanLines, l)
		}
		if len(kept) == 0 {
			continue
		}
		outPages = append(outPages, cninfo.DocumentPage{
			Number: pNum,
			Text:   strings.Join(kept, "\n"),
		})
	}
	return outPages, cleanLines
}

func collectMDAHeadings(lines []pdfLine, secOrd int) []string {
	headings := []string{}
	for idx, l := range lines {
		if idx == 0 {
			continue // 第一行是主章节标题本身
		}
		if isTopMDASubheading(l.text, secOrd) {
			headings = append(headings, l.text)
		}
	}
	return headings
}

func isTopMDASubheading(text string, secOrd int) bool {
	if utf8.RuneCountInString(text) > 42 || strings.ContainsAny(text, "。！？") {
		return false
	}
	if cnTopSubRe.MatchString(text) {
		return true
	}
	if m := decTopSubRe.FindStringSubmatch(text); m != nil {
		if secOrd <= 0 {
			return true
		}
		n, err := strconv.Atoi(m[1])
		return err == nil && n == secOrd
	}
	return false
}

func locateOutlook(lines []pdfLine, secOrd int) (*Subsection, int, int) {
	start := -1
	title := ""
	for i, l := range lines {
		if i == 0 || utf8.RuneCountInString(l.text) > 45 || strings.ContainsAny(l.text, "。！？") {
			continue
		}
		if strings.Contains(l.text, "详见") || strings.Contains(l.text, "参见") {
			continue
		}
		compact := strings.TrimSpace(l.text)
		if outlookHeadingRe.MatchString(compact) {
			start = i
			title = compact
			break
		}
	}
	if start < 0 {
		return nil, -1, -1
	}
	end := len(lines)
	for j := start + 1; j < len(lines); j++ {
		if isTopMDASubheading(lines[j].text, secOrd) && !outlookHeadingRe.MatchString(lines[j].text) {
			end = j
			break
		}
	}
	sub := buildSubsection(lines[start:end], title)
	return sub, start, end
}

func locatePlan(lines []pdfLine, outlookStart, outlookEnd int) (*Subsection, bool) {
	searchStart, searchEnd := outlookStart+1, outlookEnd
	if outlookStart < 0 {
		// 没有单独的「未来发展展望」大标题时，只在 MD&A 后半部分查找，避免误中北交所前半部分的「经营情况回顾 -> 经营计划」。
		searchStart = len(lines) / 2
		searchEnd = len(lines)
	}
	planStart := -1
	planTitle := ""
	for i := max(1, searchStart); i < searchEnd && i < len(lines); i++ {
		t := strings.TrimSpace(lines[i].text)
		if utf8.RuneCountInString(t) > 38 || strings.ContainsAny(t, "。！？，") {
			continue
		}
		if isRetrospectivePlanHeading(t) {
			continue
		}
		if planHeadingRe.MatchString(t) {
			planStart = i
			planTitle = t
			break
		}
	}
	if planStart < 0 {
		return nil, false
	}

	planEnd := searchEnd
	for j := planStart + 1; j < searchEnd; j++ {
		t := strings.TrimSpace(lines[j].text)
		if utf8.RuneCountInString(t) <= 42 && !strings.ContainsAny(t, "。！？") && afterPlanHeadingRe.MatchString(t) {
			planEnd = j
			break
		}
	}

	var bodyLines []pdfLine
	for j := planStart + 1; j < planEnd; j++ {
		t := strings.TrimSpace(lines[j].text)
		if notApplicableRe.MatchString(t) {
			return nil, true
		}
		if checkboxLineRe.MatchString(t) {
			continue
		}
		bodyLines = append(bodyLines, lines[j])
	}
	if len(bodyLines) == 0 {
		return nil, false
	}
	all := append([]pdfLine{lines[planStart]}, bodyLines...)
	return buildSubsection(all, planTitle), false
}

func isRetrospectivePlanHeading(title string) bool {
	for _, kw := range []string{"完成情况", "执行情况", "达成情况", "回顾", "审议", "考核"} {
		if strings.Contains(title, kw) {
			return true
		}
	}
	return false
}

func buildSubsection(slice []pdfLine, title string) *Subsection {
	if len(slice) == 0 {
		return nil
	}
	var b strings.Builder
	for i, l := range slice {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(l.text)
	}
	text := b.String()
	return &Subsection{
		Title:     title,
		StartPage: slice[0].page,
		EndPage:   slice[len(slice)-1].page,
		RuneCount: utf8.RuneCountInString(text),
		Text:      text,
	}
}
