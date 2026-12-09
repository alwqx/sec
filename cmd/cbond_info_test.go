package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/alwqx/sec/classify"
	"github.com/alwqx/sec/cmd/industry"
	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/swsresearch"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func setupFakeCBondStore(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	oldStore := industry.NewStore
	t.Cleanup(func() { industry.NewStore = oldStore })
	day := func(s string) time.Time {
		tm, _ := time.Parse(time.DateOnly, s)
		return tm
	}
	scale100, bal56, price21 := 100.0, 56.02, 21.20
	price12 := 12.51
	industry.NewStore = func(refresh bool) (*classify.Store, error) {
		return &classify.Store{
			Dir: dir, Refresh: refresh,
			FetchSW: func(context.Context) ([]swsresearch.Industry, []swsresearch.Assignment, error) {
				return []swsresearch.Industry{
						{Code: "410000", L1: "公用事业"},
						{Code: "410100", L1: "公用事业", L2: "电力"},
						{Code: "410102", L1: "公用事业", L2: "电力", L3: "水力发电"},
						{Code: "480000", L1: "银行"},
						{Code: "480300", L1: "银行", L2: "股份制银行Ⅱ"},
						{Code: "480301", L1: "银行", L2: "股份制银行Ⅱ", L3: "股份制银行Ⅲ"},
					}, []swsresearch.Assignment{
						{Stock: "600900", Start: day("2021-07-30"), Code: "410102"},
						{Stock: "600000", Start: day("2021-07-30"), Code: "480301"},
					}, nil
			},
			FetchCBonds: func(context.Context) ([]eastmoney.ConvertibleBond, error) {
				return []eastmoney.ConvertibleBond{
					{
						Code: "132026", ExCode: "SH132026", Name: "G三峡EB2",
						FullName: "三峡集团2022年绿色可交换债", BondType: "可交换债券-普通可交换债",
						Exchangeable: true, Issuer: "中国长江三峡集团有限公司",
						StockCode: "600900", StockExCode: "SH600900", StockName: "长江电力",
						ListingDate: "2022-06-08", ExpireDate: "2027-06-01",
						Rating: "AAA", IssueScale: &scale100, Balance: &bal56, TransferPrice: &price21,
					},
					{
						Code: "110059", ExCode: "SH110059", Name: "浦发转债",
						BondType: "可转债-普通可转债", Issuer: "上海浦东发展银行股份有限公司",
						StockCode: "600000", StockExCode: "SH600000", StockName: "浦发银行",
						ListingDate: "2019-11-15", DelistDate: "2025-10-28", ExpireDate: "2025-10-28",
						Expired: true, TransferPrice: &price12,
					},
					{
						Code: "117223", ExCode: "SZ117223", Name: "24明德EB",
						BondType: "可交换债券-可交换私募债", Exchangeable: true, Private: true,
						StockCode: "600900", StockExCode: "", StockName: "长江电力",
						ListingDate: "2024-05-29",
					},
					{
						Code: "125302", ExCode: "SZ125302", Name: "茂炼转债",
						BondType: "可转债-普通可转债", ListingDate: "1999-08-17", DelistDate: "2004-07-27", Expired: true,
					},
					{
						Code: "404001", ExCode: "NQ404001", Name: "蓝盾退债",
						BondType: "可转债-普通可转债", StockCode: "400194", StockExCode: "NQ400194", StockName: "R蓝盾1",
						ListingDate: "2023-09-18", DelistDate: "2024-08-20", Expired: true,
					},
				}, nil
			},
		}, nil
	}
}

func TestCBondInfoCommand(t *testing.T) {
	defer gock.Off()
	setupFakeCBondStore(t)

	// 1. 在市可交换债（裸代码：新浪搜索为空后走可转债列表）。
	mockSearch(`var suggestvalue="";`)
	data, _, err := runJSON(t, "info", "132026", "--json")
	require.NoError(t, err)
	require.Equal(t, "SH132026", data["ex_code"])
	require.Equal(t, "G三峡EB2", data["name"])
	require.Equal(t, true, data["exchangeable"])
	require.Equal(t, "在市", data["status"])
	require.Equal(t, "SH600900", data["stock_ex_code"])
	require.Equal(t, "长江电力", data["stock_name"])
	sw := data["sw_industry"].(map[string]any)
	require.Equal(t, "410102", sw["code"])
	require.Nil(t, data["sw_industry_note"])

	// 文本输出包含标的股票、换股价格与申万三级行业，-d 输出提示到 stderr。
	mockSearch(`var suggestvalue="";`)
	root := NewCLI()
	var out, errBuf bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errBuf)
	root.SetArgs([]string{"info", "G三峡EB2", "-d"})
	require.NoError(t, root.Execute())
	require.Contains(t, out.String(), "标的股票\tSH600900 长江电力")
	require.Contains(t, out.String(), "换股价格\t21.20元")
	require.Contains(t, out.String(), "申万三级\t水力发电")
	require.Contains(t, errBuf.String(), "不支持 -d")

	// 2. 已退市转债（显式带市场前缀 SH110059 直接查可转债列表，无需调用新浪搜索）。
	data, _, err = runJSON(t, "info", "SH110059", "--json")
	require.NoError(t, err)
	require.Equal(t, "浦发转债", data["name"])
	require.Equal(t, "已退市", data["status"])
	require.Equal(t, "2025-10-28", data["delist_date"])
	require.Equal(t, "SH600000", data["stock_ex_code"])
	require.Equal(t, "480301", data["sw_industry"].(map[string]any)["code"])

	// 3. 缺少正股代码时 sw_industry 为 null 并写明原因。
	data, _, err = runJSON(t, "info", "SZ125302", "--json")
	require.NoError(t, err)
	require.Nil(t, data["sw_industry"])
	require.Contains(t, data["sw_industry_note"], "缺少正股代码")

	// 4. 老三板正股（非沪深北 A 股）时明确说明原因。
	data, _, err = runJSON(t, "info", "NQ404001", "--json")
	require.NoError(t, err)
	require.Nil(t, data["sw_industry"])
	require.Contains(t, data["sw_industry_note"], "不是沪深北 A 股")

	// 5. StockExCode 为空、仅 StockCode 非空时，JSON 与文本均补齐交易所前缀。
	data, _, err = runJSON(t, "info", "SZ117223", "--json")
	require.NoError(t, err)
	require.Equal(t, "SH600900", data["stock_ex_code"])
	var fallbackOut bytes.Buffer
	printCBondInfo(&fallbackOut, cbondInfoRow{
		ExCode: "SZ117223", Name: "24明德EB", Exchangeable: true, Status: "在市",
		StockCode: "002352", StockName: "顺丰控股",
	})
	require.Contains(t, fallbackOut.String(), "标的股票\t002352 顺丰控股")

	// 6. 深市 ETF/LOF/REITs 带市场前缀（SZ159915）不被可转债分支拦截，仍走新浪搜索。
	mockSearch(`var suggestvalue="";`)
	_, _, err = runJSON(t, "info", "SZ159915", "--json")
	require.ErrorContains(t, err, "未找到证券")
	require.True(t, gock.IsDone(), "SZ159915 必须走 sina.Resolve 而非可转债直通分支")

	// 7. 文本输出检查正股缺失原因。
	var textOut bytes.Buffer
	printCBondInfo(&textOut, cbondInfoRow{
		ExCode: "SZ125302", Name: "茂炼转债", Status: "已退市", DelistDate: "2004-07-27",
		SWIndustryNote: "可转债 SZ125302（茂炼转债）缺少正股代码，无法确定所属行业",
	})
	require.Contains(t, textOut.String(), "退市日期\t2004-07-27")
	require.Contains(t, textOut.String(), "缺少正股代码")
	// 验证 JSON 编码始终包含 sw_industry 键（即使为 nil）。
	raw, err := json.Marshal(cbondInfoRow{ExCode: "SZ125302", Name: "茂炼转债", Status: "已退市"})
	require.NoError(t, err)
	require.Contains(t, string(raw), `"sw_industry":null`)
}
