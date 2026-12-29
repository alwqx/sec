// Package edgar 读取美国证监会 EDGAR 的官方数据：股票代码对照表、公司申报列表和申报原文。
// SEC 要求自动程序在 User-Agent 里写明身份和联系邮箱，并限制每秒最多 10 个请求。
// 文档：https://www.sec.gov/search-filings/edgar-application-programming-interfaces
package edgar

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alwqx/sec/utils"
	"github.com/alwqx/sec/version"
)

const (
	tickersURL     = "https://www.sec.gov/files/company_tickers.json"
	submissionsURL = "https://data.sec.gov/submissions/"
	archivesURL    = "https://www.sec.gov/Archives/edgar/data/"
	// tickersTTL 是代码对照表的缓存时间，SEC 每天更新一次。
	tickersTTL = 24 * time.Hour
)

// minInterval 让请求不超过每秒 10 个。测试时调小，避免每个 mock 请求都真实等待。
var minInterval = 110 * time.Millisecond

// errTooLarge 表示文件超过 getLimit 的上限。
var errTooLarge = errors.New("文件太大")

// ErrNotFound 表示 SEC 没有这个股票代码，比如只在美国上市交易、不向 SEC 申报的证券。
var ErrNotFound = errors.New("SEC EDGAR 没有这个股票代码")

// Client 访问 EDGAR。Email 是写在 User-Agent 里的联系邮箱。
type Client struct {
	Email string
	// AppName 是写在 User-Agent 前缀里的可选应用标识（如 "opensec/1.0.0"）；
	// 为空或仅空白时默认使用 "alwqx-sec/" + version.Version。不能包含换行符或控制字符。
	AppName string
	// CacheDir 为空时使用 ~/.sec/cache/edgar。
	CacheDir string
	// DisableDiskCache 为 true 时禁用本地磁盘缓存（不调用 utils.SecDir，不创建或读写本地文件），
	// 仍保留进程内内存缓存、全局限速与 ctx 取消语义；优先级高于 CacheDir。
	DisableDiskCache bool

	mu   sync.Mutex
	subs map[int]*submissions // 本 Client 已读取的申报列表
}

var throttle struct {
	sync.Mutex
	last time.Time
}

// wait 保证两次请求之间至少间隔 minInterval，多个 goroutine 共用。
func wait(ctx context.Context) error {
	// 已取消的 ctx 直接返回，不占用限速名额；否则间隔很短时 select 可能随机选中计时器而照常发请求。
	if err := ctx.Err(); err != nil {
		return err
	}
	throttle.Lock()
	next := throttle.last.Add(minInterval)
	now := time.Now()
	if next.Before(now) {
		next = now
	}
	throttle.last = next
	throttle.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Until(next)):
		return nil
	}
}

// notFoundError 是 HTTP 404，比如申报没有某个附件。
type notFoundError string

func (e notFoundError) Error() string {
	return fmt.Sprintf("SEC EDGAR 找不到 %s（HTTP 404）", string(e))
}

func (c *Client) userAgent() (string, error) {
	for i := 0; i < len(c.AppName); i++ {
		b := c.AppName[i]
		if (b < 0x20 && b != '\t') || b == 0x7f {
			return "", errors.New("SEC 应用标识不能包含换行符或控制字符")
		}
	}
	app := strings.TrimSpace(c.AppName)
	if app == "" {
		app = "alwqx-sec/" + version.Version
	}
	return app + " " + c.Email, nil
}

// get 请求 EDGAR，返回正文。403 时说明多半是联系邮箱缺失或被拒绝。
func (c *Client) get(ctx context.Context, link string) ([]byte, error) {
	return c.getLimit(ctx, link, 0)
}

// open 发送带 User-Agent 和全局限速的 GET 请求。
// timeout 大于 0 时使用 utils.MakeRequest（含超时与连接失败重试）；
// timeout 小于 0 时不设整包超时（用于流式下载大文件），由 ctx 控制取消与截止时间。
func (c *Client) open(ctx context.Context, link string, timeout time.Duration) (*http.Response, error) {
	if c.Email == "" {
		return nil, errors.New("没有配置 SEC 联系邮箱，请用 sec config set sec-edgar-email 设置")
	}
	ua, err := c.userAgent()
	if err != nil {
		return nil, err
	}
	if err := wait(ctx); err != nil {
		return nil, err
	}
	if timeout < 0 {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", ua)
		return (&http.Client{}).Do(req)
	}
	headers := http.Header{}
	headers.Set("User-Agent", ua)
	return utils.MakeRequest(ctx, http.MethodGet, link, headers, nil, timeout)
}

// getLimit 同 get，limit 大于 0 时正文最多读 limit 字节，超过时报错，不把整个文件读进内存。
func (c *Client) getLimit(ctx context.Context, link string, limit int64) ([]byte, error) {
	resp, err := c.open(ctx, link, 60*time.Second)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("SEC EDGAR 拒绝了请求（HTTP 403），请确认联系邮箱 %s 有效，或稍后再试", c.Email)
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, notFoundError(link)
	}
	if err := utils.CheckStatus(resp); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return io.ReadAll(resp.Body)
	}
	if resp.ContentLength > limit {
		return nil, errTooLarge
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err == nil && int64(len(body)) > limit {
		return nil, errTooLarge
	}
	return body, err
}

func (c *Client) cacheDir() (string, error) {
	if c.DisableDiskCache {
		return "", nil
	}
	if c.CacheDir != "" {
		return c.CacheDir, nil
	}
	return utils.SecDir("cache", "edgar")
}

// Company 是一家向 SEC 申报的公司。
type Company struct {
	CIK    int    `json:"cik"`
	Ticker string `json:"ticker"`
	Name   string `json:"name"`
}

// NormalizeTicker 把 $AAPL、brk.b 这样的写法转成 SEC 的格式：大写，类别股用连字符，比如 BRK-B。
func NormalizeTicker(ticker string) string {
	ticker = strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(ticker), "$")))
	return strings.ReplaceAll(ticker, ".", "-")
}

type tickerCacheEntry struct {
	loadedAt  time.Time
	companies map[string]Company
	ordered   []Company
}

// tickerCache 在进程内保存解析好的对照表，Desktop 翻页和无磁盘服务端复用时不用每次读取、解析约 1 MB 的文件。
// memory 与 disk 分开保存，避免同一进程混用 DisableDiskCache 与磁盘缓存客户端时互相误命中或驱逐。
var tickerCache struct {
	sync.Mutex
	memory  tickerCacheEntry
	diskDir string
	disk    tickerCacheEntry
}

// loadTickers 读取代码对照表：进程内和磁盘都缓存 24 小时。缓存过期时重新下载，下载失败时用旧缓存；
// 磁盘缓存解析失败（比如写到一半）时也重新下载。DisableDiskCache 为 true 时仅使用进程内缓存，不触碰磁盘。
func (c *Client) loadTickers(ctx context.Context) (map[string]Company, []Company, error) {
	if c.DisableDiskCache {
		return c.loadTickersMemory(ctx)
	}
	dir, err := c.cacheDir()
	if err != nil {
		return nil, nil, err
	}
	tickerCache.Lock()
	defer tickerCache.Unlock()
	if tickerCache.diskDir == dir && tickerCache.disk.companies != nil && time.Since(tickerCache.disk.loadedAt) < tickersTTL {
		return tickerCache.disk.companies, tickerCache.disk.ordered, nil
	}
	path := filepath.Join(dir, "company_tickers.json")
	var (
		cached        map[string]Company
		cachedOrdered []Company
	)
	info, statErr := os.Stat(path)
	if data, err := os.ReadFile(path); err == nil {
		cached, cachedOrdered, _ = parseTickers(data)
	}
	companies, ordered, loadedAt := cached, cachedOrdered, time.Time{}
	if statErr == nil {
		loadedAt = info.ModTime()
	}
	if cached == nil || time.Since(loadedAt) > tickersTTL {
		fresh, err := c.get(ctx, tickersURL)
		var (
			parsed        map[string]Company
			parsedOrdered []Company
		)
		if err == nil {
			parsed, parsedOrdered, err = parseTickers(fresh)
		}
		switch {
		case err == nil:
			companies, ordered, loadedAt = parsed, parsedOrdered, time.Now()
			if mkErr := os.MkdirAll(dir, 0700); mkErr == nil {
				_ = utils.AtomicWrite(path, fresh)
			}
		case cached == nil:
			return nil, nil, fmt.Errorf("下载 SEC 股票代码对照表失败：%w", err)
		}
	}
	tickerCache.diskDir = dir
	tickerCache.disk = tickerCacheEntry{loadedAt: loadedAt, companies: companies, ordered: ordered}
	return companies, ordered, nil
}

// loadTickersMemory 在 DisableDiskCache 模式下读取代码对照表：仅缓存于进程内 24 小时，不触碰磁盘；
// 过期刷新遇到非取消错误时回退旧内存缓存。
func (c *Client) loadTickersMemory(ctx context.Context) (map[string]Company, []Company, error) {
	tickerCache.Lock()
	defer tickerCache.Unlock()
	if tickerCache.memory.companies != nil && time.Since(tickerCache.memory.loadedAt) < tickersTTL {
		return tickerCache.memory.companies, tickerCache.memory.ordered, nil
	}
	fresh, err := c.get(ctx, tickersURL)
	var (
		parsed        map[string]Company
		parsedOrdered []Company
	)
	if err == nil {
		parsed, parsedOrdered, err = parseTickers(fresh)
	}
	if err != nil {
		if tickerCache.memory.companies != nil && ctx.Err() == nil {
			return tickerCache.memory.companies, tickerCache.memory.ordered, nil
		}
		return nil, nil, fmt.Errorf("下载 SEC 股票代码对照表失败：%w", err)
	}
	tickerCache.memory = tickerCacheEntry{loadedAt: time.Now(), companies: parsed, ordered: parsedOrdered}
	return parsed, parsedOrdered, nil
}

func (c *Client) tickers(ctx context.Context) (map[string]Company, error) {
	companies, _, err := c.loadTickers(ctx)
	return companies, err
}

// Companies 按 SEC 代码对照表的排列顺序（大致按市值从大到小）返回不重复的公司列表。
// 同一 CIK 对应多类股票代码（如 GOOGL 与 GOOG、BRK-B 与 BRK-A）时只保留排在前面的一条，避免同行统计重复计数。
func (c *Client) Companies(ctx context.Context) ([]Company, error) {
	_, ordered, err := c.loadTickers(ctx)
	if err != nil {
		return nil, err
	}
	return append([]Company(nil), ordered...), nil
}

// parseTickers 解析对照表。文件是以 "0"、"1"… 为键的对象，按 SEC 的排列顺序处理：
// 同一个代码对应多家公司时保留排在前面的，结果不随 map 的遍历顺序变化。
func parseTickers(data []byte) (map[string]Company, []Company, error) {
	var raw map[string]struct {
		CIK    int    `json:"cik_str"`
		Ticker string `json:"ticker"`
		Title  string `json:"title"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, nil, fmt.Errorf("SEC 股票代码对照表格式无效：%w", err)
	}
	if len(raw) == 0 {
		return nil, nil, errors.New("SEC 股票代码对照表为空")
	}
	keys := make([]string, 0, len(raw))
	for key := range raw {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, errA := strconv.Atoi(keys[i])
		b, errB := strconv.Atoi(keys[j])
		if errA != nil || errB != nil {
			return keys[i] < keys[j]
		}
		return a < b
	})
	companies := make(map[string]Company, len(raw))
	seenCIK := make(map[int]bool, len(raw))
	ordered := make([]Company, 0, len(raw))
	for _, key := range keys {
		item := raw[key]
		ticker := NormalizeTicker(item.Ticker)
		company := Company{CIK: item.CIK, Ticker: ticker, Name: item.Title}
		if _, ok := companies[ticker]; !ok {
			companies[ticker] = company
		}
		if item.CIK > 0 && !seenCIK[item.CIK] {
			seenCIK[item.CIK] = true
			ordered = append(ordered, company)
		}
	}
	return companies, ordered, nil
}

// Lookup 按股票代码查找公司。
func (c *Client) Lookup(ctx context.Context, ticker string) (Company, error) {
	companies, err := c.tickers(ctx)
	if err != nil {
		return Company{}, err
	}
	company, ok := companies[NormalizeTicker(ticker)]
	if !ok {
		return Company{}, fmt.Errorf("%w：%s", ErrNotFound, ticker)
	}
	return company, nil
}

// Filing 是一份申报。
type Filing struct {
	Form               string `json:"form"`
	FilingDate         string `json:"filing_date"`
	ReportDate         string `json:"report_date"` // 报告期末，8-K 等没有报告期的申报为空
	AcceptanceDateTime string `json:"acceptance_date_time,omitempty"`
	Accession          string `json:"accession"`
	Items              string `json:"items"`       // 8-K 事项编号，比如 2.02,9.01
	Description        string `json:"description"` // 中文说明，见 Describe；不认识的类型用 SEC 的原文说明
	Size               int64  `json:"size"`
	URL                string `json:"url"`       // 主文件
	IndexURL           string `json:"index_url"` // 申报目录，包含全部附件
}

// Profile 是申报列表里的公司信息。
type Profile struct {
	CIK           int          `json:"cik"`
	Name          string       `json:"name"`
	Tickers       []string     `json:"tickers"`
	Exchanges     []string     `json:"exchanges"`
	Industry      string       `json:"industry"`
	SIC           string       `json:"sic"`
	FiscalYearEnd string       `json:"fiscal_year_end"` // MMDD
	Category      string       `json:"category"`        // 申报人类别，比如 Large accelerated filer
	Incorporation string       `json:"state_of_incorporation"`
	Address       string       `json:"business_address"`
	Phone         string       `json:"phone"`
	Website       string       `json:"website"`
	FormerNames   []FormerName `json:"former_names"`
}

// FormerName 是公司曾用名，日期为 YYYY-MM-DD。
type FormerName struct {
	Name string `json:"name"`
	From string `json:"from"`
	To   string `json:"to"`
}

type address struct {
	Street1, Street2, City, StateOrCountry, ZipCode string
	Country                                         string
}

func (a address) String() string {
	parts := []string{}
	for _, part := range []string{a.Street1, a.Street2, a.City, strings.TrimSpace(a.StateOrCountry + " " + a.ZipCode), a.Country} {
		if part = strings.TrimSpace(part); part != "" {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, ", ")
}

// recentFilings 是 submissions 中按列存储的申报列表。
type recentFilings struct {
	Accession          []string `json:"accessionNumber"`
	FilingDate         []string `json:"filingDate"`
	ReportDate         []string `json:"reportDate"`
	AcceptanceDateTime []string `json:"acceptanceDateTime"`
	Form               []string `json:"form"`
	Size               []int64  `json:"size"`
	PrimaryDocument    []string `json:"primaryDocument"`
	Description        []string `json:"primaryDocDescription"`
	Items              []string `json:"items"`
}

type submissions struct {
	CIK           string   `json:"cik"`
	Name          string   `json:"name"`
	Tickers       []string `json:"tickers"`
	Exchanges     []string `json:"exchanges"`
	Industry      string   `json:"sicDescription"`
	SIC           string   `json:"sic"`
	FiscalYearEnd string   `json:"fiscalYearEnd"`
	Category      string   `json:"category"`
	Incorporation string   `json:"stateOfIncorporationDescription"`
	Phone         string   `json:"phone"`
	Website       string   `json:"website"`
	Addresses     struct {
		Business address `json:"business"`
	} `json:"addresses"`
	FormerNames []struct {
		Name     string `json:"name"`
		From, To string
	} `json:"formerNames"`
	Filings struct {
		Recent recentFilings `json:"recent"`
		Files  []struct {
			Name       string `json:"name"`
			FilingFrom string `json:"filingFrom"`
		} `json:"files"`
	} `json:"filings"`
}

// DefaultForms 是默认列出的申报类型：年报、季报、重大事项、外国公司年报和临时报告、委托书、上市招股书。
// Form 4 等内部人交易数量很多，需要时单独指定。CLI 和 Desktop 共用。
var DefaultForms = []string{"10-K", "10-Q", "8-K", "20-F", "6-K", "40-F", "DEF 14A", "S-1", "F-1"}

// maxOlderPages 是没有指定开始日期时，为凑够结果最多再读的历史分页数。
// 高频申报的公司（比如高盛一年 1.6 万份）最近列表只覆盖约一年，按类型筛选时需要往前读。
const maxOlderPages = 10

// FilingQuery 筛选申报。Forms 为空时不按类型筛选；指定 10-K 时也包含修订版 10-K/A。日期为 YYYY-MM-DD，留空不限。
// Want 是希望得到的条数：最近列表里不够时继续读历史分页，最多 maxOlderPages 页；指定 Begin 时一直读到该日期。
type FilingQuery struct {
	Forms      []string
	Begin, End string
	Want       int
}

// FilingsResult 是查询结果。Truncated 表示读到分页上限或全文检索失败时仍未满足查询需求，结果可能不全。
type FilingsResult struct {
	Profile   *Profile
	Filings   []Filing
	Truncated bool
}

func (q FilingQuery) match(form, date string) bool {
	if (q.Begin != "" && date < q.Begin) || (q.End != "" && date > q.End) {
		return false
	}
	if len(q.Forms) == 0 {
		return true
	}
	// 基础类型同时匹配修订版，SC 13D 与 SCHEDULE 13D 等新旧类型名互相匹配（见 FormAliases）。
	for _, want := range q.Forms {
		for _, alias := range FormAliases(want) {
			if strings.EqualFold(form, alias) || strings.EqualFold(form, alias+"/A") {
				return true
			}
		}
	}
	return false
}

func (r recentFilings) filings(cik int, q FilingQuery) []Filing {
	result := []Filing{}
	for i := range r.Accession {
		if i >= len(r.Form) || i >= len(r.FilingDate) || !q.match(r.Form[i], r.FilingDate[i]) {
			continue
		}
		f := Filing{Form: r.Form[i], FilingDate: r.FilingDate[i], Accession: r.Accession[i]}
		if i < len(r.ReportDate) {
			f.ReportDate = r.ReportDate[i]
		}
		if i < len(r.AcceptanceDateTime) {
			f.AcceptanceDateTime = r.AcceptanceDateTime[i]
		}
		if i < len(r.Items) {
			f.Items = r.Items[i]
		}
		if f.Description = Describe(f.Form, f.Items); f.Description == "" && i < len(r.Description) {
			f.Description = r.Description[i]
		}
		if i < len(r.Size) {
			f.Size = r.Size[i]
		}
		folder := archivesURL + strconv.Itoa(cik) + "/" + strings.ReplaceAll(f.Accession, "-", "") + "/"
		f.IndexURL = folder + f.Accession + "-index.htm"
		f.URL = f.IndexURL
		if i < len(r.PrimaryDocument) && r.PrimaryDocument[i] != "" {
			f.URL = folder + r.PrimaryDocument[i]
		}
		result = append(result, f)
	}
	return result
}

func (data *submissions) profile(cik int) *Profile {
	p := &Profile{CIK: cik, Name: data.Name, Tickers: data.Tickers, Exchanges: unique(data.Exchanges), Industry: data.Industry, SIC: data.SIC,
		FiscalYearEnd: data.FiscalYearEnd, Category: data.Category, Incorporation: data.Incorporation, Address: data.Addresses.Business.String(),
		Phone: data.Phone, Website: data.Website, FormerNames: []FormerName{}}
	day := func(text string) string {
		if len(text) >= 10 {
			return text[:10]
		}
		return text
	}
	for _, name := range data.FormerNames {
		p.FormerNames = append(p.FormerNames, FormerName{name.Name, day(name.From), day(name.To)})
	}
	return p
}

// Profile 返回公司信息。和 Filings 读的是同一个文件，只需要公司信息时用它。
// submissions 读取公司的申报列表。同一个 Client 内复用：估值时公司资料和封面股数要读同一份列表，不用下载两次；
// 每次请求新建 Client，所以不会用到过时的列表。
func (c *Client) submissions(ctx context.Context, cik int) (*submissions, error) {
	c.mu.Lock()
	cached := c.subs[cik]
	c.mu.Unlock()
	if cached != nil {
		return cached, nil
	}
	body, err := c.get(ctx, fmt.Sprintf("%sCIK%010d.json", submissionsURL, cik))
	if err != nil {
		return nil, err
	}
	var data submissions
	if err := json.Unmarshal(body, &data); err != nil {
		return nil, fmt.Errorf("SEC 申报列表格式无效：%w", err)
	}
	c.mu.Lock()
	if c.subs == nil {
		c.subs = map[int]*submissions{}
	}
	c.subs[cik] = &data
	c.mu.Unlock()
	return &data, nil
}

func (c *Client) Profile(ctx context.Context, cik int) (*Profile, error) {
	data, err := c.submissions(ctx, cik)
	if err != nil {
		return nil, err
	}
	return data.profile(cik), nil
}

// Filings 返回公司的申报，按申报日期从新到旧。SEC 的申报列表默认只有最近约 1000 份或一年，
// 查询开始日期更早，或按类型筛选后不够 Want 条时，再读取历史分页。
func (c *Client) Filings(ctx context.Context, cik int, q FilingQuery) (*FilingsResult, error) {
	data, err := c.submissions(ctx, cik)
	if err != nil {
		return nil, err
	}
	result := &FilingsResult{Profile: data.profile(cik)}
	result.Filings = data.Filings.Recent.filings(cik, q)
	oldest := ""
	if dates := data.Filings.Recent.FilingDate; len(dates) > 0 {
		oldest = dates[len(dates)-1]
	}
	needOlder := func() bool {
		if q.Begin != "" {
			return oldest != "" && q.Begin < oldest
		}
		return q.Want > 0 && len(result.Filings) < q.Want
	}
	for i, file := range data.Filings.Files {
		if !needOlder() {
			break
		}
		if q.Begin == "" && i >= maxOlderPages {
			result.Truncated = true
			break
		}
		body, err := c.get(ctx, submissionsURL+file.Name)
		if err != nil {
			return nil, err
		}
		var older recentFilings
		if err := json.Unmarshal(body, &older); err != nil {
			return nil, fmt.Errorf("SEC 历史申报列表格式无效：%w", err)
		}
		result.Filings = append(result.Filings, older.filings(cik, q)...)
		// 历史分页从新到旧，filingFrom 是该页最早的申报日期。
		if file.FilingFrom != "" {
			oldest = file.FilingFrom
		}
	}
	// 读到分页上限还不够时，按类型用全文检索补全；全文检索失败时保留已有结果，仍标记 Truncated。
	if result.Truncated && len(q.Forms) > 0 {
		found, err := c.SearchFilings(ctx, cik, q)
		if found != nil {
			seen := map[string]bool{}
			for _, f := range result.Filings {
				seen[f.Accession] = true
			}
			for _, f := range found.Filings {
				if !seen[f.Accession] && q.match(f.Form, f.FilingDate) {
					result.Filings = append(result.Filings, f)
					seen[f.Accession] = true
				}
			}
			result.Truncated = err != nil || found.Truncated
		}
		if err != nil {
			slog.DebugContext(ctx, "SEC 全文检索未完成，保留已有申报", "cik", cik, "error", err)
		}
	}
	sort.SliceStable(result.Filings, func(i, j int) bool { return result.Filings[i].FilingDate > result.Filings[j].FilingDate })
	return result, nil
}

// IsDocumentURL 判断链接是否是 SEC 申报目录下的文件：https、www.sec.gov、路径在 /Archives/edgar/data/ 下，
// 不含 .. 等需要规范化的部分。
func IsDocumentURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "www.sec.gov" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	return path.Clean(u.Path) == u.Path && !strings.Contains(u.Path, "..") && !strings.Contains(u.EscapedPath(), "%") && strings.HasPrefix(u.Path, "/Archives/edgar/data/")
}

// Download 下载申报文件，只允许 sec.gov 的申报目录。
func (c *Client) Download(ctx context.Context, link string) ([]byte, error) {
	if !IsDocumentURL(link) {
		return nil, fmt.Errorf("不是 SEC 申报文件地址：%s", link)
	}
	return c.get(ctx, link)
}

// unique 去掉重复项，保持原顺序。交易所列表按证券排列，同一交易所上市的优先股会重复出现。
func unique(items []string) []string {
	seen := map[string]bool{}
	result := []string{}
	for _, item := range items {
		if item != "" && !seen[item] {
			seen[item] = true
			result = append(result, item)
		}
	}
	return result
}
