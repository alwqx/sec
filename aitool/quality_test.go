package aitool

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/alwqx/sec/quality"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func stubQuality(t *testing.T, f func(context.Context, string) (*quality.Result, error)) {
	t.Helper()
	saved, savedPeers := analyzeQuality, loadQualityPeers
	t.Cleanup(func() { analyzeQuality, loadQualityPeers = saved, savedPeers })
	analyzeQuality = f
	loadQualityPeers = func(context.Context, *quality.Result) { t.Fatal("没有传 peers 时不比较同行") }
}

func fp(v float64) *float64 { return &v }

// sampleQuality 是 10 个财年的非金融企业面板，数值带很多位小数，检查精简后的取舍。
func sampleQuality(code string) *quality.Result {
	years := make([]quality.Year, 0, 11)
	for i := range 11 {
		year := 2015 + i
		profit := 1e10 * (1 + float64(i)/10)
		years = append(years, quality.Year{
			Year: fmt.Sprint(year), End: fmt.Sprintf("%d-12-31", year),
			Revenue: fp(profit * 2.123456789), NetProfit: fp(profit), ParentNetProfit: fp(profit), DeductNetProfit: fp(profit * 0.987654321),
			ROE: fp(20 + float64(i)/3), ROESource: "reported", TotalAssets: fp(profit * 5.5), TotalEquity: fp(profit * 4.4), ParentEquity: fp(profit * 4.3),
			GrossMargin: fp(60.123456), NetMargin: fp(47.0987654), OperatingCash: fp(profit * 1.1234567), Capex: fp(profit * 0.0456789),
			InterestDebt: fp(1e8), Dividends: fp(profit * 0.5), MarketCap: fp(profit * 30), MarketCapDate: fmt.Sprintf("%d-12-31", year),
			Shares: fp(1.256e9), SharesDate: fmt.Sprintf("%d-12-31", year), ShareFactor: fp(1),
		})
	}
	return quality.Compute(quality.Input{Code: code, Market: "cn", Currency: "CNY", Source: "东方财富", Years: years, Notes: []string{"口径"}, ShareNotes: []string{"股本口径"}})
}

func TestQualityTool(t *testing.T) {
	defer gock.Off()
	suggestKey("600036").Reply(200).BodyString(cmbSuggest)
	stubQuality(t, func(_ context.Context, exCode string) (*quality.Result, error) {
		require.Equal(t, "SH600036", exCode)
		return quality.Compute(quality.Input{Code: exCode, Currency: "CNY", Source: "东方财富", Financial: true,
			Years: []quality.Year{{Year: "2025", End: "2025-12-31"}}, Notes: []string{"口径"}}), nil
	})
	result, err := QualityTool().Call(context.Background(), json.RawMessage(`{"code":"600036"}`))
	require.NoError(t, err)
	require.Equal(t, "get_quality", result.Tool)
	require.Equal(t, "2025", result.AsOf)
	require.Equal(t, quality.Disclaimer, result.Disclaimer)
	require.Contains(t, result.Notes[0], "金额单位是亿元")
	require.Contains(t, result.Notes[1], "样本不足", "上市不足 10 年要说明")
	require.Contains(t, result.Notes, "口径")
	data := result.Data.(*qualityData)
	require.Equal(t, "招商银行", data.Name, "没有名称时用新浪的名称")
	require.True(t, data.Financial)
	require.NotNil(t, data.Missing, "空数组，不是 null")
	require.Nil(t, data.Years[0].GrossMargin, "缺失为 null，不用 0")
}

// TestQualityResultCompact 检查输出精简：数值取舍、金额换成亿、去掉明细，体积比完整面板小得多。
func TestQualityResultCompact(t *testing.T) {
	r := sampleQuality("SH600519")
	full, err := json.Marshal(r)
	require.NoError(t, err)
	result := QualityResult(r)
	text, err := json.Marshal(result)
	require.NoError(t, err)
	require.Less(t, len(text), len(full)*2/3, "精简后明显变小")
	for _, dropped := range []string{`"total_assets"`, `"parent_equity"`, `"shares_date"`, `"share_factor"`, `"programs":[`, `"market_cap_date"`, `"roe_source"`} {
		require.NotContains(t, string(text), dropped)
	}

	data := result.Data.(*qualityData)
	require.Len(t, data.Years, 10)
	latest := data.Years[9]
	require.Equal(t, "2025", latest.Year)
	require.Equal(t, 424.6914, *latest.Revenue, "金额换成亿，保留 4 位")
	require.Equal(t, 60.12, *latest.GrossMargin, "百分数保留 2 位")
	require.Equal(t, 1.123, *latest.CashToProfit, "倍数保留 3 位")
	require.Equal(t, 0.988, *latest.DeductRatio)
	for _, s := range data.Summaries {
		for _, v := range []*float64{s.Mean, s.StdDev, s.Cumulative} {
			if v != nil {
				digits := 2
				if s.Unit != "%" {
					digits = 3
				}
				require.Equal(t, round(*v, digits), *v, s.Key)
			}
		}
	}
	require.Equal(t, data.Retention.Retained, yi(r.Retention.Retained), "留存金额换成亿")
	require.Equal(t, 12.56, *data.Shares.Years[0].Adjusted, "股数换成亿股")
	notes := strings.Join(result.Notes, "\n")
	require.Contains(t, notes, "股数单位是亿股")
	require.Contains(t, notes, "股本口径", "股本说明并入 notes")
	require.NotContains(t, notes, "样本不足")
}

func TestQualityToolPeers(t *testing.T) {
	defer gock.Off()
	suggestKey("600036").Persist().Reply(200).BodyString(cmbSuggest)
	stubQuality(t, func(_ context.Context, exCode string) (*quality.Result, error) { return sampleQuality(exCode), nil })
	rank := 2
	loadQualityPeers = func(ctx context.Context, r *quality.Result) {
		_, ok := ctx.Deadline()
		require.True(t, ok, "同行比较有单独的时限")
		r.Peers = &quality.Peers{SchemeLabel: "申万2021二级", Industry: "银行 > 股份制银行Ⅱ", Year: "2025", Total: 9, Available: 9,
			Metrics: []quality.PeerMetric{{Key: "roe", Name: "ROE", Unit: "%", Value: fp(13.444), Samples: 9, Median: fp(9.876), Rank: &rank, Percentile: fp(83.33333)}},
			Items:   []quality.PeerItem{{Code: "SH600000", Name: "浦发银行"}},
			Notes:   []string{"同行口径"}}
	}
	result, err := QualityTool().Call(context.Background(), json.RawMessage(`{"code":"600036","peers":true}`))
	require.NoError(t, err)
	data := result.Data.(*qualityData)
	require.NotNil(t, data.Peers)
	require.Equal(t, 83.33, *data.Peers.Metrics[0].Percentile)
	require.Equal(t, 13.44, *data.Peers.Metrics[0].Value)
	text, _ := json.Marshal(result)
	require.NotContains(t, string(text), "浦发银行", "不返回同行逐家数据")
	require.Contains(t, result.Notes, "同行口径")

	// 同行比较超时：只返回本公司面板，并说明原因。
	saved, savedMinimum := qualityPeersTimeout, qualityPeersMinimum
	t.Cleanup(func() { qualityPeersTimeout, qualityPeersMinimum = saved, savedMinimum })
	qualityPeersTimeout, qualityPeersMinimum = time.Millisecond, 0
	loadQualityPeers = func(ctx context.Context, r *quality.Result) { <-ctx.Done() }
	result, err = QualityTool().Call(context.Background(), json.RawMessage(`{"code":"600036","peers":true}`))
	require.NoError(t, err)
	data = result.Data.(*qualityData)
	require.Nil(t, data.Peers)
	require.Contains(t, data.PeersNote, "没有在限定时间内完成")
}

func TestQualityToolErrors(t *testing.T) {
	for input, want := range map[string]string{
		`{"code":" "}`:              "code 不能为空",
		`{"code":"x","foo":1}`:      "参数格式不正确",
		`{"code":"x","peers":"y"}`:  "参数格式不正确",
		`{"code":123}`:              "参数格式不正确",
		`{"code":"x"} {"code":"y"}`: "多余内容",
	} {
		_, err := QualityTool().Call(context.Background(), json.RawMessage(input))
		require.True(t, IsInputError(err), input)
		require.ErrorContains(t, err, want, input)
	}

	defer gock.Off()
	suggestKey("600036").Reply(200).BodyString(cmbSuggest)
	stubQuality(t, func(context.Context, string) (*quality.Result, error) {
		return nil, fmt.Errorf("外国公司：%w", quality.ErrUnsupported)
	})
	_, err := QualityTool().Call(context.Background(), json.RawMessage(`{"code":"600036"}`))
	require.True(t, IsInputError(err))
	require.Contains(t, err.Error(), "外国公司")
}

func TestPeersBudget(t *testing.T) {
	budget, ok := peersBudget(context.Background())
	require.True(t, ok)
	require.Equal(t, qualityPeersTimeout, budget, "没有截止时间时用 20 秒")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	budget, ok = peersBudget(ctx)
	require.True(t, ok)
	require.Equal(t, qualityPeersTimeout, budget, "剩余时间充足时仍是 20 秒")

	ctx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	budget, ok = peersBudget(ctx)
	require.True(t, ok)
	require.LessOrEqual(t, budget, 8*time.Second, "本公司面板用掉 20 秒后，只用剩下的时间减去预留")
	require.Greater(t, budget, 7*time.Second)

	ctx, cancel = context.WithTimeout(context.Background(), 2500*time.Millisecond)
	defer cancel()
	_, ok = peersBudget(ctx)
	require.False(t, ok, "剩下不到 1 秒时不比较")
}

// TestQualityToolPeersNoTime 模拟冷缓存：本公司面板用掉了几乎全部时间，不再比较同行，仍然返回面板。
func TestQualityToolPeersNoTime(t *testing.T) {
	defer gock.Off()
	suggestKey("600036").Reply(200).BodyString(cmbSuggest)
	stubQuality(t, func(_ context.Context, exCode string) (*quality.Result, error) { return sampleQuality(exCode), nil })
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	result, err := QualityTool().Call(ctx, json.RawMessage(`{"code":"600036","peers":true}`))
	require.NoError(t, err, "stubQuality 的 loadQualityPeers 被调用时会失败")
	data := result.Data.(*qualityData)
	require.Nil(t, data.Peers)
	require.Contains(t, data.PeersNote, "来不及比较同行")
	require.Len(t, data.Years, 10)
}
