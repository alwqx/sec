package sina

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

const futuresQuoteBody = `var hq_str_nf_SC0="上海原油连续,150000,717.600,719.700,677.300,698.200,698.200,698.500,698.200,694.900,745.200,1,5,24109.000,177041,沪,上海原油,2026-11-03,1,,,,,,,,,694.957,698.100,3";
var hq_str_hf_CL="98.456,,98.420,98.440,98.690,96.120,19:28:50,96.460,96.300,0,7,4,2026-11-03,纽约原油,0";
`

func TestParseCommodityQuotes(t *testing.T) {
	sc, _ := FindCommodity("SC")
	cl, _ := FindCommodity("cl")
	quotes, failed := parseCommodityQuotes(futuresQuoteBody, []Commodity{sc, cl})
	require.Empty(t, failed)
	require.Len(t, quotes, 2)

	require.Equal(t, "原油", quotes[0].Name)
	require.Equal(t, 698.2, quotes[0].Price)
	require.Equal(t, 717.6, quotes[0].Open)
	require.Equal(t, 677.3, quotes[0].Low)
	require.Equal(t, 745.2, *quotes[0].PrevSettle, "国内涨跌相对昨结算")
	require.InDelta(t, -47, *quotes[0].Change, 1e-9)
	require.Equal(t, "2026-11-03", quotes[0].Date)
	require.Equal(t, "15:00:00", quotes[0].Time)

	require.Equal(t, 98.456, quotes[1].Price)
	require.Equal(t, 96.3, quotes[1].Open)
	require.Equal(t, 98.69, quotes[1].High)
	require.Equal(t, 96.46, *quotes[1].PrevSettle)
	require.Equal(t, "19:28:50", quotes[1].Time)
	require.Equal(t, "美元/桶", quotes[1].Unit)

	// 个别品种缺行情或格式无效时，其余品种照常返回。
	hg, _ := FindCommodity("hg")
	quotes, failed = parseCommodityQuotes(futuresQuoteBody, []Commodity{sc, hg})
	require.Len(t, quotes, 1)
	require.Equal(t, []string{"COMEX 铜：新浪没有返回行情"}, failed)
	_, failed = parseCommodityQuotes(`var hq_str_nf_SC0="上海原油连续,150000";`, []Commodity{sc})
	require.Contains(t, failed[0], "字段不足")
}

func TestFindCommodity(t *testing.T) {
	item, err := FindCommodity(" Brent ")
	require.NoError(t, err)
	require.Equal(t, "布伦特原油", item.Name)

	au, err := FindCommodity("au")
	require.NoError(t, err)
	require.Equal(t, Commodity{"au", "沪金", "上海期货交易所", "元/克", true, "AU0"}, au)

	gc, err := FindCommodity("GC")
	require.NoError(t, err)
	require.Equal(t, Commodity{"gc", "COMEX 黄金", "纽约商品交易所", "美元/盎司", false, "GC"}, gc)

	xau, err := FindCommodity("xau")
	require.NoError(t, err)
	require.Equal(t, Commodity{"xau", "伦敦现货金", "伦敦金银市场协会", "美元/盎司", false, "XAU"}, xau)

	_, err = FindCommodity("unknown")
	require.ErrorContains(t, err, "不支持的品种 unknown")
	require.ErrorContains(t, err, "au（沪金）")
	require.ErrorContains(t, err, "gc（COMEX 黄金）")
	require.ErrorContains(t, err, "xau（伦敦现货金）")
	require.ErrorContains(t, err, "hg（COMEX 铜）")
}

// 国内用前一天的结算价算涨跌，国际没有结算价，用前一天的收盘价；无效行跳过，日期乱序也能排好。
func TestParseCommodityHistory(t *testing.T) {
	sc, _ := FindCommodity("sc")
	bars, err := parseCommodityHistory(sc, `/*<script>location.href='//sina.com';</script>*/
var t=([{"d":"2026-11-03","o":"717.600","h":"719.700","l":"677.300","c":"698.200","v":"177041","p":"24109","s":"694.900"},{"d":"2026-11-02","o":"750.900","h":"763.900","l":"719.400","c":"729.500","v":"156040","p":"26207","s":"745.200"},{"d":"2026-11-01","o":"0","h":"0","l":"0","c":"0","v":"0","p":"0","s":"0"}]);`)
	require.NoError(t, err)
	require.Len(t, bars, 2)
	require.Equal(t, "2026-11-02", bars[0].Date)
	require.Nil(t, bars[0].Change)
	require.Equal(t, 745.2, *bars[1].PrevClose)
	require.Equal(t, "settle", bars[1].Basis)
	require.InDelta(t, 698.2-745.2, *bars[1].Change, 1e-9)
	require.Equal(t, 694.9, *bars[1].Settle)

	cl, _ := FindCommodity("cl")
	bars, err = parseCommodityHistory(cl, `var t=([{"date":"2026-11-02","open":"102.770","high":"102.750","low":"95.150","close":"96.250","volume":"0","position":"0","s":"0.000","settlement":"0"},{"date":"2026-11-03","open":"96.250","high":"98.690","low":"96.120","close":"98.430","volume":"0","position":"0","s":"0.000","settlement":"0"}]);`)
	require.NoError(t, err)
	require.Nil(t, bars[1].Settle)
	require.Equal(t, 96.25, *bars[1].PrevClose, "国际用昨收")
	require.Equal(t, "close", bars[1].Basis)

	_, err = parseCommodityHistory(cl, `<html>`)
	require.ErrorContains(t, err, "格式无效")
}

func TestQueryCommodityHistoryRange(t *testing.T) {
	defer gock.Off()
	gock.New("https://stock2.finance.sina.com.cn").Get("/futures/api/jsonp.php/var.t=/InnerFuturesNewService.getDailyKLine").MatchParam("symbol", "CU0").
		Reply(200).BodyString(`var t=([{"d":"2026-10-30","o":"1","h":"1","l":"1","c":"100","v":"1","s":"100"},{"d":"2026-11-02","o":"1","h":"1","l":"1","c":"102","v":"1","s":"101"},{"d":"2026-11-03","o":"1","h":"1","l":"1","c":"99","v":"1","s":"100"}]);`)
	cu, _ := FindCommodity("cu")
	bars, err := QueryCommodityHistory(context.Background(), cu, "2026-11-02", "2026-11-03")
	require.NoError(t, err)
	require.Len(t, bars, 2)
	require.InDelta(t, 2, *bars[0].Change, 1e-9, "区间第一天的涨跌用区间之前的结算价")
	require.True(t, gock.IsDone())
}

// 国内品种前一天没有结算价时，涨跌相对收盘价，并用 Basis 标出。
func TestParseCommodityHistoryMissingSettle(t *testing.T) {
	cu, _ := FindCommodity("cu")
	bars, err := parseCommodityHistory(cu, `var t=([{"d":"2005-01-04","o":"1","h":"1","l":"1","c":"100","v":"1","s":"0"},{"d":"2005-01-05","o":"1","h":"1","l":"1","c":"103","v":"1","s":"101"},{"d":"2005-01-06","o":"1","h":"1","l":"1","c":"102","v":"1","s":"0"}]);`)
	require.NoError(t, err)
	require.Equal(t, "close", bars[1].Basis)
	require.InDelta(t, 3, *bars[1].Change, 1e-9)
	require.Equal(t, "settle", bars[2].Basis)
	require.InDelta(t, 1, *bars[2].Change, 1e-9)
}

func TestGoldCommodityQuotes(t *testing.T) {
	defer gock.Off()
	// hf_XAU 实测返回 14 个逗号分隔字段（fields[1] 非空，fields[7] 为昨收而非期货昨结算）。
	xauPayload := "4702.50,0.52,4702.10,4702.90,4718.30,4670.00,19:28:55,4678.20,4680.00,0,0,0,2026-12-11,伦敦金（现货黄金）"
	require.Len(t, strings.Split(xauPayload, ","), 14)

	body := `var hq_str_nf_AU0="黄金连续,150000,1048.500,1055.200,1040.100,1052.800,1052.600,1052.800,1052.800,1049.600,1045.000,10,8,215000.000,185000,沪,黄金,2026-12-11,1";
var hq_str_hf_GC="4725.600,,4725.100,4725.800,4740.000,4688.200,19:28:50,4698.400,4701.000,0,12,9,2026-12-11,COMEX黄金,0";
var hq_str_hf_XAU="` + xauPayload + `";
`
	gock.New("https://hq.sinajs.cn").Get("/list=nf_AU0,hf_GC,hf_XAU").Reply(200).BodyString(body)

	au, err := FindCommodity("au")
	require.NoError(t, err)
	gc, err := FindCommodity("gc")
	require.NoError(t, err)
	xau, err := FindCommodity("xau")
	require.NoError(t, err)

	quotes, failed, err := QueryCommodities(context.Background(), []Commodity{au, gc, xau})
	require.NoError(t, err)
	require.Empty(t, failed)
	require.Len(t, quotes, 3)

	require.Equal(t, "au", quotes[0].ID)
	require.Equal(t, "沪金", quotes[0].Name)
	require.Equal(t, "元/克", quotes[0].Unit)
	require.Equal(t, 1052.8, quotes[0].Price)
	require.Equal(t, 1045.0, *quotes[0].PrevSettle)
	require.InDelta(t, 7.8, *quotes[0].Change, 1e-9)
	require.Equal(t, "2026-12-11", quotes[0].Date)
	require.Equal(t, "15:00:00", quotes[0].Time)

	require.Equal(t, "gc", quotes[1].ID)
	require.Equal(t, "COMEX 黄金", quotes[1].Name)
	require.Equal(t, "美元/盎司", quotes[1].Unit)
	require.Equal(t, 4725.6, quotes[1].Price)
	require.Equal(t, 4698.4, *quotes[1].PrevSettle)
	require.InDelta(t, 27.2, *quotes[1].Change, 1e-9)
	require.Equal(t, "19:28:50", quotes[1].Time)

	require.Equal(t, "xau", quotes[2].ID)
	require.Equal(t, "伦敦现货金", quotes[2].Name)
	require.Equal(t, "伦敦金银市场协会", quotes[2].Exchange)
	require.Equal(t, "美元/盎司", quotes[2].Unit)
	require.Equal(t, 4702.5, quotes[2].Price)
	require.Equal(t, 4680.0, quotes[2].Open)
	require.Equal(t, 4718.3, quotes[2].High)
	require.Equal(t, 4670.0, quotes[2].Low)
	require.Equal(t, 4678.2, *quotes[2].PrevSettle, "伦敦现货金取昨收作为基准")
	require.InDelta(t, 24.3, *quotes[2].Change, 1e-9)
	require.Equal(t, "2026-12-11", quotes[2].Date)
	require.Equal(t, "19:28:55", quotes[2].Time)
	require.True(t, gock.IsDone())
}

func TestGoldCommodityHistory(t *testing.T) {
	defer gock.Off()

	gock.New("https://stock2.finance.sina.com.cn").Get("/futures/api/jsonp.php/var.t=/InnerFuturesNewService.getDailyKLine").MatchParam("symbol", "AU0").
		Reply(200).BodyString(`var t=([{"d":"2026-12-10","o":"1040.000","h":"1048.000","l":"1035.000","c":"1044.200","v":"150000","p":"210000","s":"1045.000"},{"d":"2026-12-11","o":"1048.500","h":"1055.200","l":"1040.100","c":"1052.800","v":"185000","p":"215000","s":"1049.600"}]);`)
	au, _ := FindCommodity("au")
	bars, err := QueryCommodityHistory(context.Background(), au, "2026-12-11", "2026-12-11")
	require.NoError(t, err)
	require.Len(t, bars, 1)
	require.Equal(t, "settle", bars[0].Basis)
	require.Equal(t, 1045.0, *bars[0].PrevClose)
	require.Equal(t, 1049.6, *bars[0].Settle)
	require.InDelta(t, 1052.8-1045.0, *bars[0].Change, 1e-9)

	gock.New("https://stock2.finance.sina.com.cn").Get("/futures/api/jsonp.php/var.t=/GlobalFuturesService.getGlobalFuturesDailyKLine").MatchParam("symbol", "GC").
		Reply(200).BodyString(`var t=([{"date":"2026-12-10","open":"4680.000","high":"4705.000","low":"4660.000","close":"4698.400","volume":"0","position":"0","s":"0.000","settlement":"0"},{"date":"2026-12-11","open":"4701.000","high":"4740.000","low":"4688.200","close":"4725.600","volume":"0","position":"0","s":"0.000","settlement":"0"}]);`)
	gc, _ := FindCommodity("gc")
	bars, err = QueryCommodityHistory(context.Background(), gc, "2026-12-11", "2026-12-11")
	require.NoError(t, err)
	require.Len(t, bars, 1)
	require.Nil(t, bars[0].Settle)
	require.Equal(t, "close", bars[0].Basis)
	require.Equal(t, 4698.4, *bars[0].PrevClose)
	require.InDelta(t, 4725.6-4698.4, *bars[0].Change, 1e-9)

	// hf_XAU 日线不含 settlement 字段，现有解析器兼容。
	gock.New("https://stock2.finance.sina.com.cn").Get("/futures/api/jsonp.php/var.t=/GlobalFuturesService.getGlobalFuturesDailyKLine").MatchParam("symbol", "XAU").
		Reply(200).BodyString(`var t=([{"date":"2026-12-10","open":"4650.00","high":"4690.00","low":"4640.00","close":"4678.20","volume":"0","position":"0","s":"0.000"},{"date":"2026-12-11","open":"4680.00","high":"4718.30","low":"4670.00","close":"4702.50","volume":"0","position":"0","s":"0.000"}]);`)
	xau, _ := FindCommodity("xau")
	bars, err = QueryCommodityHistoryAll(context.Background(), xau)
	require.NoError(t, err)
	require.Len(t, bars, 2)
	require.Nil(t, bars[0].Change)
	require.Nil(t, bars[1].Settle)
	require.Equal(t, "close", bars[1].Basis)
	require.Equal(t, 4678.2, *bars[1].PrevClose)
	require.InDelta(t, 4702.5-4678.2, *bars[1].Change, 1e-9)
	require.True(t, gock.IsDone())
}

func TestNewCommodity(t *testing.T) {
	defer gock.Off()

	ag, err := NewCommodity(" AG ", " 沪银 ", " 上海期货交易所 ", " 元/千克 ", true, " ag0 ")
	require.NoError(t, err)
	require.Equal(t, Commodity{"ag", "沪银", "上海期货交易所", "元/千克", true, "AG0"}, ag)

	// 保持 symbol 未导出，JSON 序列化结构不变。
	raw, err := json.Marshal(ag)
	require.NoError(t, err)
	var fields map[string]any
	require.NoError(t, json.Unmarshal(raw, &fields))
	require.Equal(t, map[string]any{
		"id":       "ag",
		"name":     "沪银",
		"exchange": "上海期货交易所",
		"unit":     "元/千克",
		"domestic": true,
	}, fields)

	// 自定义品种可直接复用实时行情与历史日线接口。
	gock.New("https://hq.sinajs.cn").Get("/list=nf_AG0").
		Reply(200).BodyString(`var hq_str_nf_AG0="白银连续,150000,8100.000,8200.000,8050.000,8150.000,8149.000,8150.000,8150.000,8120.000,8080.000,5,3,100000.000,90000,沪,白银,2026-12-11,1";`)
	quotes, failed, err := QueryCommodities(context.Background(), []Commodity{ag})
	require.NoError(t, err)
	require.Empty(t, failed)
	require.Len(t, quotes, 1)
	require.Equal(t, 8150.0, quotes[0].Price)

	si, err := NewCommodity("si", "COMEX 白银", "纽约商品交易所", "美元/盎司", false, "si")
	require.NoError(t, err)
	gock.New("https://stock2.finance.sina.com.cn").Get("/futures/api/jsonp.php/var.t=/GlobalFuturesService.getGlobalFuturesDailyKLine").MatchParam("symbol", "SI").
		Reply(200).BodyString(`var t=([{"date":"2026-12-10","open":"31.0","high":"31.5","low":"30.8","close":"31.2","volume":"0"},{"date":"2026-12-11","open":"31.2","high":"32.0","low":"31.1","close":"31.8","volume":"0"}]);`)
	bars, err := QueryCommodityHistoryAll(context.Background(), si)
	require.NoError(t, err)
	require.Len(t, bars, 2)
	require.InDelta(t, 0.6, *bars[1].Change, 1e-9)
	require.True(t, gock.IsDone())

	// 非法参数校验。
	for _, tc := range []struct {
		name   string
		id     string
		title  string
		symbol string
		want   string
	}{
		{"空代码", "  ", "沪银", "AG0", "品种代码不能为空"},
		{"空名称", "ag", "  ", "AG0", "品种名称不能为空"},
		{"空新浪代码", "ag", "沪银", " ", "新浪期货代码不能为空"},
		{"含下划线", "ag", "沪银", "nf_AG0", "仅允许字母和数字"},
		{"含查询字符", "gc", "黄金", "GC&foo=1", "仅允许字母和数字"},
		{"含路径斜杠", "gc", "黄金", "GC/1", "仅允许字母和数字"},
		{"含中文", "au", "沪金", "沪金0", "仅允许字母和数字"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewCommodity(tc.id, tc.title, "交易所", "元", true, tc.symbol)
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestCommodityEmptySymbolGuard(t *testing.T) {
	defer gock.Off()

	quotes, failed, err := QueryCommodities(context.Background(), nil)
	require.NoError(t, err)
	require.Empty(t, quotes)
	require.Empty(t, failed)

	_, _, err = QueryCommodities(context.Background(), []Commodity{{}})
	require.ErrorContains(t, err, "缺少有效的新浪代码")

	_, _, err = QueryCommodities(context.Background(), []Commodity{{ID: "custom", Name: "自定义黄金"}})
	require.ErrorContains(t, err, "自定义黄金 缺少有效的新浪代码")

	_, err = QueryCommodityHistoryAll(context.Background(), Commodity{})
	require.ErrorContains(t, err, "缺少有效的新浪代码")

	_, err = QueryCommodityHistory(context.Background(), Commodity{ID: "custom", Name: "自定义黄金"}, "2026-12-01", "2026-12-11")
	require.ErrorContains(t, err, "自定义黄金 缺少有效的新浪代码")
}
