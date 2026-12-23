package simulate

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

var base = []string{"600036", "--date", "2026-06-30", "--shares", "1000", "--end", "2026-07-02", "--commission", "0", "--min-commission", "0"}

func TestSimulateTaxCNTable(t *testing.T) {
	defer gock.Off()
	mockUpstream()
	out, err := execute(t, append(base, "--tax", "CN")...)
	require.NoError(t, err)
	// 2026-07-01 每股派 1 元，按 2026-07-02 卖出持有 1 个月以内，20%。
	for _, want := range []string{
		"按 A 股差别化红利税扣税（假设 2026-07-02 卖出）",
		"累计分红（税前）", "1000.00",
		"累计分红（税后）", "800.00",
		"红利税", "200.00",
		"总收益 = 累计分红（税前） + 持仓市值变化 − 费用 − 红利税",
		"税制: A 股差别化红利税：按 2026-07-02 全部卖出",
		"税额", "红利税：持有 1 个月以内 20%",
		"红利税按所选税制估算",
	} {
		require.Contains(t, out, want)
	}
	require.NotContains(t, out, "没有扣红利税")
	require.NotContains(t, out, "总资产 ·", "没有 --chart 不画图")
}

func TestSimulateTaxFixedJSON(t *testing.T) {
	defer gock.Off()
	mockUpstream()
	out, err := execute(t, append(base, "--tax", "0.1", "--json")...)
	require.NoError(t, err)
	var data struct {
		Result struct {
			Options struct {
				Tax string `json:"tax"`
			} `json:"options"`
			Summary struct {
				Tax               string   `json:"tax"`
				Dividends         float64  `json:"dividends"`
				DividendsAfterTax *float64 `json:"dividends_after_tax"`
				TaxPaid           *float64 `json:"tax_paid"`
				TaxNote           string   `json:"tax_note"`
			} `json:"summary"`
			Ledger []map[string]any `json:"ledger"`
			Years  []map[string]any `json:"years"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &data), out)
	s := data.Result.Summary
	require.Equal(t, "0.1", data.Result.Options.Tax)
	require.Equal(t, "0.1", s.Tax)
	require.Equal(t, 1000.0, s.Dividends)
	require.Equal(t, 900.0, *s.DividendsAfterTax)
	require.Equal(t, 100.0, *s.TaxPaid)
	require.Contains(t, s.TaxNote, "固定税率 10%")
	require.Equal(t, 100.0, data.Result.Ledger[1]["tax"])
	require.NotContains(t, data.Result.Ledger[0], "tax", "买入没有税额字段")
	require.Equal(t, 100.0, data.Result.Years[0]["tax"])
}

func TestSimulateTaxInvalid(t *testing.T) {
	// 和 TestOptionsErrorsBeforeNetwork 一样拦截全部请求，不调用 EnableNetworking。
	defer gock.OffAll()
	gock.CleanUnmatchedRequest()
	gock.Intercept()
	gock.DisableNetworking()
	_, err := execute(t, append(base, "--tax", "hk")...)
	require.ErrorContains(t, err, "--tax: 红利税只能是 none、cn")
	require.False(t, gock.HasUnmatchedRequest(), "参数错误不联网")
}

func TestSimulateChart(t *testing.T) {
	t.Setenv("COLUMNS", "100")
	defer gock.Off()
	mockUpstream()
	out, err := execute(t, append(base, "--chart")...)
	require.NoError(t, err)
	require.Contains(t, out, "总资产 · 不复权+分红送转")
	require.Contains(t, out, "累计分红 1000")
	// 图在汇总之后、年度明细之前。
	require.Less(t, strings.Index(out, "总资产 ·"), strings.Index(out, "【年度明细】"))
	require.Less(t, strings.Index(out, "总收益 ="), strings.Index(out, "总资产 ·"))

	defer gock.Off()
	mockUpstream()
	out, err = execute(t, append(base, "--chart", "--tax", "cn")...)
	require.NoError(t, err)
	require.Contains(t, out, "累计分红（税后） 800")
}

func TestSimulateChartNarrow(t *testing.T) {
	t.Setenv("COLUMNS", "40")
	defer gock.Off()
	mockUpstream()
	out, err := execute(t, append(base, "--chart")...)
	require.NoError(t, err, "宽度不够不报错")
	require.Contains(t, out, "终端宽度 40 列，画总资产曲线至少需要 60 列，已跳过")
	require.NotContains(t, out, "总资产 ·")
	require.Contains(t, out, "【事件流水】")
}

func TestSimulateChartIgnoredWithJSON(t *testing.T) {
	defer gock.Off()
	mockUpstream()
	out, err := execute(t, append(base, "--chart", "--json")...)
	require.NoError(t, err)
	require.True(t, json.Valid([]byte(out)), "--json 时不画图，输出仍是合法 JSON")
}
