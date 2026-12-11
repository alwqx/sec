// Package qualityref 将 sec quality 的确定性年报指标挂载到自选检查清单对应的条目上作为事实参考。
// 只陈述年报计算出的数值和规则说明，不自动勾选检查项，也不计算评分或给出买卖建议。
package qualityref

import (
	"errors"
	"fmt"
	"strings"

	"github.com/alwqx/sec/quality"
	"github.com/alwqx/sec/types"
	"github.com/alwqx/sec/utils"
	"github.com/alwqx/sec/watchlist"
)

func boolPtr(v bool) *bool        { return &v }
func floatPtr(v float64) *float64 { return &v }

// CanAnalyze 判断自选证券是否可以请求 sec quality 质量参考数据；不支持时直接返回面向用户的说明，避免无谓请求。
func CanAnalyze(item watchlist.Item) (bool, string) {
	if item.SecurityType == types.SecurityTypeFund || item.SecurityType == types.SecurityTypeIndex {
		return false, "指数与基金无企业年报质量指标（质量参考暂只支持沪深北 A 股和美国本土上市美股）"
	}
	if types.IsHCode(item.ExCode) {
		return false, "港股暂不支持质量参考指标（第一版仅覆盖沪深北 A 股和美国本土上市美股）"
	}
	if !strings.HasPrefix(item.ExCode, "$") && !types.IsACode(item.ExCode) {
		return false, "该市场暂不支持质量参考指标（第一版仅覆盖沪深北 A 股和美国本土上市美股）"
	}
	return true, ""
}

// Attach 将质量面板结果（或错误说明）附加到 ChecklistView 上，不改动任何 Checked 状态。
func Attach(view *watchlist.ChecklistView, item watchlist.Item, res *quality.Result, err error) {
	if view == nil {
		return
	}
	if ok, reason := CanAnalyze(item); !ok {
		view.QualitySupported = boolPtr(false)
		view.QualityNote = reason
		return
	}
	if err != nil {
		switch {
		case errors.Is(err, quality.ErrUnsupported):
			view.QualitySupported = boolPtr(false)
			msg := err.Error()
			if !strings.Contains(msg, "暂不支持") {
				msg = "暂不支持：" + msg
			}
			view.QualityNote = msg
		case errors.Is(err, quality.ErrNoData):
			view.QualitySupported = boolPtr(false)
			view.QualityNote = err.Error()
		default:
			view.QualitySupported = nil
			view.QualityNote = "质量参考数据获取失败：" + err.Error()
		}
		return
	}
	if res == nil {
		return
	}

	view.QualitySupported = boolPtr(true)
	view.QualityShort = res.Short
	view.QualityFromYear = res.FromYear
	view.QualityToYear = res.ToYear
	if res.Disclaimer != "" {
		view.Disclaimer = watchlist.ChecklistDisclaimer + res.Disclaimer
	}

	var topNotes []string
	if res.Short {
		if len(res.Years) == 0 {
			topNotes = append(topNotes, "暂无年报数据，样本不足")
		} else {
			topNotes = append(topNotes, fmt.Sprintf("仅有 %d 年年报（%s–%s），少于 %d 年，样本不足，统计结果参考价值有限", len(res.Years), res.FromYear, res.ToYear, res.Expected))
		}
	}
	if len(res.Missing) > 0 {
		topNotes = append(topNotes, fmt.Sprintf("缺少 %s 年年报数据，统计仅基于有数据的年份", strings.Join(res.Missing, "、")))
	}
	view.QualityNote = strings.Join(topNotes, "；")

	byKey := make(map[string]quality.Summary, len(res.Summaries))
	for _, s := range res.Summaries {
		byKey[s.Key] = s
	}
	shortNote := ""
	if res.Short && len(res.Years) > 0 {
		shortNote = fmt.Sprintf("样本不足（仅 %d/%d 年年报）", len(res.Years), res.Expected)
	}

	for i := range view.Items {
		entry := &view.Items[i]
		switch entry.ID {
		case "business_history":
			entry.Reference = buildHistoryRef(res, shortNote)
		case "business_moat":
			entry.Reference = buildMoatRef(res, byKey, shortNote)
		case "mgmt_allocation":
			entry.Reference = buildAllocationRef(res, shortNote)
		case "fin_roe":
			entry.Reference = buildROERef(res, byKey, shortNote)
		case "fin_owner_earnings":
			entry.Reference = buildCashRef(res, byKey, shortNote)
		case "fin_margins":
			entry.Reference = buildMarginsRef(res, byKey, shortNote)
		case "fin_retention":
			entry.Reference = buildRetentionRef(res, shortNote)
		}
	}
}

func joinNotes(parts ...string) string {
	var clean []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			clean = append(clean, p)
		}
	}
	return strings.Join(clean, "；")
}

func currencyUnit(res *quality.Result) string {
	if res.Currency == "USD" {
		return "美元"
	}
	return "元"
}

func formatMoney(v float64, unit string) string {
	if v < 0 {
		return "-" + utils.HumanNum(-v) + unit
	}
	return utils.HumanNum(v) + unit
}

func missingReason(s quality.Summary, fallback string) string {
	if s.Note != "" {
		return s.Note
	}
	return fallback
}

func buildHistoryRef(res *quality.Result, shortNote string) *watchlist.ChecklistReference {
	n := len(res.Years)
	if n == 0 {
		return &watchlist.ChecklistReference{
			Short:   true,
			Summary: "暂无可用年报数据",
			Metrics: []watchlist.ChecklistMetric{
				{Key: "report_years", Label: "年报年数", Value: nil, Unit: "年", Note: "暂无年报数据"},
			},
			Note: "暂无年报数据",
		}
	}
	yearsVal := floatPtr(float64(n))
	summary := fmt.Sprintf("年报覆盖 %s–%s 共 %d 个财年", res.FromYear, res.ToYear, n)
	if res.Short {
		summary += fmt.Sprintf("（少于 %d 年，样本不足）", res.Expected)
	}
	var missingNote string
	if len(res.Missing) > 0 {
		missingNote = fmt.Sprintf("中间缺少 %s 年年报", strings.Join(res.Missing, "、"))
	}
	return &watchlist.ChecklistReference{
		Short:   res.Short,
		Summary: summary,
		Metrics: []watchlist.ChecklistMetric{
			{Key: "report_years", Label: "年报年数", Value: yearsVal, Unit: "年", Note: joinNotes(shortNote, missingNote)},
		},
		Note: joinNotes(shortNote, missingNote),
	}
}

func buildMoatRef(res *quality.Result, byKey map[string]quality.Summary, shortNote string) *watchlist.ChecklistReference {
	capex := byKey["capex_to_profit"]
	debt := byKey["debt_to_profit"]

	capexNote := ""
	if capex.Cumulative == nil {
		capexNote = missingReason(capex, "缺少资本支出或归母净利润数据")
	}
	debtNote := ""
	if debt.Latest == nil {
		debtNote = missingReason(debt, "缺少最近一年有息负债或归母净利润数据")
	}

	var parts []string
	if capex.Cumulative != nil {
		parts = append(parts, fmt.Sprintf("累计资本支出 ÷ 归母净利润 = %.2f 倍", *capex.Cumulative))
	} else {
		parts = append(parts, "资本支出 ÷ 归母净利润：暂无（"+capexNote+"）")
	}
	if debt.Latest != nil {
		parts = append(parts, fmt.Sprintf("%s 年有息负债 ÷ 归母净利润 = %.2f 倍", debt.LatestYear, *debt.Latest))
	} else {
		parts = append(parts, "有息负债 ÷ 归母净利润：暂无（"+debtNote+"）")
	}

	return &watchlist.ChecklistReference{
		Short:   res.Short,
		Summary: strings.Join(parts, "；"),
		Metrics: []watchlist.ChecklistMetric{
			{Key: "capex_to_profit", Label: "累计资本支出 ÷ 归母净利润", Value: capex.Cumulative, Unit: "倍", Note: capexNote},
			{Key: "debt_to_profit_latest", Label: "最近一年有息负债 ÷ 归母净利润", Value: debt.Latest, Unit: "倍", Note: debtNote},
		},
		Note: shortNote,
	}
}

func buildAllocationRef(res *quality.Result, shortNote string) *watchlist.ChecklistReference {
	s := res.Shares
	unit := currencyUnit(res)

	cagrNote := ""
	if s.CAGR == nil {
		if s.Note != "" {
			cagrNote = s.Note
		} else {
			cagrNote = "可比股数样本不足两年，无法计算复合变化率"
		}
	}
	buybackNote := ""
	if s.BuybackTotal == nil {
		if s.BuybackRule != "" {
			buybackNote = s.BuybackRule
		} else {
			buybackNote = "面板期内无已统计的结构化回购金额"
		}
	}

	var parts []string
	if s.Rule != "" {
		parts = append(parts, s.Rule)
	} else if cagrNote != "" {
		parts = append(parts, "股本变化：暂无（"+cagrNote+"）")
	}
	if s.BuybackTotal != nil {
		parts = append(parts, fmt.Sprintf("期内累计回购 %s（%d 个财年有回购）", formatMoney(*s.BuybackTotal, unit), len(s.BuybackYears)))
	} else if s.BuybackRule != "" {
		parts = append(parts, s.BuybackRule)
	}

	return &watchlist.ChecklistReference{
		Short:   res.Short,
		Summary: strings.Join(parts, "；"),
		Metrics: []watchlist.ChecklistMetric{
			{Key: "shares_cagr", Label: "可比股本年复合变化率", Value: s.CAGR, Unit: "%", Note: cagrNote},
			{Key: "buyback_total", Label: "面板期累计回购金额", Value: s.BuybackTotal, Unit: unit, Note: buybackNote},
		},
		Note: joinNotes(shortNote, s.Note),
	}
}

func buildROERef(res *quality.Result, byKey map[string]quality.Summary, shortNote string) *watchlist.ChecklistReference {
	roe := byKey["roe"]
	em := byKey["equity_multiplier"]
	dr := byKey["debt_ratio"]

	var aboveVal *float64
	aboveNote := ""
	if roe.Above != nil {
		aboveVal = floatPtr(float64(*roe.Above))
	} else {
		aboveNote = missingReason(roe, "没有可用的 ROE")
	}
	roeMeanNote := ""
	if roe.Mean == nil {
		roeMeanNote = missingReason(roe, "没有可用的 ROE")
	}
	roeMinNote := roe.MinYear
	if roe.Min == nil {
		roeMinNote = missingReason(roe, "没有可用的 ROE")
	}
	emNote := ""
	if em.Mean == nil {
		emNote = missingReason(em, "缺少总资产或股东权益数据")
	}
	drNote := ""
	if dr.Mean == nil {
		drNote = missingReason(dr, "缺少资产负债率数据")
	}

	var parts []string
	if roe.Rule != "" {
		parts = append(parts, roe.Rule)
	} else {
		parts = append(parts, "ROE：暂无（"+roeMeanNote+"）")
	}
	if em.Mean != nil {
		parts = append(parts, fmt.Sprintf("权益乘数均值 %.2f 倍", *em.Mean))
	}
	if dr.Mean != nil {
		parts = append(parts, fmt.Sprintf("资产负债率均值 %.1f%%", *dr.Mean))
	}

	return &watchlist.ChecklistReference{
		Short:   res.Short,
		Summary: strings.Join(parts, "；"),
		Metrics: []watchlist.ChecklistMetric{
			{Key: "roe_mean", Label: "ROE 均值", Value: roe.Mean, Unit: "%", Note: roeMeanNote},
			{Key: "roe_min", Label: "ROE 最低值", Value: roe.Min, Unit: "%", Note: roeMinNote},
			{Key: "roe_above_15_years", Label: "ROE > 15% 年数", Value: aboveVal, Unit: "年", Note: aboveNote},
			{Key: "equity_multiplier_mean", Label: "权益乘数均值", Value: em.Mean, Unit: "倍", Note: emNote},
			{Key: "debt_ratio_mean", Label: "资产负债率均值", Value: dr.Mean, Unit: "%", Note: drNote},
		},
		Note: shortNote,
	}
}

func buildCashRef(res *quality.Result, byKey map[string]quality.Summary, shortNote string) *watchlist.ChecklistReference {
	cash := byKey["cash_to_profit"]
	deduct := byKey["deduct_ratio"]

	cashNote := ""
	if cash.Cumulative == nil {
		cashNote = missingReason(cash, "缺少经营现金流或净利润数据")
	}
	deductNote := ""
	if deduct.Cumulative == nil {
		deductNote = missingReason(deduct, "缺少扣非净利润数据")
	}

	var parts []string
	if cash.Cumulative != nil {
		parts = append(parts, fmt.Sprintf("经营现金流 ÷ 净利润累计 %.2f 倍", *cash.Cumulative))
	} else {
		parts = append(parts, "经营现金流 ÷ 净利润：暂无（"+cashNote+"）")
	}
	if deduct.Cumulative != nil {
		parts = append(parts, fmt.Sprintf("扣非 ÷ 归母净利润累计 %.2f 倍", *deduct.Cumulative))
	} else if res.Market == "cn" {
		parts = append(parts, "扣非 ÷ 归母净利润：暂无（"+deductNote+"）")
	}

	return &watchlist.ChecklistReference{
		Short:   res.Short,
		Summary: strings.Join(parts, "；"),
		Metrics: []watchlist.ChecklistMetric{
			{Key: "cash_to_profit", Label: "累计经营现金流 ÷ 净利润", Value: cash.Cumulative, Unit: "倍", Note: cashNote},
			{Key: "deduct_ratio", Label: "累计扣非 ÷ 归母净利润", Value: deduct.Cumulative, Unit: "倍", Note: deductNote},
		},
		Note: shortNote,
	}
}

func buildMarginsRef(res *quality.Result, byKey map[string]quality.Summary, shortNote string) *watchlist.ChecklistReference {
	gm := byKey["gross_margin"]
	nm := byKey["net_margin"]

	gmNote := ""
	if gm.Mean == nil {
		gmNote = missingReason(gm, "没有营业成本或毛利数据")
	}
	nmNote := ""
	if nm.Mean == nil {
		nmNote = missingReason(nm, "没有净利率数据")
	}

	metrics := []watchlist.ChecklistMetric{
		{Key: "gross_margin_mean", Label: "毛利率均值", Value: gm.Mean, Unit: "%", Note: gmNote},
		{Key: "gross_margin_stddev", Label: "毛利率标准差", Value: gm.StdDev, Unit: "百分点", Note: gmNote},
	}

	var parts []string
	if gm.Mean != nil && gm.StdDev != nil {
		parts = append(parts, fmt.Sprintf("毛利率均值 %.1f%%（最低 %.1f%%，标准差 %.1f 个百分点）", *gm.Mean, *gm.Min, *gm.StdDev))
	} else {
		parts = append(parts, "毛利率：暂无（"+gmNote+"）")
	}

	if res.Financial {
		cir := byKey["cost_income_ratio"]
		cirNote := ""
		if cir.Mean == nil {
			cirNote = missingReason(cir, "没有业务及管理费数据")
		}
		metrics = append(metrics, watchlist.ChecklistMetric{
			Key: "cost_income_ratio_mean", Label: "成本收入比均值", Value: cir.Mean, Unit: "%", Note: cirNote,
		})
		if cir.Mean != nil && cir.StdDev != nil {
			parts = append(parts, fmt.Sprintf("成本收入比均值 %.1f%%（标准差 %.1f 个百分点）", *cir.Mean, *cir.StdDev))
		} else if cirNote != "" {
			parts = append(parts, "成本收入比：暂无（"+cirNote+"）")
		}
	}

	metrics = append(metrics,
		watchlist.ChecklistMetric{Key: "net_margin_mean", Label: "净利率均值", Value: nm.Mean, Unit: "%", Note: nmNote},
		watchlist.ChecklistMetric{Key: "net_margin_stddev", Label: "净利率标准差", Value: nm.StdDev, Unit: "百分点", Note: nmNote},
	)
	if nm.Mean != nil && nm.StdDev != nil {
		parts = append(parts, fmt.Sprintf("净利率均值 %.1f%%（最低 %.1f%%，标准差 %.1f 个百分点）", *nm.Mean, *nm.Min, *nm.StdDev))
	} else {
		parts = append(parts, "净利率：暂无（"+nmNote+"）")
	}

	return &watchlist.ChecklistReference{
		Short:   res.Short,
		Summary: strings.Join(parts, "；"),
		Metrics: metrics,
		Note:    shortNote,
	}
}

func buildRetentionRef(res *quality.Result, shortNote string) *watchlist.ChecklistReference {
	ret := res.Retention
	unit := currencyUnit(res)

	perDollarNote := ""
	if ret.PerDollar == nil {
		perDollarNote = ret.Note
		if perDollarNote == "" {
			perDollarNote = "无法计算留存检验"
		}
	}
	incROENote := ""
	if ret.IncrementalROE == nil {
		incROENote = ret.Note
		if incROENote == "" {
			incROENote = "无法计算增量 ROE"
		}
	}

	var parts []string
	if ret.PerDollar != nil {
		parts = append(parts, fmt.Sprintf("%s–%s（%d 年）：每留存 1 %s对应市值增加 %.2f 倍", ret.FromYear, ret.ToYear, ret.Years, unit, *ret.PerDollar))
	} else {
		parts = append(parts, "每留存 1 "+unit+"对应市值增加：暂无（"+perDollarNote+"）")
	}
	if ret.IncrementalROE != nil {
		parts = append(parts, fmt.Sprintf("增量 ROE %.1f%%", *ret.IncrementalROE))
	}

	return &watchlist.ChecklistReference{
		Short:   res.Short,
		Summary: strings.Join(parts, "；"),
		Metrics: []watchlist.ChecklistMetric{
			{Key: "per_dollar", Label: "每留存 1 " + unit + "对应市值增加", Value: ret.PerDollar, Unit: "倍", Note: perDollarNote},
			{Key: "incremental_roe", Label: "增量 ROE", Value: ret.IncrementalROE, Unit: "%", Note: incROENote},
		},
		Note: joinNotes(shortNote, ret.Note),
	}
}
