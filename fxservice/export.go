package fxservice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/alwqx/sec/provider/forex"
	"github.com/alwqx/sec/provider/hkma"
)

// ErrInvalidQuery 表示请求的命令、参数取值或日期格式无效。
var ErrInvalidQuery = errors.New("无效的汇率查询")

// ExportQuery 是一次汇率查询。与所选命令和来源无关的字段不会传给命令。
type ExportQuery struct {
	Command, Source string
	Begin, End      string
	Pair            string
	At              string
	MaxSkew, MaxAge string
	Refresh         bool
}

var (
	exportSource = map[string][]string{"history": {"sina", "fred", "hkma"}, "cross": {"fred", "cfets", "sina"}}
	exportAt     = []string{"10:00", "11:00", "14:00", "15:00", "16:00"}
	exportSkew   = []string{"0s", "60s"}
	exportAge    = []string{"15m", "1h", "24h"}
	// 各命令／来源可查询的最早日期，与命令自身校验一致；提前拦截以返回参数错误而非上游错误。
	exportEarliest = map[string]string{"fixing": "20060104", "reference": "20150824", "history/hkma": hkma.Earliest}
)

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidQuery, fmt.Sprintf(format, args...))
}

func validDate(value string) bool {
	parsed, err := time.Parse("20060102", value)
	return err == nil && parsed.Format("20060102") == value
}

// exportPlan 是一次导出对应的服务调用，三个字段只有一个非空。
type exportPlan struct {
	rates  *RatesQuery
	cross  *CrossQuery
	spread *SpreadQuery
}

func (p exportPlan) run(ctx context.Context) (any, error) {
	switch {
	case p.cross != nil:
		return Cross(ctx, *p.cross)
	case p.spread != nil:
		return Spread(ctx, *p.spread)
	}
	return Rates(ctx, *p.rates)
}

// exportQuery 校验查询，只保留所选命令和来源支持的参数（例如新浪交叉汇率用最近报价，不接受日期），返回对应的服务调用。
func exportQuery(query ExportQuery) (exportPlan, error) {
	if !slices.Contains([]string{"quote", "history", "fixing", "reference", "cross", "spread"}, query.Command) {
		return exportPlan{}, invalid("未知命令 %s", query.Command)
	}
	source := ""
	if sources, ok := exportSource[query.Command]; ok {
		if query.Source == "" {
			source = sources[0]
		} else {
			idx := slices.Index(sources, query.Source)
			if idx < 0 {
				return exportPlan{}, invalid("不支持来源 %s", query.Source)
			}
			source = sources[idx]
		}
	}
	common := Common{Refresh: query.Refresh}
	var begin, end string
	daily := query.Command != "quote" && query.Command != "spread" && !(query.Command == "cross" && source == "sina")
	if daily {
		for _, value := range []string{query.Begin, query.End} {
			if value != "" && !validDate(value) {
				return exportPlan{}, invalid("日期 %q 格式无效", value)
			}
		}
		if query.Begin != "" && query.End != "" && query.Begin > query.End {
			return exportPlan{}, invalid("开始日期不能晚于截至日期")
		}
		key := query.Command
		if source != "" {
			key += "/" + source
		}
		if earliest := exportEarliest[key]; earliest != "" {
			for _, value := range []string{query.Begin, query.End} {
				if value != "" && value < earliest {
					return exportPlan{}, invalid("该来源支持自 %s 起查询", earliest)
				}
			}
		}
		begin, end = query.Begin, query.End
	}
	var pairs []string
	if query.Command == "cross" && query.Pair != "" {
		if !slices.Contains(forex.CrossPairs(source), query.Pair) {
			return exportPlan{}, invalid("来源 %s 不支持货币对 %q", source, query.Pair)
		}
		pairs = []string{query.Pair}
	}
	at := ""
	if query.At != "" && (query.Command == "reference" || (query.Command == "cross" && source == "cfets")) {
		if !slices.Contains(exportAt, query.At) {
			return exportPlan{}, invalid("不支持时点 %s", query.At)
		}
		at = query.At
	}
	var policy QuotePolicy
	if query.Command == "spread" || (query.Command == "cross" && source == "sina") {
		if query.MaxSkew != "" {
			if !slices.Contains(exportSkew, query.MaxSkew) {
				return exportPlan{}, invalid("不支持时间差 %s", query.MaxSkew)
			}
			skew, _ := time.ParseDuration(query.MaxSkew)
			policy.MaxSkew = &skew
		}
		if query.MaxAge != "" {
			if !slices.Contains(exportAge, query.MaxAge) {
				return exportPlan{}, invalid("不支持报价年龄 %s", query.MaxAge)
			}
			age, _ := time.ParseDuration(query.MaxAge)
			policy.MaxAge = &age
		}
	}
	switch query.Command {
	case "cross":
		return exportPlan{cross: &CrossQuery{Common: common, QuotePolicy: policy, Source: source, Pairs: pairs, Begin: begin, End: end, At: at}}, nil
	case "spread":
		return exportPlan{spread: &SpreadQuery{Common: common, QuotePolicy: policy}}, nil
	}
	return exportPlan{rates: &RatesQuery{Common: common, Kind: query.Command, Source: source, Begin: begin, End: end, At: at}}, nil
}

// Export 返回保留来源和口径的 JSON（与命令的 --json 输出一致），通过服务层取数。
func Export(ctx context.Context, query ExportQuery) ([]byte, error) {
	plan, err := exportQuery(query)
	if err != nil {
		return nil, err
	}
	result, err := plan.run(ctx)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(result); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
