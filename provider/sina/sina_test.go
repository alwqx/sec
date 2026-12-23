package sina

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/alwqx/sec/types"
	"github.com/alwqx/sec/utils"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/encoding/simplifiedchinese"
	"gopkg.in/h2non/gock.v1"
)

func TestParseBasicSecuritys(t *testing.T) {
	body := `var suggestvalue="龙芯中科,11,688047,sh688047,龙芯中科,,龙芯中科,99,1,,,;绿叶制药,31,02186,02186,绿叶制药,,绿叶制药,99,1,ESG,,";`
	res := parseBasicSecurity(body)
	require.Equal(t, 2, len(res))
	require.Equal(t, "龙芯中科", res[0].Name)
	require.Equal(t, "SH688047", res[0].ExCode)
	require.Equal(t, "sh", res[0].ExChange)
	require.Equal(t, types.SecurityTypeStock, res[0].SecurityType)

	require.Equal(t, "绿叶制药", res[1].Name)
	require.Equal(t, "HK02186", res[1].ExCode)
	require.Equal(t, "hk", res[1].ExChange)
	require.Equal(t, types.SecurityTypeStock, res[1].SecurityType)

	// 证券
	body2 := `var suggestvalue="汇泉兴至未来一年持有混合C,21,014826,of014826,汇泉兴至未来一年持有混合C,,汇泉兴至未来一年持有混合C,99,1,,,";`
	res = parseBasicSecurity(body2)
	require.Len(t, res, 1)
	require.Equal(t, types.SecurityTypeFund, res[0].SecurityType)

	// 沪深北指数、港股指数（类型 33）和美股点号前缀指数均标为 index；同数字深市个股仍为 stock。
	indexBody := `var suggestvalue="` +
		`上证指数,11,000001,sh000001,上证指数,,上证指数,99,1,,,,;` +
		`平安银行,11,000001,sz000001,平安银行,,平安银行,99,1,ESG,,,;` +
		`深证成指,11,399001,sz399001,深证成指,,深证成指,99,1,,,,;` +
		`北证50,11,899050,bj899050,北证50,,北证50,99,1,,,,;` +
		`HSI,33,hsi,hsi,恒生指数,,恒生指数,99,1,,,,;` +
		`道琼斯,41,.dji,.dji,道琼斯,,道琼斯,99,1,,,,;` +
		`标普500,41,.inx,.inx,标普500指数,,标普500指数,99,1,,,,;` +
		`纳斯达克,41,.ixic,.ixic,纳斯达克,,纳斯达克,99,1,,,,";`
	res = parseBasicSecurity(indexBody)
	require.Equal(t, []*BasicSecurity{
		{Name: "上证指数", Code: "000001", ExCode: "SH000001", ExChange: "sh", SecurityType: types.SecurityTypeIndex},
		{Name: "平安银行", Code: "000001", ExCode: "SZ000001", ExChange: "sz", SecurityType: types.SecurityTypeStock},
		{Name: "深证成指", Code: "399001", ExCode: "SZ399001", ExChange: "sz", SecurityType: types.SecurityTypeIndex},
		{Name: "北证50", Code: "899050", ExCode: "BJ899050", ExChange: "bj", SecurityType: types.SecurityTypeIndex},
		{Name: "恒生指数", Code: "hsi", ExCode: "HKHSI", ExChange: types.ExChangeHKex, SecurityType: types.SecurityTypeIndex},
		{Name: "道琼斯", Code: ".dji", ExCode: "$.DJI", ExChange: types.ExChangeNasdaq, SecurityType: types.SecurityTypeIndex},
		{Name: "标普500指数", Code: ".inx", ExCode: "$.INX", ExChange: types.ExChangeNasdaq, SecurityType: types.SecurityTypeIndex},
		{Name: "纳斯达克", Code: ".ixic", ExCode: "$.IXIC", ExChange: types.ExChangeNasdaq, SecurityType: types.SecurityTypeIndex},
	}, res)
}

// 搜索只依赖前 9 列；新浪会增减后面的可选字段，不能按固定总列数丢掉有效证券。
func TestParseBasicSecurityOptionalFields(t *testing.T) {
	base := "龙芯中科,11,688047,sh688047,龙芯中科,,龙芯中科,99,1"
	for _, tail := range []string{"", ",ESG,,", ",ESG,,,", ",ESG,,,new-field,another-field"} {
		t.Run(fmt.Sprintf("%d_columns", len(strings.Split(base+tail, ","))), func(t *testing.T) {
			res := parseBasicSecurity(`var suggestvalue="` + base + tail + `";`)
			require.Len(t, res, 1)
			require.Equal(t, "龙芯中科", res[0].Name)
			require.Equal(t, "688047", res[0].Code)
			require.Equal(t, "SH688047", res[0].ExCode)
			require.Equal(t, types.SecurityTypeStock, res[0].SecurityType)
		})
	}

	res := parseBasicSecurity(`var suggestvalue="too,short;龙芯中科,11,688047,sh688047,龙芯中科,,龙芯中科,99;已退市,11,688047,sh688047,已退市,,已退市,99,0,ESG,,,;` + base + `,ESG,,,";`)
	require.Len(t, res, 1, "仍跳过缺少必需字段和非在市的记录")
	require.Equal(t, "SH688047", res[0].ExCode)
}

func TestSearchExpandedFields(t *testing.T) {
	defer gock.Off()
	searchURL().Reply(200).BodyString(`var suggestvalue="龙芯中科,11,688047,sh688047,龙芯中科,,龙芯中科,99,1,ESG,,,;万讯自控,11,300112,sz300112,万讯自控,,万讯自控,99,1,,,,;绿叶制药,31,02186,02186,绿叶制药,,绿叶制药,99,1,ESG,,,;龙鑫智能,11,920117,bj920117,龙鑫智能,,龙鑫智能,99,1,,,,;AAPL,41,aapl,aapl,苹果,,苹果,99,1,ESG,,,";`)
	res, err := Search(context.Background(), "lxzk")
	require.NoError(t, err)
	require.Len(t, res, 5)
	for i, code := range []string{"SH688047", "SZ300112", "HK02186", "BJ920117", "$AAPL"} {
		require.Equal(t, code, res[i].ExCode)
	}
	require.True(t, gock.IsDone())
}

func TestProfile(t *testing.T) {
	t.Skip("just test for dev/debug")
	ctx := context.TODO()
	// Profile("688047")
	quote, part, err := Info(ctx, "SH688047")
	require.Nil(t, err)
	require.NotNil(t, quote)
	require.NotNil(t, part)
}

func TestParseSinaInfoQuote(t *testing.T) {
	// 0. A 股
	exCode := "SH688047"
	body := `"龙芯中科,106.000,99.680,119.620,119.620,104.500,119.620,0.000,8256723,938310086.000,25600,119.620,7255,119.610,3033,119.600,1767,119.570,6300,119.550,0,0.000,0,0.000,0,0.000,0,0.000,0,0.000,2024-09-30,15:00:01,00,"`
	quote, err := parseSecQuote(exCode, body)
	require.Nil(t, err)
	require.NotNil(t, quote)
	require.Equal(t, "2024-09-30", quote.TradeDate)
	require.EqualValues(t, "15:00:01", quote.Time)
	require.Equal(t, "", quote.Code)
	require.Equal(t, "龙芯中科", quote.Name)
	require.EqualValues(t, 119.62, quote.Current)
	require.EqualValues(t, 106.00, quote.Open)
	require.EqualValues(t, 99.68, quote.YClose)
	require.EqualValues(t, 119.62, quote.High)
	require.EqualValues(t, 104.5, quote.Low)
	require.EqualValues(t, 8256723, quote.TurnOver)
	require.EqualValues(t, 938310086.000, quote.Volume)

	// 1. H 股
	exCode1 := "HK00700"
	body1 := `"TENCENT,腾讯控股,508.500,510.000,514.500,507.000,512.000,2.000,0.392,512.00000,512.50000,7662280393,14986877,0.000,0.000,542.266,345.980,2025/05/27,16:08"`
	quote1, err := parseSecQuote(exCode1, body1)
	require.Nil(t, err)
	require.NotNil(t, quote1)
	require.Equal(t, "2025-05-27", quote1.TradeDate)
	require.EqualValues(t, "16:08", quote1.Time)
	require.Equal(t, "", quote1.Code)
	require.Equal(t, "腾讯控股", quote1.Name)
	require.EqualValues(t, 512.000, quote1.Current)
	require.EqualValues(t, 508.500, quote1.Open)
	require.EqualValues(t, 510.000, quote1.YClose)
	require.EqualValues(t, 514.500, quote1.High)
	require.EqualValues(t, 507.000, quote1.Low)
	require.EqualValues(t, 14986877, quote1.TurnOver)
	require.EqualValues(t, 7662280393, quote1.Volume)

	// 2. 非 A/H 股
	exCode2 := "xxx"
	body2 := `"龙芯中科,106.000,99.680,119.620,119.620,104.500,119.620,0.000,8256723,938310086.000,25600,119.620,7255,119.610,3033,119.600,1767,119.570,6300,119.550,0,0.000,0,0.000,0,0.000,0,0.000,0,0.000,2024-09-30,15:00:01,00,"`
	quote2, err := parseSecQuote(exCode2, body2)
	require.Equal(t, fmt.Errorf("unsupported code %s", exCode2), err)
	require.Nil(t, quote2)
}

func TestParseInfo(t *testing.T) {
	t.Run("A股", func(t *testing.T) {
		body := []byte(`var hq_str_sh688047="龙芯中科,106.000,99.680,119.620,119.620,104.500,119.620,0.000,8256723,938310086.000,25600,119.620,7255,119.610,3033,119.600,1767,119.570,6300,119.550,0,0.000,0,0.000,0,0.000,0,0.000,0,0.000,2024-09-30,15:00:01,00,";
var hq_str_sh688047_i="A,lxzk,-0.8200,-1.1566,-0.5900,8.2671,94.6804,40100,27964.4729,27964.4729,0,CNY,-3.2944,-4.6378,60.0600,1,-6.9400,2.1959,-2.3813,133.21,67.89,0.2,龙芯中科,K|D|0|40100|4100,119.62|79.74,20240630|-119064971.81,700.7400|90.1790,|,,1/1,EQA,,0.00,110.610|119.620|99.680,半导体,龙芯中科,7,417392977.82";
`)
		quote, part, err := parseInfo("SH688047", body)
		require.NoError(t, err)
		require.NotNil(t, quote)
		require.NotNil(t, part)

		require.Equal(t, "SH688047", quote.ExCode)
		require.Equal(t, "龙芯中科", quote.Name)
		require.EqualValues(t, 119.62, quote.Current)
		require.Equal(t, "2024-09-30", quote.TradeDate)

		require.False(t, part.BShare)
		require.EqualValues(t, 8.2671, part.VPS)
		require.EqualValues(t, 40100, part.Cap)
		require.EqualValues(t, 27964.4729, part.TradeCap)
		require.EqualValues(t, -4.6378, part.Profit)
		require.Equal(t, "半导体", part.Category)
	})

	t.Run("港股", func(t *testing.T) {
		body := []byte(`var hq_str_hk00700="TENCENT,腾讯控股,508.500,510.000,514.500,507.000,512.000,2.000,0.392,512.00000,512.50000,7662280393,14986877,0.000,0.000,542.266,345.980,2025/05/27,16:08";
var hq_str_hk00700_i="EQTY,MAIN,542.266,345.980,2.9127,0,0,9189794319,0,9189794319,0,195076015710.40,51819945047.20,5.69,1,腾讯控股,3.700,0.5,100,腾讯控股,50028.230,209573020603.860,216730058624.020,1216841671768.900,,,0.8788,122.528696,,413.391|473.070|518.000,4.756824,2.589747,51,HKD";
`)
		quote, part, err := parseInfo("HK00700", body)
		require.NoError(t, err)
		require.NotNil(t, quote)
		require.NotNil(t, part)

		require.Equal(t, "HK00700", quote.ExCode)
		require.Equal(t, "腾讯控股", quote.Name)
		require.EqualValues(t, 512.0, quote.Current)
		require.Equal(t, "2025-05-27", quote.TradeDate)

		require.EqualValues(t, 122.528696, part.VPS)
		require.EqualValues(t, 9189794319, part.Cap)
		require.EqualValues(t, 9189794319, part.TradeCap)
		require.EqualValues(t, 51819945047.20, part.Profit)
		require.Equal(t, "51", part.Category)
		require.Equal(t, "EQTY", part.HKType)
		require.Equal(t, "HKD", part.Currency)
		require.EqualValues(t, 100, part.LotSize)
	})

	t.Run("代码不存在返回ErrNotFound", func(t *testing.T) {
		body := []byte("var hq_str_sh999999=\"\";\nvar hq_str_sh999999_i=\"\";\n")
		quote, part, err := parseInfo("SH999999", body)
		require.ErrorIs(t, err, ErrNotFound)
		require.ErrorContains(t, err, "SH999999")
		require.Nil(t, quote)
		require.Nil(t, part)
	})

	t.Run("异常行数", func(t *testing.T) {
		cases := []struct {
			name string
			body string
		}{
			{name: "空响应", body: ""},
			{name: "无双引号错误页", body: "<html>503 Service Unavailable</html>"},
			{name: "仅1行", body: "var hq_str_sh688047=\"龙芯中科,106.000\";\n"},
			{name: "超过2行", body: "var a=\"1\";\nvar b=\"2\";\nvar c=\"3\";\n"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				quote, part, err := parseInfo("SH688047", []byte(tc.body))
				require.Error(t, err)
				require.NotErrorIs(t, err, ErrNotFound)
				require.Nil(t, quote)
				require.Nil(t, part)
			})
		}
	})

	t.Run("解析失败透传错误", func(t *testing.T) {
		// 第 1 行行情字段不足
		_, _, err := parseInfo("SH688047", []byte("var a=\"bad\";\nvar b=\"A,lxzk\";\n"))
		require.Error(t, err)

		// 第 2 行股本字段不足
		validQuote := `var hq_str_sh688047="龙芯中科,106.000,99.680,119.620,119.620,104.500,119.620,0.000,8256723,938310086.000,25600,119.620,7255,119.610,3033,119.600,1767,119.570,6300,119.550,0,0.000,0,0.000,0,0.000,0,0.000,0,0.000,2024-09-30,15:00:01,00,";`
		_, _, err = parseInfo("SH688047", []byte(validQuote+"\nvar hq_str_sh688047_i=\"too,short\";\n"))
		require.Error(t, err)
	})
}

func TestInfo(t *testing.T) {
	defer gock.Off()

	raw := `var hq_str_sh688047="龙芯中科,106.000,99.680,119.620,119.620,104.500,119.620,0.000,8256723,938310086.000,25600,119.620,7255,119.610,3033,119.600,1767,119.570,6300,119.550,0,0.000,0,0.000,0,0.000,0,0.000,0,0.000,2024-09-30,15:00:01,00,";
var hq_str_sh688047_i="A,lxzk,-0.8200,-1.1566,-0.5900,8.2671,94.6804,40100,27964.4729,27964.4729,0,CNY,-3.2944,-4.6378,60.0600,1,-6.9400,2.1959,-2.3813,133.21,67.89,0.2,龙芯中科,K|D|0|40100|4100,119.62|79.74,20240630|-119064971.81,700.7400|90.1790,|,,1/1,EQA,,0.00,110.610|119.620|99.680,半导体,龙芯中科,7,417392977.82";
`
	gb, err := simplifiedchinese.GBK.NewEncoder().String(raw)
	require.NoError(t, err)
	gock.New("https://hq.sinajs.cn").
		Get("/list=sh688047,sh688047_i").
		Reply(200).
		SetHeader("Content-Type", "application/javascript; charset=GBK").
		BodyString(gb)

	quote, part, err := Info(context.Background(), "SH688047")
	require.NoError(t, err)
	require.Equal(t, "龙芯中科", quote.Name)
	require.Equal(t, "半导体", part.Category)
	require.True(t, gock.IsDone())
}

func TestDefaultHttpHeaders(t *testing.T) {
	hs := defaultHTTPHeaders()
	require.Equal(t, 1, len(hs))
	require.Equal(t, SinaReferer, hs.Get("Referer"))
	require.Equal(t, "", hs.Get("Others"))
}

func TestParseDividend(t *testing.T) {
	// 读取 body 信息
	data, err := os.ReadFile("./testdata/corp_ShareBonus_stockid_600036.html")
	require.Nil(t, err)
	res, err := parseDividend(data)
	require.Nil(t, err)
	require.NotNil(t, res)
	require.Equal(t, 24, len(res))

	// 2024年
	require.EqualValues(t, 19.72, res[0].Bonus)
	require.EqualValues(t, "2024-07-04", res[0].PublicDate)
	require.EqualValues(t, "2024-07-11", res[0].DividendedDate)
	require.EqualValues(t, "2024-07-10", res[0].RecordDate)
	require.EqualValues(t, 0, res[0].Shares)
	require.EqualValues(t, 0, res[0].AddShares)

	// 2009年
	require.EqualValues(t, 3, res[15].Shares)

	// 2004年
	require.EqualValues(t, 0.92, res[22].Bonus)

	// 2003年
	require.EqualValues(t, 1.2, res[23].Bonus)
	require.EqualValues(t, "2003-07-08", res[23].PublicDate)
	require.EqualValues(t, "2003-07-16", res[23].DividendedDate)
	require.EqualValues(t, "2003-07-15", res[23].RecordDate)
	require.EqualValues(t, 0, res[23].Shares)
	require.EqualValues(t, 0, res[23].AddShares)
}

func searchURL() *gock.Request {
	return gock.New("https://suggest3.sinajs.cn").Get("/suggest/")
}

func TestSearch(t *testing.T) {
	defer gock.Off()
	body := `var suggestvalue="招商银行,11,600036,sh600036,招商银行,,招商银行,99,1,ESG,,";`
	searchURL().Reply(200).BodyString(body)
	secs, err := Search(context.Background(), "招商银行")
	require.NoError(t, err)
	require.Equal(t, "SH600036", secs[0].ExCode)

	searchURL().Reply(200).BodyString(`var suggestvalue="";`)
	secs, err = Search(context.Background(), "没有这只证券")
	require.NoError(t, err, "没有匹配不是错误")
	require.Empty(t, secs)

	searchURL().Reply(503)
	_, err = Search(context.Background(), "招商银行")
	require.ErrorContains(t, err, "HTTP 503")

	searchURL().Reply(200).BodyString("<html>验证页面</html>")
	_, err = Search(context.Background(), "招商银行")
	require.ErrorContains(t, err, "无法识别", "200 的异常页面不是没有匹配")

	gock.New("https://suggest3.sinajs.cn").Get("/suggest/").ReplyError(errors.New("network down"))
	_, err = Search(context.Background(), "招商银行")
	require.Error(t, err, "网络失败不能当成没有结果")
}

// 带 HK 前缀的港股代码改用数字搜索，只留下代码相同的港股，不要同数字的 A 股和基金。
func TestSearchHKPrefix(t *testing.T) {
	defer gock.Off()
	body := `var suggestvalue="00700,31,00700,00700,腾讯控股,,腾讯控股,99,1,ESG,,,;sz000700,11,000700,sz000700,模塑科技,,模塑科技,99,1,,,,;of007002,21,007002,of007002,某基金,,某基金,99,1,,,,";`
	for _, key := range []string{"hk00700", "HK00700", " Hk700 ", "hk0700"} {
		var got string
		searchURL().AddMatcher(func(req *http.Request, _ *gock.Request) (bool, error) {
			got = req.URL.EscapedPath()
			return true, nil
		}).Reply(200).BodyString(body)
		secs, err := Search(context.Background(), key)
		require.NoError(t, err, key)
		require.True(t, strings.HasSuffix(got, "key=00700"), "%s -> %s", key, got)
		require.Len(t, secs, 1, key)
		require.Equal(t, "HK00700", secs[0].ExCode, key)
		require.Equal(t, "腾讯控股", secs[0].Name, key)
	}

	searchURL().Reply(200).BodyString(`var suggestvalue="sz000700,11,000700,sz000700,模塑科技,,模塑科技,99,1,,,,";`)
	secs, err := Search(context.Background(), "hk00700")
	require.NoError(t, err)
	require.Empty(t, secs, "没有这只港股时不能返回同数字的 A 股")

	searchURL().Reply(503)
	_, err = Search(context.Background(), "hk00700")
	require.ErrorContains(t, err, "HTTP 503", "搜索失败仍然报错")

	// 不是 hk 加数字或港股指数代码的关键字照常搜索（包括 3 字母 hkd，不能误拦截）。
	for _, key := range []string{"hk", "hk123456", "hkd", "腾讯"} {
		var got string
		searchURL().AddMatcher(func(req *http.Request, _ *gock.Request) (bool, error) {
			got = req.URL.EscapedPath()
			return true, nil
		}).Reply(200).BodyString(`var suggestvalue="";`)
		_, err := Search(context.Background(), key)
		require.NoError(t, err, key)
		require.False(t, strings.HasSuffix(got, "key=00700"), key)
		require.False(t, strings.HasSuffix(got, "key=d"), key)
		require.Contains(t, got, "key=", key)
	}

	// 带 HK 前缀的港股指数代码剥离 hk 后按裸代码搜索，并只保留精确匹配的港股指数。
	hsiBody := `var suggestvalue="HSI,33,hsi,hsi,恒生指数,,恒生指数,99,1,,,,;HSI-UTL,33,hsi-utl,hsi-utl,HSI-UTL,,HSI-UTL,99,1,,,,;HSIC,41,hsic,hsic,亨利香恩服务,,亨利香恩服务,99,1,ESG,,,";`
	for _, key := range []string{"HKhsi", "HKHSI", " hkhsi "} {
		var got string
		searchURL().AddMatcher(func(req *http.Request, _ *gock.Request) (bool, error) {
			got = req.URL.EscapedPath()
			return true, nil
		}).Reply(200).BodyString(hsiBody)
		secs, err := Search(context.Background(), key)
		require.NoError(t, err, key)
		require.True(t, strings.HasSuffix(got, "key=hsi"), "%s -> %s", key, got)
		require.Len(t, secs, 1, key)
		require.Equal(t, "HKHSI", secs[0].ExCode, key)
		require.Equal(t, "恒生指数", secs[0].Name, key)
		require.Equal(t, types.SecurityTypeIndex, secs[0].SecurityType, key)
	}

	for _, tc := range []struct {
		key      string
		wantKey  string
		body     string
		wantCode string
	}{
		{"HKHSI-UTL", "key=hsi-utl", hsiBody, "HKHSI-UTL"},
		{"HKVHSI", "key=vhsi", `var suggestvalue="VHSI,33,vhsi,vhsi,恒指波幅指数,,恒指波幅指数,99,1,,,,";`, "HKVHSI"},
	} {
		var got string
		searchURL().AddMatcher(func(req *http.Request, _ *gock.Request) (bool, error) {
			got = req.URL.EscapedPath()
			return true, nil
		}).Reply(200).BodyString(tc.body)
		secs, err := Search(context.Background(), tc.key)
		require.NoError(t, err, tc.key)
		require.True(t, strings.HasSuffix(got, tc.wantKey), "%s -> %s", tc.key, got)
		require.Len(t, secs, 1, tc.key)
		require.Equal(t, tc.wantCode, secs[0].ExCode, tc.key)
	}

	// 以 hk 开头但不是港股指数的拼音（hkws 海康威视）或美股代码（hkit $HKIT），在裸后缀未匹配到同名港股指数时回退到原关键字搜索。
	for _, tc := range []struct {
		key       string
		bareKey   string
		bareBody  string
		rawBody   string
		wantCode  string
		wantName  string
		wantTypes types.SecurityType
	}{
		{
			key:       "hkws",
			bareKey:   "key=ws",
			bareBody:  `var suggestvalue="维萨卡,41,v,v,维萨卡,,维萨卡,99,1,ESG,,,";`,
			rawBody:   `var suggestvalue="海康威视,11,002415,sz002415,海康威视,,海康威视,99,1,ESG,,,";`,
			wantCode:  "SZ002415",
			wantName:  "海康威视",
			wantTypes: types.SecurityTypeStock,
		},
		{
			key:       "hkit",
			bareKey:   "key=it",
			bareBody:  `var suggestvalue="IT,41,it,it,加特纳,,加特纳,99,1,ESG,,,;HSCI-ITC,33,hsci-itc,hsci-itc,HSCI-ITC,,HSCI-ITC,99,1,,,,";`,
			rawBody:   `var suggestvalue="HKIT,41,hkit,hkit,海天网络,,海天网络,99,1,,,,";`,
			wantCode:  "$HKIT",
			wantName:  "海天网络",
			wantTypes: types.SecurityTypeStock,
		},
	} {
		var paths []string
		searchURL().AddMatcher(func(req *http.Request, _ *gock.Request) (bool, error) {
			paths = append(paths, req.URL.EscapedPath())
			return true, nil
		}).Reply(200).BodyString(tc.bareBody)
		searchURL().AddMatcher(func(req *http.Request, _ *gock.Request) (bool, error) {
			paths = append(paths, req.URL.EscapedPath())
			return true, nil
		}).Reply(200).BodyString(tc.rawBody)

		secs, err := Search(context.Background(), tc.key)
		require.NoError(t, err, tc.key)
		require.Len(t, paths, 2, tc.key)
		require.True(t, strings.HasSuffix(paths[0], tc.bareKey), "%s first -> %s", tc.key, paths[0])
		require.True(t, strings.HasSuffix(paths[1], "key="+tc.key), "%s fallback -> %s", tc.key, paths[1])
		require.Len(t, secs, 1, tc.key)
		require.Equal(t, tc.wantCode, secs[0].ExCode, tc.key)
		require.Equal(t, tc.wantName, secs[0].Name, tc.key)
		require.Equal(t, tc.wantTypes, secs[0].SecurityType, tc.key)
	}
}

// 美股场外交易的外国公司代码排到港股和 A 股后面，交易所上市的美股和直接搜索的场外代码不动。
func TestSearchOTCLast(t *testing.T) {
	defer gock.Off()
	body := `var suggestvalue="腾讯,41,tcehy,tcehy,腾讯(ADR),,腾讯(ADR),99,1,ADR|ESG,,,;腾讯,41,tctzf,tctzf,腾讯,,腾讯,99,1,,,,;腾讯控股,31,00700,00700,腾讯控股,,腾讯控股,99,1,ESG,,,;腾讯音乐,41,tme,tme,腾讯音乐,,腾讯音乐,99,1,ESG,,,;腾讯济安,11,000847,sh000847,腾讯济安,,腾讯济安,99,1,,,,";`
	searchURL().Reply(200).BodyString(body)
	secs, err := Search(context.Background(), "腾讯")
	require.NoError(t, err)
	var got []string
	for _, sec := range secs {
		got = append(got, sec.ExCode)
	}
	require.Equal(t, []string{"HK00700", "$TME", "SH000847", "$TCEHY", "$TCTZF"}, got)

	for _, key := range []string{"tcehy", "$TCEHY", " TCEHY "} {
		searchURL().Reply(200).BodyString(body)
		secs, err = Search(context.Background(), key)
		require.NoError(t, err, key)
		require.Equal(t, "$TCEHY", secs[0].ExCode, "直接搜索场外代码时保持在前面：%s", key)
	}
}

// 关键字明确是代码（带市场前缀或纯数字）时，代码相同的结果排在最前，不让拼音首字母相同的布鲁可（HK00325）抢在贝莱德前面；
// 不带前缀的字母可能是拼音首字母，保持新浪的顺序。
func TestSearchExactCodeFirst(t *testing.T) {
	defer gock.Off()
	codes := func(key, body string) []string {
		searchURL().Reply(200).BodyString(body)
		secs, err := Search(context.Background(), key)
		require.NoError(t, err, key)
		got := []string{}
		for _, sec := range secs {
			got = append(got, sec.ExCode)
		}
		return got
	}
	blk := `var suggestvalue="布鲁可,31,00325,00325,布鲁可,,布鲁可,99,1,,,,;贝莱德,41,blk,blk,贝莱德,,贝莱德,99,1,ESG,,,;布鲁克,41,brkr,brkr,布鲁克,,布鲁克,99,1,,,,";`
	for _, key := range []string{"$BLK", "$blk", " $Blk "} {
		require.Equal(t, []string{"$BLK", "HK00325", "$BRKR"}, codes(key, blk), key)
	}
	for _, key := range []string{"BLK", "blk", "布鲁"} {
		require.Equal(t, []string{"HK00325", "$BLK", "$BRKR"}, codes(key, blk), "不带前缀的字母和名称保持新浪的顺序：%s", key)
	}
	byd := `var suggestvalue="比亚迪,11,002594,sz002594,比亚迪,,比亚迪,99,1,,,,;博伊德赌场,41,byd,byd,博伊德赌场,,博伊德赌场,99,1,,,,";`
	require.Equal(t, []string{"SZ002594", "$BYD"}, codes("byd", byd), "拼音首字母 byd 仍然先是比亚迪")
	require.Equal(t, []string{"$BYD", "SZ002594"}, codes("$BYD", byd))

	// 纯数字比较不带前缀的代码，同代码的多个结果（平安银行、上证指数、华夏成长都是 000001）保持原来的先后；带前缀时只认完整代码。
	same := `var suggestvalue="平安银行,11,000001,sz000001,平安银行,,平安银行,99,1,,,,;某股票,11,600001,sh600001,某股票,,某股票,99,1,,,,;上证指数,11,000001,sh000001,上证指数,,上证指数,99,1,,,,;华夏成长,21,000001,of000001,华夏成长,,华夏成长,99,1,,,,";`
	require.Equal(t, []string{"SZ000001", "SH000001", "OF000001", "SH600001"}, codes("000001", same))
	require.Equal(t, []string{"SH000001", "SZ000001", "SH600001", "OF000001"}, codes("sh000001", same))
}

// 关键字里的 & 和 = 不能变成新的参数。
func TestSearchEscapesKeyword(t *testing.T) {
	defer gock.Off()
	for key, want := range map[string]string{"AT&T": "key=AT%26T", "a=b": "key=a%3Db", "a b": "key=a%20b", "a+b": "key=a%2Bb", "招商": "key=%E6%8B%9B%E5%95%86"} {
		var got string
		searchURL().AddMatcher(func(req *http.Request, _ *gock.Request) (bool, error) {
			got = req.URL.EscapedPath()
			return true, nil
		}).Reply(200).BodyString(`var suggestvalue="";`)
		_, err := Search(context.Background(), key)
		require.NoError(t, err)
		require.True(t, strings.HasSuffix(got, want), "%s -> %s", key, got)
	}
}

// 搜索接口失败时，完整代码按代码处理；名称、简称等不是完整代码的关键字仍然报错。
func TestResolveFallsBackToCode(t *testing.T) {
	defer gock.Off()
	ctx := context.Background()
	for _, tc := range []struct {
		key  string
		want BasicSecurity
	}{
		{"sh600519", BasicSecurity{Code: "600519", ExCode: "SH600519", ExChange: "sh", SecurityType: types.SecurityTypeStock}},
		{"sh000001", BasicSecurity{Code: "000001", ExCode: "SH000001", ExChange: "sh", SecurityType: types.SecurityTypeIndex}},
		{" SZ000001 ", BasicSecurity{Code: "000001", ExCode: "SZ000001", ExChange: "sz", SecurityType: types.SecurityTypeStock}},
		{"sz399001", BasicSecurity{Code: "399001", ExCode: "SZ399001", ExChange: "sz", SecurityType: types.SecurityTypeIndex}},
		{"BJ920000", BasicSecurity{Code: "920000", ExCode: "BJ920000", ExChange: "bj", SecurityType: types.SecurityTypeStock}},
		{"bj899050", BasicSecurity{Code: "899050", ExCode: "BJ899050", ExChange: "bj", SecurityType: types.SecurityTypeIndex}},
		{"hk00700", BasicSecurity{Code: "00700", ExCode: "HK00700", ExChange: types.ExChangeHKex, SecurityType: types.SecurityTypeStock}},
		{"HKhsi", BasicSecurity{Code: "hsi", ExCode: "HKHSI", ExChange: types.ExChangeHKex, SecurityType: types.SecurityTypeIndex}},
		{"HKHSI-UTL", BasicSecurity{Code: "hsi-utl", ExCode: "HKHSI-UTL", ExChange: types.ExChangeHKex, SecurityType: types.SecurityTypeIndex}},
		{"HKVHSI", BasicSecurity{Code: "vhsi", ExCode: "HKVHSI", ExChange: types.ExChangeHKex, SecurityType: types.SecurityTypeIndex}},
		{"$brk.b", BasicSecurity{Code: "brk.b", ExCode: "$BRK.B", ExChange: types.ExChangeNasdaq, SecurityType: types.SecurityTypeStock}},
		{"$.dji", BasicSecurity{Code: ".dji", ExCode: "$.DJI", ExChange: types.ExChangeNasdaq, SecurityType: types.SecurityTypeIndex}},
	} {
		gock.New("https://suggest3.sinajs.cn").Reply(503)
		secs, err := Resolve(ctx, tc.key)
		require.NoError(t, err, tc.key)
		require.Len(t, secs, 1, tc.key)
		require.Equal(t, tc.want, *secs[0], tc.key)
	}

	for _, key := range []string{"茅台", "mt", "AAPL", "600519", "SH60051", "HK0070", "hkd", "hkws", "hkit"} {
		gock.New("https://suggest3.sinajs.cn").Reply(503)
		_, err := Resolve(ctx, key)
		require.ErrorContains(t, err, "HTTP 503", key)
	}

	// 搜索正常时用搜索结果，带名称。
	gock.New("https://suggest3.sinajs.cn").Reply(200).
		BodyString(`var suggestvalue="贵州茅台,11,600519,sh600519,贵州茅台,,贵州茅台,99,1,ESG,,,";`)
	secs, err := Resolve(ctx, "sh600519")
	require.NoError(t, err)
	require.Equal(t, "贵州茅台", secs[0].Name)
	require.True(t, gock.IsDone())
}

func TestResolveAll(t *testing.T) {
	defer gock.Off()
	cmb := `var suggestvalue="招商银行,11,600036,sh600036,招商银行,,招商银行,99,1,ESG,,";`
	gock.New("https://suggest3.sinajs.cn").Get("/suggest/.*key=600036$").Reply(200).BodyString(cmb)
	gock.New("https://suggest3.sinajs.cn").Get("/suggest/.*key=cmb$").Reply(200).BodyString(cmb)
	gock.New("https://suggest3.sinajs.cn").Get("/suggest/.*key=zsyh$").Reply(200).BodyString(cmb)
	gock.New("https://suggest3.sinajs.cn").Get("/suggest/.*key=nosuch$").Reply(200).BodyString(`var suggestvalue="";`)
	gock.New("https://suggest3.sinajs.cn").Get("/suggest/.*key=broken$").Persist().Reply(500)

	results := ResolveAll(context.Background(), []string{"nosuch", "600036", "broken", "cmb", "zsyh"})
	require.Len(t, results, 5)
	keys := []string{}
	for _, result := range results {
		keys = append(keys, result.Key)
	}
	require.Equal(t, []string{"nosuch", "600036", "broken", "cmb", "zsyh"}, keys, "保持输入顺序")

	require.True(t, results[0].NotFound())
	require.Equal(t, "SH600036", results[1].Security.ExCode)
	require.Empty(t, results[1].DuplicateOf)
	require.Error(t, results[2].Err)
	require.False(t, results[2].NotFound(), "搜索失败不是没找到")
	// 重复的都指向第一个搜到的关键字，Security 仍然给出，便于说明合并了哪只。
	require.Equal(t, "600036", results[3].DuplicateOf)
	require.Equal(t, "600036", results[4].DuplicateOf)
	require.Equal(t, "SH600036", results[4].Security.ExCode)
	require.False(t, results[3].NotFound())
}

func TestResolveAllCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	results := ResolveAll(ctx, []string{"600036"})
	require.Len(t, results, 1)
	require.Equal(t, "600036", results[0].Key)
	require.Error(t, results[0].Err)
}

func TestResolveAllRecoversPanic(t *testing.T) {
	orig := resolveKey
	t.Cleanup(func() { resolveKey = orig })
	resolveKey = func(_ context.Context, key string) ([]*BasicSecurity, error) {
		if key == "boom" {
			panic("unexpected nil slice")
		}
		return []*BasicSecurity{{Code: "600036", ExCode: "SH600036", Name: "招商银行"}}, nil
	}

	results := ResolveAll(context.Background(), []string{"boom", "600036"})
	require.Len(t, results, 2)
	require.ErrorIs(t, results[0].Err, utils.ErrPanic)
	require.Nil(t, results[0].Security)
	require.NoError(t, results[1].Err)
	require.NotNil(t, results[1].Security)
	require.Equal(t, "SH600036", results[1].Security.ExCode)
}
