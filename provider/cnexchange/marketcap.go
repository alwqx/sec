// Package cnexchange 读取上海证券交易所、深圳证券交易所官网公布的股票市场统计：每月月末的股票总市值。
//
// 数据只在用户本机按需从交易所官网获取并缓存在 ~/.sec/cache/cnexchange/，仓库和安装包不包含交易所数据；
// 两家交易所的法律声明见 docs/data-sources.md。北京证券交易所官网有脚本校验（JS Cookie），不绕过，暂不计入。
package cnexchange

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
	"sync"
	"time"

	"github.com/alwqx/sec/utils"
)

const (
	// SSEQueryURL 是上交所官网数据查询接口（页面「股票数据 → 成交概况 → 月度」所用）。
	SSEQueryURL = "https://query.sse.com.cn/commonQuery.do"
	// SZSEReportURL 是深交所官网报表接口（页面「市场总貌」所用）。
	SZSEReportURL = "https://www.szse.cn/api/report/ShowReport/data"

	// EarliestMonth 是两家交易所都能取到月末总市值的最早月份：深交所「市场总貌」按日查询自 2008 年 1 月起有数据。
	EarliestMonth = "200801"
	// sseNewEndpointFrom 起上交所月度概况改用新口径接口（官网注明 2021 年 11 月之前为历史数据）。
	sseNewEndpointFrom = "202112"

	sseNewSQL   = "COMMON_SSE_SJ_GPSJ_CJGK_MYGK_C"
	sseOldSQL   = "COMMON_SSE_SJ_GPSJ_CJGK_MONTHCJGK_C"
	szseCatalog = "1803_sczm"

	// 交易所接口偶发返回空响应或 “System Error”，需要重试。
	maxAttempts = 4
	maxBody     = 4 << 20
	// fetchConcurrency 是同时查询的月份数上限，避免长区间首次查询逐月串行，又不给交易所接口过大压力。
	fetchConcurrency = 4
	// missingTTL 是“交易所该月没有数据”结果的缓存时长：确认缺失的月份（如上交所 2021-12）短期内不再反复查询，
	// 过期后重新确认，以便交易所补发数据。
	missingTTL = 24 * time.Hour
	// browserUA 是交易所接口接受的通用浏览器标识；默认 sec 标识会被上交所接口拒绝。
	browserUA = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120 Safari/537.36"
)

var cst = time.FixedZone("CST", 8*60*60)

// Client 读取两家交易所的月末股票总市值。CacheDir 为空时不读写磁盘；Refresh 跳过已有缓存。
// 已结束月份的月末市值不会再变，缓存长期有效；确认缺失的结果缓存 24 小时。
type Client struct {
	CacheDir string
	Refresh  bool
	sseURL   string
	szseURL  string
	now      func() time.Time
	sleep    func(context.Context, time.Duration) error
}

// NewClient 创建采集客户端。
func NewClient(cacheDir string) *Client {
	return &Client{CacheDir: cacheDir, sseURL: SSEQueryURL, szseURL: SZSEReportURL, now: time.Now, sleep: sleepContext}
}

// ExchangeValue 是一家交易所某月月末的股票总市值。
type ExchangeValue struct {
	Exchange string `json:"exchange"`
	// Value 是股票市价总值（亿元）；交易所未公布或公布为 0 时为 null。
	Value *float64 `json:"value"`
	// RawValue 保留交易所返回的原始字符串。
	RawValue string `json:"raw_value"`
	// TradeDate 是该值对应的交易日 YYYY-MM-DD；上交所 2021 年 11 月及以前的月度接口不返回日期，为空。
	TradeDate string `json:"trade_date,omitempty"`
	// Scope 说明「股票」统计口径。
	Scope     string    `json:"scope"`
	Source    string    `json:"source"`
	FetchedAt time.Time `json:"fetched_at"`
	Note      string    `json:"note,omitempty"`
}

// MarketCapObservation 是某月月末沪深两市股票总市值。
type MarketCapObservation struct {
	// Period 是所属月份 YYYYMM。
	Period string `json:"period"`
	// TradeDate 是月末最后一个交易日 YYYY-MM-DD（深交所按日查询得到，上交所新接口返回的日期与之核对）。
	TradeDate string        `json:"trade_date"`
	SSE       ExchangeValue `json:"sse"`
	SZSE      ExchangeValue `json:"szse"`
	// Total 是上交所与深交所股票总市值之和（亿元），任一缺失时为 null，不用单边值代替。
	Total  *float64 `json:"total"`
	Status string   `json:"status"`
	Note   string   `json:"note,omitempty"`
}

// MarketCapResult 是一段月份的月末股票总市值。
type MarketCapResult struct {
	Begin        string                 `json:"begin"`
	End          string                 `json:"end"`
	Unit         string                 `json:"unit"`
	Observations []MarketCapObservation `json:"observations"`
	Note         string                 `json:"note"`
}

// MarketCapRequest 使用 YYYYMM 月份范围，包含端点。
type MarketCapRequest struct{ Begin, End string }

// Validate 校验月份格式与覆盖范围；截至月份不能晚于北京时间上一个已结束的月份。
func (r *MarketCapRequest) Validate(now time.Time) error {
	if r == nil {
		return fmt.Errorf("总市值查询请求不能为空")
	}
	for _, period := range []string{r.Begin, r.End} {
		parsed, err := time.Parse("200601", period)
		if err != nil || parsed.Format("200601") != period {
			return fmt.Errorf("无效月份 %q，请使用 YYYYMM", period)
		}
	}
	if r.Begin > r.End {
		return fmt.Errorf("开始月份不能晚于截至月份")
	}
	if r.Begin < EarliestMonth {
		return fmt.Errorf("沪深两市月末总市值自 %s 起可得（深交所按日统计的最早月份）", EarliestMonth)
	}
	if last := LastCompletedMonth(now); r.End > last {
		return fmt.Errorf("截至月份 %s 尚未结束，最晚可查询 %s", r.End, last)
	}
	return nil
}

// LastCompletedMonth 返回北京时间上一个已结束的月份 YYYYMM。
func LastCompletedMonth(now time.Time) string {
	local := now.In(cst)
	return time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, cst).AddDate(0, -1, 0).Format("200601")
}

const (
	sseScopeNew = "上交所「股票」合计：主板 A 股、主板 B 股、科创板（不含股票回购）"
	sseScopeOld = "上交所「股票」合计（产品类型 12）：A 股、B 股（2019 年 7 月起含科创板）"
	szseScope   = "深交所「股票」合计：主板 A 股、主板 B 股、创业板 A 股（含存托凭证；2021 年 4 月前含中小企业板）"
	resultNote  = "月末股票市价总值，单位亿元，取自上交所、深交所官网市场统计；B 股按交易所公布的人民币折算值计入。北京证券交易所暂不计入（官网有脚本校验，不绕过），合计略低于沪深北全市场。交易所数据的知识产权归各交易所，仅在本机获取、不再分发。"
)

// MarketCap 逐月读取两家交易所的月末股票总市值，最多同时查询 4 个月。网络或解析失败时整次查询失败，
// 不返回部分结果；多个月份失败时报告最早月份的错误。
func (c *Client) MarketCap(ctx context.Context, req *MarketCapRequest) (*MarketCapResult, error) {
	if err := req.Validate(c.now()); err != nil {
		return nil, err
	}
	begin, _ := time.Parse("200601", req.Begin)
	end, _ := time.Parse("200601", req.End)
	periods := []string{}
	for month := begin; !month.After(end); month = month.AddDate(0, 1, 0) {
		periods = append(periods, month.Format("200601"))
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	observations := make([]MarketCapObservation, len(periods))
	errs := make([]error, len(periods))
	slots := make(chan struct{}, fetchConcurrency)
	var wg sync.WaitGroup
	for i, period := range periods {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				errs[i] = ctx.Err()
				return
			}
			observations[i], errs[i] = c.month(ctx, period)
			if errs[i] != nil {
				cancel()
			}
		}()
	}
	wg.Wait()
	// 优先报告真实失败，而不是其他月份因此被取消的错误。
	var canceled error
	for _, err := range errs {
		switch {
		case err == nil:
		case errors.Is(err, context.Canceled) && canceled == nil:
			canceled = err
		case !errors.Is(err, context.Canceled):
			return nil, err
		}
	}
	if canceled != nil {
		return nil, canceled
	}
	return &MarketCapResult{Begin: req.Begin, End: req.End, Unit: "亿元", Observations: observations, Note: resultNote}, nil
}

// month 读取单月两家交易所的数据；深交所优先查询上交所返回的统计日。
func (c *Client) month(ctx context.Context, period string) (MarketCapObservation, error) {
	sse, err := c.cached(ctx, "sse", period, func() (ExchangeValue, error) { return c.fetchSSE(ctx, period) })
	if err != nil {
		return MarketCapObservation{}, fmt.Errorf("上交所 %s: %w", period, err)
	}
	szse, err := c.cached(ctx, "szse", period, func() (ExchangeValue, error) { return c.fetchSZSE(ctx, period, sse.TradeDate) })
	if err != nil {
		return MarketCapObservation{}, fmt.Errorf("深交所 %s: %w", period, err)
	}
	return combine(period, sse, szse), nil
}

func combine(period string, sse, szse ExchangeValue) MarketCapObservation {
	item := MarketCapObservation{Period: period, TradeDate: szse.TradeDate, SSE: sse, SZSE: szse, Status: "complete"}
	if item.TradeDate == "" {
		item.TradeDate = sse.TradeDate
	}
	var notes []string
	if sse.TradeDate != "" && szse.TradeDate != "" && sse.TradeDate != szse.TradeDate {
		notes = append(notes, fmt.Sprintf("上交所统计日 %s 与深交所月末交易日 %s 不一致", sse.TradeDate, szse.TradeDate))
	}
	if sse.Value != nil && szse.Value != nil {
		total := math.Round((*sse.Value+*szse.Value)*100) / 100
		item.Total = &total
	} else {
		item.Status = "missing-values"
		for _, side := range []ExchangeValue{sse, szse} {
			if side.Value == nil {
				notes = append(notes, side.Note)
			}
		}
	}
	item.Note = strings.Join(nonEmpty(notes), "；")
	return item
}

func nonEmpty(values []string) []string {
	out := values[:0:0]
	for _, v := range values {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

// cached 读写单月单交易所的缓存。有数值的结果长期有效；确认缺失的结果在 missingTTL 内有效，
// 避免已知缺失的月份每次都重新请求交易所。
func (c *Client) cached(ctx context.Context, exchange, period string, fetch func() (ExchangeValue, error)) (ExchangeValue, error) {
	if err := ctx.Err(); err != nil {
		return ExchangeValue{}, err
	}
	path := filepath.Join(c.CacheDir, fmt.Sprintf("%s-%s.json", exchange, period))
	if c.CacheDir != "" && !c.Refresh {
		if raw, err := os.ReadFile(path); err == nil {
			var value ExchangeValue
			if json.Unmarshal(raw, &value) == nil && value.Exchange != "" {
				age := c.now().Sub(value.FetchedAt)
				if value.Value != nil || (!value.FetchedAt.IsZero() && age >= 0 && age < missingTTL) {
					return value, nil
				}
			}
		}
	}
	value, err := fetch()
	if err != nil {
		return ExchangeValue{}, err
	}
	if c.CacheDir != "" {
		if err := writeFileAtomic(c.CacheDir, path, value); err != nil {
			return ExchangeValue{}, err
		}
	}
	return value, nil
}

func writeFileAtomic(dir, path string, value any) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".cnexchange-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

type sseResponse struct {
	Success string            `json:"success"`
	Error   string            `json:"error"`
	Result  []json.RawMessage `json:"result"`
}

// fetchSSE 读取上交所月度概况：2021 年 12 月起取新接口的产品代码 17（股票），之前取历史接口的产品类型 12（股票）。
// 新接口某月没有数据时再查一次历史接口；两者都没有时该月为缺失。
func (c *Client) fetchSSE(ctx context.Context, period string) (ExchangeValue, error) {
	if period >= sseNewEndpointFrom {
		value, err := c.fetchSSEEndpoint(ctx, period, true)
		if err != nil || value.RawValue != "" {
			return value, err
		}
		fallback, err := c.fetchSSEEndpoint(ctx, period, false)
		if err != nil || fallback.RawValue != "" {
			return fallback, err
		}
		return value, nil
	}
	return c.fetchSSEEndpoint(ctx, period, false)
}

func (c *Client) fetchSSEEndpoint(ctx context.Context, period string, newEndpoint bool) (ExchangeValue, error) {
	month := period[:4] + "-" + period[4:]
	params := url.Values{"jsonCallBack": {"jsonpCallback"}, "isPagination": {"false"}}
	scope := sseScopeOld
	if newEndpoint {
		scope = sseScopeNew
		params.Set("sqlId", sseNewSQL)
		params.Set("PRODUCT_CODE", "01,02,03,11,17")
		params.Set("type", "inParams")
		params.Set("SEARCH_DATE", month)
	} else {
		params.Set("sqlId", sseOldSQL)
		params.Set("stockType", "90")
		params.Set("inYear", month)
	}
	endpoint := c.sseURL + "?" + params.Encode()
	value := ExchangeValue{Exchange: "SSE", Scope: scope, Source: endpoint}
	var response sseResponse
	err := c.retry(ctx, func() error {
		body, err := c.get(ctx, endpoint, "https://www.sse.com.cn/")
		if err != nil {
			return err
		}
		payload, err := unwrapJSONP(body)
		if err != nil {
			return err
		}
		response = sseResponse{}
		if err := json.Unmarshal(payload, &response); err != nil {
			return fmt.Errorf("解析上交所响应: %w", err)
		}
		if response.Success == "false" {
			return retryableError{fmt.Errorf("上交所接口返回错误: %s", response.Error)}
		}
		return nil
	})
	if err != nil {
		return ExchangeValue{}, err
	}
	value.FetchedAt = c.now().UTC()
	for _, raw := range response.Result {
		var row map[string]string
		if err := json.Unmarshal(raw, &row); err != nil {
			return ExchangeValue{}, fmt.Errorf("解析上交所行: %w", err)
		}
		codeField, codeFieldB, field, want, dateField := "PRODUCT_TYPE", "PRODUCT_TYPE_B", "MKT_VALUE", "12", ""
		if newEndpoint {
			codeField, codeFieldB, field, want, dateField = "PRODUCT_CODE", "PRODUCT_CODE_B", "TOTAL_VALUE", "17", "TRADE_DATE"
		}
		code := row[codeField]
		if code == "" || code == "-" {
			code = row[codeFieldB]
		}
		if code != want {
			continue
		}
		date := ""
		if dateField != "" {
			date = row[dateField]
			if date == "" {
				date = row["DATA_DATE"]
			}
			if date != "" {
				iso, err := isoFromCompact(date, period)
				if err != nil {
					return ExchangeValue{}, fmt.Errorf("上交所统计日期: %w", err)
				}
				date = iso
			}
		}
		if value.RawValue != "" {
			// 历史接口会原样重复返回同一行；内容不同才视为异常。
			if value.RawValue == row[field] && value.TradeDate == date {
				continue
			}
			return ExchangeValue{}, fmt.Errorf("上交所返回内容不同的重复股票合计行")
		}
		value.RawValue, value.TradeDate = row[field], date
		parsed, err := parseAmount(value.RawValue)
		if err != nil {
			return ExchangeValue{}, fmt.Errorf("上交所股票市价总值: %w", err)
		}
		value.Value = parsed
	}
	switch {
	case value.RawValue == "":
		value.Note = "上交所该月没有股票合计统计"
	case value.Value == nil:
		value.Note = "上交所该月股票市价总值为空或 0，视为未公布"
	}
	return value, nil
}

type szseTable struct {
	Metadata struct {
		Catalog string `json:"catalogid"`
		Subname string `json:"subname"`
	} `json:"metadata"`
	Data []map[string]string `json:"data"`
}

// fetchSZSE 读取深交所「市场总貌」月末最后一个交易日的股票总市值。已知上交所统计日时直接查询该日，
// 否则从月末向前逐日查询，非交易日返回空表。
func (c *Client) fetchSZSE(ctx context.Context, period, hint string) (ExchangeValue, error) {
	month, _ := time.Parse("200601", period)
	last := month.AddDate(0, 1, -1)
	days := []time.Time{}
	if hint != "" {
		if day, err := time.Parse("2006-01-02", hint); err == nil && day.Format("200601") == period {
			days = append(days, day)
		}
	}
	for day := last; day.Month() == month.Month() && len(days) < 16; day = day.AddDate(0, 0, -1) {
		if len(days) > 0 && days[0].Equal(day) {
			continue
		}
		days = append(days, day)
	}
	value := ExchangeValue{Exchange: "SZSE", Scope: szseScope}
	for _, day := range days {
		date := day.Format("2006-01-02")
		params := url.Values{"SHOWTYPE": {"JSON"}, "CATALOGID": {szseCatalog}, "TABKEY": {"tab1"}, "txtQueryDate": {date}}
		endpoint := c.szseURL + "?" + params.Encode()
		var tables []szseTable
		err := c.retry(ctx, func() error {
			body, err := c.get(ctx, endpoint, "https://www.szse.cn/market/overview/index.html")
			if err != nil {
				return err
			}
			tables = nil
			if err := json.Unmarshal(body, &tables); err != nil {
				return fmt.Errorf("解析深交所响应: %w", err)
			}
			return nil
		})
		if err != nil {
			return ExchangeValue{}, err
		}
		if len(tables) == 0 || tables[0].Metadata.Catalog != szseCatalog {
			return ExchangeValue{}, fmt.Errorf("深交所返回了意外的报表")
		}
		var row map[string]string
		for _, candidate := range tables[0].Data {
			if strings.TrimSpace(candidate["lbmc"]) == "股票" {
				if row != nil {
					return ExchangeValue{}, fmt.Errorf("深交所返回重复的股票合计行")
				}
				row = candidate
			}
		}
		if row == nil {
			if len(tables[0].Data) > 0 {
				return ExchangeValue{}, fmt.Errorf("深交所 %s 的市场总貌缺少「股票」行", date)
			}
			continue
		}
		value.Source, value.TradeDate, value.RawValue, value.FetchedAt = endpoint, date, row["sjzz"], c.now().UTC()
		parsed, err := parseAmount(value.RawValue)
		if err != nil {
			return ExchangeValue{}, fmt.Errorf("深交所股票总市值: %w", err)
		}
		value.Value = parsed
		if parsed == nil {
			value.Note = "深交所该日股票总市值为空或 0，视为未公布"
		}
		return value, nil
	}
	value.Source = c.szseURL
	value.FetchedAt = c.now().UTC()
	value.Note = "深交所该月没有可查询的交易日统计"
	return value, nil
}

type retryableError struct{ error }

func (e retryableError) Unwrap() error { return e.error }

// retry 在空响应、5xx 与接口 “System Error” 时重试，其他错误直接返回。
func (c *Client) retry(ctx context.Context, attempt func() error) error {
	var err error
	for i := 0; i < maxAttempts; i++ {
		if i > 0 {
			if sleepErr := c.sleep(ctx, time.Duration(i)*700*time.Millisecond); sleepErr != nil {
				return sleepErr
			}
		}
		err = attempt()
		var retryable retryableError
		if err == nil || !errors.As(err, &retryable) {
			return err
		}
		slog.DebugContext(ctx, "交易所接口暂时不可用，重试", "attempt", i+1, "error", err)
	}
	return err
}

func (c *Client) get(ctx context.Context, endpoint, referer string) ([]byte, error) {
	headers := http.Header{"User-Agent": {browserUA}, "Referer": {referer}, "Accept": {"application/json, text/javascript, */*"}}
	slog.DebugContext(ctx, "请求交易所市场统计", "url", endpoint)
	resp, err := utils.MakeRequest(ctx, http.MethodGet, endpoint, headers, nil, 30*time.Second)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, retryableError{err}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, retryableError{err}
	}
	if len(raw) > maxBody {
		return nil, fmt.Errorf("交易所响应超过大小限制")
	}
	if resp.StatusCode >= 500 {
		return nil, retryableError{fmt.Errorf("交易所返回 HTTP %d", resp.StatusCode)}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("交易所返回 HTTP %d", resp.StatusCode)
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil, retryableError{fmt.Errorf("交易所返回空响应")}
	}
	return raw, nil
}

// unwrapJSONP 去掉上交所 JSONP 回调包装：callback({...}) 或 ({...})。
func unwrapJSONP(body []byte) ([]byte, error) {
	start := bytes.IndexByte(body, '(')
	end := bytes.LastIndexByte(body, ')')
	if start < 0 || end <= start {
		if json.Valid(body) {
			return body, nil
		}
		return nil, fmt.Errorf("无法识别的上交所响应")
	}
	return bytes.TrimSpace(body[start+1 : end]), nil
}

// parseAmount 解析带千分位的金额；空、"-"、0 视为未公布（交易所对未开设或停止统计的板块填 0）。
func parseAmount(raw string) (*float64, error) {
	text := strings.ReplaceAll(strings.TrimSpace(raw), ",", "")
	if text == "" || text == "-" || text == "--" {
		return nil, nil
	}
	n, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return nil, fmt.Errorf("无效金额 %q", raw)
	}
	if n < 0 {
		return nil, fmt.Errorf("市值为负 %q", raw)
	}
	if n == 0 {
		return nil, nil
	}
	return &n, nil
}

func isoFromCompact(date, period string) (string, error) {
	parsed, err := time.Parse("20060102", date)
	if err != nil || parsed.Format("20060102") != date {
		return "", fmt.Errorf("无效日期 %q", date)
	}
	if parsed.Format("200601") != period {
		return "", fmt.Errorf("日期 %s 不在所属月份 %s 内", date, period)
	}
	return parsed.Format("2006-01-02"), nil
}

func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
