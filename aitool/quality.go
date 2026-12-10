package aitool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/alwqx/sec/provider/edgar"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/quality"
	"github.com/alwqx/sec/utils"
	"github.com/alwqx/sec/valuation"
)

const qualitySchema = `{
  "type": "object",
  "properties": {
    "code": {
      "type": "string",
      "description": "一只沪深北 A 股或美国本土上市美股的代码或名称，最好用 search_security 返回的 ex_code，如 SH600519、$AAPL。不支持港股、基金、指数和外国公司的美股 ADS",
      "minLength": 1
    }
  },
  "required": ["code"],
  "additionalProperties": false
}`

// QualityTool 返回 get_quality：一家公司近 10 年的生意质量面板。
func QualityTool() Tool {
	return Tool{
		Name: "get_quality",
		Description: "查询一只 A 股或美国本土美股近 10 个财年的生意质量：逐年 ROE、ROA、权益乘数和资产负债率（看 ROE 是否靠杠杆），" +
			"毛利率、净利率的均值和波动（金融企业改用成本收入比），经营现金流 ÷ 净利润和扣非 ÷ 归母净利润的多年累计值，" +
			"资本支出 ÷ 净利润、有息负债 ÷ 净利润，“留存 1 元是否创造 1 元市值”的检验和增量 ROE，" +
			"以及按拆股、送转调整后的股本变化（稀释或缩股）、逐年回购金额与均价和当年 PE、PB 在近 10 年中的分位。" +
			"回答“这门生意好不好、能好多久”时用它，“现在贵不贵”用 get_valuation。所有数值由 sec 按固定规则计算，只陈述事实，" +
			"回答时保留 notes 里的口径说明，不能把结果说成评分或买卖建议。",
		InputSchema: json.RawMessage(qualitySchema),
		Call:        callQuality,
	}
}

// analyzeQuality 计算质量面板，测试时替换。
var analyzeQuality = func(ctx context.Context, exCode string) (*quality.Result, error) {
	return quality.Analyze(ctx, exCode, func(ctx context.Context) (*edgar.Client, func(context.Context, int) (*edgar.Facts, error), error) {
		client := secClient(ctx)
		return client, secFacts.Loader(client), nil
	})
}

func callQuality(ctx context.Context, input json.RawMessage) (*Result, error) {
	var in struct {
		Code string `json:"code"`
	}
	if err := Decode(input, &in); err != nil {
		return nil, err
	}
	code := strings.TrimSpace(in.Code)
	if code == "" {
		return nil, Inputf("code 不能为空，请给出一只 A 股或美股的代码或名称")
	}
	secs, err := sina.Resolve(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("搜索证券失败：%w", err)
	}
	if len(secs) == 0 {
		return nil, Inputf("没有找到证券 %s，请检查代码，或先用 search_security 搜索", code)
	}
	var noData error
	for _, sec := range valuation.Candidates(secs, code) {
		r, err := analyzeQuality(ctx, sec.ExCode)
		switch {
		case errors.Is(err, utils.ErrPanic):
			return nil, fmt.Errorf("质量面板计算失败：%w", err)
		case ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled):
			return nil, fmt.Errorf("质量面板计算超时或被取消：%w", err)
		case errors.Is(err, quality.ErrNoData):
			if noData == nil {
				noData = Inputf("%s：%v", securityLabel(sec.ExCode, sec.Name), err)
			}
			continue
		case errors.Is(err, quality.ErrUnsupported):
			return nil, Inputf("%s：%v", securityLabel(sec.ExCode, sec.Name), err)
		case err != nil:
			return nil, fmt.Errorf("质量面板计算失败：%w", err)
		}
		if r.Name == "" {
			r.Name = sec.Name
		}
		return QualityResult(r), nil
	}
	return nil, noData
}

// QualityResult 把质量面板包成工具结果。逐年数据只有 10 行，原样保留，金额单位是元（美股是美元）。
func QualityResult(r *quality.Result) *Result {
	result := NewResult("get_quality", r.Source, r)
	result.AsOf = r.ToYear
	result.Disclaimer = r.Disclaimer
	result.Notes = append(result.Notes, fmt.Sprintf("金额单位是%s，比率单位是 %%，倍数没有单位；null 表示缺失或不适用，原因见 note", currencyUnit(r.Currency)))
	result.Notes = append(result.Notes, r.Notes...)
	return result
}

func currencyUnit(currency string) string {
	if currency == "USD" {
		return "美元"
	}
	return "元"
}
