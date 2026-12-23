package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/alwqx/sec/backtest"
	"github.com/alwqx/sec/holding"
	"github.com/alwqx/sec/internal/memcache"
	"github.com/alwqx/sec/provider/sina"
)

// 模拟一次要读日线、两份分红送转、复权因子和对照行情，同样的参数短时间内直接用缓存。
const (
	simulateCacheTTL        = 10 * time.Minute
	simulateCacheMaxEntries = 32
)

// simulateResponse 和 sec simulate --json 的输出一致。
type simulateResponse struct {
	ExCode   string               `json:"ex_code"`
	Name     string               `json:"name"`
	Currency string               `json:"currency"`
	Result   *backtest.HoldResult `json:"result"`
}

// simulateCache 按规范化后的参数缓存结果；相同参数同时只请求一次上游。
var simulateCache = memcache.New[string, *simulateResponse](memcache.Options{TTL: simulateCacheTTL, MaxEntries: simulateCacheMaxEntries})

// simulateTimeout 是一次模拟（含等待同参数的加载）的最长时间，测试时缩短。
var simulateTimeout = 30 * time.Second

// 测试替换上游。
var (
	simulateHolding = holding.Simulate
	resolveSecurity = sina.Resolve
)

// simulateCode 接受带交易所前缀的沪深六位代码，也接受只有六位数字的代码（之后按搜索结果补交易所）。
var simulateCode = regexp.MustCompile(`^(SH|SZ)?[0-9]{6}$`)

// simulateRequest 是校验后的模拟参数。
type simulateRequest struct {
	code  string
	order backtest.Order
	end   string
	opts  backtest.HoldOptions
}

// key 是缓存键，包含影响结果的全部参数。
func (r simulateRequest) key() string {
	f := r.opts.Fees
	return fmt.Sprintf("%s|%s|%s|%d|%g|%g|%t|%t|%s|%g|%g|%g|%g", r.code, r.order.Date, r.end, r.order.Shares, r.order.Cash, r.order.Price, r.order.AtOpen,
		r.opts.Reinvest, r.opts.Tax, f.Commission, f.MinCommission, f.StampTax, f.Slippage)
}

// simulateDate 接受 YYYY-MM-DD 和 YYYYMMDD，返回 YYYY-MM-DD；和 sec simulate 一致。
func simulateDate(label, text string) (string, error) {
	text = strings.TrimSpace(text)
	for _, layout := range []string{time.DateOnly, "20060102"} {
		if value, err := time.Parse(layout, text); err == nil {
			return value.Format(time.DateOnly), nil
		}
	}
	return "", fmt.Errorf("%s须为 YYYY-MM-DD", label)
}

// parseSimulate 读取并检查参数，口径和 sec simulate 相同：费率以 % 为单位，滑点默认 0。
func parseSimulate(q url.Values) (simulateRequest, error) {
	var req simulateRequest
	req.code = strings.ToUpper(strings.TrimSpace(q.Get("code")))
	if !simulateCode.MatchString(req.code) {
		return req, errors.New("请提供沪深 A 股六位代码，如 SH600036 或 600036")
	}
	if len(req.code) == 8 {
		if err := holding.Supported(req.code); err != nil {
			return req, err
		}
	}
	if q.Get("date") == "" {
		return req, errors.New("请填写买入日")
	}
	date, err := simulateDate("买入日", q.Get("date"))
	if err != nil {
		return req, err
	}
	req.order.Date = date
	if text := strings.TrimSpace(q.Get("end")); text != "" {
		if req.end, err = simulateDate("结束日", text); err != nil {
			return req, err
		}
		if req.end < date {
			return req, fmt.Errorf("结束日 %s 早于买入日 %s", req.end, date)
		}
	}
	if text := strings.TrimSpace(q.Get("shares")); text != "" {
		if req.order.Shares, err = strconv.ParseInt(text, 10, 64); err != nil {
			return req, errors.New("股数须为整数")
		}
	}
	number := func(name, label string, target *float64, percent bool) error {
		text := strings.TrimSpace(q.Get(name))
		if text == "" {
			return nil
		}
		value, err := strconv.ParseFloat(text, 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
			return fmt.Errorf("%s须为数字", label)
		}
		if percent {
			value /= 100
		}
		*target = value
		return nil
	}
	defaults := backtest.DefaultConfig()
	req.opts.Fees = backtest.Config{Commission: defaults.Commission, MinCommission: defaults.MinCommission, StampTax: defaults.StampTax}
	for _, item := range []struct {
		name, label string
		target      *float64
		percent     bool
	}{
		{"cash", "投入现金", &req.order.Cash, false}, {"price", "成交价", &req.order.Price, false},
		{"commission", "佣金费率", &req.opts.Fees.Commission, true}, {"min_commission", "最低佣金", &req.opts.Fees.MinCommission, false},
		{"stamp_tax", "印花税率", &req.opts.Fees.StampTax, true}, {"slippage", "滑点", &req.opts.Fees.Slippage, true},
	} {
		if err := number(item.name, item.label, item.target, item.percent); err != nil {
			return req, err
		}
	}
	switch at := q.Get("at"); at {
	case "", "close":
	case "open":
		req.order.AtOpen = true
	default:
		return req, errors.New("成交时点只能是 close（收盘）或 open（开盘）")
	}
	switch reinvest := q.Get("reinvest"); reinvest {
	case "", "false", "0":
	case "true", "1":
		req.opts.Reinvest = true
	default:
		return req, errors.New("reinvest 只能是 true 或 false")
	}
	if req.opts.Tax, _, err = backtest.ParseTax(q.Get("tax")); err != nil {
		return req, err
	}
	return req, backtest.ValidateHold(req.order, req.opts)
}

// loadSimulate 补全代码和名称后模拟。只有六位数字时必须搜到证券；带交易所时名称取不到也照常模拟。
func loadSimulate(ctx context.Context, req simulateRequest) (*simulateResponse, error) {
	exCode, name := req.code, ""
	secs, err := resolveSecurity(ctx, req.code)
	if len(req.code) == 6 {
		if err != nil {
			return nil, &holding.LoadError{Err: fmt.Errorf("搜索证券失败: %w", err)}
		}
		if len(secs) == 0 || secs[0] == nil {
			return nil, fmt.Errorf("未找到证券: %s", req.code)
		}
		exCode = strings.ToUpper(secs[0].ExCode)
	}
	if err == nil && len(secs) > 0 && secs[0] != nil && strings.EqualFold(secs[0].ExCode, exCode) {
		name = secs[0].Name
	}
	result, err := simulateHolding(ctx, exCode, req.order, req.end, req.opts)
	if err != nil {
		return nil, err
	}
	return &simulateResponse{ExCode: exCode, Name: name, Currency: "CNY", Result: result}, nil
}

// handleSimulate 模拟某天买入一只沪深 A 股后一直持有的总资产变化，结果和 sec simulate --json 相同。
func (s *desktopServer) handleSimulate(w http.ResponseWriter, r *http.Request) {
	req, err := parseSimulate(r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), simulateTimeout)
	defer cancel()
	data, err := simulateCache.Do(ctx, req.key(), func(ctx context.Context) (*simulateResponse, error) {
		return loadSimulate(ctx, req)
	})
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		// 等待同参数加载的请求超时时拿到的是 ctx 的错误，不是 LoadError，也不是输入问题。
		if errors.Is(err, context.DeadlineExceeded) {
			slog.ErrorContext(ctx, "模拟投资超时", "code", req.code, "error", err)
			writeError(w, http.StatusGatewayTimeout, "数据获取超时，请稍后重试")
			return
		}
		var loadErr *holding.LoadError
		if errors.As(err, &loadErr) || errors.Is(err, memcache.ErrInterrupted) {
			slog.ErrorContext(ctx, "模拟投资读取数据失败", "code", req.code, "error", err)
			writeError(w, http.StatusBadGateway, "行情或分红送转数据获取失败，请稍后重试")
			return
		}
		// 其余是区间、现金不足等输入问题，错误文字本身就是给用户看的说明。
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, data)
}
