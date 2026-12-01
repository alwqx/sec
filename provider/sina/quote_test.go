package sina

import (
	"context"
	"strings"
	"testing"

	"github.com/alwqx/sec/types"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func TestQuoteWs(t *testing.T) {
	t.Skip("仅用于开发调试")
	ctx := context.TODO()
	keys := []string{"sh600036", "sh688047"}
	res, err := QuoteWs(ctx, keys)
	require.Nil(t, err)
	require.Equal(t, len(keys), len(res))
}

func TestParseQuoteWsBody(t *testing.T) {
	// 1. nil or empty
	res, err := parseQuoteWsBody("")
	require.NotNil(t, err)
	require.Equal(t, 0, len(res))

	// 2. common
	body := `sh600036=招商银行,36.350,35.630,37.610,38.000,35.920,37.610,37.620,256101260,9443438268.000,690801,37.610,286600,37.600,17000,37.590,55400,37.580,12200,37.570,161925,37.620,90600,37.630,50400,37.640,104100,37.650,126000,37.660,2024-09-30,15:00:00,00,
sh688047=龙芯中科,106.000,99.680,119.620,119.620,104.500,119.620,0.000,8256723,938310086.000,25600,119.620,7255,119.610,3033,119.600,1767,119.570,6300,119.550,0,0.000,0,0.000,0,0.000,0,0.000,0,0.000,2024-09-30,15:00:01,00,
sys_nxkey=SH688047,SZ002475`
	res, err = parseQuoteWsBody(body)
	require.Nil(t, err)
	require.Equal(t, 2, len(res))
	require.EqualValues(t, "招商银行", res[0].Name)
}

func TestFormatQuoteKeys(t *testing.T) {
	// 1. nil or empty
	res := formatQuoteKeys(nil)
	require.Equal(t, 0, len(res))
	res = formatQuoteKeys([]string{})
	require.Equal(t, 0, len(res))

	// 2. common（兼容大小写 hk 前缀：港股个股与港股指数）
	res = formatQuoteKeys([]string{"SH600036", "SZ000001", "hk00700", "HK00700", "hkhsi", "HKhsi", "HKHSI", "HKHSI-UTL", "HKVHSI", "$AMD"})
	exp := []string{"sh600036", "sz000001", "hk00700", "hk00700", "hkHSI", "hkHSI", "hkHSI", "hkHSI-UTL", "hkVHSI", "gb_amd"}
	require.EqualValues(t, strings.Join(exp, ","), strings.Join(res, ","))
}

func TestFormatQuoteListLine(t *testing.T) {
	testCases := []struct {
		Name    string
		Line    string
		ExCode  string
		ResLine string
	}{
		{
			Name: "1 empty",
		},
		{
			Name:    "2 common a stock",
			Line:    `var hq_str_sh688047="龙芯中科,106.000,99.680,119.620,119.620,104.500,119.620,0.000,8256723,938310086.000,25600,119.620,7255,119.610,3033,119.600,1767,119.570,6300,119.550,0,0.000,0,0.000,0,0.000,0,0.000,0,0.000,2024-09-30,15:00:01,00,";`,
			ExCode:  "SH688047",
			ResLine: "龙芯中科,106.000,99.680,119.620,119.620,104.500,119.620,0.000,8256723,938310086.000,25600,119.620,7255,119.610,3033,119.600,1767,119.570,6300,119.550,0,0.000,0,0.000,0,0.000,0,0.000,0,0.000,2024-09-30,15:00:01,00,",
		},
		{
			Name:    "2.1 common h stock",
			Line:    `var hq_str_rt_hk09992="POP MART,泡泡玛特,266.800,266.800,272.000,263.200,265.600,-1.200,-0.450,265.400,265.600,1385751264.400,5192605,103.455,0.000,283.400,36.101,2025/07/10,16:08:15,100|0,N|Y|Y,265.400|252.200|278.600,0|||0.000|0.000|0.000, |0,Y";`,
			ExCode:  "HK09992",
			ResLine: "POP MART,泡泡玛特,266.800,266.800,272.000,263.200,265.600,-1.200,-0.450,265.400,265.600,1385751264.400,5192605,103.455,0.000,283.400,36.101,2025/07/10,16:08:15,100|0,N|Y|Y,265.400|252.200|278.600,0|||0.000|0.000|0.000, |0,Y",
		},
		{
			Name:    "2.2 common m stock",
			Line:    `var hq_str_gb_amd="AMD,144.5500,4.44,2025-07-10 22:55:35,6.1400,143.0000,145.8200,141.8500,187.1100,76.4800,32285637,47105949,234373976387,1.37,105.510000,0.00,0.00,0.00,0.00,1621404195,73,0.0000,0.00,0.00,,Jul 10 10:55AM EDT,138.4100,0,1,2025,4641781226.0000,0.0000,0.0000,0.0000,0.0000,138.4100";`,
			ExCode:  "$AMD",
			ResLine: "AMD,144.5500,4.44,2025-07-10 22:55:35,6.1400,143.0000,145.8200,141.8500,187.1100,76.4800,32285637,47105949,234373976387,1.37,105.510000,0.00,0.00,0.00,0.00,1621404195,73,0.0000,0.00,0.00,,Jul 10 10:55AM EDT,138.4100,0,1,2025,4641781226.0000,0.0000,0.0000,0.0000,0.0000,138.4100",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.Name, func(t *testing.T) {
			exCode, newLine := formatQuoteListLine(tc.Line)
			require.Equal(t, tc.ExCode, exCode, tc.Name)
			require.Equal(t, tc.ResLine, newLine, tc.Name)
		})
	}
}

func TestParseQuoteListBody(t *testing.T) {
	body1 := `var hq_str_sh688047="龙芯中科,131.560,131.600,131.950,132.870,130.820,131.950,132.000,1972190,259739142.000,3237,131.950,1900,131.940,1000,131.930,6331,131.920,430,131.880,200,132.000,600,132.010,300,132.020,2373,132.040,2340,132.050,2025-07-10,15:00:01,00,";`
	res, err := parseQuoteListBody(body1)
	require.Nil(t, err)
	require.EqualValues(t, 1, len(res))
	require.EqualValues(t, "SH688047", res[0].ExCode)
	require.EqualValues(t, "龙芯中科", res[0].Name)

	body2 := `var hq_str_rt_hk09992="POP MART,泡泡玛特,266.800,266.800,272.000,263.200,265.600,-1.200,-0.450,265.400,265.600,1385751264.400,5192605,103.455,0.000,283.400,36.101,2025/07/10,16:08:15,100|0,N|Y|Y,265.400|252.200|278.600,0|||0.000|0.000|0.000, |0,Y";`
	res2, err2 := parseQuoteListBody(body2)
	require.Nil(t, err2)
	require.EqualValues(t, 1, len(res2))
	require.EqualValues(t, "HK09992", res2[0].ExCode)
	require.EqualValues(t, "泡泡玛特", res2[0].Name)

	body3 := `var hq_str_gb_amd="AMD,144.5500,4.44,2025-07-10 22:55:35,6.1400,143.0000,145.8200,141.8500,187.1100,76.4800,32285637,47105949,234373976387,1.37,105.510000,0.00,0.00,0.00,0.00,1621404195,73,0.0000,0.00,0.00,,Jul 10 10:55AM EDT,138.4100,0,1,2025,4641781226.0000,0.0000,0.0000,0.0000,0.0000,138.4100";`
	res3, err3 := parseQuoteListBody(body3)
	require.Nil(t, err3)
	require.EqualValues(t, 1, len(res3))
	require.EqualValues(t, "$AMD", res3[0].ExCode)
	require.EqualValues(t, "AMD", res3[0].Name)

	body4 := `var hq_str_sh688047="龙芯中科,131.560,131.600,131.950,132.870,130.820,131.950,132.000,1972190,259739142.000,3237,131.950,1900,131.940,1000,131.930,6331,131.920,430,131.880,200,132.000,600,132.010,300,132.020,2373,132.040,2340,132.050,2025-07-10,15:00:01,00,";
var hq_str_rt_hk09992="POP MART,泡泡玛特,266.800,266.800,272.000,263.200,265.600,-1.200,-0.450,265.400,265.600,1385751264.400,5192605,103.455,0.000,283.400,36.101,2025/07/10,16:08:15,100|0,N|Y|Y,265.400|252.200|278.600,0|||0.000|0.000|0.000, |0,Y";
var hq_str_gb_amd="AMD,144.5500,4.44,2025-07-10 22:55:35,6.1400,143.0000,145.8200,141.8500,187.1100,76.4800,32285637,47105949,234373976387,1.37,105.510000,0.00,0.00,0.00,0.00,1621404195,73,0.0000,0.00,0.00,,Jul 10 10:55AM EDT,138.4100,0,1,2025,4641781226.0000,0.0000,0.0000,0.0000,0.0000,138.4100";`
	res4, err4 := parseQuoteListBody(body4)
	require.Nil(t, err4)
	require.EqualValues(t, 3, len(res4))
	require.EqualValues(t, "SH688047", res4[0].ExCode)
	require.EqualValues(t, "龙芯中科", res4[0].Name)
	require.EqualValues(t, "HK09992", res4[1].ExCode)
	require.EqualValues(t, "泡泡玛特", res4[1].Name)
	require.EqualValues(t, "$AMD", res4[2].ExCode)
	require.EqualValues(t, "AMD", res4[2].Name)
}

func TestQueryQuoteList(t *testing.T) {
	body1 := `var hq_str_sh688047="龙芯中科,131.560,131.600,131.950,132.870,130.820,131.950,132.000,1972190,259739142.000,3237,131.950,1900,131.940,1000,131.930,6331,131.920,430,131.880,200,132.000,600,132.010,300,132.020,2373,132.040,2340,132.050,2025-07-10,15:00:01,00,";\n`
	defer gock.Off()
	gock.New("https://hq.sinajs.cn").Get("/list=sh688047").
		Reply(200).BodyString(body1).
		Header.Add("content-type", "application/javascript; charset=gbk")

	ctx := context.TODO()
	res, err := QueryQuoteList(ctx, []string{"SH688047"})
	require.Nil(t, err)
	require.EqualValues(t, 1, len(res))
	require.EqualValues(t, "SH688047", res[0].ExCode)
	// require.EqualValues(t, "龙芯中科", res[0].Name)

	body4 := `var hq_str_sh688047="龙芯中科,131.560,131.600,131.950,132.870,130.820,131.950,132.000,1972190,259739142.000,3237,131.950,1900,131.940,1000,131.930,6331,131.920,430,131.880,200,132.000,600,132.010,300,132.020,2373,132.040,2340,132.050,2025-07-10,15:00:01,00,";
var hq_str_rt_hk09992="POP MART,泡泡玛特,266.800,266.800,272.000,263.200,265.600,-1.200,-0.450,265.400,265.600,1385751264.400,5192605,103.455,0.000,283.400,36.101,2025/07/10,16:08:15,100|0,N|Y|Y,265.400|252.200|278.600,0|||0.000|0.000|0.000, |0,Y";
var hq_str_gb_amd="AMD,144.5500,4.44,2025-07-10 22:55:35,6.1400,143.0000,145.8200,141.8500,187.1100,76.4800,32285637,47105949,234373976387,1.37,105.510000,0.00,0.00,0.00,0.00,1621404195,73,0.0000,0.00,0.00,,Jul 10 10:55AM EDT,138.4100,0,1,2025,4641781226.0000,0.0000,0.0000,0.0000,0.0000,138.4100";`
	defer gock.Off()
	gock.New("https://hq.sinajs.cn").Get("/list=sh688047,hk09992,gb_amd").
		Reply(200).BodyString(body4).
		Header.Add("content-type", "application/javascript; charset=gbk")

	res4, err4 := QueryQuoteList(ctx, []string{"SH688047", "HK09992", "$AMD"})
	require.Nil(t, err4)
	require.EqualValues(t, 3, len(res4))
	require.EqualValues(t, "SH688047", res4[0].ExCode)
	// require.EqualValues(t, "龙芯中科", res4[0].Name)
	require.EqualValues(t, "HK09992", res4[1].ExCode)
	// require.EqualValues(t, "泡泡玛特", res4[1].Name)
	require.EqualValues(t, "$AMD", res4[2].ExCode)
	require.EqualValues(t, "AMD", res4[2].Name)
}

// TestQuerySecQuoteUSCode 美股 ExCode 为 $AMD，行情 key 应归一化为 gb_amd，
// 否则新浪返回空行情，parseSecQuoteOfMstock 会越界 panic。
func TestQuerySecQuoteUSCode(t *testing.T) {
	defer gock.Off()
	ctx := context.TODO()

	body := `var hq_str_gb_amd="AMD,144.5500,4.44,2025-07-10 22:55:35,6.1400,143.0000,145.8200,141.8500,187.1100,76.4800,32285637,47105949,234373976387,1.37,105.510000,0.00,0.00,0.00,0.00,1621404195,73,0.0000,0.00,0.00,,Jul 10 10:55AM EDT,138.4100,0,1,2025,4641781226.0000,0.0000,0.0000,0.0000,0.0000,138.4100";`
	gock.New("https://hq.sinajs.cn").Get("/list=gb_amd").
		Reply(200).BodyString(body).
		Header.Add("content-type", "application/javascript; charset=gbk")

	q, err := QuerySecQuote(ctx, "$AMD")
	require.Nil(t, err)
	require.NotNil(t, q)
	require.Equal(t, "$AMD", q.ExCode)
	require.Equal(t, "AMD", q.Name)
	require.True(t, gock.IsDone())
}

// OTC 证券的行情只有 31 列，昨收取第 26 列。
func TestParseSecQuoteOTC(t *testing.T) {
	line := `"腾讯,54.2600,0.00,2026-11-06 05:09:07,0.0000,54.8600,54.9000,52.7200,85.3930,48.1300,12770378,7474890,487419408996.08,3.65,14.87,0.00,0.00,0.00,0.00,8983033708,0,54.1914,0.11,0.0614,Nov 5 8:01PM EST,Nov 5 04:00PM EST,52.4100,0,1,2026,691003000"`
	q, err := parseSecQuote("$TCEHY", line)
	require.NoError(t, err)
	require.Equal(t, "$TCEHY", q.ExCode)
	require.Equal(t, 54.26, q.Current)
	require.Equal(t, 52.41, q.YClose)
	require.Equal(t, 54.86, q.Open)
	require.Equal(t, "2026-11-05", q.TradeDate) // 直接搜 `腾讯` 是美股，搜 `腾讯控股` 才是港股

	_, err = parseSecQuote("$TCEHY", `"腾讯,54.2600,0.00,2026-11-06 05:09:07"`)
	require.Error(t, err, "少于 31 列仍然报错")
}

// TestParseSecQuoteInvalidLine 空/畸形行情行应返回错误而非越界 panic。
func TestParseSecQuoteInvalidLine(t *testing.T) {
	for _, exCode := range []string{"SH600036", "HK00700", "$AMD"} {
		q, err := parseSecQuote(exCode, `""`)
		require.NotNil(t, err, exCode)
		require.Nil(t, q, exCode)
	}
}

// 一只证券解析不了时只跳过这一只；整个响应都不是行情时才报错。
func TestParseQuoteListBodySkipsBadLines(t *testing.T) {
	good := `var hq_str_sh600036="招商银行,43.290,42.940,43.550,43.550,42.800,43.540,43.550,102000000,4442000000.000,100,43.540,200,43.530,300,43.520,400,43.510,500,43.500,100,43.550,200,43.560,300,43.570,400,43.580,500,43.590,2026-10-30,15:34:59,00,";`
	res, err := parseQuoteListBody(`var hq_str_sh999999="";` + "\n" + `var hq_str_of000001="基金,1.0";` + "\n" + good + "\n")
	require.NoError(t, err)
	require.Len(t, res, 1)
	require.Equal(t, "SH600036", res[0].ExCode)

	res, err = parseQuoteListBody(`var hq_str_sh999999="";` + "\n")
	require.NoError(t, err, "证券都不可用不是响应错误")
	require.Empty(t, res)

	_, err = parseQuoteListBody("<html>error</html>\n")
	require.ErrorContains(t, err, "invalid quote list body")
}

// 美股行情的北京时间换成美东时间，夏令时和冬令时都要对；A 股、港股保持交易所时间。
func TestParseSecQuoteTimezone(t *testing.T) {
	summer := `"AMD,144.5500,4.44,2025-07-10 22:55:35,6.1400,143.0000,145.8200,141.8500,187.1100,76.4800,32285637,47105949,234373976387,1.37,105.510000,0.00,0.00,0.00,0.00,1621404195,73,0.0000,0.00,0.00,,Jul 10 10:55AM EDT,138.4100,0,1,2025,4641781226.0000,0.0000,0.0000,0.0000,0.0000,138.4100"`
	q, err := parseSecQuote("$AMD", summer)
	require.NoError(t, err)
	require.Equal(t, "2025-07-10", q.TradeDate)
	require.Equal(t, "10:55:35", q.Time, "和第 25 列的 10:55AM EDT 一致")
	require.Equal(t, types.TimezoneNewYork, q.Timezone)

	winter := `"苹果,344.1700,-1.53,2026-11-06 09:45:05,-5.3400,353.8900,355.3800,342.0600,360.0000,200.0000,75678945,60000000,5100000000000,7.00,49.00,0.00,0.00,0.00,0.00,14800000000,0,0.0000,0.00,0.00,,Nov 05 04:00PM EST,349.5100,0,1,2026,26236189155.0000,0.0000,0.0000,0.0000,0.0000,349.5100"`
	q, err = parseSecQuote("$AAPL", winter)
	require.NoError(t, err)
	require.Equal(t, "2026-11-05", q.TradeDate, "北京时间第二天上午仍是美东前一个交易日")
	require.Equal(t, "20:45:05", q.Time)

	_, err = parseSecQuote("$AAPL", strings.Replace(winter, "2026-11-06 09:45:05", "2026-11-06", 1))
	require.ErrorContains(t, err, "invalid US stock quote date")

	q, err = parseSecQuote("SH688047", `"龙芯中科,106.000,99.680,119.620,119.620,104.500,119.620,0.000,8256723,938310086.000,25600,119.620,7255,119.610,3033,119.600,1767,119.570,6300,119.550,0,0.000,0,0.000,0,0.000,0,0.000,0,0.000,2024-09-30,15:00:01,00,"`)
	require.NoError(t, err)
	require.Equal(t, "15:00:01", q.Time)
	require.Equal(t, types.TimezoneShanghai, q.Timezone)

	q, err = parseSecQuote("HK00700", `"TENCENT,腾讯控股,508.500,510.000,514.500,507.000,512.000,2.000,0.392,512.00000,512.50000,7662280393,14986877,0.000,0.000,542.266,345.980,2025/05/27,16:08"`)
	require.NoError(t, err)
	require.Equal(t, types.TimezoneHongKong, q.Timezone)
}

func TestParseSecQuoteHKIndex(t *testing.T) {
	// 恒生指数：第 12 列（items[11]）单位为千港元，换算为港元（× 1000）。
	hsiLine := `"HSI,恒生指数,22640.950,22902.430,22805.430,22596.770,22800.889,-101.541,-0.443,0.00000,0.00000,204099907,16728313879,0.000,0.000,28056.100,21915.880,2026/12/01,16:08"`
	q, err := parseSecQuote("HKHSI", hsiLine)
	require.NoError(t, err)
	require.Equal(t, "HKHSI", q.ExCode)
	require.Equal(t, "恒生指数", q.Name)
	require.Equal(t, 22800.889, q.Current)
	require.Equal(t, 22640.95, q.Open)
	require.Equal(t, 22902.43, q.YClose)
	require.Equal(t, 22805.43, q.High)
	require.Equal(t, 22596.77, q.Low)
	require.Equal(t, 204099907000.0, q.Volume, "千港元 × 1000 换算为港元")
	require.Equal(t, int64(16728313879), q.TurnOver)
	require.Equal(t, "2026-12-01", q.TradeDate)
	require.Equal(t, "16:08", q.Time)
	require.Equal(t, types.TimezoneHongKong, q.Timezone)

	// 兼容小写后缀写法 HKhsi。
	qMixed, err := parseSecQuote("HKhsi", hsiLine)
	require.NoError(t, err)
	require.Equal(t, 204099907000.0, qMixed.Volume)

	// 行业指数（hkHSI-UTL）：部分数值列为空字符串，成交股数为 0。
	utlLine := `"HSI-UTL,HSI-UTL,40538.8900,40609.7100,41131.5900,40480.8400,41131.5900,521.8800,1.2851,,,1551903.0410,0,,,,,2026/12/01,16:08"`
	utl, err := parseSecQuote("HKHSI-UTL", utlLine)
	require.NoError(t, err)
	require.Equal(t, "HKHSI-UTL", utl.ExCode)
	require.Equal(t, "HSI-UTL", utl.Name)
	require.Equal(t, 41131.59, utl.Current)
	require.Equal(t, 1551903041.0, utl.Volume)
	require.Equal(t, int64(0), utl.TurnOver)

	// 波幅指数（hkVHSI）：成交额与成交量均为 0。
	vhsiLine := `"VHSI,恒指波幅指数,21.380,21.310,21.420,19.660,19.680,-1.630,-7.649,0.00000,0.00000,0,0,0.000,0.000,33.150,16.350,2026/12/01,16:00"`
	vhsi, err := parseSecQuote("HKVHSI", vhsiLine)
	require.NoError(t, err)
	require.Equal(t, "恒指波幅指数", vhsi.Name)
	require.Equal(t, 19.68, vhsi.Current)
	require.Equal(t, 0.0, vhsi.Volume)
	require.Equal(t, int64(0), vhsi.TurnOver)

	// 异常行校验：空行、字段不足或全空字段应报错。
	for _, bad := range []string{`""`, `"HSI,恒生指数,22640.950"`, `",,,,,,,,,,,,,,,,,,"`} {
		_, err := parseSecQuote("HKHSI", bad)
		require.Error(t, err, bad)
	}
}

func TestQuerySecQuoteHKIndexAndNotFound(t *testing.T) {
	defer gock.Off()
	ctx := context.Background()

	hsiBody := `var hq_str_hkHSI="HSI,恒生指数,22640.950,22902.430,22805.430,22596.770,22800.889,-101.541,-0.443,0.00000,0.00000,204099907,16728313879,0.000,0.000,28056.100,21915.880,2026/12/01,16:08";`
	for _, exCode := range []string{"HKhsi", "HKHSI"} {
		gock.New("https://hq.sinajs.cn").Get("/list=hkHSI").
			Reply(200).BodyString(hsiBody).
			Header.Add("content-type", "application/javascript; charset=utf-8")
		q, err := QuerySecQuote(ctx, exCode)
		require.NoError(t, err, exCode)
		require.Equal(t, exCode, q.ExCode)
		require.Equal(t, "恒生指数", q.Name)
		require.Equal(t, 204099907000.0, q.Volume)
	}

	gock.New("https://hq.sinajs.cn").Get("/list=hkNOPE").
		Reply(200).BodyString(`var hq_str_hkNOPE="";`).
		Header.Add("content-type", "application/javascript; charset=utf-8")
	_, err := QuerySecQuote(ctx, "HKNOPE")
	require.ErrorIs(t, err, ErrNotFound)
	require.ErrorContains(t, err, "HKNOPE")
	require.True(t, gock.IsDone())
}
