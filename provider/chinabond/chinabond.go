// Package chinabond 采集中债官方国债收益率曲线。
package chinabond

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/alwqx/sec/utils"
)

const CoverageStart = "20060301"

const (
	chinaBondOrigin    = "https://yield.chinabond.com.cn"
	historyQueryPath   = "/cbweb-czb-web/czb/historyQuery"
	defaultCacheTTL    = 6 * time.Hour
	historicalCacheTTL = 30 * 24 * time.Hour
	// HistoryQueryURL 是中债收益率曲线历史查询接口。
	HistoryQueryURL = chinaBondOrigin + historyQueryPath
)

// Client 支持中债国债收益率曲线的原子磁盘缓存与强制刷新。
type Client struct {
	CacheDir string
	Refresh  bool
	Now      func() time.Time
}

// NewClient 创建中债客户端；cacheDir 为空时禁用磁盘缓存。
func NewClient(cacheDir string) *Client {
	return &Client{CacheDir: cacheDir}
}

type cachedChinaBond struct {
	SourceURL string    `json:"source_url"`
	Start     string    `json:"start"`
	End       string    `json:"end"`
	FetchedAt time.Time `json:"fetched_at"`
	Body      string    `json:"body"`
}

// ChinaBondItem 恢复PR #66删除的官方日期行结构，空字符串和null字段均表示未提供值。
type ChinaBondItem struct {
	Date        string `json:"workTime"`
	ThreeMonth  string `json:"threeMonth"`
	SixMonth    string `json:"sixMonth"`
	OneYear     string `json:"oneYear"`
	TwoYear     string `json:"twoYear"`
	ThreeYear   string `json:"threeYear"`
	FiveYear    string `json:"fiveYear"`
	SevenYear   string `json:"sevenYear"`
	TenYear     string `json:"tenYear"`
	FifteenYear string `json:"fifteenYear"`
	TwentyYear  string `json:"twentyYear"`
	ThirtyYear  string `json:"thirtyYear"`
	Qxmc        string `json:"qxmc"`
}

// GetChinaBondReq 起止日期为YYYY-MM-DD，单次区间不超过一年。
type GetChinaBondReq struct{ Start, End string }

type GetChinaBondResp struct {
	HeList    []*ChinaBondItem `json:"heList"`
	Flag      string           `json:"flag"`
	SourceURL string           `json:"-"`
	FetchedAt time.Time        `json:"-"`
	RawBody   string           `json:"-"`
}

// GetChinaBond 恢复PR #66中的GET historyQuery采集接口（无缓存），校验日期有效、不越界、不重复；
// 收益率原文不做数值校验，展示路径用 ValidateTableYields 校验。
func GetChinaBond(ctx context.Context, req *GetChinaBondReq) (*GetChinaBondResp, error) {
	return NewClient("").GetChinaBond(ctx, req)
}

// GetChinaBond 查询中债收益率曲线；启用缓存时复用未过期原始响应并保留真实抓取时间，历史已封账年度采用长TTL。
func (c *Client) GetChinaBond(ctx context.Context, req *GetChinaBondReq) (*GetChinaBondResp, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if req == nil {
		return nil, fmt.Errorf("国债收益率查询请求不能为空")
	}
	start, err := time.Parse("2006-01-02", req.Start)
	if err != nil {
		return nil, fmt.Errorf("无效开始日期: %s", req.Start)
	}
	end, err := time.Parse("2006-01-02", req.End)
	if err != nil {
		return nil, fmt.Errorf("无效截至日期: %s", req.End)
	}
	if start.After(end) || !end.Before(start.AddDate(1, 0, 0)) {
		return nil, fmt.Errorf("单次国债查询区间需按日期升序且小于一年")
	}
	now := time.Now()
	if c != nil && c.Now != nil {
		now = c.Now()
	}
	source := chinaBondURL(chinaBondOrigin, req)
	var cacheFile string
	if c != nil && c.CacheDir != "" {
		cacheFile = chinaBondCachePath(c.CacheDir, source)
		if !c.Refresh {
			if result, ok := c.readChinaBondCache(cacheFile, source, req.Start, req.End, start, end, now); ok {
				return result, nil
			}
			if result, ok := c.findCoveringChinaBondCache(req.Start, req.End, start, end, now); ok {
				return result, nil
			}
		}
	}
	raw, err := requestChinaBond(ctx, source)
	if err != nil {
		return nil, err
	}
	result, err := parseAndValidateChinaBond(raw, start, end)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fetched := now.UTC()
	if cacheFile != "" {
		if err := writeChinaBondCache(c.CacheDir, cacheFile, cachedChinaBond{
			SourceURL: source,
			Start:     req.Start,
			End:       req.End,
			FetchedAt: fetched,
			Body:      string(raw),
		}); err != nil {
			slog.WarnContext(ctx, "写入中债国债收益率缓存失败，跳过缓存继续返回数据", "path", cacheFile, "error", err)
		}
	}
	result.SourceURL = source
	result.FetchedAt = fetched
	result.RawBody = string(raw)
	return result, nil
}

func (c *Client) readChinaBondCache(cacheFile, expectedSource, reqStart, reqEnd string, start, end, now time.Time) (*GetChinaBondResp, bool) {
	data, err := os.ReadFile(cacheFile)
	if err != nil {
		return nil, false
	}
	var cached cachedChinaBond
	if json.Unmarshal(data, &cached) != nil || cached.Start != reqStart || cached.End != reqEnd || (expectedSource != "" && cached.SourceURL != expectedSource) {
		return nil, false
	}
	ttl := chinaBondCacheTTL(end, cached.FetchedAt, now)
	if age := now.Sub(cached.FetchedAt); age < 0 || age >= ttl {
		return nil, false
	}
	result, err := parseAndValidateChinaBond([]byte(cached.Body), start, end)
	if err != nil {
		return nil, false
	}
	result.SourceURL = cached.SourceURL
	result.FetchedAt = cached.FetchedAt
	result.RawBody = cached.Body
	return result, true
}

// findCoveringChinaBondCache 在本地缓存目录中查找已覆盖 [reqStart, reqEnd] 闭区间且仍在有效期内的缓存，
// 使桌面端“近1年→近3个月→近1个月”切换或已封账年度子区间查询直接复用已有缓存，同时保持上游请求不擅自扩窗。
func (c *Client) findCoveringChinaBondCache(reqStart, reqEnd string, start, end, now time.Time) (*GetChinaBondResp, bool) {
	entries, err := os.ReadDir(c.CacheDir)
	if err != nil {
		return nil, false
	}
	var best *GetChinaBondResp
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(c.CacheDir, entry.Name()))
		if err != nil {
			continue
		}
		var cached cachedChinaBond
		if json.Unmarshal(data, &cached) != nil || cached.Start == "" || cached.End == "" || cached.SourceURL == "" {
			continue
		}
		if cached.Start > reqStart || cached.End < reqEnd {
			continue
		}
		cStart, err1 := time.Parse("2006-01-02", cached.Start)
		cEnd, err2 := time.Parse("2006-01-02", cached.End)
		if err1 != nil || err2 != nil || cached.SourceURL != chinaBondURL(chinaBondOrigin, &GetChinaBondReq{Start: cached.Start, End: cached.End}) {
			continue
		}
		ttl := chinaBondCacheTTL(cEnd, cached.FetchedAt, now)
		if age := now.Sub(cached.FetchedAt); age < 0 || age >= ttl {
			continue
		}
		full, err := parseAndValidateChinaBond([]byte(cached.Body), cStart, cEnd)
		if err != nil {
			continue
		}
		filtered := make([]*ChinaBondItem, 0, len(full.HeList))
		for _, item := range full.HeList {
			if item.Date >= reqStart && item.Date <= reqEnd {
				filtered = append(filtered, item)
			}
		}
		candidate := &GetChinaBondResp{
			HeList:    filtered,
			Flag:      full.Flag,
			SourceURL: cached.SourceURL,
			FetchedAt: cached.FetchedAt,
			RawBody:   cached.Body,
		}
		if best == nil || candidate.FetchedAt.After(best.FetchedAt) {
			best = candidate
		}
	}
	if best == nil {
		return nil, false
	}
	return best, true
}

func chinaBondCachePath(dir, source string) string {
	sum := sha256.Sum256([]byte(source))
	return filepath.Join(dir, hex.EncodeToString(sum[:])+".json")
}

// chinaBondCacheTTL 对已封账的历史自然年（且缓存抓取发生在次年1月8日及以后）使用30天长TTL，其余使用6小时常规TTL。
func chinaBondCacheTTL(end, fetchedAt, now time.Time) time.Duration {
	beijing := time.FixedZone("CST", 8*60*60)
	if end.Year() < now.In(beijing).Year() && !fetchedAt.Before(time.Date(end.Year()+1, 1, 8, 0, 0, 0, 0, beijing)) {
		return historicalCacheTTL
	}
	return defaultCacheTTL
}

func writeChinaBondCache(dir, path string, entry cachedChinaBond) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".chinabond-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), path)
}

func parseAndValidateChinaBond(raw []byte, start, end time.Time) (*GetChinaBondResp, error) {
	result, err := decodeChinaBond(raw)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, item := range result.HeList {
		if item == nil {
			return nil, fmt.Errorf("中债返回空数据行")
		}
		date, err := time.Parse("2006-01-02", item.Date)
		if err != nil || date.Before(start) || date.After(end) || seen[item.Date] {
			return nil, fmt.Errorf("中债所属日期无效、越界或重复: %s", item.Date)
		}
		seen[item.Date] = true
	}
	return result, nil
}

// ValidateTableYields 校验表格和普通JSON展示的六个期限都是空值或有限数值，遇到 "--" 等非数值标记返回错误。
// GetChinaBond 不做这项校验，统一导出把全部十一个期限的非数值标记按缺失处理。
func ValidateTableYields(result *GetChinaBondResp) error {
	if result == nil {
		return fmt.Errorf("国债收益率结果不能为空")
	}
	for _, item := range result.HeList {
		if item == nil {
			return fmt.Errorf("中债返回空数据行")
		}
		for _, text := range []string{item.ThreeMonth, item.SixMonth, item.OneYear, item.TwoYear, item.FiveYear, item.TenYear} {
			if strings.TrimSpace(text) == "" {
				continue
			}
			value, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
			if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
				return fmt.Errorf("中债 %s 收益率无效: %s", item.Date, text)
			}
		}
	}
	return nil
}

func chinaBondURL(origin string, req *GetChinaBondReq) string {
	query := url.Values{"startDate": {req.Start}, "endDate": {req.End}, "gjqx": {"0"}, "locale": {"cn_ZH"}, "qxmc": {"1"}}
	return origin + historyQueryPath + "?" + query.Encode()
}

func decodeChinaBond(raw []byte) (*GetChinaBondResp, error) {
	var result *GetChinaBondResp
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, fmt.Errorf("中债响应不是有效JSON: %w", err)
	}
	if result == nil || result.Flag != "0" || result.HeList == nil {
		return nil, fmt.Errorf("中债响应失败或缺少heList/flag字段")
	}
	return result, nil
}

func requestChinaBond(ctx context.Context, source string) ([]byte, error) {
	headers := make(http.Header)
	headers.Set("User-Agent", utils.UserAgent())
	headers.Set("Content-Type", "application/json;charset=UTF-8")
	headers.Set("Accept", "application/json, text/javascript, */*; q=0.01")
	headers.Set("Accept-Language", "zh-CN,zh;q=0.9")
	headers.Set("Origin", "https://yield.chinabond.com.cn")
	slog.DebugContext(ctx, "请求中债国债收益率曲线", "url", source)
	resp, err := utils.MakeRequest(ctx, http.MethodGet, source, headers, nil, 30*time.Second)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("中债返回 HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (16<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > 16<<20 {
		return nil, fmt.Errorf("中债响应超过大小限制")
	}
	return raw, nil
}
