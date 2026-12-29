// Package cninfo provides access to the CNINFO (巨潮资讯网) official disclosure platform.
// CNINFO is the CSRC-designated platform for listed company announcements in China,
// covering all A-share stocks across Shanghai, Shenzhen, and Beijing exchanges,
// and also mirrors HKEX announcements of Hong Kong listed companies (column=hke).
package cninfo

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
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alwqx/sec/utils"
)

const (
	stockListURL   = "https://www.cninfo.com.cn/new/data/szse_stock.json"
	hkStockListURL = "https://www.cninfo.com.cn/new/data/hke_stock.json"
	queryURL       = "https://www.cninfo.com.cn/new/hisAnnouncement/query"
	detailURL      = "https://www.cninfo.com.cn/new/disclosure/detail"
	pdfBaseURL     = "http://static.cninfo.com.cn"

	// Announcement category codes
	CategoryAnnual   = "category_ndbg_szsh"   // 年报
	CategoryHalfYear = "category_bndbg_szsh"  // 半年报
	CategoryQ1       = "category_yjdbg_szsh"  // 一季报
	CategoryQ3       = "category_sjdbg_szsh"  // 三季报
	CategoryIPO      = "category_sf_szsh"     // 首次公开发行及上市（招股书）
	CategoryProspect = "category_scgkfx_szsh" // 招股说明书公开发行
)

// ErrHKCategory 表示港股公告不支持按类别筛选：巨潮的类别代码只适用于 A 股，港股公告没有类别字段，
// 只能用标题关键字（SearchKey）筛选。
var ErrHKCategory = errors.New("港股公告不支持按类别筛选，可以用标题关键字查询")

// StockInfo holds a stock entry from the CNINFO stock list.
type StockInfo struct {
	Code     string `json:"code"`
	OrgID    string `json:"orgId"`
	Name     string `json:"zwjc"`
	Category string `json:"category"`
}

// Announcement represents a single disclosure announcement.
type Announcement struct {
	ID               string `json:"announcementId"`
	Title            string `json:"announcementTitle"`
	Time             int64  `json:"announcementTime"`
	AdjunctURL       string `json:"adjunctUrl"`
	AdjunctSize      int64  `json:"adjunctSize"` // 单位 KB
	AdjunctType      string `json:"adjunctType"`
	SecCode          string `json:"secCode"`
	SecName          string `json:"secName"`
	OrgID            string `json:"orgId"`
	TypeName         string `json:"announcementTypeName"`
	ExistFlag        int    `json:"existFlag"`
	InvalidationFlag int    `json:"invalidationFlag"`
	// Derived fields, 非 JSON 字段，由本包内部计算填充
	Date   string // YYYYMMDD，由 Time(毫秒) 字段派生
	PDFURL string // 完整 PDF 下载直链，由 AdjunctURL 派生
}

// QueryRequest holds parameters for querying announcements.
type QueryRequest struct {
	StockCode string // "{code},{orgId}" format
	Category  string // announcement category code
	StartDate string // "YYYY-MM-DD"
	EndDate   string // "YYYY-MM-DD"
	SearchKey string // full-text search keyword
	PageNum   int
	PageSize  int
}

// QueryResponse wraps the CNINFO API response.
type QueryResponse struct {
	Total      int             `json:"totalAnnouncement"`
	TotalPages int             `json:"totalpages"`
	HasMore    bool            `json:"hasMore"`
	Data       []*Announcement `json:"announcements"`
}

// columnForCode determines the exchange column parameter from a stock code.
// QueryIPOByDateRange 按公告日期范围查询 IPO / 发行相关公告。
// CNINFO 按 seDate 参数做过滤：seDate = "{start} ~ {end}"，其中日期格式为 YYYY-MM-DD。
// 返回范围为 (start, end) 区间内所有 category_sf_szsh 公告（亦含少量 scgkfx）。
func QueryIPOByDateRange(ctx context.Context, startDate, endDate string, max int) ([]*Announcement, error) {
	const pageSize = 30 // cninfo pageSize 固定 30（见 QueryAnnouncements 内部约束）
	items := make([]*Announcement, 0)
	pageNum := 1

	for {
		req := &QueryRequest{
			Category:  CategoryIPO,
			PageNum:   pageNum,
			PageSize:  pageSize,
			StartDate: startDate,
			EndDate:   endDate,
		}

		resp, err := QueryAnnouncements(ctx, req)
		if err != nil {
			return items, fmt.Errorf("QueryIPOByDateRange: %w", err)
		}
		if resp == nil || len(resp.Data) == 0 {
			break
		}

		for _, a := range resp.Data {
			if a == nil {
				continue
			}
			if a.Time > 0 {
				a.Date = time.Unix(a.Time/1000, 0).In(Beijing).Format("20060102")
			}
			// if a.AdjunctURL != "" && !strings.HasPrefix(a.AdjunctURL, "http") {
			// 	a.PDFURL = "http://static.cninfo.com.cn/" + strings.TrimLeft(a.AdjunctURL, "/")
			// } else {
			// 	a.PDFURL = a.AdjunctURL
			// }
			a.PDFURL = resolvePDFURL(a)
			items = append(items, a)
			if max > 0 && len(items) >= max {
				return items, nil
			}
		}
		if !resp.HasMore {
			break
		}
		pageNum++
	}
	return items, nil
}

func columnForCode(code string) string {
	if IsHKCode(code) {
		return "hke"
	}
	if len(code) < 2 {
		return "szse"
	}
	switch code[:2] {
	case "60", "68":
		return "sse"
	case "83", "87", "43", "40":
		return "bj"
	default:
		return "szse"
	}
}

// plateForCode determines the plate parameter (market segment).
func plateForCode(code string) string {
	if len(code) < 2 {
		return "sz;sh"
	}
	switch code[:2] {
	case "60", "68":
		return "sh"
	case "83", "87", "43", "40":
		return "bj"
	default:
		return "sz"
	}
}

// ErrStockNotFound 表示巨潮资讯的证券列表里没有这个代码（已按限频规则重新下载过列表）。
var ErrStockNotFound = errors.New("巨潮资讯没有这只证券")

const (
	// stockListTTL 是本地证券列表缓存的有效期。
	stockListTTL = 24 * time.Hour
	// stockListRefreshCooldown 是缓存里查不到代码时两次重新下载之间的最短间隔，
	// 避免反复查询不存在的代码时每次都下载几 MB 的列表。
	stockListRefreshCooldown = 10 * time.Minute
)

// nowFunc 在测试中替换。
var nowFunc = time.Now

// readStockListFile 读取证券列表缓存文件，测试中替换以统计读盘次数。
var readStockListFile = os.ReadFile

// stockList 是巨潮资讯的一份证券列表（A 股或港股）及其本地缓存和限频状态。
type stockList struct {
	url string
	// cacheFile 返回本地缓存路径，测试中替换。
	cacheFile func() string
	// fetch 下载列表，为 nil 时用 download，测试中替换。
	fetch func(ctx context.Context) ([]*StockInfo, error)

	// sem 串行化缓存未命中时的重新下载（容量 1 的信号量，等待时能响应 ctx 取消）。
	sem chan struct{}
	// lastAttempt 是进程内上次尝试重新下载的时间，上游故障没能更新缓存文件时也能限频；
	// lastErr 是那次下载的错误，冷却期内原样返回，不把上游故障误报为 ErrStockNotFound。
	// 两者只在持有 sem 时读写。
	lastAttempt time.Time
	lastErr     error

	// mu 保护 parsed。
	mu sync.Mutex
	// loadMu 串行化读盘解析，冷启动时并发查询只解析一次文件。
	loadMu sync.Mutex
	// parsed 是进程内已解析的列表，按缓存文件的身份（路径、文件、大小、修改时间）失效，
	// 同一进程反复查询时不用每次读盘、解析约 600 KB 的 JSON。
	parsed *parsedStockList
}

// parsedStockList 是解析好的证券列表及其来源文件。
type parsedStockList struct {
	stocks []*StockInfo
	byCode map[string]*StockInfo
	// path、file 是列表对应的缓存文件；file 为 nil 表示缓存文件没写成功，只在进程内保存。
	path string
	file os.FileInfo
	// modTime 是缓存文件的修改时间，没写成文件时是下载时间，用于判断 TTL。
	modTime time.Time
}

func newParsedStockList(stocks []*StockInfo, path string, file os.FileInfo, modTime time.Time) *parsedStockList {
	byCode := make(map[string]*StockInfo, len(stocks))
	for _, s := range stocks {
		// 和原来的线性查找一致：代码重复时取第一条。
		if s != nil {
			if _, ok := byCode[s.Code]; !ok {
				byCode[s.Code] = s
			}
		}
	}
	return &parsedStockList{stocks: stocks, byCode: byCode, path: path, file: file, modTime: modTime}
}

// find 按代码查找证券，p 为 nil 时返回 nil。
func (p *parsedStockList) find(code string) *StockInfo {
	if p == nil {
		return nil
	}
	return p.byCode[code]
}

// sameFile 判断 info 是否就是解析时的那个缓存文件：其他进程原子替换（新 inode）或改写（大小、修改时间变化）后不再命中。
func (p *parsedStockList) sameFile(path string, info os.FileInfo) bool {
	return p.file != nil && p.path == path && os.SameFile(p.file, info) &&
		p.file.Size() == info.Size() && p.file.ModTime().Equal(info.ModTime())
}

func (l *stockList) memory() *parsedStockList {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.parsed
}

func (l *stockList) remember(p *parsedStockList) {
	l.mu.Lock()
	l.parsed = p
	l.mu.Unlock()
}

// rememberIf 只在进程内缓存仍是 old 时替换为 p，读盘期间下载刚存入的新列表不会被覆盖。
func (l *stockList) rememberIf(old, p *parsedStockList) {
	l.mu.Lock()
	if l.parsed == old {
		l.parsed = p
	}
	l.mu.Unlock()
}

var (
	// aShareStocks 是沪深北 A 股的证券列表。
	aShareStocks = newStockListSource(stockListURL, "cninfo_stocks.json")
	// hkStocks 是港股的证券列表。代码是 5 位，和 A 股的 6 位代码不会混淆。
	hkStocks = newStockListSource(hkStockListURL, "cninfo_hk_stocks.json")
)

func newStockListSource(url, cacheName string) *stockList {
	return &stockList{url: url, cacheFile: func() string { return stockListCachePath(cacheName) }, sem: make(chan struct{}, 1)}
}

// stockListFor 按代码选择证券列表：5 位数字是港股，其余是 A 股。
func stockListFor(code string) *stockList {
	if IsHKCode(code) {
		return hkStocks
	}
	return aShareStocks
}

// IsHKCode 判断是不是 5 位数字的港股代码，如 00700。
func IsHKCode(code string) bool {
	if len(code) != 5 {
		return false
	}
	for _, c := range code {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// stockListCachePath returns the path for caching a stock list JSON.
// Uses ~/.sec/cache/ directory, falling back to os.TempDir if unavailable.
func stockListCachePath(name string) (path string) {
	dir, err := utils.SecDir("cache")
	if err != nil {
		path = filepath.Join(os.TempDir(), "sec_"+name)
		slog.Warn("stockListCachePath err and use tmp dir", "error", err, "tmp_path", path)
	} else {
		path = filepath.Join(dir, name)
	}

	return
}

// stockListPayload 是巨潮资讯证券列表接口和本地缓存文件的格式。
type stockListPayload struct {
	StockList []*StockInfo `json:"stockList"`
}

// parseStockList 解析证券列表，空列表视为无效，避免把异常响应当成有效数据。
func parseStockList(data []byte) ([]*StockInfo, error) {
	var payload stockListPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, fmt.Errorf("parse stock list: %w", err)
	}
	if len(payload.StockList) == 0 {
		return nil, errors.New("parse stock list: empty stockList")
	}
	return payload.StockList, nil
}

// loadCache 读取未过期的本地证券列表缓存，同时返回缓存文件的修改时间。
// 缓存文件没变时直接用进程内已解析的列表，只 stat 不读盘；文件被其他进程更新后重新读取、解析。
// 下载成功但缓存文件没写成（如缓存目录不可写）时，TTL 内用进程内的列表，除非之后出现了更新的缓存文件。
func (l *stockList) loadCache(ctx context.Context) (*parsedStockList, time.Time, bool) {
	if r := l.checkMemory(); r.decided {
		return r.list, r.modTime, r.ok
	}
	// 需要读盘时串行化：拿到锁后重新检查，等待期间其他调用可能已经解析好了同一个文件。
	l.loadMu.Lock()
	defer l.loadMu.Unlock()
	r := l.checkMemory()
	if r.decided {
		return r.list, r.modTime, r.ok
	}
	path, info := r.path, r.info
	data, err := readStockListFile(path)
	if err != nil {
		return nil, info.ModTime(), false
	}
	stocks, err := parseStockList(data)
	if err != nil {
		slog.ErrorContext(ctx, "GetStockList invalid cache", "path", path, "error", err)
		return nil, info.ModTime(), false
	}
	p := newParsedStockList(stocks, path, info, info.ModTime())
	// 读文件期间文件可能又被替换：只有读前读后是同一个文件时才记住，否则下次再读；
	// 读盘期间下载更新过进程内缓存时也不覆盖。
	if after, err := os.Stat(path); err == nil && p.sameFile(path, after) {
		l.rememberIf(r.mem, p)
	}
	return p, info.ModTime(), true
}

// memoryCheck 是只用 stat 检查进程内缓存的结果。
type memoryCheck struct {
	// decided 为 true 时 list、modTime、ok 就是 loadCache 的结果，不用读盘；
	// 否则需要读取、解析 path，info 是它的 stat 结果，mem 是检查时的进程内缓存。
	decided bool
	list    *parsedStockList
	modTime time.Time
	ok      bool

	path string
	info os.FileInfo
	mem  *parsedStockList
}

func (l *stockList) checkMemory() memoryCheck {
	path := l.cacheFile()
	mem := l.memory()
	info, statErr := os.Stat(path)
	switch {
	case mem != nil && mem.file == nil && mem.path == path && nowFunc().Sub(mem.modTime) <= stockListTTL &&
		(statErr != nil || !info.ModTime().After(mem.modTime)):
		return memoryCheck{decided: true, list: mem, modTime: mem.modTime, ok: true}
	case statErr != nil:
		return memoryCheck{decided: true}
	case nowFunc().Sub(info.ModTime()) > stockListTTL:
		return memoryCheck{decided: true, modTime: info.ModTime()}
	case mem != nil && mem.sameFile(path, info):
		return memoryCheck{decided: true, list: mem, modTime: info.ModTime(), ok: true}
	}
	return memoryCheck{path: path, info: info, mem: mem}
}

// writeStockListCache 先写临时文件再改名，同时查询公告的调用（如问答同一轮查两家公司）不会读到写了一半的缓存。
// 返回改名前临时文件的信息：改名不改变文件身份和修改时间，用来让进程内缓存对应到这个文件。
func writeStockListCache(path string, data []byte) (os.FileInfo, error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".cninfo-stocks-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if err := os.Chmod(f.Name(), 0644); err != nil {
		return nil, err
	}
	info, err := os.Stat(f.Name())
	if err != nil {
		return nil, err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return nil, err
	}
	return info, nil
}

// download 从巨潮资讯下载证券列表。只有 HTTP 200 且解析出非空列表时才写入缓存，
// 上游返回错误页或拦截页时不会覆盖本地有效的缓存。
func (l *stockList) download(ctx context.Context) (*parsedStockList, error) {
	resp, err := utils.MakeRequest(ctx, http.MethodGet, l.url, nil, nil, 0)
	if err != nil {
		return nil, fmt.Errorf("fetch stock list: %w", err)
	}
	defer resp.Body.Close()
	if err := utils.CheckStatus(resp); err != nil {
		return nil, fmt.Errorf("fetch stock list: %w", err)
	}

	body, err := utils.ReadBody(resp.Body, 0)
	if err != nil {
		return nil, fmt.Errorf("fetch stock list: %w", err)
	}
	stocks, err := parseStockList(body)
	if err != nil {
		return nil, err
	}
	path := l.cacheFile()
	info, err := writeStockListCache(path, body)
	if err != nil {
		slog.WarnContext(ctx, "failed to cache stock list", "error", err)
		return newParsedStockList(stocks, path, nil, nowFunc()), nil
	}
	return newParsedStockList(stocks, path, info, info.ModTime()), nil
}

// fetchList 下载列表并记到进程内缓存。
func (l *stockList) fetchList(ctx context.Context) (*parsedStockList, error) {
	var (
		p   *parsedStockList
		err error
	)
	if l.fetch != nil {
		var stocks []*StockInfo
		if stocks, err = l.fetch(ctx); err == nil {
			p = newParsedStockList(stocks, l.cacheFile(), nil, nowFunc())
		}
	} else {
		p, err = l.download(ctx)
	}
	if err != nil {
		return nil, err
	}
	l.remember(p)
	return p, nil
}

// GetStockList fetches the full A-share stock-to-orgId mapping from CNINFO.
// 本地缓存有效期 24 小时，过期或无效时重新下载。进程内复用已解析的列表，返回的切片和元素调用方不要修改。
func GetStockList(ctx context.Context) ([]*StockInfo, error) {
	p, _, _, err := aShareStocks.get(ctx)
	if err != nil {
		return nil, err
	}
	return p.stocks, nil
}

// get 返回证券列表、缓存文件修改时间，以及列表是否是本次刚下载的。
func (l *stockList) get(ctx context.Context) (list *parsedStockList, modTime time.Time, fetched bool, err error) {
	if list, modTime, ok := l.loadCache(ctx); ok {
		slog.DebugContext(ctx, "GetStockList get cache")
		return list, modTime, false, nil
	}
	list, err = l.fetchList(ctx)
	return list, time.Time{}, true, err
}

func stockNotFound(code string) error {
	return fmt.Errorf("%w: %s", ErrStockNotFound, code)
}

// LookupOrgID finds the orgId for a given stock code: 6 位 A 股代码或 5 位港股代码（如 00700）。
// orgId 不能由代码推出（港股有 gshk0000700，也有 9900042435），必须查列表；
// 查询公告时 orgId 不对，巨潮会返回全市场公告，所以找不到时报错，不能带着空 orgId 查询。
// 缓存里没有这个代码时绕过缓存重新下载一次列表（刚上市的股票），重新下载受冷却时间限制：
// 缓存文件修改时间（跨进程）和进程内上次尝试时间都要超过 stockListRefreshCooldown。
// 列表里确实没有这个代码时返回包装了 ErrStockNotFound 的错误；下载失败（包括冷却期内上次下载失败）返回上游错误。
func LookupOrgID(ctx context.Context, code string) (string, string, error) {
	return stockListFor(code).lookup(ctx, code)
}

func (l *stockList) lookup(ctx context.Context, code string) (string, string, error) {
	list, modTime, fetched, err := l.get(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "LookupOrgID", "error", err)
		return "", "", err
	}
	if s := list.find(code); s != nil {
		return s.OrgID, s.Name, nil
	}
	// 列表是刚下载的，不用再下载一次。
	if fetched {
		return "", "", stockNotFound(code)
	}

	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	select {
	case l.sem <- struct{}{}:
	case <-ctx.Done():
		return "", "", ctx.Err()
	}
	defer func() { <-l.sem }()

	// 等待期间其他调用可能已经更新了缓存：文件修改时间变了才重新读取。
	if info, err := os.Stat(l.cacheFile()); err == nil && !info.ModTime().Equal(modTime) {
		if cached, mt, ok := l.loadCache(ctx); ok {
			modTime = mt
			if s := cached.find(code); s != nil {
				return s.OrgID, s.Name, nil
			}
		}
	}

	now := nowFunc()
	if !l.lastAttempt.IsZero() && now.Sub(l.lastAttempt) < stockListRefreshCooldown {
		if l.lastErr != nil {
			return "", "", fmt.Errorf("巨潮资讯证券列表刷新失败，%s 内不再重试：%w", stockListRefreshCooldown, l.lastErr)
		}
		return "", "", stockNotFound(code)
	}
	if now.Sub(modTime) < stockListRefreshCooldown {
		return "", "", stockNotFound(code)
	}

	prevAttempt := l.lastAttempt
	l.lastAttempt = now
	slog.InfoContext(ctx, "LookupOrgID code not in cached stock list, refreshing", "code", code)
	list, err = l.fetchList(ctx)
	if err != nil {
		if ctx.Err() != nil {
			// 调用方取消或超时不是上游故障，不占用冷却时间。
			l.lastAttempt = prevAttempt
			return "", "", err
		}
		l.lastErr = err
		slog.ErrorContext(ctx, "LookupOrgID refresh", "error", err)
		return "", "", err
	}
	l.lastErr = nil
	if s := list.find(code); s != nil {
		return s.OrgID, s.Name, nil
	}
	return "", "", stockNotFound(code)
}

// QueryIPOs 查询指定股票的 IPO 相关公告（招股书、发行公告等）。
// 覆盖 category_sf_szsh（首次公开发行及上市），并在返回时解析 PDF 直链。
func QueryIPOs(ctx context.Context, stockCode string, size int) ([]*Announcement, error) {
	if size <= 0 || size > 5000 {
		size = 30
	}
	req := &QueryRequest{
		StockCode: stockCode,
		Category:  CategoryIPO,
		PageSize:  size,
	}

	resp, err := QueryAnnouncements(ctx, req)
	if err != nil {
		return nil, err
	}

	// 对每个公告解析 PDF 直链 & 日期（由 Time(ms) 派生）
	out := make([]*Announcement, 0)
	for _, a := range resp.Data {
		if a == nil {
			continue
		}
		// 从毫秒时间戳派生日期（YYYYMMDD）
		if a.Time > 0 {
			a.Date = time.Unix(a.Time/1000, 0).In(Beijing).Format("20060102")
		}

		// 解析 PDF 直链：优先用 AdjunctURL 直接拼接，
		// 否则构造 detail 链接
		// if a.AdjunctURL != "" && !strings.HasPrefix(a.AdjunctURL, "http") {
		// 	a.PDFURL = "http://static.cninfo.com.cn/" + strings.TrimLeft(a.AdjunctURL, "/")
		// } else {
		// 	a.PDFURL = a.AdjunctURL
		// }
		a.PDFURL = resolvePDFURL(a)

		if a.PDFURL == "" {
			a.PDFURL = fmt.Sprintf("https://www.cninfo.com.cn/new/disclosure/detail?stockCode=%s&announcementId=%s&orgId=%s",
				a.SecCode, a.ID, a.OrgID)
		}
		out = append(out, a)
	}
	return out, nil
}

// QueryAnnouncements queries CNINFO for announcements matching the request.
func QueryAnnouncements(ctx context.Context, req *QueryRequest) (*QueryResponse, error) {
	if req == nil {
		return nil, fmt.Errorf("req is nil")
	}

	pageNum := req.PageNum
	if pageNum <= 0 {
		pageNum = 1
	}
	// 经过在页面 https://www.cninfo.com.cn/new/disclosure/stock?stockCode=600036&orgId=gssh0600036&sjstsBond=false#latestAnnouncement
	// 测试，page-size=30 是固定的，如果调整成其它值，会导致查询参数失效，默认返回第一页的结果
	pageSize := req.PageSize
	if req.PageSize != 30 {
		slog.DebugContext(ctx, "QueryAnnouncements page is fixed to 30", "PageSize", req.PageSize)
		pageSize = 30
	}

	// Determine column and plate from stock code
	codeOnly := req.StockCode
	if idx := strings.Index(codeOnly, ","); idx > 0 {
		codeOnly = codeOnly[:idx]
	}
	// stock 参数的 orgId 缺失或不对时巨潮不报错，而是返回全市场公告（港股约 210 万条），
	// 调用方必须先用 LookupOrgID 查到 orgId。
	if req.StockCode != "" {
		code, org, ok := strings.Cut(req.StockCode, ",")
		if !ok || strings.TrimSpace(code) == "" || strings.TrimSpace(org) == "" {
			return nil, fmt.Errorf("query announcements: stock 参数须为 \"代码,orgId\"，实际为 %q", req.StockCode)
		}
	}
	column := columnForCode(codeOnly)
	if column == "hke" && req.Category != "" {
		return nil, ErrHKCategory
	}

	form := url.Values{}
	form.Set("pageNum", strconv.Itoa(pageNum))
	form.Set("pageSize", strconv.Itoa(pageSize))
	form.Set("column", column)
	form.Set("tabName", "fulltext")
	// form.Set("sortName", "announcementTime")
	// form.Set("sortType", "desc")
	form.Set("isHLtitle", "true")

	if req.StockCode != "" {
		form.Set("stock", req.StockCode)
	}
	if req.Category != "" {
		form.Set("category", req.Category)
	}
	if req.StartDate != "" && req.EndDate != "" {
		form.Set("seDate", req.StartDate+"~"+req.EndDate)
	}
	if req.SearchKey != "" {
		form.Set("searchkey", req.SearchKey)
	}

	// CNINFO requires specific headers
	headers := http.Header{}
	headers.Set("X-Requested-With", "XMLHttpRequest")
	headers.Set("Referer", "https://www.cninfo.com.cn/new/commonUrl/pageOfSearch?url=disclosure/list/search")
	headers.Set("Accept", "application/json, text/javascript, */*; q=0.01")

	// Send parameters as query string in a POST request
	reqURL := queryURL + "?" + form.Encode()

	slog.DebugContext(ctx, "QueryAnnouncements", "params", form.Encode(), "reqURL", reqURL)

	resp, err := utils.MakeRequest(ctx, http.MethodPost, reqURL, headers, nil, 0)
	if err != nil {
		slog.ErrorContext(ctx, "QueryAnnouncements failed request", "url", reqURL)
		return nil, fmt.Errorf("query announcements: %w", err)
	}
	defer resp.Body.Close()

	body, err := utils.ReadBody(resp.Body, 0)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		slog.ErrorContext(ctx, "QueryAnnouncements http status code", "code", resp.StatusCode, "body", string(body))
		return nil, fmt.Errorf("invalid status code %d", resp.StatusCode)
	}

	var qr QueryResponse
	if err := json.Unmarshal(body, &qr); err != nil {
		return nil, fmt.Errorf("parse response: %w", err)
	}

	return &qr, nil
}

// resolvePDFURL
func resolvePDFURL(a *Announcement) string {
	if a.AdjunctURL != "" && !strings.HasPrefix(a.AdjunctURL, "http") {
		return pdfBaseURL + "/" + strings.TrimLeft(a.AdjunctURL, "/")
	}
	if a.AdjunctURL != "" {
		return a.AdjunctURL
	}
	return fmt.Sprintf("%s?stockCode=%s&announcementId=%s&orgId=%s", detailURL, a.SecCode, a.ID, a.OrgID)
}

// PDFDownloadResult holds the result of downloading a PDF.
type PDFDownloadResult struct {
	Title    string
	Year     string
	FilePath string
	FileSize int64
}

// DownloadPDF downloads an announcement PDF from the CNINFO CDN.
func DownloadPDF(ctx context.Context, adjunctURL, destPath string) error {
	fullURL, err := url.JoinPath(pdfBaseURL, adjunctURL)
	if err != nil {
		slog.ErrorContext(ctx, "failed to JoinPath", "error", err)
		return err
	}
	resp, err := utils.MakeRequest(ctx, http.MethodGet, fullURL, nil, nil, 10*time.Minute)
	if err != nil {
		slog.ErrorContext(ctx, "failed to download PDF", "fullURL", fullURL, "error", err)
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download PDF returned status %d", resp.StatusCode)
	}

	if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
		return err
	}

	f, err := os.Create(destPath)
	if err != nil {
		return err
	}
	defer f.Close()

	written, err := io.Copy(f, resp.Body)
	if err != nil {
		return err
	}

	slog.Info("downloaded PDF", "path", destPath, "size", written)
	return nil
}
