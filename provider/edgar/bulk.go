package edgar

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/alwqx/sec/utils"
)

const (
	// SubmissionsZipURL 是 SEC EDGAR 官方夜间全量申报元数据压缩包地址。
	SubmissionsZipURL = "https://www.sec.gov/Archives/edgar/daily-index/bulkdata/submissions.zip"
	// CompanyFactsZipURL 是 SEC EDGAR 官方夜间全量 XBRL 财务数据压缩包地址。
	CompanyFactsZipURL = "https://www.sec.gov/Archives/edgar/daily-index/bulkdata/companyfacts.zip"
	// MaxBulkEntryBytes 是批量 zip 内单个解压 JSON 条目的大小上限，防止异常压缩包耗尽内存。
	MaxBulkEntryBytes int64 = 256 * 1024 * 1024
)

// maxBulkEntryBytes 允许单测缩小单条目上限，不必构造上百 MB 测试压缩包。
var maxBulkEntryBytes = MaxBulkEntryBytes

var (
	cikJSONPattern        = regexp.MustCompile(`(?i)^CIK(\d+)\.json$`)
	submissionsPageRegexp = regexp.MustCompile(`(?i)^CIK(\d+)-submissions-(\d+)\.json$`)
)

// SubmissionsZipEntry 表示 submissions.zip 中的单个公司申报文件：
//   - 主文件（CIK##########.json）：Page 为 false，包含 Profile 与最近申报列表（filings.recent）；
//   - 历史分页文件（CIK##########-submissions-NNN.json）：Page 为 true，Profile 为 nil，Filings 包含该分页内的历史申报。
type SubmissionsZipEntry struct {
	CIK      int
	FileName string
	Page     bool
	Profile  *Profile
	Filings  []Filing
}

// WalkSubmissionsZip 流式遍历 submissions.zip（同时识别主文件与历史分页文件），逐条目解压并通过 fn 交付。
// 不会将整包或全部结果加载进内存；每条目处理前检查 ctx.Err()，fn 返回非 nil 错误时立即中止并返回该错误。
func WalkSubmissionsZip(ctx context.Context, r io.ReaderAt, size int64, fn func(SubmissionsZipEntry) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if r == nil {
		return errors.New("zip 读取器不能为空")
	}
	if fn == nil {
		return errors.New("回调函数不能为空")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return fmt.Errorf("打开 submissions.zip 失败：%w", err)
	}
	for _, f := range zr.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		base, ok := zipEntryBaseName(f)
		if !ok {
			continue
		}
		if m := cikJSONPattern.FindStringSubmatch(base); m != nil {
			cik, err := strconv.Atoi(m[1])
			if err != nil || cik <= 0 {
				continue
			}
			body, err := readZipEntry(f, maxBulkEntryBytes)
			if err != nil {
				return err
			}
			var data submissions
			if err := json.Unmarshal(body, &data); err != nil {
				return fmt.Errorf("解析 %s 失败：%w", f.Name, err)
			}
			entry := SubmissionsZipEntry{
				CIK:      cik,
				FileName: f.Name,
				Page:     false,
				Profile:  data.profile(cik),
				Filings:  data.Filings.Recent.filings(cik, FilingQuery{}),
			}
			if err := fn(entry); err != nil {
				return err
			}
			continue
		}
		if m := submissionsPageRegexp.FindStringSubmatch(base); m != nil {
			cik, err := strconv.Atoi(m[1])
			if err != nil || cik <= 0 {
				continue
			}
			body, err := readZipEntry(f, maxBulkEntryBytes)
			if err != nil {
				return err
			}
			var older recentFilings
			if err := json.Unmarshal(body, &older); err != nil {
				return fmt.Errorf("解析 %s 失败：%w", f.Name, err)
			}
			entry := SubmissionsZipEntry{
				CIK:      cik,
				FileName: f.Name,
				Page:     true,
				Filings:  older.filings(cik, FilingQuery{}),
			}
			if err := fn(entry); err != nil {
				return err
			}
		}
	}
	return nil
}

// WalkSubmissionsZipFile 打开本地 submissions.zip 并调用 WalkSubmissionsZip 流式遍历。
func WalkSubmissionsZipFile(ctx context.Context, zipPath string, fn func(SubmissionsZipEntry) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	f, err := os.Open(zipPath)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	return WalkSubmissionsZip(ctx, f, info.Size(), fn)
}

// WalkCompanyFactsZipRaw 流式遍历 companyfacts.zip 中的每个 CIK##########.json，
// 逐条目交付 CIK、zip 条目名与解压后的原始 JSON 字节，便于调用方复用自定义解析（如全量原始 XBRL 事实）。
func WalkCompanyFactsZipRaw(ctx context.Context, r io.ReaderAt, size int64, fn func(cik int, fileName string, body []byte) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if r == nil {
		return errors.New("zip 读取器不能为空")
	}
	if fn == nil {
		return errors.New("回调函数不能为空")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return fmt.Errorf("打开 companyfacts.zip 失败：%w", err)
	}
	for _, f := range zr.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		base, ok := zipEntryBaseName(f)
		if !ok {
			continue
		}
		m := cikJSONPattern.FindStringSubmatch(base)
		if m == nil {
			continue
		}
		cik, err := strconv.Atoi(m[1])
		if err != nil || cik <= 0 {
			continue
		}
		body, err := readZipEntry(f, maxBulkEntryBytes)
		if err != nil {
			return err
		}
		if err := fn(cik, f.Name, body); err != nil {
			return err
		}
	}
	return nil
}

// WalkCompanyFactsZipFileRaw 打开本地 companyfacts.zip 并调用 WalkCompanyFactsZipRaw 流式遍历。
func WalkCompanyFactsZipFileRaw(ctx context.Context, zipPath string, fn func(cik int, fileName string, body []byte) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	f, err := os.Open(zipPath)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	return WalkCompanyFactsZipRaw(ctx, f, info.Size(), fn)
}

// WalkCompanyFactsZip 流式遍历 companyfacts.zip，逐条目调用 ParseFacts 并通过 fn 交付。
// 对没有 US GAAP 或 IFRS 财务科目的空壳公司（ErrNoXBRL）安全跳过，不中断整包遍历。
func WalkCompanyFactsZip(ctx context.Context, r io.ReaderAt, size int64, fn func(cik int, facts *Facts) error) error {
	if fn == nil {
		return errors.New("回调函数不能为空")
	}
	return WalkCompanyFactsZipRaw(ctx, r, size, func(cik int, fileName string, body []byte) error {
		facts, err := ParseFacts(cik, body)
		if errors.Is(err, ErrNoXBRL) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("解析 %s 失败：%w", fileName, err)
		}
		return fn(cik, facts)
	})
}

// WalkCompanyFactsZipFile 打开本地 companyfacts.zip 并调用 WalkCompanyFactsZip 流式遍历。
func WalkCompanyFactsZipFile(ctx context.Context, zipPath string, fn func(cik int, facts *Facts) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	f, err := os.Open(zipPath)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	return WalkCompanyFactsZip(ctx, f, info.Size(), fn)
}

// DownloadSubmissionsZip 流式下载官方 submissions.zip 到 w，复用 Client 的 User-Agent、全局限速与 ctx 取消语义。
func (c *Client) DownloadSubmissionsZip(ctx context.Context, w io.Writer) (int64, error) {
	return c.downloadBulk(ctx, SubmissionsZipURL, w)
}

// DownloadCompanyFactsZip 流式下载官方 companyfacts.zip 到 w，复用 Client 的 User-Agent、全局限速与 ctx 取消语义。
func (c *Client) DownloadCompanyFactsZip(ctx context.Context, w io.Writer) (int64, error) {
	return c.downloadBulk(ctx, CompanyFactsZipURL, w)
}

// DownloadSubmissionsZipFile 流式下载官方 submissions.zip 到指定路径（先写同目录临时文件再原子替换），不触碰 ~/.sec。
func (c *Client) DownloadSubmissionsZipFile(ctx context.Context, dstPath string) (int64, error) {
	return c.downloadBulkFile(ctx, SubmissionsZipURL, dstPath)
}

// DownloadCompanyFactsZipFile 流式下载官方 companyfacts.zip 到指定路径（先写同目录临时文件再原子替换），不触碰 ~/.sec。
func (c *Client) DownloadCompanyFactsZipFile(ctx context.Context, dstPath string) (int64, error) {
	return c.downloadBulkFile(ctx, CompanyFactsZipURL, dstPath)
}

func (c *Client) openBulk(ctx context.Context, link string) (*http.Response, error) {
	resp, err := c.open(ctx, link, -1)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusForbidden {
		resp.Body.Close()
		return nil, fmt.Errorf("SEC EDGAR 拒绝了请求（HTTP 403），请确认联系邮箱 %s 有效，或稍后再试", c.Email)
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return nil, notFoundError(link)
	}
	if err := utils.CheckStatus(resp); err != nil {
		resp.Body.Close()
		return nil, err
	}
	return resp, nil
}

func (c *Client) downloadBulk(ctx context.Context, link string, w io.Writer) (int64, error) {
	if w == nil {
		return 0, errors.New("输出写入器不能为空")
	}
	resp, err := c.openBulk(ctx, link)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return io.Copy(w, resp.Body)
}

func (c *Client) downloadBulkFile(ctx context.Context, link, dstPath string) (int64, error) {
	if strings.TrimSpace(dstPath) == "" {
		return 0, errors.New("目标路径不能为空")
	}
	resp, err := c.openBulk(ctx, link)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	dir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(dir, ".sec-bulk-*")
	if err != nil {
		return 0, err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	n, err := io.Copy(tmp, resp.Body)
	if err != nil {
		_ = tmp.Close()
		return n, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return n, err
	}
	if err := tmp.Close(); err != nil {
		return n, err
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		return n, err
	}
	cleanup = false
	return n, nil
}

func zipEntryBaseName(f *zip.File) (string, bool) {
	if f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/") || strings.HasSuffix(f.Name, "\\") {
		return "", false
	}
	normalized := strings.ReplaceAll(f.Name, "\\", "/")
	for _, seg := range strings.Split(normalized, "/") {
		if seg == "__MACOSX" {
			return "", false
		}
	}
	base := path.Base(normalized)
	if base == "" || base == "." || base == "/" || strings.HasPrefix(base, ".") {
		return "", false
	}
	if !strings.EqualFold(path.Ext(base), ".json") {
		return "", false
	}
	return base, true
}

func readZipEntry(f *zip.File, limit int64) ([]byte, error) {
	if limit > 0 && f.UncompressedSize64 > uint64(limit) {
		return nil, fmt.Errorf("%w：%s（超过 %d 字节上限）", errTooLarge, f.Name, limit)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("打开 zip 条目 %s 失败：%w", f.Name, err)
	}
	defer rc.Close()
	if limit <= 0 {
		return io.ReadAll(rc)
	}
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, fmt.Errorf("读取 zip 条目 %s 失败：%w", f.Name, err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w：%s（超过 %d 字节上限）", errTooLarge, f.Name, limit)
	}
	return data, nil
}
