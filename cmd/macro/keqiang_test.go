package macro

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/alwqx/sec/keqiang"
	"github.com/alwqx/sec/provider/macrodata"
	"github.com/alwqx/sec/provider/pbc"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

// stubKeqiang 用固定分项数据替换网络取数，并记录命令传入的窗口与口径。
func stubKeqiang(t *testing.T) *[]string {
	t.Helper()
	v := func(x float64) *float64 { return &x }
	calls := []string{}
	original := keqiangFetch
	t.Cleanup(func() { keqiangFetch = original })
	keqiangFetch = func(_ context.Context, _ *cobra.Command, begin, end, proxy string) (*keqiangInputs, error) {
		calls = append(calls, begin+"-"+end+":"+proxy)
		power := v(1.6)
		if proxy == keqiang.PowerGeneration {
			power = v(2.4)
		}
		loan := func(period string, h, e float64) pbc.LoanObservation {
			return pbc.LoanObservation{Period: period, Components: []pbc.LoanComponent{{Key: "households-long", Balance: v(h)}, {Key: "enterprises-long", Balance: v(e)}}}
		}
		return &keqiangInputs{
			rail:  []keqiang.Point{{Period: "202601", Note: "1 月未单独发布，并入 2 月累计"}, {Period: "202610", YoY: v(3.1)}},
			power: []keqiang.Point{{Period: "202610", YoY: power}},
			loans: []pbc.LoanObservation{loan("202501", 1, 1), loan("202510", 400, 600), loan("202601", 1, 1), loan("202610", 412, 650)},
		}, nil
	}
	return &calls
}

func runMacro(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	root := NewMacroCLI()
	root.SetOut(&out)
	root.SetErr(&bytes.Buffer{})
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), err
}

func TestKeqiangCLITable(t *testing.T) {
	calls := stubKeqiang(t)
	text, err := runMacro(t, "cn", "keqiang", "--begin", "202610", "--end", "202610", "--no-cache")
	require.NoError(t, err)
	require.Equal(t, []string{"202610-202610:consumption"}, *calls)
	require.Contains(t, text, "克强指数（%）")
	require.Contains(t, text, "全社会用电量同比（%）")
	require.Contains(t, text, "3.97")
	require.Contains(t, text, "6.20")
	require.Contains(t, text, "不是官方定义")
	require.Contains(t, text, "中长期贷款同比 × 40% + 全社会用电量同比 × 25% + 铁路货运量同比 × 35%")
}

func TestKeqiangCLIMissingMonthAndProxy(t *testing.T) {
	calls := stubKeqiang(t)
	text, err := runMacro(t, "cn", "keqiang", "--begin", "202601", "--end", "202601", "--power-proxy", "generation", "--json")
	require.NoError(t, err)
	require.Equal(t, []string{"202601-202601:generation"}, *calls)
	var result keqiang.Result
	require.NoError(t, json.Unmarshal([]byte(text), &result))
	require.Equal(t, "发电量", result.PowerTitle)
	require.Equal(t, "market_convention", result.WeightsBasis)
	require.Len(t, result.Observations, 1)
	require.Nil(t, result.Observations[0].Index)
	require.Equal(t, "发电量、铁路货运量同比缺失，合成值为空", result.Observations[0].Note)
	require.Equal(t, 0.0, *result.Observations[0].Loans.YoY)
}

func TestKeqiangCLIStandardJSONAndExport(t *testing.T) {
	stubKeqiang(t)
	text, err := runMacro(t, "cn", "keqiang", "--begin", "202610", "--end", "202610", "--standard-json")
	require.NoError(t, err)
	var dataset macrodata.Dataset
	require.NoError(t, json.Unmarshal([]byte(text), &dataset))
	require.Len(t, dataset.Series, 4)
	require.Equal(t, "cn.keqiang.index_percent", dataset.Series[3].ID)

	raw, err := Export(context.Background(), ExportQuery{Region: "cn", Command: "keqiang", Begin: "202610", End: "202610", Options: map[string]string{"power-proxy": "generation"}})
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &dataset))
	require.Equal(t, "cn.keqiang.power-generation_yoy_percent", dataset.Series[1].ID)

	_, err = Export(context.Background(), ExportQuery{Region: "cn", Command: "keqiang", Options: map[string]string{"power-proxy": "coal"}})
	require.ErrorIs(t, err, ErrInvalidQuery)
}

func TestKeqiangCLIValidation(t *testing.T) {
	calls := stubKeqiang(t)
	_, err := runMacro(t, "cn", "keqiang", "--begin", "202006", "--end", "202106")
	require.ErrorContains(t, err, "最早可查询 202101")
	_, err = runMacro(t, "cn", "keqiang", "--begin", "202601", "--end", "202601", "--power-proxy", "coal")
	require.ErrorContains(t, err, "无效的用电量口径")
	require.Empty(t, *calls)
}

func TestKeqiangDefaultWindow(t *testing.T) {
	command := newKeqiangCLI()
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	begin, end, err := keqiangMonths(command, now)
	require.NoError(t, err)
	require.Equal(t, keqiang.EarliestMonth, begin)
	require.Equal(t, "202611", end)
	// 北京时间已到 1 月 1 日，上个月是 12 月。
	begin, end, err = keqiangMonths(command, time.Date(2026, 12, 31, 17, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.Equal(t, "202101", begin)
	require.Equal(t, "202612", end)
}

func TestKeqiangFetchReadsLoanBalancesWithoutFinancialReports(t *testing.T) {
	defer gock.Off()
	mockStandardVolume(t, "rail-freight")
	mockStandardVolume(t, "power-generation")

	loans2025, err := os.ReadFile("../../provider/pbc/testdata/deposits-2025.html")
	require.NoError(t, err)
	loans2026, err := os.ReadFile("../../provider/pbc/testdata/loans-2026.html")
	require.NoError(t, err)

	gock.New("https://www.pbc.gov.cn").Get("/diaochatongjisi/116219/116319/index.html").Reply(200).
		BodyString(`<a href="/y2025.html">2025年统计数据</a><a href="/y2026.html">2026年统计数据</a>`)
	gock.New("https://www.pbc.gov.cn").Get("/y2025.html").Reply(200).
		BodyString(`<a href="/c2025.html">金融机构信贷收支统计</a>`)
	gock.New("https://www.pbc.gov.cn").Get("/c2025.html").Reply(200).
		BodyString(`<table><tr><td>金融机构人民币信贷收支表</td><td><a href="/loans2025.htm">htm</a></td></tr></table>`)
	gock.New("https://www.pbc.gov.cn").Get("/loans2025.htm").Reply(200).Body(bytes.NewReader(loans2025))
	gock.New("https://www.pbc.gov.cn").Get("/y2026.html").Reply(200).
		BodyString(`<a href="/c2026.html">金融机构信贷收支统计</a>`)
	gock.New("https://www.pbc.gov.cn").Get("/c2026.html").Reply(200).
		BodyString(`<table><tr><td>金融机构人民币信贷收支表</td><td><a href="/loans2026.htm">htm</a></td></tr></table>`)
	gock.New("https://www.pbc.gov.cn").Get("/loans2026.htm").Reply(200).Body(bytes.NewReader(loans2026))

	text, err := runMacro(t, "cn", "keqiang", "--begin", "202603", "--end", "202603", "--power-proxy", "generation", "--standard-json", "--no-cache")
	require.NoError(t, err)
	requirePublicationJSON(t, []byte(text))
	var dataset macrodata.Dataset
	require.NoError(t, json.Unmarshal([]byte(text), &dataset))
	require.Len(t, dataset.Observations, 4)
	require.NotNil(t, dataset.Observations[3].Value)
	require.True(t, gock.IsDone())
}
