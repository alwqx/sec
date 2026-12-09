package eastmoney

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func buildHoldingsHTML(reportDate string, latestLayout bool, hasMore bool, rows [][4]string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `<div class='boxitem w790'><h4 class='t'><label class='left'>测试ETF</label><label class='right'>截止至：<font class='px12'>%s</font></label></h4>`, reportDate)
	if latestLayout {
		b.WriteString(`<table><thead><tr><th>序号</th><th>股票代码</th><th>股票名称</th><th>最新价</th><th>涨跌幅</th><th>相关资讯</th><th>占净值<br />比例</th><th>持股数</th><th>持仓市值</th></tr></thead><tbody>`)
		for _, r := range rows {
			fmt.Fprintf(&b, `<tr><td>%s</td><td>%s</td><td>%s</td><td></td><td></td><td>行情</td><td>%s</td><td>100</td><td>1000</td></tr>`, r[0], r[1], r[2], r[3])
		}
	} else {
		b.WriteString(`<table><thead><tr><th>序号</th><th>股票代码</th><th>股票名称</th><th>相关资讯</th><th>占净值<br />比例</th><th>持股数</th><th>持仓市值</th></tr></thead><tbody>`)
		for _, r := range rows {
			fmt.Fprintf(&b, `<tr><td>%s</td><td>%s</td><td>%s</td><td>行情</td><td>%s</td><td>100</td><td>1000</td></tr>`, r[0], r[1], r[2], r[3])
		}
	}
	b.WriteString(`</tbody></table>`)
	if hasMore {
		b.WriteString(`<a onclick='LoadMore(this,3,LoadStockPos)'>显示全部持仓明细>></a>`)
	}
	b.WriteString(`</div>`)
	return b.String()
}

func wrapAPIData(html string, years string, curYear int) string {
	return fmt.Sprintf(`var apidata={ content:"<div class='box'>%s</div>",arryear:[%s],curyear:%d};`, html, years, curYear)
}

func makeSampleRows(n int, weight string) [][4]string {
	rows := make([][4]string, 0, n)
	for i := 1; i <= n; i++ {
		rows = append(rows, [4]string{
			fmt.Sprintf("%d", i),
			fmt.Sprintf("60%04d", i),
			fmt.Sprintf("股票%d", i),
			weight,
		})
	}
	return rows
}

func TestGetFundHoldingsPreferH1FullOverQ3Top10(t *testing.T) {
	defer gock.Off()

	q3Top10 := buildHoldingsHTML("2026-09-30", true, true, makeSampleRows(10, "2.25%"))
	h1Top10 := buildHoldingsHTML("2026-06-30", false, true, makeSampleRows(10, "2.20%"))
	h1Full := buildHoldingsHTML("2026-06-30", false, false, makeSampleRows(15, "6.40%"))

	gock.New("https://fundf10.eastmoney.com").
		Get("/FundArchivesDatas.aspx").
		MatchHeader("Referer", "https://fundf10.eastmoney.com/").
		MatchParam("type", "jjcc").
		MatchParam("code", "510300").
		MatchParam("topline", "10").
		Reply(200).BodyString(wrapAPIData(q3Top10+h1Top10, "2026,2025", 2026))

	gock.New("https://fundf10.eastmoney.com").
		Get("/FundArchivesDatas.aspx").
		MatchHeader("Referer", "https://fundf10.eastmoney.com/").
		MatchParam("type", "jjcc").
		MatchParam("code", "510300").
		MatchParam("topline", "5000").
		MatchParam("year", "2026").
		MatchParam("month", "6").
		Reply(200).BodyString(wrapAPIData(q3Top10+h1Full, "2026,2025", 2026))

	report, err := GetFundHoldings(context.Background(), "510300")
	require.NoError(t, err)
	require.NotNil(t, report)
	require.Equal(t, "510300", report.Code)
	require.Equal(t, "2026-06-30", report.ReportDate)
	require.True(t, report.Full)
	require.Len(t, report.Holdings, 15)
	require.Equal(t, "600001", report.Holdings[0].Code)
	require.Equal(t, 6.40, report.Holdings[0].Weight)
	require.True(t, gock.IsDone())
}

func TestGetFundHoldingsQ1FallsBackToPriorAnnualFull(t *testing.T) {
	defer gock.Off()

	q1Top10 := buildHoldingsHTML("2026-03-31", true, true, makeSampleRows(10, "3.00%"))
	annualFull := buildHoldingsHTML("2025-12-31", true, false, makeSampleRows(12, "8.00%"))

	gock.New("https://fundf10.eastmoney.com").
		Get("/FundArchivesDatas.aspx").
		MatchParam("code", "512480").
		MatchParam("topline", "10").
		Reply(200).BodyString(wrapAPIData(q1Top10, "2026,2025", 2026))

	gock.New("https://fundf10.eastmoney.com").
		Get("/FundArchivesDatas.aspx").
		MatchParam("code", "512480").
		MatchParam("topline", "5000").
		MatchParam("year", "2025").
		MatchParam("month", "12").
		Reply(200).BodyString(wrapAPIData(annualFull, "2026,2025", 2026))

	report, err := GetFundHoldings(context.Background(), "512480")
	require.NoError(t, err)
	require.NotNil(t, report)
	require.Equal(t, "2025-12-31", report.ReportDate)
	require.True(t, report.Full)
	require.Len(t, report.Holdings, 12)
	require.True(t, gock.IsDone())
}

func TestGetFundHoldingsNewETFFallsBackToQ3Top10(t *testing.T) {
	defer gock.Off()

	// 新成立 ETF 只有一期三季报，没有半年报/年报：不应再发一次无效的 2026-06 请求，直接返回前十大并剔除带 * 行。
	rows := append(makeSampleRows(10, "5.10%"), [4]string{"11*", "609999", "补充股", "0.50%"})
	q3Top10 := buildHoldingsHTML("2026-09-30", true, true, rows)

	gock.New("https://fundf10.eastmoney.com").
		Get("/FundArchivesDatas.aspx").
		MatchParam("code", "519999").
		MatchParam("topline", "10").
		Reply(200).BodyString(wrapAPIData(q3Top10, "2026", 2026))

	report, err := GetFundHoldings(context.Background(), "519999")
	require.NoError(t, err)
	require.NotNil(t, report)
	require.Equal(t, "2026-09-30", report.ReportDate)
	require.False(t, report.Full)
	require.Len(t, report.Holdings, 10)
	require.True(t, gock.IsDone())
	// 确认当前年度页已存在且未包含目标日期时，hasFullCandidate 返回 false，不再触发无效 HTTP 请求。
	require.False(t, hasFullCandidate(holdingsPage{
		sections: []holdingsSection{{reportDate: "2026-09-30"}},
		years:    []int{2026},
		curYear:  2026,
	}, 2026, "2026-06-30"))
	require.True(t, hasFullCandidate(holdingsPage{
		sections: []holdingsSection{{reportDate: "2026-03-31"}},
		years:    []int{2026, 2025},
		curYear:  2026,
	}, 2025, "2025-12-31"))
}

func TestGetFundHoldingsQ2WindowStaysTop10(t *testing.T) {
	defer gock.Off()

	// 二季报窗口期（7-8月，尚未披露半年报全文）：06-30 仅有 10 行且无 hasMore、总权重 22.5%，必须标为 Full=false。
	q2Top10 := buildHoldingsHTML("2026-06-30", true, false, makeSampleRows(10, "2.25%"))
	gock.New("https://fundf10.eastmoney.com").
		Get("/FundArchivesDatas.aspx").
		MatchParam("code", "510300").
		MatchParam("topline", "10").
		Reply(200).BodyString(wrapAPIData(q2Top10, "2026,2025", 2026))

	report, err := GetFundHoldings(context.Background(), "510300")
	require.NoError(t, err)
	require.NotNil(t, report)
	require.Equal(t, "2026-06-30", report.ReportDate)
	require.False(t, report.Full, "未发布半年报全部持仓的窗口期前十大不能误标为 Full")
	require.Len(t, report.Holdings, 10)
	require.True(t, gock.IsDone())

	// 极少数仅持有 <= 10 只重仓股且总权重 >= 80%、无折叠按钮的半年报，仍视为全部持仓。
	concentratedH1 := buildHoldingsHTML("2026-06-30", true, false, makeSampleRows(8, "11.00%"))
	gock.New("https://fundf10.eastmoney.com").
		Get("/FundArchivesDatas.aspx").
		MatchParam("code", "519001").
		MatchParam("topline", "10").
		Reply(200).BodyString(wrapAPIData(concentratedH1, "2026", 2026))

	report, err = GetFundHoldings(context.Background(), "519001")
	require.NoError(t, err)
	require.NotNil(t, report)
	require.True(t, report.Full)
	require.Len(t, report.Holdings, 8)
	require.True(t, gock.IsDone())
}

func TestGetFundHoldingsLatestIsH1Full(t *testing.T) {
	defer gock.Off()

	h1Top10 := buildHoldingsHTML("2026-06-30", true, true, makeSampleRows(10, "5.00%"))
	h1Full := buildHoldingsHTML("2026-06-30", true, false, makeSampleRows(20, "4.80%"))

	gock.New("https://fundf10.eastmoney.com").
		Get("/FundArchivesDatas.aspx").
		MatchParam("code", "512800").
		MatchParam("topline", "10").
		Reply(200).BodyString(wrapAPIData(h1Top10, "2026", 2026))

	gock.New("https://fundf10.eastmoney.com").
		Get("/FundArchivesDatas.aspx").
		MatchParam("code", "512800").
		MatchParam("topline", "5000").
		MatchParam("year", "2026").
		MatchParam("month", "6").
		Reply(200).BodyString(wrapAPIData(h1Full, "2026", 2026))

	report, err := GetFundHoldings(context.Background(), "512800")
	require.NoError(t, err)
	require.NotNil(t, report)
	require.Equal(t, "2026-06-30", report.ReportDate)
	require.True(t, report.Full)
	require.Len(t, report.Holdings, 20)
	require.True(t, gock.IsDone())
}

func TestGetFundHoldingsEmptyAndPreviousYearFallback(t *testing.T) {
	defer gock.Off()

	// 债券/商品基金没有任何股票持仓。
	gock.New("https://fundf10.eastmoney.com").
		Get("/FundArchivesDatas.aspx").
		MatchParam("code", "511010").
		Reply(200).BodyString(`var apidata={ content:"",arryear:[],curyear:2026};`)

	report, err := GetFundHoldings(context.Background(), "511010")
	require.NoError(t, err)
	require.Nil(t, report)

	// 年初 curyear 尚无记录时，按 arryear[0] 回查上一年。
	annualFull := buildHoldingsHTML("2026-12-31", true, false, makeSampleRows(14, "7.00%"))
	gock.New("https://fundf10.eastmoney.com").
		Get("/FundArchivesDatas.aspx").
		MatchParam("code", "510300").
		MatchParam("year", "").
		Reply(200).BodyString(`var apidata={ content:"",arryear:[2026,2025],curyear:2027};`)
	gock.New("https://fundf10.eastmoney.com").
		Get("/FundArchivesDatas.aspx").
		MatchParam("code", "510300").
		MatchParam("year", "2026").
		Reply(200).BodyString(wrapAPIData(annualFull, "2026,2025", 2026))

	report, err = GetFundHoldings(context.Background(), "510300")
	require.NoError(t, err)
	require.NotNil(t, report)
	require.Equal(t, "2026-12-31", report.ReportDate)
	require.True(t, report.Full)
	require.Len(t, report.Holdings, 14)
	require.True(t, gock.IsDone())
}

func TestGetFundHoldingsError(t *testing.T) {
	defer gock.Off()
	gock.New("https://fundf10.eastmoney.com").
		Get("/FundArchivesDatas.aspx").
		Reply(404)
	_, err := GetFundHoldings(context.Background(), "510300")
	require.Error(t, err)
}
