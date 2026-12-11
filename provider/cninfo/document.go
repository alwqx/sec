package cninfo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/alwqx/sec/utils"
	"github.com/ledongthuc/pdf"
)

// 公告摘要只处理有限大小的文本 PDF；扫描件不做 OCR，超限不静默截断。
const (
	MaxDocumentBytes = 20 * 1024 * 1024
	MaxDocumentPages = 200
	MaxDocumentRunes = 400000
)

// 招股书问答读取整份招股说明书（科创板、北交所的常有 400 多页、10 MB 左右），只把和问题相关的几页发给模型，
// 上限比公告摘要大。
const (
	MaxProspectusBytes = 40 * 1024 * 1024
	MaxProspectusPages = 1000
	MaxProspectusRunes = 1500000
)

// 年报章节提取只抽取“管理层讨论与分析 / 未来发展展望”章节，银行等大型企业整份年报可达 30 MB 以上。
const (
	MaxAnnualReportBytes = 60 * 1024 * 1024
	MaxAnnualReportPages = 1000
	MaxAnnualReportRunes = 1500000
)

// documentLimits 是读取一份 PDF 的大小、页数和字数上限。
type documentLimits struct {
	bytes, pages, runes int
	toleratePagePanic   bool
}

var (
	announcementLimits = documentLimits{bytes: MaxDocumentBytes, pages: MaxDocumentPages, runes: MaxDocumentRunes}
	prospectusLimits   = documentLimits{bytes: MaxProspectusBytes, pages: MaxProspectusPages, runes: MaxProspectusRunes}
	annualReportLimits = documentLimits{bytes: MaxAnnualReportBytes, pages: MaxAnnualReportPages, runes: MaxAnnualReportRunes, toleratePagePanic: true}
)

// documentOrigin 是巨潮 CDN 的固定来源，请求地址只拼接已校验的路径。
const documentOrigin = "https://static.cninfo.com.cn/"

var (
	documentPath = regexp.MustCompile(`^/finalpage/(\d{4}-\d{2}-\d{2})/(\d+)\.[pP][dD][fF]$`)
	ErrDocument  = errors.New("公告 PDF 无法读取")
)

// DocumentPage 的页码是 PDF 的物理页码，从 1 开始，不是正文印刷页码。
type DocumentPage struct {
	Number int    `json:"page"`
	Text   string `json:"text"`
}

type Document struct {
	ID          string         `json:"id"`
	URL         string         `json:"url"`
	AsOf        string         `json:"as_of"` // CDN 路径中的披露日期，不是报告期
	Pages       []DocumentPage `json:"pages"`
	FailedPages []int          `json:"failed_pages,omitempty"` // 单页对象流损坏跳过的物理页码（仅年报读取）
}

// DocumentURL 严格限制巨潮 CDN 文件，兼容上游提供的 HTTP 地址并升级为 HTTPS。
// 不接受详情页、任意域名、查询参数、端口、编码路径或非数字文档 ID。
func DocumentURL(raw string) (*Document, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host != "static.cninfo.com.cn" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" {
		return nil, fmt.Errorf("%w：请使用巨潮资讯的 PDF 原文链接", ErrDocument)
	}
	m := documentPath.FindStringSubmatch(u.Path)
	if m == nil {
		return nil, fmt.Errorf("%w：无效的巨潮资讯 PDF 路径", ErrDocument)
	}
	if _, err := time.Parse("2006-01-02", m[1]); err != nil {
		return nil, fmt.Errorf("%w：PDF 路径中的日期无效", ErrDocument)
	}
	// 用固定的 HTTPS 源拼接已校验的路径，请求地址的主机部分不来自用户输入。
	return &Document{ID: m[2], URL: documentOrigin + strings.TrimPrefix(u.Path, "/"), AsOf: m[1]}, nil
}

// ReadDocument 下载公告 PDF 并按页提取文本。重定向也检查来源，防止服务端请求离开巨潮 CDN。
func ReadDocument(ctx context.Context, raw string) (*Document, error) {
	return readDocument(ctx, raw, announcementLimits)
}

// ReadProspectus 和 ReadDocument 一样读取巨潮的 PDF，用招股书的上限（见 MaxProspectusPages）。
func ReadProspectus(ctx context.Context, raw string) (*Document, error) {
	return readDocument(ctx, raw, prospectusLimits)
}

// ReadAnnualReport 读取巨潮年报 PDF：使用年报大小上限，单页插图或对象流损坏时记录到 FailedPages 而不中止整份年报；
// 整份 PDF 都无法提取文本（如扫描件或内嵌字体无 Unicode 映射）时仍返回说明原因的 ErrDocument。
func ReadAnnualReport(ctx context.Context, raw string) (*Document, error) {
	return readDocument(ctx, raw, annualReportLimits)
}

func readDocument(ctx context.Context, raw string, limits documentLimits) (*Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	doc, err := DocumentURL(raw)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return fmt.Errorf("%w：重定向次数过多", ErrDocument)
		}
		if req.URL.Scheme != "https" {
			return fmt.Errorf("%w：重定向必须使用 HTTPS", ErrDocument)
		}
		_, err := DocumentURL(req.URL.String())
		return err
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, doc.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", utils.UserAgent())
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w：下载失败：%w", ErrDocument, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w：下载返回 HTTP %d", ErrDocument, resp.StatusCode)
	}
	tooLarge := fmt.Errorf("%w：文件超过 %d MB", ErrDocument, limits.bytes/1024/1024)
	if resp.ContentLength > int64(limits.bytes) {
		return nil, tooLarge
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(limits.bytes)+1))
	if err != nil {
		return nil, fmt.Errorf("%w：下载未完成：%w", ErrDocument, err)
	}
	if len(data) > limits.bytes {
		return nil, tooLarge
	}
	doc.Pages, doc.FailedPages, err = extractPages(ctx, data, limits)
	if err != nil {
		return nil, err
	}
	return doc, nil
}

type documentReader struct {
	ctx context.Context
	*bytes.Reader
}

func (r documentReader) ReadAt(p []byte, off int64) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.ReadAt(p, off)
}

func extractDocumentPages(ctx context.Context, data []byte, limits documentLimits) ([]DocumentPage, error) {
	pages, _, err := extractPages(ctx, data, limits)
	return pages, err
}

func extractPages(ctx context.Context, data []byte, limits documentLimits) (pages []DocumentPage, failed []int, err error) {
	// 第三方解析器遇到损坏文件时可能 panic，不能让 CLI 或 Desktop 随之退出。
	defer func() {
		if recover() != nil {
			pages, failed, err = nil, nil, fmt.Errorf("%w：PDF 损坏或编码不支持", ErrDocument)
		}
		if ctx.Err() != nil {
			pages, failed, err = nil, nil, ctx.Err()
		}
	}()
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		return nil, nil, fmt.Errorf("%w：返回内容不是 PDF", ErrDocument)
	}
	// 巨潮的部分 PDF 在 %%EOF 后面还附了一串十六进制字符（如森峰激光的招股说明书），解析器要求文件以 %%EOF 结尾。
	if i := bytes.LastIndex(data, []byte("%%EOF")); i >= 0 {
		data = data[:i+len("%%EOF")]
	}
	reader, err := pdf.NewReader(documentReader{ctx, bytes.NewReader(data)}, int64(len(data)))
	if err != nil {
		return nil, nil, fmt.Errorf("%w：PDF 损坏、加密或编码不支持", ErrDocument)
	}
	count := reader.NumPage()
	if count < 1 || count > limits.pages {
		return nil, nil, fmt.Errorf("%w：页数须在 1 至 %d 页之间", ErrDocument, limits.pages)
	}
	return collectDocumentPages(ctx, count, limits, func(n int) string {
		return pageText(reader.Page(n))
	})
}

func collectDocumentPages(ctx context.Context, count int, limits documentLimits, readPage func(n int) string) (pages []DocumentPage, failed []int, err error) {
	defer func() {
		if recover() != nil {
			pages, failed, err = nil, nil, fmt.Errorf("%w：PDF 损坏或编码不支持", ErrDocument)
		}
		if ctx.Err() != nil {
			pages, failed, err = nil, nil, ctx.Err()
		}
	}()
	total := 0
	for n := 1; n <= count; n++ {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		var text string
		if limits.toleratePagePanic {
			var ok bool
			text, ok = safeReadPage(readPage, n)
			if !ok {
				failed = append(failed, n)
			}
		} else {
			text = readPage(n)
		}
		text = strings.TrimSpace(strings.Map(func(r rune) rune {
			if r == '\n' || r == '\t' || !unicode.IsControl(r) {
				return r
			}
			return -1
		}, text))
		total += utf8.RuneCountInString(text)
		if total > limits.runes {
			return nil, nil, fmt.Errorf("%w：文本超过 %d 字", ErrDocument, limits.runes)
		}
		pages = append(pages, DocumentPage{Number: n, Text: text})
	}
	if total == 0 {
		if len(failed) > 0 {
			return nil, nil, fmt.Errorf("%w：共 %d 页解析失败且未提取到文本，可能是内嵌字体缺少 Unicode 映射或编码不支持", ErrDocument, len(failed))
		}
		return nil, nil, fmt.Errorf("%w：未提取到文本，可能是扫描件或内嵌字体缺少 Unicode 映射；暂不支持 OCR", ErrDocument)
	}
	return pages, failed, nil
}

func safeReadPage(readPage func(n int) string, n int) (text string, ok bool) {
	defer func() {
		if recover() != nil {
			text, ok = "", false
		}
	}()
	return readPage(n), true
}

// textMatrix 是 PDF 的 3×3 变换矩阵 [a b 0; c d 0; e f 1]，只存前两列。
type textMatrix [6]float64

var identityMatrix = textMatrix{1, 0, 0, 1, 0, 0}

func (m textMatrix) mul(n textMatrix) textMatrix {
	return textMatrix{
		m[0]*n[0] + m[1]*n[2], m[0]*n[1] + m[1]*n[3],
		m[2]*n[0] + m[3]*n[2], m[2]*n[1] + m[3]*n[3],
		m[4]*n[0] + m[5]*n[2] + n[4], m[4]*n[1] + m[5]*n[3] + n[5],
	}
}

func translate(x, y float64) textMatrix { return textMatrix{1, 0, 0, 1, x, y} }

// pageText 按文字在页面上的位置拼接文本。巨潮的 PDF 常把一行拆成很多文本对象（一个数字也会拆开），
// 库自带的 GetPlainText 在每个文本对象前加换行，会把 2026 拆成 202 和 6；GetTextByRow 又不跟踪 Td 等移动。
// 这里自己跟踪文本矩阵：同一行紧挨着的片段直接相连，间距大（如表格的相邻单元格）时加空格，换行或回退时换行，
// 避免把不同单元格的数字拼成一个数。字宽没有可靠来源，按中文全角 1 em、其他 0.5 em 估算。
func pageText(page pdf.Page) string {
	var out strings.Builder
	fonts := map[string]pdf.TextEncoding{}
	var enc pdf.TextEncoding
	var size, leading float64
	ctm, tm, tlm := identityMatrix, identityMatrix, identityMatrix
	var saved []textMatrix
	started := false
	var endX, lastY, lastEm float64
	show := func(raw string) {
		text := raw
		if enc != nil {
			text = enc.Decode(raw)
		}
		if text == "" {
			return
		}
		trm := textMatrix{size, 0, 0, size, 0, 0}.mul(tm).mul(ctm)
		x, y := trm[4], trm[5]
		em := math.Hypot(trm[0], trm[1])
		if em == 0 {
			em = 1
		}
		if started {
			switch {
			case math.Abs(y-lastY) > 0.5*math.Max(em, lastEm) || x < endX-0.5*em:
				out.WriteByte('\n')
			case x-endX > 0.3*em:
				out.WriteByte(' ')
			}
		}
		out.WriteString(text)
		width := 0.0
		for _, r := range text {
			if unicode.Is(unicode.Han, r) || (r >= 0x3000 && r <= 0x303f) || (r >= 0xff00 && r <= 0xffef) {
				width++
			} else {
				width += 0.5
			}
		}
		endX, lastY, lastEm, started = x+width*em, y, em, true
		// 同一文本对象里没有用 Td 定位的后续文字接在估算的宽度之后。
		tm = translate(width*size, 0).mul(tm)
	}
	nextLine := func() {
		tlm = translate(0, -leading).mul(tlm)
		tm = tlm
	}
	pdf.Interpret(page.V.Key("Contents"), func(stk *pdf.Stack, op string) {
		args := make([]pdf.Value, stk.Len())
		for i := len(args) - 1; i >= 0; i-- {
			args[i] = stk.Pop()
		}
		num := func(i int) float64 { return args[i].Float64() }
		switch {
		case op == "q":
			saved = append(saved, ctm)
		case op == "Q" && len(saved) > 0:
			ctm, saved = saved[len(saved)-1], saved[:len(saved)-1]
		case op == "cm" && len(args) == 6:
			ctm = textMatrix{num(0), num(1), num(2), num(3), num(4), num(5)}.mul(ctm)
		case op == "BT":
			tm, tlm = identityMatrix, identityMatrix
		case op == "Tf" && len(args) == 2:
			name := args[0].Name()
			if _, ok := fonts[name]; !ok {
				font := page.Font(name)
				fonts[name] = font.Encoder()
			}
			enc, size = fonts[name], num(1)
		case op == "TL" && len(args) == 1:
			leading = num(0)
		case op == "Tm" && len(args) == 6:
			tlm = textMatrix{num(0), num(1), num(2), num(3), num(4), num(5)}
			tm = tlm
		case (op == "Td" || op == "TD") && len(args) == 2:
			if op == "TD" {
				leading = -num(1)
			}
			tlm = translate(num(0), num(1)).mul(tlm)
			tm = tlm
		case op == "T*":
			nextLine()
		case op == "Tj" && len(args) == 1:
			show(args[0].RawString())
		case (op == "'" && len(args) == 1) || (op == "\"" && len(args) == 3):
			nextLine()
			show(args[len(args)-1].RawString())
		case op == "TJ" && len(args) == 1:
			for i := 0; i < args[0].Len(); i++ {
				if item := args[0].Index(i); item.Kind() == pdf.String {
					show(item.RawString())
				} else {
					// 数字是以千分之一 em 为单位的反向位移，较大的负值相当于空格。
					tm = translate(-item.Float64()/1000*size, 0).mul(tm)
				}
			}
		}
	})
	return out.String()
}
