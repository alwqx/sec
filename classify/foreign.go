package classify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/gofrs/flock"
)

const (
	// 港股所属行业全量约 14 页、几秒取完；行业很少变化，每周最多取一次。
	hkTTL = 7 * 24 * time.Hour
	// 美股 SIC 由 SEC 指定，极少变化；每只股票最多 90 天重新取一次。
	usSICTTL = 90 * 24 * time.Hour
	// EDGAR 查不到的代码（ADR、新上市、持仓里的特殊代码）缓存 7 天，避免每次跨境 ETF 查询都重查、占用查询时间。
	usNotFoundTTL = 7 * 24 * time.Hour
)

// HKIndustryList 是港股所属行业的本地快照（~/.sec/classify/hk.json），只保存当前结果，没有历史。
type HKIndustryList struct {
	Source    string                          `json:"source"`
	FetchedAt string                          `json:"fetched_at"`
	Items     map[string]eastmoney.HKIndustry `json:"items"`
}

// Lookup 按 5 位港股代码（可带 HK 前缀或 .HK 后缀、可少前导 0）返回所属行业。
func (l *HKIndustryList) Lookup(code string) (eastmoney.HKIndustry, bool) {
	if l == nil {
		return eastmoney.HKIndustry{}, false
	}
	normalized, ok := NormalizeHKCode(code)
	if !ok {
		return eastmoney.HKIndustry{}, false
	}
	item, ok := l.Items[normalized]
	return item, ok
}

// NormalizeHKCode 把 700、00700、HK00700、00700.HK 统一成 5 位港股代码。
func NormalizeHKCode(text string) (string, bool) {
	code := strings.ToUpper(strings.TrimSpace(text))
	code = strings.TrimPrefix(code, "HK")
	code = strings.TrimSuffix(code, ".HK")
	if code == "" || len(code) > 5 {
		return "", false
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	return strings.Repeat("0", 5-len(code)) + code, true
}

// USCompany 是一只美股在 SEC EDGAR 的 SIC 归属。
type USCompany struct {
	Ticker         string `json:"ticker"`
	CIK            int    `json:"cik"`
	Name           string `json:"name"`
	SIC            string `json:"sic"`
	SICDescription string `json:"sic_description"`
	FetchedAt      string `json:"fetched_at"`
	// NotFound 表示 EDGAR 没有这个代码（负缓存，有效期 7 天）。
	NotFound bool `json:"not_found,omitempty"`
}

// USSICCache 是查过的美股 SIC（~/.sec/classify/us_sic.json）。EDGAR 没有按 SIC 批量列出公司的接口，
// 只能逐只查询申报列表，所以按需查询并缓存；sec industry members -s gics 的美股范围就是这份缓存。
type USSICCache struct {
	Items map[string]USCompany `json:"items"`
}

// USFetcher 按股票代码从 SEC EDGAR 查询公司的 SIC。
type USFetcher func(ctx context.Context, ticker string) (USCompany, error)

// ErrUSNotFound 表示 SEC EDGAR 没有这个股票代码。USFetcher 返回包装了它的错误时，结果会缓存 7 天。
var ErrUSNotFound = errors.New("SEC EDGAR 没有这个股票代码")

// ErrNoUSFetcher 表示没有配置美股 SIC 查询（通常是没有配置 SEC 联系邮箱）。
var ErrNoUSFetcher = errors.New("没有配置 SEC EDGAR 查询，无法获取美股 SIC")

func (s *Store) hkPath() string    { return filepath.Join(s.Dir, "hk.json") }
func (s *Store) usSICPath() string { return filepath.Join(s.Dir, "us_sic.json") }

// readJSON 读取本地 JSON 文件，文件不存在时返回 false, nil。
func readJSON(path string, v any) (bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return false, fmt.Errorf("本地文件损坏（%s）: %w", path, err)
	}
	return true, nil
}

// writeJSON 先写临时文件、落盘再改名，其他进程不会读到写了一半的文件。
func writeJSON(dir, path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (s *Store) fetchHK(ctx context.Context) ([]eastmoney.HKIndustry, error) {
	if s.FetchHK != nil {
		return s.FetchHK(ctx)
	}
	return eastmoney.GetHKIndustries(ctx)
}

func (s *Store) readHK() (*HKIndustryList, error) {
	var list HKIndustryList
	ok, err := readJSON(s.hkPath(), &list)
	if err != nil || !ok {
		return nil, err
	}
	if len(list.Items) == 0 {
		return nil, fmt.Errorf("本地港股行业数据为空（%s）", s.hkPath())
	}
	return &list, nil
}

func (s *Store) freshTime(fetchedAt string, ttl time.Duration) bool {
	at, err := time.Parse(time.RFC3339, fetchedAt)
	return err == nil && s.now().Sub(at) < ttl && !at.After(s.now().Add(time.Hour))
}

// LoadHK 返回港股所属行业：本地数据在有效期内直接用，否则从东方财富获取；获取失败时退回本地旧数据并记录警告。
func (s *Store) LoadHK(ctx context.Context) (*HKIndustryList, error) {
	cached, err := s.readHK()
	if err != nil {
		slog.WarnContext(ctx, "读取本地港股行业数据失败，重新获取", "error", err)
		cached = nil
	}
	s.mu.Lock()
	refreshed := s.refreshedHK
	s.mu.Unlock()
	if cached != nil && (!s.Refresh || refreshed) && s.freshTime(cached.FetchedAt, hkTTL) {
		return cached, nil
	}
	fetchCtx := ctx
	if s.FetchTimeout > 0 {
		var cancel context.CancelFunc
		fetchCtx, cancel = context.WithTimeout(ctx, s.FetchTimeout)
		defer cancel()
	}
	rows, err := s.fetchHK(fetchCtx)
	if err == nil && len(rows) == 0 {
		err = errors.New("东方财富没有返回港股所属行业")
	}
	if err == nil {
		list := &HKIndustryList{Source: "东方财富港股 F10 所属行业（RPT_HKF10_INFO_ORGPROFILE.BELONG_INDUSTRY）",
			FetchedAt: s.now().Format(time.RFC3339), Items: make(map[string]eastmoney.HKIndustry, len(rows))}
		for _, row := range rows {
			list.Items[row.Code] = row
		}
		if writeErr := writeJSON(s.Dir, s.hkPath(), list); writeErr != nil {
			return nil, fmt.Errorf("保存港股行业数据失败: %w", writeErr)
		}
		s.mu.Lock()
		s.refreshedHK = true
		s.mu.Unlock()
		return list, nil
	}
	if cached != nil && ctx.Err() == nil {
		slog.WarnContext(ctx, "更新港股行业数据失败，使用本地数据", "fetched_at", cached.FetchedAt, "error", err)
		return cached, nil
	}
	return nil, err
}

// ReadUSSIC 返回本地缓存的美股 SIC（不访问网络），没有缓存时返回空表。
func (s *Store) ReadUSSIC() (*USSICCache, error) {
	cache := &USSICCache{}
	if _, err := readJSON(s.usSICPath(), cache); err != nil {
		return nil, err
	}
	if cache.Items == nil {
		cache.Items = map[string]USCompany{}
	}
	return cache, nil
}

// USLookupResult 是批量查询美股 SIC 的结果。
type USLookupResult struct {
	Companies map[string]USCompany // 查到的，键是传入的股票代码（大写）
	Errors    map[string]error     // 查询失败的
	// Skipped 是因为 ctx 超时或取消没来得及查的股票代码。
	Skipped []string
}

// LookupUSSIC 按顺序查询美股的 SIC：缓存有效时直接用，否则调用 FetchUS 并写回缓存。
// tickers 按优先级排列（如持仓按权重从大到小），ctx 超时或取消时剩下的记入 Skipped，已查到的仍然保存。
// 没有配置 FetchUS 或 allowStale 为 true 时，缓存里有的直接用（过期的也用）；没有配置 FetchUS 时缓存里没有的记为 ErrNoUSFetcher。
// Refresh 为 true 时忽略有效期重新查询（allowStale 优先）。
func (s *Store) LookupUSSIC(ctx context.Context, tickers []string, allowStale bool) (*USLookupResult, error) {
	result := &USLookupResult{Companies: map[string]USCompany{}, Errors: map[string]error{}}
	cache, err := s.ReadUSSIC()
	if err != nil {
		slog.WarnContext(ctx, "读取本地美股 SIC 缓存失败，重新获取", "error", err)
		cache = &USSICCache{Items: map[string]USCompany{}}
	}
	changed := 0
	for _, raw := range tickers {
		ticker := strings.ToUpper(strings.TrimSpace(raw))
		if ticker == "" {
			continue
		}
		if _, done := result.Companies[ticker]; done {
			continue
		}
		cached, ok := cache.Items[ticker]
		if ok && cached.NotFound {
			// 查不到的结果只在有效期内使用，过期或刷新时重新查询。
			if s.FetchUS == nil || !s.Refresh && s.freshTime(cached.FetchedAt, usNotFoundTTL) {
				result.Errors[ticker] = fmt.Errorf("%w：%s", ErrUSNotFound, ticker)
				continue
			}
			ok = false
		}
		if ok && (s.FetchUS == nil || allowStale || !s.Refresh && s.freshTime(cached.FetchedAt, usSICTTL)) {
			result.Companies[ticker] = cached
			continue
		}
		if s.FetchUS == nil {
			result.Errors[ticker] = ErrNoUSFetcher
			continue
		}
		var (
			company USCompany
			err     = ctx.Err()
		)
		if err == nil {
			company, err = s.FetchUS(ctx, ticker)
		}
		if err != nil {
			switch {
			case ok: // 刷新失败或没时间刷新时用过期的缓存
				result.Companies[ticker] = cached
			case ctx.Err() != nil:
				if !slices.Contains(result.Skipped, ticker) {
					result.Skipped = append(result.Skipped, ticker)
				}
			default:
				result.Errors[ticker] = err
				if errors.Is(err, ErrUSNotFound) {
					cache.Items[ticker] = USCompany{Ticker: ticker, NotFound: true, FetchedAt: s.now().Format(time.RFC3339)}
					changed++
				}
			}
			continue
		}
		company.Ticker = ticker
		company.FetchedAt = s.now().Format(time.RFC3339)
		cache.Items[ticker] = company
		result.Companies[ticker] = company
		changed++
	}
	if changed > 0 {
		if err := s.saveUSSIC(cache); err != nil {
			slog.WarnContext(ctx, "保存美股 SIC 缓存失败", "error", err)
		}
	}
	return result, nil
}

// saveUSSIC 合并本进程查到的结果和磁盘上的最新内容后写回，多个进程同时查询不会互相覆盖。
func (s *Store) saveUSSIC(cache *USSICCache) error {
	lock := flock.New(filepath.Join(s.Dir, ".us_sic.lock"))
	if err := lock.Lock(); err != nil {
		return err
	}
	defer lock.Unlock()
	latest, err := s.ReadUSSIC()
	if err != nil {
		latest = &USSICCache{Items: map[string]USCompany{}}
	}
	for ticker, item := range cache.Items {
		if prev, ok := latest.Items[ticker]; !ok || prev.FetchedAt < item.FetchedAt {
			latest.Items[ticker] = item
		}
	}
	return writeJSON(s.Dir, s.usSICPath(), latest)
}

// SortedTickers 返回缓存里查到 SIC 的股票代码（不含查不到的），按代码排序。
func (c *USSICCache) SortedTickers() []string {
	out := make([]string, 0, len(c.Items))
	for t, item := range c.Items {
		if !item.NotFound {
			out = append(out, t)
		}
	}
	sort.Strings(out)
	return out
}
