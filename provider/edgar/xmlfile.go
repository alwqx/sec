package edgar

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"math"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/html/charset"
)

// ErrUnsupportedFormat 表示申报不是受支持的 XML 格式：旧版 HTML / 纯文本 / 纸质扫描申报，或申报目录里没有原始 XML 文件。
// 返回的错误同时也是 ErrDocument。
var ErrUnsupportedFormat = errors.New("SEC 申报不是受支持的 XML 格式")

// xslPath 匹配 submissions 与全文检索给出的 XSL 渲染路径，如 /Archives/edgar/data/{cik}/{accn}/xslF345X06/form4.xml：
// 直接请求返回服务端渲染的 HTML，去掉 xsl 样式目录才是原始 XML。
// xsl 目录名和 .xml 扩展名不区分大小写（submissions 里常见 xslF345X06/DOC4.XML）。
var xslPath = regexp.MustCompile(`^(/Archives/edgar/data/\d+/\d{18}/)(?i:xsl)[^/]+/([^/]+(?i:\.xml))$`)

// unsupportedFormat 返回同时是 ErrDocument 与 ErrUnsupportedFormat 的错误。
func unsupportedFormat(format string, args ...any) error {
	return fmt.Errorf("%w：%w：%s", ErrDocument, ErrUnsupportedFormat, fmt.Sprintf(format, args...))
}

// stripXSL 去掉申报文件地址里的 XSL 样式目录，返回同一申报目录下原始 XML 的地址；不是 XSL 渲染路径时原样返回。
func stripXSL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	m := xslPath.FindStringSubmatch(u.Path)
	if m == nil {
		return raw
	}
	u.Path = m[1] + m[2]
	return u.String()
}

// filingXML 下载申报的原始 XML 文件，供 Ownership、Form144 等结构化解析共用。raw 可以是申报目录下的原始 .xml、
// XSL 渲染路径（去掉样式目录后直接请求原始 XML，一次请求），也可以是目录页或其他文件（读取目录页，按表格类型找原始 .xml）。
// forms 是可以读取的基本类型（不含 /A），只在读取目录页时校验。返回 XML 正文和实际读取的地址。
func (c *Client) filingXML(ctx context.Context, raw string, forms ...string) ([]byte, string, error) {
	if !IsDocumentURL(raw) {
		return nil, "", fmt.Errorf("%w：请使用 www.sec.gov/Archives/edgar/data/ 下的申报文件链接", ErrDocument)
	}
	link := stripXSL(raw)
	ref, err := ParseFilingURL(link)
	if err != nil {
		return nil, "", err
	}
	if strings.EqualFold(path.Ext(link), ".xml") {
		body, err := c.xmlDocument(ctx, link)
		// 链接里的文件不存在（比如手写的地址）时再读目录页。
		if !errors.As(err, new(notFoundError)) {
			return body, link, err
		}
	}
	link, err = c.indexXML(ctx, ref, forms)
	if err != nil {
		return nil, "", err
	}
	body, err := c.xmlDocument(ctx, link)
	return body, link, err
}

// indexXML 读取申报目录页，返回表格类型对应的原始 XML 文件地址。
func (c *Client) indexXML(ctx context.Context, ref *FilingRef, forms []string) (string, error) {
	body, err := c.getLimit(ctx, ref.IndexURL, MaxDocumentBytes)
	if errors.Is(err, errTooLarge) {
		return "", fmt.Errorf("%w：申报目录页超过 20 MB", ErrDocument)
	}
	if err != nil {
		return "", fmt.Errorf("%w（申报目录）：%w", ErrDownload, err)
	}
	doc := &FilingDocument{FilingRef: *ref}
	docs, err := parseFilingIndex(body, ref, doc)
	if err != nil {
		return "", err
	}
	if len(forms) > 0 && !slices.Contains(forms, BaseForm(doc.Form)) {
		want := forms[len(forms)-1]
		if len(forms) > 1 {
			want = strings.Join(forms[:len(forms)-1], "、") + " 或 " + want
		}
		return "", unsupportedForm{got: doc.Form, want: want}
	}
	// parseFilingIndex 只保留申报目录下一级的文件，XSL 渲染路径（xslF345X06/...）不会出现在这里。
	for _, d := range docs {
		if strings.EqualFold(d.Type, doc.Form) && strings.EqualFold(path.Ext(d.URL), ".xml") {
			return d.URL, nil
		}
	}
	return "", unsupportedFormat("申报目录里没有 %s 的原始 XML 文件，可能是旧版 HTML、纯文本或纸质申报", doc.Form)
}

// xmlDocument 下载申报文件，确认是 XML 而不是 HTML 或 SGML 纯文本。
func (c *Client) xmlDocument(ctx context.Context, link string) ([]byte, error) {
	body, err := c.getLimit(ctx, link, MaxDocumentBytes)
	if errors.Is(err, errTooLarge) {
		return nil, fmt.Errorf("%w：%s 超过 20 MB", ErrDocument, path.Base(link))
	}
	if err != nil {
		return nil, fmt.Errorf("%w（%s）：%w", ErrDownload, path.Base(link), err)
	}
	if err := checkXML(body); err != nil {
		return nil, err
	}
	return body, nil
}

// checkXML 根据开头判断内容是不是 XML：HTML 页面、SGML 纯文本（<SEC-DOCUMENT> 等）和非标记文本都不是。
func checkXML(body []byte) error {
	head := bytes.TrimSpace(bytes.TrimPrefix(body, []byte("\xef\xbb\xbf")))
	if len(head) > 512 {
		head = head[:512]
	}
	lower := strings.ToLower(string(head))
	switch {
	case len(head) == 0:
		return unsupportedFormat("文件为空")
	case head[0] != '<':
		return unsupportedFormat("文件不是 XML")
	case strings.HasPrefix(lower, "<!doctype html") || (!strings.HasPrefix(lower, "<?xml") && strings.Contains(lower, "<html")):
		return unsupportedFormat("文件是 HTML 页面，不是原始 XML")
	case strings.HasPrefix(lower, "<sec-document") || strings.HasPrefix(lower, "<sec-header") ||
		strings.HasPrefix(lower, "<ims-document") || strings.HasPrefix(lower, "<document>"):
		return unsupportedFormat("文件是 SGML 纯文本申报，不是 XML")
	}
	return nil
}

// decodeXML 把 XML 解析到 v，root 是要求的根元素名（不比较命名空间）。根元素不对时返回 ErrUnsupportedFormat，
// 语法错误返回 ErrDocument。
func decodeXML(data []byte, root, label string, v any) error {
	if err := checkXML(data); err != nil {
		return err
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.CharsetReader = charset.NewReaderLabel
	for {
		tok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("%w：%s XML 格式无效：%w", ErrDocument, label, err)
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if start.Name.Local != root {
			return unsupportedFormat("根元素是 <%s>，不是 %s 的 <%s>", start.Name.Local, label, root)
		}
		if err := dec.DecodeElement(v, &start); err != nil {
			return fmt.Errorf("%w：%s XML 格式无效：%w", ErrDocument, label, err)
		}
		return nil
	}
}

// xmlBool 兼容申报里的 1/0、true/false、Y/N（大小写与空白不限），也接受包在 <value> 里的写法；空节点为 false。
type xmlBool bool

func (b *xmlBool) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	text, err := innerText(d, start)
	if err != nil {
		return err
	}
	v, err := parseFlag(text)
	if err != nil {
		return fmt.Errorf("<%s>：%w", start.Name.Local, err)
	}
	*b = xmlBool(v)
	return nil
}

// optBool 同 xmlBool，但区分没有这个节点（nil）。
type optBool struct{ v *bool }

func (b *optBool) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	var v xmlBool
	if err := v.UnmarshalXML(d, start); err != nil {
		return err
	}
	x := bool(v)
	b.v = &x
	return nil
}

func parseFlag(text string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "1", "true", "y", "yes":
		return true, nil
	case "0", "false", "n", "no", "":
		return false, nil
	}
	return false, fmt.Errorf("无法识别的布尔值 %q", strings.TrimSpace(text))
}

// innerText 读取元素里的全部文字（含子元素），读到元素结束。
func innerText(d *xml.Decoder, start xml.StartElement) (string, error) {
	var b strings.Builder
	depth := 1
	for depth > 0 {
		tok, err := d.Token()
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
		case xml.EndElement:
			depth--
		case xml.CharData:
			b.Write(t)
		}
	}
	return strings.TrimSpace(b.String()), nil
}

// parseNumber 解析数值文本，允许千分位逗号、美元符号和空白；空文本返回 nil（只有脚注、没有数值），NaN 与 Inf 报错。
func parseNumber(text, field string) (*float64, error) {
	text = strings.TrimSpace(strings.NewReplacer(",", "", "$", "").Replace(text))
	if text == "" {
		return nil, nil
	}
	v, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return nil, fmt.Errorf("%w：%s 不是数值：%q", ErrDocument, field, text)
	}
	return &v, nil
}

// isoDate 把申报里的日期规范化为 YYYY-MM-DD：兼容 MM/DD/YYYY 与带时区后缀的 YYYY-MM-DD（如 2026-11-03-05:00）；
// 无法识别时原样返回去掉空白后的文本。
func isoDate(text string) string {
	text = strings.TrimSpace(text)
	if m := usDate.FindStringSubmatch(text); m != nil {
		month, _ := strconv.Atoi(m[1])
		day, _ := strconv.Atoi(m[2])
		return fmt.Sprintf("%s-%02d-%02d", m[3], month, day)
	}
	if m := isoDatePrefix.FindString(text); m != "" {
		return m
	}
	return text
}

var (
	usDate        = regexp.MustCompile(`^(\d{1,2})/(\d{1,2})/(\d{4})$`)
	isoDatePrefix = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}`)
)
