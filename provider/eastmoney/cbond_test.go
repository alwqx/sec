package eastmoney

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func TestParseConvertibleBonds(t *testing.T) {
	infoRows := []map[string]any{
		{
			"SECUCODE": "111027.SH", "SECURITY_CODE": "111027", "BOND_NAME_ABBR": "百龙转债",
			"BOND_NAME": "山东百龙创园生物科技股份有限公司可转换公司债券", "BOND_TYPE": "可转债-普通可转债",
			"ISSUE_NAME": "山东百龙创园生物科技股份有限公司", "LISTING_DATE": "2026-12-03 00:00:00",
			"DELIST_DATE": nil, "EXPIRE_DATE": "2032-11-16 00:00:00", "IS_EXPIRE": "0",
			"BOND_RATING": "AA", "ISSUE_SCALE": 7.48, "REMAINVOL_F": 7.48,
		},
		{
			"SECUCODE": "110059.SH", "SECURITY_CODE": "110059", "BOND_NAME_ABBR": "浦发转债",
			"BOND_TYPE": "可转债-普通可转债", "ISSUE_NAME": "上海浦东发展银行股份有限公司",
			"LISTING_DATE": "2019-11-15 00:00:00", "DELIST_DATE": "2025-10-28 00:00:00",
			"EXPIRE_DATE": "2025-10-28 00:00:00", "IS_EXPIRE": "1",
			"BOND_RATING": "AAA", "ISSUE_SCALE": 500.0, "REMAINVOL_F": 0.0,
		},
		{
			"SECUCODE": "132026.SH", "SECURITY_CODE": "132026", "BOND_NAME_ABBR": "G三峡EB2",
			"BOND_TYPE": "可交换债券-普通可交换债", "ISSUE_NAME": "中国长江三峡集团有限公司",
			"LISTING_DATE": "2022-06-08 00:00:00", "DELIST_DATE": nil,
			"EXPIRE_DATE": "2027-06-01 00:00:00", "IS_EXPIRE": "0",
			"BOND_RATING": "AAA", "ISSUE_SCALE": 100.0, "REMAINVOL_F": 56.02,
		},
		{
			"SECUCODE": "117223.SZ", "SECURITY_CODE": "117223", "BOND_NAME_ABBR": "24明德EB",
			"BOND_TYPE": "可交换债券-可交换私募债", "ISSUE_NAME": "深圳明德控股发展有限公司",
			"LISTING_DATE": "2024-05-29 00:00:00", "DELIST_DATE": nil,
			"EXPIRE_DATE": "2027-05-20 00:00:00", "IS_EXPIRE": "0",
		},
		{
			"SECUCODE": "125302.SZ", "SECURITY_CODE": "125302", "BOND_NAME_ABBR": "茂炼转债",
			"BOND_TYPE": "可转债-普通可转债", "LISTING_DATE": "1999-08-17 00:00:00",
			"DELIST_DATE": "2004-07-27 00:00:00", "IS_EXPIRE": "1",
		},
		{
			"SECUCODE": "404001.NQ", "SECURITY_CODE": "404001", "BOND_NAME_ABBR": "蓝盾退债",
			"BOND_TYPE": "可转债-普通可转债", "LISTING_DATE": "2023-09-18 00:00:00",
			"DELIST_DATE": "2024-08-20 00:00:00", "IS_EXPIRE": "1",
		},
		{
			// 区域股权交易中心的私募债，6 位代码和创业板股票 300001 重号，应过滤掉。
			"SECUCODE": "300001.ZYEE", "SECURITY_CODE": "300001", "BOND_NAME_ABBR": "某区域私募转债",
			"BOND_TYPE": "可转债-私募可转债",
		},
	}
	clauseRows := []map[string]any{
		{"SECUCODE": "111027.SH", "CONVERT_SECUCODE": "605016.SH", "CONVERT_SECURITY_CODE": "605016", "CONVERT_SECUNAME": "百龙创园", "TRANSFER_PRICE": 19.42},
		{"SECUCODE": "110059.SH", "CONVERT_SECUCODE": "600000.SH", "CONVERT_SECURITY_CODE": "600000", "CONVERT_SECUNAME": "浦发银行", "TRANSFER_PRICE": 12.51},
		{"SECUCODE": "132026.SH", "CONVERT_SECUCODE": "600900.SH", "CONVERT_SECURITY_CODE": "600900", "CONVERT_SECUNAME": "长江电力", "TRANSFER_PRICE": 21.2},
		{"SECUCODE": "117223.SZ", "CONVERT_SECUCODE": "", "CONVERT_SECURITY_CODE": "002352", "CONVERT_SECUNAME": "顺丰控股"},
		{"SECUCODE": "404001.NQ", "CONVERT_SECUCODE": "400194.NQ", "CONVERT_SECURITY_CODE": "400194", "CONVERT_SECUNAME": "R蓝盾1"},
	}

	bonds, err := parseConvertibleBonds(infoRows, clauseRows)
	require.NoError(t, err)
	require.Len(t, bonds, 6, "区域股权交易中心的 300001.ZYEE 应被过滤")

	byEx := map[string]ConvertibleBond{}
	for _, b := range bonds {
		byEx[b.ExCode] = b
	}

	cb := byEx["SH111027"]
	require.Equal(t, "百龙转债", cb.Name)
	require.Equal(t, "605016", cb.StockCode)
	require.Equal(t, "SH605016", cb.StockExCode)
	require.Equal(t, "百龙创园", cb.StockName)
	require.Equal(t, "2026-12-03", cb.ListingDate)
	require.Empty(t, cb.DelistDate)
	require.False(t, cb.Exchangeable)
	require.False(t, cb.Private)
	require.NotNil(t, cb.TransferPrice)
	require.InDelta(t, 19.42, *cb.TransferPrice, 1e-9)

	delisted := byEx["SH110059"]
	require.Equal(t, "2025-10-28", delisted.DelistDate)
	require.True(t, delisted.Expired)

	eb := byEx["SH132026"]
	require.True(t, eb.Exchangeable)
	require.False(t, eb.Private)
	require.Equal(t, "SH600900", eb.StockExCode)
	require.Equal(t, "长江电力", eb.StockName)

	privEB := byEx["SZ117223"]
	require.True(t, privEB.Exchangeable)
	require.True(t, privEB.Private)
	require.Equal(t, "002352", privEB.StockCode, "CONVERT_SECUCODE 为空时退回 CONVERT_SECURITY_CODE")
	require.Empty(t, privEB.StockExCode)

	noStock := byEx["SZ125302"]
	require.Empty(t, noStock.StockCode)
	require.Empty(t, noStock.StockExCode)

	nq := byEx["NQ404001"]
	require.Equal(t, "NQ400194", nq.StockExCode)

	_, err = parseConvertibleBonds(nil, nil)
	require.ErrorContains(t, err, "为空")
}

func TestConvertibleBondLifecycle(t *testing.T) {
	active := ConvertibleBond{Code: "111027", ExCode: "SH111027", ListingDate: "2026-12-03", ExpireDate: "2032-11-16"}
	require.False(t, active.ActiveOn("2026-12-02"))
	require.Equal(t, "未上市", active.StatusOn("2026-12-02"))
	require.True(t, active.ActiveOn("2026-12-03"))
	require.Equal(t, "在市", active.StatusOn("2026-12-03"))
	require.Equal(t, "可转债", active.TypeLabel())

	delisted := ConvertibleBond{Code: "110059", ExCode: "SH110059", ListingDate: "2019-11-15", DelistDate: "2025-10-28", Expired: true}
	require.Equal(t, "2025-10-28", delisted.EndDate())
	require.True(t, delisted.ActiveOn("2025-10-27"))
	require.Equal(t, "在市", delisted.StatusOn("2025-10-27"), "退市前即使 Expired 为 true 也应在市")
	require.False(t, delisted.ActiveOn("2025-10-28"), "退市当天起不再在市")
	require.Equal(t, "已退市", delisted.StatusOn("2025-10-28"))

	expiredNoDelist := ConvertibleBond{Code: "128044", ExCode: "SZ128044", ListingDate: "2018-09-04", ExpireDate: "2024-08-14", Expired: true}
	require.Equal(t, "2024-08-14", expiredNoDelist.EndDate())
	require.True(t, expiredNoDelist.ActiveOn("2024-08-13"))
	require.False(t, expiredNoDelist.ActiveOn("2024-08-14"))
	require.Equal(t, "已到期", expiredNoDelist.StatusOn("2024-08-14"))

	eb := ConvertibleBond{Exchangeable: true, Private: true}
	require.Equal(t, "私募可交换债", eb.TypeLabel())
	require.False(t, eb.ActiveOn("2026-12-09"), "没有上市日期的不算在市")
	require.Equal(t, "未上市", eb.StatusOn("2026-12-09"))

	// 无退市日期且无到期日期、但已标记过期时，早于上市日期的历史查询仍应返回未上市。
	expiredNoDates := ConvertibleBond{Code: "124001", ExCode: "SZ124001", ListingDate: "2020-01-01", Expired: true}
	require.Equal(t, "未上市", expiredNoDates.StatusOn("2019-12-31"))
	require.Equal(t, "已到期", expiredNoDates.StatusOn("2020-01-01"))
}

func TestGetConvertibleBondsPagination(t *testing.T) {
	defer gock.Off()

	gock.New("https://datacenter-web.eastmoney.com").Get("/api/data/v1/get").
		MatchParam("reportName", reportBondInfo).MatchParam("sortColumns", "SECUCODE").MatchParam("pageNumber", "1").
		Reply(200).JSON(map[string]any{
		"code": 0, "success": true,
		"result": map[string]any{
			"pages": 2, "count": 2,
			"data": []map[string]any{
				{"SECUCODE": "110059.SH", "SECURITY_CODE": "110059", "BOND_NAME_ABBR": "浦发转债", "BOND_TYPE": "可转债-普通可转债", "LISTING_DATE": "2019-11-15 00:00:00", "DELIST_DATE": "2025-10-28 00:00:00", "IS_EXPIRE": "1"},
			},
		},
	})
	gock.New("https://datacenter-web.eastmoney.com").Get("/api/data/v1/get").
		MatchParam("reportName", reportBondInfo).MatchParam("sortColumns", "SECUCODE").MatchParam("pageNumber", "2").
		Reply(200).JSON(map[string]any{
		"code": 0, "success": true,
		"result": map[string]any{
			"pages": 2, "count": 2,
			"data": []map[string]any{
				{"SECUCODE": "132026.SH", "SECURITY_CODE": "132026", "BOND_NAME_ABBR": "G三峡EB2", "BOND_TYPE": "可交换债券-普通可交换债", "LISTING_DATE": "2022-06-08 00:00:00", "IS_EXPIRE": "0"},
			},
		},
	})
	gock.New("https://datacenter-web.eastmoney.com").Get("/api/data/v1/get").
		MatchParam("reportName", reportBondCBClause).MatchParam("sortColumns", "SECUCODE").MatchParam("pageNumber", "1").
		Reply(200).JSON(map[string]any{
		"code": 0, "success": true,
		"result": map[string]any{
			"pages": 1, "count": 2,
			"data": []map[string]any{
				{"SECUCODE": "110059.SH", "CONVERT_SECUCODE": "600000.SH", "CONVERT_SECUNAME": "浦发银行"},
				{"SECUCODE": "132026.SH", "CONVERT_SECUCODE": "600900.SH", "CONVERT_SECUNAME": "长江电力"},
			},
		},
	})

	bonds, err := GetConvertibleBonds(context.Background())
	require.NoError(t, err)
	require.Len(t, bonds, 2)
	require.Equal(t, "SH110059", bonds[0].ExCode)
	require.Equal(t, "SH600000", bonds[0].StockExCode)
	require.Equal(t, "SH132026", bonds[1].ExCode)
	require.True(t, bonds[1].Exchangeable)
	require.Equal(t, "SH600900", bonds[1].StockExCode)
	require.True(t, gock.IsDone())
}

func TestGetConvertibleBondsErrors(t *testing.T) {
	defer gock.Off()

	// RPT_BOND_CB_CLAUSE 异常返回空结果时必须报错，不能覆盖出无正股的缓存。
	gock.New("https://datacenter-web.eastmoney.com").Get("/api/data/v1/get").
		MatchParam("reportName", reportBondInfo).MatchParam("pageNumber", "1").
		Reply(200).JSON(map[string]any{
		"code": 0, "success": true,
		"result": map[string]any{
			"pages": 1, "count": 1,
			"data": []map[string]any{
				{"SECUCODE": "110059.SH", "SECURITY_CODE": "110059", "BOND_NAME_ABBR": "浦发转债", "BOND_TYPE": "可转债-普通可转债"},
			},
		},
	})
	gock.New("https://datacenter-web.eastmoney.com").Get("/api/data/v1/get").
		MatchParam("reportName", reportBondCBClause).MatchParam("pageNumber", "1").
		Reply(200).JSON(map[string]any{"code": datacenterEmptyCode, "success": false})
	_, err := GetConvertibleBonds(context.Background())
	require.ErrorContains(t, err, "转股条款列表为空")

	// 分页总数超过上限时在第一页立即失败。
	gock.New("https://datacenter-web.eastmoney.com").Get("/api/data/v1/get").
		MatchParam("reportName", reportBondInfo).MatchParam("pageNumber", "1").
		Reply(200).JSON(map[string]any{
		"code": 0, "success": true,
		"result": map[string]any{"pages": cbondMaxPages + 1, "count": 99999, "data": []map[string]any{}},
	})
	_, err = GetConvertibleBonds(context.Background())
	require.ErrorContains(t, err, "超过上限")
	require.True(t, gock.IsDone())
}
