package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/types"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func TestPrintHKDividends(t *testing.T) {
	usd, hkd, cash := 0.1, 0.784812, 5.3
	var out bytes.Buffer
	printHKDividends(&out, []*eastmoney.HKDividend{
		{NoticeDate: "2026-10-14", FiscalYear: "2026", Type: "三季度分配", Currency: "USD", Amount: &usd, HKDAmount: &hkd, HKDEstimated: true, Scrip: true, ExDate: "2026-11-05", PayDate: "2026-12-17"},
		{NoticeDate: "2026-03-18", FiscalYear: "2025", Type: "年度分配", Currency: "HKD", Amount: &cash, HKDAmount: &cash, ExDate: "2026-05-15"},
		{NoticeDate: "2022-11-16", FiscalYear: "2022", Type: "特别分配", Plan: "特殊说明:每10股分派1股美团B类普通股股份"},
	})
	text := out.String()
	require.Contains(t, text, "USD 0.1（可选以股代息）")
	require.Contains(t, text, "≈0.784812", "折算的港币金额加 ≈")
	require.Contains(t, text, "HKD 5.3")
	require.Contains(t, text, "每10股分派1股美团", "非现金分配列出方案原文")

	out.Reset()
	printHKDividends(&out, nil)
	require.Contains(t, out.String(), "没有这只港股的分配记录")
}

func TestHKDividendsJSON(t *testing.T) {
	original := queryHKDividends
	t.Cleanup(func() { queryHKDividends = original })
	queryHKDividends = func(ctx context.Context, code string) ([]*eastmoney.HKDividend, error) { return nil, nil }
	dividends, err := hkDividends(context.Background(), "02800")
	require.NoError(t, err)
	body, err := json.Marshal(infoRow{Dividends: dividends})
	require.NoError(t, err)
	var data map[string]any
	require.NoError(t, json.Unmarshal(body, &data))
	require.Equal(t, []any{}, data["dividends"], "港股查了但没有分配也是空数组")
}

// printInfoJSON 对港股代码要走东方财富港股分红，不能回退到只支持 A 股的新浪分红页。
func TestPrintInfoJSONHKDividends(t *testing.T) {
	original := queryHKDividends
	t.Cleanup(func() { queryHKDividends = original })
	var got string
	amount := 5.3
	queryHKDividends = func(ctx context.Context, code string) ([]*eastmoney.HKDividend, error) {
		got = code
		return []*eastmoney.HKDividend{{NoticeDate: "2026-03-18", FiscalYear: "2025", Type: "年度分配", Currency: "HKD", Amount: &amount, HKDAmount: &amount}}, nil
	}
	// Intercept 拦截全部请求，没有 mock 的请求记为未匹配；不调用 EnableNetworking，否则会打开后面测试的真实网络。
	defer gock.Off()
	gock.CleanUnmatchedRequest()
	gock.Intercept()

	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	var out bytes.Buffer
	cmd.SetOut(&out)
	require.NoError(t, printInfoJSON(cmd, "HK00700", &sina.CorpProfile{Name: "腾讯控股有限公司"}, &types.InfoOptions{Code: "00700", ExCode: "HK00700", Dividend: true}, nil, "", nil))
	require.Equal(t, "00700", got)
	require.False(t, gock.HasUnmatchedRequest(), "不请求新浪 A 股分红页")
	var data struct {
		Dividends []eastmoney.HKDividend `json:"dividends"`
	}
	require.NoError(t, json.Unmarshal(out.Bytes(), &data))
	require.Len(t, data.Dividends, 1)
	require.Equal(t, "HKD", data.Dividends[0].Currency)
	require.InDelta(t, 5.3, *data.Dividends[0].Amount, 1e-9)
}
