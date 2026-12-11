package llm

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/alwqx/sec/annualreport"
	"github.com/alwqx/sec/provider/cninfo"
)

//go:embed prompts/annual_report_summary.md
var annualReportPrompt string

const (
	// AnnualReportPromptVersion 标记 A 股年报管理层讨论摘要的提示词版本。
	AnnualReportPromptVersion = "cninfo-annual-mda-summary-v1"

	// annualReportChunkRunes 是每块发给模型的中文字符数上限（约 1.4 万 token），典型年报 MD&A 1–3 块即可完成。
	annualReportChunkRunes = 24000
	// maxAnnualMDARunes 是参与摘要的 MD&A 总字数上限；超出时保留前部经营回顾与尾部未来展望/经营计划并注明。
	maxAnnualMDARunes     = 120000
	annualMDAHeadBudget   = 85000
	annualSectionMaxRunes = 600
)

// ErrAnnualReportSummary 表示年报管理层讨论摘要生成失败。
var ErrAnnualReportSummary = errors.New("年报管理层讨论摘要生成失败")

var annualReportPromptHash = promptHash(AnnualReportPromptVersion+"\x00"+annualreport.ParserVersion, annualReportPrompt)

// AnnualReportSummary 是一份 A 股年度报告「管理层讨论与分析」章节的 AI 摘要结果。
type AnnualReportSummary struct {
	DocumentID    string           `json:"document_id"`
	SourceURL     string           `json:"source_url"`
	AsOf          string           `json:"as_of"`
	ReportYear    int              `json:"report_year,omitempty"`
	PageCount     int              `json:"page_count"`
	SectionTitle  string           `json:"section_title"`
	StartPage     int              `json:"start_page"`
	EndPage       int              `json:"end_page"`
	Sections      []SummarySection `json:"sections"`
	Text          string           `json:"text"`
	Notes         []string         `json:"notes"`
	Check         Check            `json:"check"`
	Disclaimer    string           `json:"disclaimer"`
	Model         string           `json:"model"`
	Profile       string           `json:"profile"`
	PromptVersion string           `json:"prompt_version"`
	PromptHash    string           `json:"prompt_hash"`
	Cached        bool             `json:"cached"`
	CreatedAt     time.Time        `json:"created_at"`
}

// AnnualReportSummarizer 提取巨潮 A 股年报 PDF 中的「管理层讨论与分析」章节并生成带页码引用与数字核对的 AI 摘要。
// CLI 和 Desktop 共用，Read 仅用于单测注入。
type AnnualReportSummarizer struct {
	Client   Client
	Model    Model
	CacheDir string
	Read     func(context.Context, string) (*cninfo.Document, error)
}

// Summarize 读取 rawURL 指向的巨潮年报 PDF，提取管理层讨论与分析章节后分块请求模型摘要并核对数字。
func (s *AnnualReportSummarizer) Summarize(ctx context.Context, rawURL string) (*AnnualReportSummary, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	meta, err := cninfo.DocumentURL(rawURL)
	if err != nil {
		return nil, err
	}
	key := s.cacheKey(meta)
	if cached := readSummaryCache(s.CacheDir, key, func(r *AnnualReportSummary) bool {
		return r.Text != "" && len(r.Sections) > 0 && r.DocumentID == meta.ID && r.SourceURL == meta.URL &&
			r.PromptHash == annualReportPromptHash && r.Check.OK()
	}); cached != nil {
		cached.Profile, cached.Cached = s.Model.Profile, true
		return cached, nil
	}

	read := s.Read
	if read == nil {
		read = annualreport.NewService().ReadDocument
	}
	doc, err := read(ctx, meta.URL)
	if err != nil {
		return nil, err
	}
	extracted, err := annualreport.Extract(doc, 0, "")
	if err != nil {
		return nil, err
	}
	if len(extracted.Pages) == 0 {
		return nil, fmt.Errorf("%w：未提取到管理层讨论与分析页面", ErrAnnualReportSummary)
	}

	selectedPages, truncNote := capAnnualMDAPages(extracted)
	sources := pageNumberSources(doc.Pages, selectedPages)
	yearHint := ""
	if extracted.ReportYear > 0 {
		yearHint = strconv.Itoa(extracted.ReportYear)
	}

	d := summaryDoc[cninfo.DocumentPage, int]{
		call:    summaryCall{client: s.Client, model: s.Model, system: annualReportPrompt, err: ErrAnnualReportSummary, what: "年报管理层讨论"},
		pages:   true,
		refName: "页码",
		refWhat: " PDF 页码",
		chunkInput: func(chunk []cninfo.DocumentPage) (any, []int) {
			var pages []int
			for _, p := range chunk {
				pages = append(pages, p.Number)
			}
			return struct {
				Task       string                `json:"task"`
				AsOf       string                `json:"as_of"`
				ReportYear int                   `json:"report_year,omitempty"`
				Section    string                `json:"section"`
				Pages      []cninfo.DocumentPage `json:"pages"`
			}{
				Task:       "分块摘要 A 股年报管理层讨论与分析；as_of 是披露日期，report_year 是报告年度",
				AsOf:       meta.AsOf,
				ReportYear: extracted.ReportYear,
				Section:    extracted.MDA.Title,
				Pages:      chunk,
			}, pages
		},
		mergeInput: func(sections []citedJSON[int]) any {
			return struct {
				Task       string           `json:"task"`
				AsOf       string           `json:"as_of"`
				ReportYear int              `json:"report_year,omitempty"`
				Section    string           `json:"section"`
				Sections   []citedJSON[int] `json:"sections"`
			}{
				Task:       "合并分块摘要，保留经营结果与原因、未来发展展望与下一年度经营计划（保留量化目标）、主要风险和页码引用",
				AsOf:       meta.AsOf,
				ReportYear: extracted.ReportYear,
				Section:    extracted.MDA.Title,
				Sections:   sections,
			}
		},
		chunkLimit: sectionLimit{6, annualSectionMaxRunes},
		mergeLimit: sectionLimit{12, 800},
		source: func(n int) []string {
			if yearHint != "" {
				return []string{sources[n], yearHint}
			}
			return []string{sources[n]}
		},
		cite: CitePDFPages,
	}

	chunks := chunkText(selectedPages, annualReportChunkRunes,
		func(p cninfo.DocumentPage) string { return p.Text },
		func(p cninfo.DocumentPage, text string) cninfo.DocumentPage {
			return cninfo.DocumentPage{Number: p.Number, Text: text}
		},
	)
	cited, model, err := d.summarize(ctx, chunks)
	if err != nil {
		return nil, err
	}

	notes := []string{
		fmt.Sprintf("只摘要已定位的“%s”（PDF 第 %d–%d 页）；公司治理、财务报表及附注等其他章节不参与摘要。",
			extracted.MDA.Title, extracted.MDA.StartPage, extracted.MDA.EndPage),
		"页码从 PDF 首页起计，与正文印刷页码可能不同；披露日期来自巨潮 PDF 路径，不是报告期。摘要基于可提取文本，不解析图片，请核对原文表格与前瞻性陈述限定。",
	}
	if truncNote != "" {
		notes = append(notes, truncNote)
	}
	notes = append(notes, extracted.Notes...)

	result := &AnnualReportSummary{
		DocumentID:    meta.ID,
		SourceURL:     meta.URL,
		AsOf:          meta.AsOf,
		ReportYear:    extracted.ReportYear,
		PageCount:     len(doc.Pages),
		SectionTitle:  extracted.MDA.Title,
		StartPage:     extracted.MDA.StartPage,
		EndPage:       extracted.MDA.EndPage,
		Sections:      make([]SummarySection, 0, len(cited)),
		Notes:         notes,
		Disclaimer:    defaultDisclaimer,
		Model:         model,
		Profile:       s.Model.Profile,
		PromptVersion: AnnualReportPromptVersion,
		PromptHash:    annualReportPromptHash,
		CreatedAt:     time.Now(),
	}
	for _, section := range cited {
		result.Sections = append(result.Sections, SummarySection{Text: section.Text, Pages: section.Refs})
	}
	result.Text, result.Check = d.check(cited)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if result.Check.OK() {
		writeSummaryCache(s.CacheDir, key, result)
	}
	return result, nil
}

// capAnnualMDAPages 控制发给模型的总字数上限：超长年报保留前部经营分析与尾部「未来发展展望 / 经营计划」所在页。
func capAnnualMDAPages(ext *annualreport.ExtractedReport) ([]cninfo.DocumentPage, string) {
	if ext.MDA.RuneCount <= maxAnnualMDARunes {
		return ext.Pages, ""
	}
	outlookStartPage := 0
	if ext.Outlook != nil {
		outlookStartPage = ext.Outlook.StartPage
	}
	var headPages, tailPages []cninfo.DocumentPage
	tailBudget := maxAnnualMDARunes - annualMDAHeadBudget
	if outlookStartPage > 0 {
		tailUsed := 0
		for _, p := range ext.Pages {
			if p.Number >= outlookStartPage {
				r := utf8.RuneCountInString(p.Text)
				if tailUsed+r <= tailBudget {
					tailPages = append(tailPages, p)
					tailUsed += r
				}
			}
		}
	}
	tailStart := 0
	if len(tailPages) > 0 {
		tailStart = tailPages[0].Number
	}
	headBudget := maxAnnualMDARunes
	if len(tailPages) > 0 {
		headBudget = annualMDAHeadBudget
	}
	headUsed := 0
	partialPage, partialRunes := 0, 0
	for _, p := range ext.Pages {
		if tailStart > 0 && p.Number >= tailStart {
			break
		}
		r := utf8.RuneCountInString(p.Text)
		if headUsed+r > headBudget {
			rem := headBudget - headUsed
			if rem > 200 {
				runes := []rune(p.Text)
				headPages = append(headPages, cninfo.DocumentPage{Number: p.Number, Text: string(runes[:rem])})
				partialPage, partialRunes = p.Number, rem
			}
			break
		}
		headPages = append(headPages, p)
		headUsed += r
	}
	combined := append(headPages, tailPages...)
	includedSet := make(map[int]bool, len(combined))
	includedNums := make([]int, 0, len(combined))
	for _, p := range combined {
		if !includedSet[p.Number] {
			includedSet[p.Number] = true
			includedNums = append(includedNums, p.Number)
		}
	}
	var omittedNums []int
	for _, p := range ext.Pages {
		if !includedSet[p.Number] {
			omittedNums = append(omittedNums, p.Number)
		}
	}
	omittedPart := ""
	if len(omittedNums) > 0 {
		omittedPart = "，省略 PDF " + formatPageRanges(omittedNums)
	}
	partialPart := ""
	if partialPage > 0 {
		partialPart = fmt.Sprintf("（第 %d 页仅保留前 %d 字）", partialPage, partialRunes)
	}
	note := fmt.Sprintf("管理层讨论与分析原文共 %d 字，超过 %d 字上限，已截取 PDF %s参与摘要%s%s。",
		ext.MDA.RuneCount, maxAnnualMDARunes, formatPageRanges(includedNums), omittedPart, partialPart)
	return combined, note
}

func formatPageRanges(nums []int) string {
	if len(nums) == 0 {
		return "无页面"
	}
	var parts []string
	start, prev := nums[0], nums[0]
	flush := func(a, b int) {
		if a == b {
			parts = append(parts, strconv.Itoa(a))
		} else {
			parts = append(parts, fmt.Sprintf("%d–%d", a, b))
		}
	}
	for _, n := range nums[1:] {
		if n == prev+1 {
			prev = n
			continue
		}
		flush(start, prev)
		start, prev = n, n
	}
	flush(start, prev)
	return "第 " + strings.Join(parts, "、") + " 页"
}

func (s *AnnualReportSummarizer) cacheKey(doc *cninfo.Document) string {
	return summaryCacheKey(s.CacheDir, doc.ID, doc.URL, s.Model.ID(), "cninfo-annual-mda-summary")
}
