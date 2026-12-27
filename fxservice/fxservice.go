// Package fxservice 是汇率查询的服务层：补全默认区间、校验参数、拉取 provider 数据并推导交叉汇率和价差。
//
// CLI（cmd/fx）和 Desktop/`sec web` 共用这里的函数；cobra 只负责解析 flag 和渲染，
// Export 不再通过进程内执行命令树取数。参数错误的文案与迁移前命令一致。
package fxservice

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/alwqx/sec/provider/chinamoney"
	"github.com/alwqx/sec/provider/forex"
	"github.com/alwqx/sec/provider/fred"
	"github.com/alwqx/sec/provider/hkma"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/utils"
)

// Common 是所有汇率查询共用的参数。
type Common struct {
	// Refresh 重新采集并更新磁盘缓存；NoCache 不读写磁盘缓存。
	Refresh, NoCache bool
	// Now 用于计算默认日期和报价年龄，零值表示当前时间（测试可固定）。
	Now time.Time
}

func (c Common) now() time.Time {
	if c.Now.IsZero() {
		return time.Now()
	}
	return c.Now
}

// cacheDir 返回来源的磁盘缓存目录 ~/.sec/cache/fx/<source>，NoCache 时为空。
func (c Common) cacheDir(source string) (string, error) {
	if c.NoCache {
		return "", nil
	}
	// 按白名单映射为固定字面量，避免外部输入作为路径分量进入文件系统操作（go/path-injection）。
	switch source {
	case "sina":
		return utils.SecDir("cache", "fx", "sina")
	case "fred":
		return utils.SecDir("cache", "fx", "fred")
	case "hkma":
		return utils.SecDir("cache", "fx", "hkma")
	case "chinamoney":
		return utils.SecDir("cache", "fx", "chinamoney")
	default:
		return "", fmt.Errorf("未知汇率缓存来源 %q", source)
	}
}

// RatesQuery 是 quote、history、fixing、reference 四类汇率查询。
type RatesQuery struct {
	Common
	// Kind 为 quote（新浪最新参考报价）、history（日线历史）、fixing（人民币中间价）或 reference（在岸参考汇率）。
	Kind string
	// Source 只用于 history：sina（默认）、fred 或 hkma。
	Source string
	// Pairs 为空时查询来源支持的全部货币对。
	Pairs []string
	// Begin、End 为 YYYYMMDD，quote 不使用；End 默认北京时间今天，Begin 默认截至日前一年（不早于来源起点）。
	Begin, End string
	// At 只用于 reference：10:00、11:00、14:00、15:00 或 16:00（默认）。
	At string
}

// ratesRequest 补全默认值并校验，返回 provider 请求和来源（chinamoney、sina、fred 或 hkma）。
func ratesRequest(query RatesQuery) (*forex.Request, string, error) {
	kind := query.Kind
	source := "chinamoney"
	allowed := forex.OnshorePairs
	switch kind {
	case "quote", "history":
		source = "sina"
		allowed = forex.MarketPairs
	case "fixing", "reference":
	default:
		return nil, "", fmt.Errorf("未知汇率查询 %s", kind)
	}
	if kind == "history" {
		switch query.Source {
		case "", "sina":
			source = "sina"
		case "fred":
			source = "fred"
			allowed = forex.FREDPairs
		case "hkma":
			source = "hkma"
			allowed = hkma.Pairs
		default:
			return nil, "", fmt.Errorf("汇率历史来源可选 sina、fred 或 hkma")
		}
	}
	pairs := append([]string(nil), query.Pairs...)
	if len(pairs) == 0 {
		pairs = append(pairs, allowed...)
	}
	for i, pair := range pairs {
		pairs[i] = strings.ToUpper(strings.TrimSpace(pair))
	}
	req := &forex.Request{Pairs: pairs}
	if kind == "quote" {
		return req, source, forex.ValidatePairs(pairs, allowed)
	}
	req.Begin, req.End = query.Begin, query.End
	if req.End == "" {
		req.End = query.now().In(forex.Beijing).Format("20060102")
	}
	defaultBegin := req.Begin == ""
	if defaultBegin {
		end, err := time.Parse("20060102", req.End)
		if err != nil {
			return nil, "", fmt.Errorf("无效汇率截至日期：%s", req.End)
		}
		req.Begin = end.AddDate(-1, 0, 0).Format("20060102")
	}
	if kind == "reference" {
		req.At = query.At
		if req.At == "" {
			req.At = "16:00"
		}
		return req, source, chinamoney.ValidateReference(req)
	}
	earliest := ""
	if kind == "fixing" {
		earliest = "20060104"
	}
	if source == "hkma" {
		earliest = hkma.Earliest
	}
	// 默认开始日期（截至日前一年）早于来源起点时，改用来源起点，而不是报错。
	if defaultBegin && earliest != "" && req.Begin < earliest && req.End >= earliest {
		req.Begin = earliest
	}
	return req, source, req.Validate(allowed, earliest)
}

// Rates 查询汇率报价、历史、人民币中间价或在岸参考汇率，结果保留来源、价格口径和观测时点。
func Rates(ctx context.Context, query RatesQuery) (*forex.Result, error) {
	req, source, err := ratesRequest(query)
	if err != nil {
		return nil, err
	}
	dir, err := query.cacheDir(source)
	if err != nil {
		return nil, err
	}
	switch source {
	case "sina":
		client := sina.NewForexClient(dir)
		client.Refresh = query.Refresh
		if query.Kind == "quote" {
			return client.ForexQuotes(ctx, req)
		}
		return client.ForexHistory(ctx, req)
	case "fred":
		client := fred.NewClient(dir)
		client.Refresh = query.Refresh
		return client.ForexHistory(ctx, req)
	case "hkma":
		client := hkma.NewClient(dir)
		client.Refresh = query.Refresh
		return client.ForexHistory(ctx, req)
	}
	client := chinamoney.NewClient(dir)
	client.Refresh = query.Refresh
	if query.Kind == "fixing" {
		return client.Fixing(ctx, req)
	}
	return client.Reference(ctx, req)
}

// QuotePolicy 是新浪报价的对齐要求；字段为 nil 时使用默认值（时间差 0s、报价年龄 15m）。
type QuotePolicy struct {
	MaxSkew, MaxAge *time.Duration
}

func (p QuotePolicy) set() bool { return p.MaxSkew != nil || p.MaxAge != nil }

// policy 返回以 now 为参照的报价对齐要求并校验取值范围。
func (p QuotePolicy) policy(now time.Time) (forex.QuotePolicy, error) {
	policy := forex.QuotePolicy{Now: now, MaxAge: 15 * time.Minute}
	if p.MaxSkew != nil {
		policy.MaxSkew = *p.MaxSkew
	}
	if p.MaxAge != nil {
		policy.MaxAge = *p.MaxAge
	}
	return policy, policy.Validate()
}

// CrossQuery 是交叉汇率推导查询。
type CrossQuery struct {
	Common
	QuotePolicy
	// Source 为 fred（纽约中午，默认）、cfets（固定参考时点）或 sina（最近报价）。
	Source string
	// Pairs 为 nil 时推导 HKD/CNY，非 nil 的空列表报错。
	Pairs []string
	// Begin、End 为日度输入的 YYYYMMDD，sina 不能指定；默认同 RatesQuery。
	Begin, End string
	// At 只用于 cfets，默认 16:00。
	At string
}

// crossRequest 校验参数并返回输入请求、目标货币对和来源。
func crossRequest(query CrossQuery) (*forex.Request, []string, string, error) {
	var source string
	switch query.Source {
	case "", "fred":
		source = "fred"
	case "cfets":
		source = "cfets"
	case "sina":
		source = "sina"
	default:
		return nil, nil, "", fmt.Errorf("交叉汇率来源可选 fred、cfets 或 sina")
	}
	// nil 表示取默认 HKD/CNY；显式传入的空列表按“至少一个货币对”报错。
	targets := []string{"HKD/CNY"}
	if query.Pairs != nil {
		targets = append([]string{}, query.Pairs...)
	}
	for i, pair := range targets {
		targets[i] = strings.ToUpper(strings.TrimSpace(pair))
	}
	if err := forex.ValidatePairs(targets, forex.CrossPairs(source)); err != nil {
		return nil, nil, "", err
	}
	if source != "sina" && query.QuotePolicy.set() {
		return nil, nil, "", fmt.Errorf("报价时间差和年龄参数仅适用于新浪报价")
	}
	if source != "cfets" && query.At != "" {
		return nil, nil, "", fmt.Errorf("--at 仅适用于CFETS参考汇率")
	}
	req := &forex.Request{}
	if source == "sina" {
		if query.Begin != "" || query.End != "" {
			return nil, nil, "", fmt.Errorf("新浪交叉汇率使用最近报价，不能指定历史日期")
		}
		req.Pairs = []string{"USD/CNY", "USD/CNH", "USD/HKD"}
		if _, err := query.policy(query.now()); err != nil {
			return nil, nil, "", err
		}
		return req, targets, source, nil
	}
	req.Begin, req.End = query.Begin, query.End
	if req.End == "" {
		req.End = query.now().In(forex.Beijing).Format("20060102")
	}
	if req.Begin == "" {
		end, err := time.Parse("20060102", req.End)
		if err != nil {
			return nil, nil, "", fmt.Errorf("无效汇率截至日期")
		}
		req.Begin = end.AddDate(-1, 0, 0).Format("20060102")
	}
	if source == "fred" {
		req.Pairs = forex.FREDPairs
		return req, targets, source, req.Validate(forex.FREDPairs, "")
	}
	req.Pairs = forex.OnshorePairs
	req.At = query.At
	if req.At == "" {
		req.At = "16:00"
	}
	return req, targets, source, chinamoney.ValidateReference(req)
}

// Cross 从单一来源推导交叉汇率，结果保留公式、原始输入和时点对齐情况。
func Cross(ctx context.Context, query CrossQuery) (*forex.Result, error) {
	req, targets, source, err := crossRequest(query)
	if err != nil {
		return nil, err
	}
	cacheSource := source
	if source == "cfets" {
		cacheSource = "chinamoney"
	}
	dir, err := query.cacheDir(cacheSource)
	if err != nil {
		return nil, err
	}
	var input *forex.Result
	switch source {
	case "fred":
		client := fred.NewClient(dir)
		client.Refresh = query.Refresh
		input, err = client.ForexHistory(ctx, req)
	case "cfets":
		client := chinamoney.NewClient(dir)
		client.Refresh = query.Refresh
		input, err = client.Reference(ctx, req)
	case "sina":
		client := sina.NewForexClient(dir)
		client.Refresh = query.Refresh
		input, err = client.ForexQuotes(ctx, req)
	}
	if err != nil {
		return nil, err
	}
	policy := forex.QuotePolicy{}
	if source == "sina" {
		// 报价年龄以取到报价后的时间为参照。
		if policy, err = query.policy(query.now()); err != nil {
			return nil, err
		}
	}
	return forex.CrossRates(input, targets, policy)
}

// SpreadQuery 是在岸、离岸人民币报价价差查询。
type SpreadQuery struct {
	Common
	QuotePolicy
}

// Spread 用新浪最近报价推导 USD/CNY 与 USD/CNH 的价差，并核验报价时点和年龄。
func Spread(ctx context.Context, query SpreadQuery) (*forex.SpreadResult, error) {
	if _, err := query.policy(query.now()); err != nil {
		return nil, err
	}
	dir, err := query.cacheDir("sina")
	if err != nil {
		return nil, err
	}
	client := sina.NewForexClient(dir)
	client.Refresh = query.Refresh
	input, err := client.ForexQuotes(ctx, &forex.Request{Pairs: []string{"USD/CNY", "USD/CNH"}})
	if err != nil {
		return nil, err
	}
	policy, err := query.policy(query.now())
	if err != nil {
		return nil, err
	}
	return forex.QuoteSpread(input, policy)
}
