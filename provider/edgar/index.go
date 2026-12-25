package edgar

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/alwqx/sec/utils"
)

const (
	archivesRootURL = "https://www.sec.gov/Archives/"
	dailyIndexURL   = "https://www.sec.gov/Archives/edgar/daily-index/"
	fullIndexURL    = "https://www.sec.gov/Archives/edgar/full-index/"
	// MaxIndexBytes 是单个申报索引文件的大小上限（季度全量 form.idx 可达数十 MB）。
	MaxIndexBytes int64 = 128 * 1024 * 1024
	// minIndexYear 是 SEC EDGAR 提供全量季度索引的最早年份。
	minIndexYear = 1993
)

// maxIndexBytes 允许单测缩小体积上限，避免在测试中构造上百 MB 数据。
var maxIndexBytes = MaxIndexBytes

// ErrIndexNotFound 表示 SEC EDGAR 在该日期或季度没有对应的申报索引（如周末、美股节假日或当日索引尚未生成）。
var ErrIndexNotFound = errors.New("SEC EDGAR 没有该日期或季度的申报索引")

// IndexEntry 是 SEC 每日或季度申报索引（form.idx / master.idx）中的一条申报记录。
type IndexEntry struct {
	CIK         int    `json:"cik"`
	CompanyName string `json:"company_name"`
	Form        string `json:"form"`
	FilingDate  string `json:"filing_date"` // 统一为 YYYY-MM-DD
	FileName    string `json:"file_name"`   // 如 edgar/data/320193/0000320193-26-000026.txt
	Accession   string `json:"accession"`   // 如 0000320193-26-000026
	URL         string `json:"url"`         // https://www.sec.gov/Archives/ + FileName
	IndexURL    string `json:"index_url"`   // https://www.sec.gov/Archives/edgar/data/{cik}/{accnNoDash}/{accn}-index.htm
}

// DailyIndex 读取指定日期的 SEC EDGAR 每日申报索引（form.YYYYMMDD.idx）。
// 周末、美股节假日或当日索引尚未生成时返回包装 ErrIndexNotFound 的错误。
func (c *Client) DailyIndex(ctx context.Context, date time.Time) ([]IndexEntry, error) {
	if date.IsZero() {
		return nil, errors.New("日期不能为空")
	}
	year := date.Year()
	if year < minIndexYear || year > 9999 {
		return nil, fmt.Errorf("年份无效：%d", year)
	}
	quarter := (int(date.Month())-1)/3 + 1
	link := fmt.Sprintf("%s%04d/QTR%d/form.%s.idx", dailyIndexURL, year, quarter, date.Format("20060102"))
	body, err := c.getIndex(ctx, link)
	if err != nil {
		return nil, err
	}
	return ParseIndex(body)
}

// FullIndex 读取指定年份与季度（1..4）的 SEC EDGAR 季度全量申报索引（form.idx）。
// 对应季度尚未生成或不存在时返回包装 ErrIndexNotFound 的错误。
func (c *Client) FullIndex(ctx context.Context, year, quarter int) ([]IndexEntry, error) {
	if year < minIndexYear || year > 9999 {
		return nil, fmt.Errorf("年份无效：%d", year)
	}
	if quarter < 1 || quarter > 4 {
		return nil, fmt.Errorf("季度无效：%d（应为 1-4）", quarter)
	}
	link := fmt.Sprintf("%s%04d/QTR%d/form.idx", fullIndexURL, year, quarter)
	body, err := c.getIndex(ctx, link)
	if err != nil {
		return nil, err
	}
	return ParseIndex(body)
}

// getIndex 下载申报索引文件，区分缺失索引（HTTP 404 或对象存储 XML AccessDenied/NoSuchKey）与邮箱/限流导致的 403。
func (c *Client) getIndex(ctx context.Context, link string) ([]byte, error) {
	resp, err := c.open(ctx, link, 120*time.Second)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("%w：%w", ErrIndexNotFound, notFoundError(link))
	}
	if resp.StatusCode == http.StatusForbidden {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if code, ok := s3NotFoundCode(snippet); ok {
			return nil, fmt.Errorf("%w：%s（HTTP 403 %s）", ErrIndexNotFound, link, code)
		}
		return nil, fmt.Errorf("SEC EDGAR 拒绝了请求（HTTP 403），请确认联系邮箱 %s 有效，或稍后再试", c.Email)
	}
	if err := utils.CheckStatus(resp); err != nil {
		return nil, err
	}
	limit := maxIndexBytes
	if limit > 0 {
		if resp.ContentLength > limit {
			return nil, fmt.Errorf("SEC 申报索引超过大小上限（%d 字节）：%w", limit, errTooLarge)
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if err != nil {
			return nil, err
		}
		if int64(len(body)) > limit {
			return nil, fmt.Errorf("SEC 申报索引超过大小上限（%d 字节）：%w", limit, errTooLarge)
		}
		return body, nil
	}
	return io.ReadAll(resp.Body)
}

// s3NotFoundCode 判断 403 响应体是否是底层对象存储返回的标准 XML AccessDenied / NoSuchKey，
// 用于与 Akamai 因联系邮箱缺失或无效返回的 HTML 403 区分，并返回匹配到的错误码。
func s3NotFoundCode(body []byte) (string, bool) {
	var s3Err struct {
		XMLName xml.Name `xml:"Error"`
		Code    string   `xml:"Code"`
	}
	if err := xml.Unmarshal(bytes.TrimSpace(body), &s3Err); err != nil {
		return "", false
	}
	code := strings.TrimSpace(s3Err.Code)
	if s3Err.XMLName.Local == "Error" && (code == "AccessDenied" || code == "NoSuchKey") {
		return code, true
	}
	return "", false
}

// ParseIndex 解析 SEC EDGAR 的 form.idx（固定列宽）与 master.idx（管道符分隔）索引内容。
func ParseIndex(data []byte) ([]IndexEntry, error) {
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	var (
		header     string
		prevHeader string // 表头前一行（同一段连续非空行内），用于拼接折行的 form.idx 表头
		foundSep   bool
		remaining  []byte
	)
	rest := data
	for len(rest) > 0 {
		var rawLine []byte
		if idx := bytes.IndexByte(rest, '\n'); idx >= 0 {
			rawLine = rest[:idx]
			rest = rest[idx+1:]
		} else {
			rawLine = rest
			rest = nil
		}
		line := strings.TrimSuffix(string(rawLine), "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			header, prevHeader = "", ""
			continue
		}
		if isIndexSeparator(trimmed) {
			if header != "" {
				foundSep = true
				remaining = rest
				break
			}
			continue
		}
		prevHeader, header = header, line
	}
	if !foundSep {
		return nil, errors.New("SEC 申报索引格式无效：缺少表头或分隔线")
	}
	if strings.Contains(header, "|") {
		return parseMasterIndex(header, remaining)
	}
	// 部分 form.idx（如 2026-12-22 日索引）把表头折成两行：
	// "Form Type   Company Name ... CIK" 与 "      Date Filed  File Name"。
	// 此时把上一行与本行拼接，保留上一行的列起点供 Company Name 切分使用。
	if prevHeader != "" && !strings.Contains(strings.ToLower(header), "form type") &&
		strings.Contains(strings.ToLower(prevHeader), "form type") {
		header = prevHeader + " " + header
	}
	return parseFormIndex(header, remaining)
}

func isIndexSeparator(trimmed string) bool {
	if len(trimmed) < 5 {
		return false
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] != '-' {
			return false
		}
	}
	return true
}

func parseMasterIndex(header string, body []byte) ([]IndexEntry, error) {
	cols := strings.Split(header, "|")
	if len(cols) != 5 {
		return nil, fmt.Errorf("SEC master.idx 表头列数无效：%q", header)
	}
	norm := func(s string) string { return strings.ToLower(strings.TrimSpace(s)) }
	if norm(cols[0]) != "cik" ||
		norm(cols[1]) != "company name" ||
		norm(cols[2]) != "form type" ||
		norm(cols[3]) != "date filed" ||
		(norm(cols[4]) != "filename" && norm(cols[4]) != "file name") {
		return nil, fmt.Errorf("SEC master.idx 表头格式无效：%q", header)
	}
	entries := []IndexEntry{}
	rest := body
	lineNo := 0
	for len(rest) > 0 {
		lineNo++
		var rawLine []byte
		if idx := bytes.IndexByte(rest, '\n'); idx >= 0 {
			rawLine = rest[:idx]
			rest = rest[idx+1:]
		} else {
			rawLine = rest
			rest = nil
		}
		line := strings.TrimSpace(strings.TrimSuffix(string(rawLine), "\r"))
		if line == "" {
			continue
		}
		parts := strings.Split(line, "|")
		if len(parts) < 5 {
			return nil, fmt.Errorf("SEC master.idx 第 %d 行字段不足：%q", lineNo, line)
		}
		n := len(parts)
		cikStr := strings.TrimSpace(parts[0])
		company := strings.TrimSpace(strings.Join(parts[1:n-3], "|"))
		form := strings.TrimSpace(parts[n-3])
		dateStr := strings.TrimSpace(parts[n-2])
		fileName := strings.TrimSpace(parts[n-1])
		entry, err := buildIndexEntry(cikStr, company, form, dateStr, fileName)
		if err != nil {
			return nil, fmt.Errorf("SEC master.idx 第 %d 行无效：%w", lineNo, err)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func parseFormIndex(header string, body []byte) ([]IndexEntry, error) {
	lowerHeader := strings.ToLower(header)
	colForm := strings.Index(lowerHeader, "form type")
	colCompany := strings.Index(lowerHeader, "company name")
	colCIK := strings.Index(lowerHeader, "cik")
	colDate := strings.Index(lowerHeader, "date filed")
	colFile := strings.Index(lowerHeader, "file name")
	if colFile < 0 {
		colFile = strings.Index(lowerHeader, "filename")
	}
	if colForm < 0 || colCompany <= colForm || colCIK <= colCompany || colDate <= colCIK || colFile <= colDate {
		return nil, fmt.Errorf("SEC form.idx 表头格式无效：%q", header)
	}
	entries := []IndexEntry{}
	rest := body
	lineNo := 0
	for len(rest) > 0 {
		lineNo++
		var rawLine []byte
		if idx := bytes.IndexByte(rest, '\n'); idx >= 0 {
			rawLine = rest[:idx]
			rest = rest[idx+1:]
		} else {
			rawLine = rest
			rest = nil
		}
		line := strings.TrimRight(strings.TrimSuffix(string(rawLine), "\r"), " \t")
		if strings.TrimSpace(line) == "" {
			continue
		}
		// 从行尾依次锚定格式确定的 FileName、Date Filed、CIK，避免长公司名或超宽表单名右移后错位。
		prefix, fileName, ok := cutLastToken(line)
		if !ok {
			return nil, fmt.Errorf("SEC form.idx 第 %d 行缺少文件名：%q", lineNo, line)
		}
		prefix, dateStr, ok := cutLastToken(prefix)
		if !ok {
			return nil, fmt.Errorf("SEC form.idx 第 %d 行缺少申报日期：%q", lineNo, line)
		}
		prefix, cikStr, ok := cutLastToken(prefix)
		if !ok {
			return nil, fmt.Errorf("SEC form.idx 第 %d 行缺少 CIK：%q", lineNo, line)
		}
		form, company := splitFormAndCompany(prefix, colCompany)
		entry, err := buildIndexEntry(cikStr, company, form, dateStr, fileName)
		if err != nil {
			return nil, fmt.Errorf("SEC form.idx 第 %d 行无效：%w", lineNo, err)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// splitFormAndCompany 根据表头 Company Name 列起点切分表单类型与公司名。
// 若表单名超出列宽（例如 14 字符的 SCHEDULE 13D/A 超出 12 列宽），则向前推进到该词末尾的空白处再切分。
func splitFormAndCompany(left string, colCompany int) (form, company string) {
	if len(left) <= colCompany {
		return strings.TrimSpace(left), ""
	}
	split := colCompany
	if split > 0 && !isIndexSpace(left[split-1]) && !isIndexSpace(left[split]) {
		for split < len(left) && !isIndexSpace(left[split]) {
			split++
		}
	}
	return strings.TrimSpace(left[:split]), strings.TrimSpace(left[split:])
}

func cutLastToken(s string) (prefix, token string, ok bool) {
	s = strings.TrimRight(s, " \t")
	if s == "" {
		return "", "", false
	}
	i := len(s) - 1
	for i >= 0 && !isIndexSpace(s[i]) {
		i--
	}
	return strings.TrimRight(s[:i+1], " \t"), s[i+1:], true
}

func isIndexSpace(b byte) bool {
	return b == ' ' || b == '\t'
}

func normalizeIndexDate(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	switch len(raw) {
	case 10:
		t, err := time.Parse(time.DateOnly, raw)
		if err != nil {
			return "", fmt.Errorf("日期格式无效：%q", raw)
		}
		return t.Format(time.DateOnly), nil
	case 8:
		t, err := time.Parse("20060102", raw)
		if err != nil {
			return "", fmt.Errorf("日期格式无效：%q", raw)
		}
		return t.Format(time.DateOnly), nil
	default:
		return "", fmt.Errorf("日期格式无效：%q", raw)
	}
}

func buildIndexEntry(cikStr, company, form, dateStr, fileName string) (IndexEntry, error) {
	cik, err := strconv.Atoi(strings.TrimSpace(cikStr))
	if err != nil || cik <= 0 {
		return IndexEntry{}, fmt.Errorf("CIK 无效：%q", cikStr)
	}
	form = strings.TrimSpace(form)
	if form == "" {
		return IndexEntry{}, errors.New("申报类型为空")
	}
	filingDate, err := normalizeIndexDate(dateStr)
	if err != nil {
		return IndexEntry{}, err
	}
	fileName = strings.TrimPrefix(strings.TrimSpace(fileName), "/")
	if fileName == "" || !strings.Contains(fileName, "/") || strings.HasSuffix(fileName, "/") || strings.Contains(fileName, "..") {
		return IndexEntry{}, fmt.Errorf("文件路径无效：%q", fileName)
	}
	base := path.Base(fileName)
	accession := strings.TrimSuffix(base, ".txt")
	if accession == "" || accession == "." || accession == "/" {
		return IndexEntry{}, fmt.Errorf("无法从路径提取受理号：%q", fileName)
	}
	indexURL := archivesURL + strconv.Itoa(cik) + "/" + strings.ReplaceAll(accession, "-", "") + "/" + accession + "-index.htm"
	return IndexEntry{
		CIK:         cik,
		CompanyName: strings.TrimSpace(company),
		Form:        form,
		FilingDate:  filingDate,
		FileName:    fileName,
		Accession:   accession,
		URL:         archivesRootURL + fileName,
		IndexURL:    indexURL,
	}, nil
}
