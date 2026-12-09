package classify

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/swsresearch"
	"github.com/stretchr/testify/require"
)

func sampleCBonds() []eastmoney.ConvertibleBond {
	return []eastmoney.ConvertibleBond{
		{
			Code: "113050", ExCode: "SH113050", Name: "南银转债", BondType: "可转债-普通可转债",
			StockCode: "601009", StockExCode: "SH601009", StockName: "南京银行",
			ListingDate: "2021-07-01",
		},
		{
			Code: "110059", ExCode: "SH110059", Name: "浦发转债", BondType: "可转债-普通可转债",
			StockCode: "600000", StockExCode: "SH600000", StockName: "浦发银行",
			ListingDate: "2019-11-15", DelistDate: "2025-10-28", Expired: true,
		},
		{
			Code: "132026", ExCode: "SH132026", Name: "G三峡EB2", BondType: "可交换债券-普通可交换债",
			Exchangeable: true, Issuer: "中国长江三峡集团有限公司",
			StockCode: "600900", StockExCode: "SH600900", StockName: "长江电力",
			ListingDate: "2022-06-08",
		},
		{
			Code: "132018", ExCode: "SH132018", Name: "G三峡EB1", BondType: "可交换债券-普通可交换债",
			Exchangeable: true, Issuer: "中国长江三峡集团有限公司",
			StockCode: "600900", StockExCode: "SH600900", StockName: "长江电力",
			ListingDate: "2019-04-25", DelistDate: "2024-04-09", Expired: true,
		},
		{
			Code: "125302", ExCode: "SZ125302", Name: "茂炼转债", BondType: "可转债-普通可转债",
			ListingDate: "1999-08-17", DelistDate: "2004-07-27", Expired: true,
		},
		{
			Code: "404001", ExCode: "NQ404001", Name: "蓝盾退债", BondType: "可转债-普通可转债",
			StockCode: "400194", StockExCode: "NQ400194", StockName: "R蓝盾1",
			ListingDate: "2023-09-18", DelistDate: "2024-08-20", Expired: true,
		},
	}
}

func TestCBondListFindAndCodes(t *testing.T) {
	list, err := BuildCBonds(sampleCBonds(), time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC))
	require.NoError(t, err)

	for _, query := range []string{"132026", "SH132026", "sh132026", "132026.SH", "G三峡EB2", "g三峡eb2"} {
		b, ok := list.Find(query)
		require.True(t, ok, query)
		require.Equal(t, "SH132026", b.ExCode, query)
	}
	b, ok := list.Find("404001.NQ")
	require.True(t, ok)
	require.Equal(t, "蓝盾退债", b.Name)

	// FindByExCode 只匹配显式带市场前缀/后缀的代码。
	_, ok = list.FindByExCode("113050")
	require.False(t, ok)
	b, ok = list.FindByExCode("sh113050")
	require.True(t, ok)
	require.Equal(t, "南银转债", b.Name)

	// ForStock 返回同一正股的全部转债/可交换债，且忽略非 A 股正股。
	ebList := list.ForStock("SH600900")
	require.Len(t, ebList, 2)
	require.Equal(t, []string{"SH132018", "SH132026"}, []string{ebList[0].ExCode, ebList[1].ExCode})
	require.Empty(t, list.ForStock("400194"))

	// 代码段识别不与 A 股、深市 ETF/LOF/REITs（15/16/18）和沪市基金（5xxxxx）重号。
	for _, code := range []string{"113050", "SH113050", "127085.SZ", "132026", "SH132026", "SZ117223", "404001", "NQ404001", "810011", "BJ810011"} {
		require.True(t, IsBondCode(code), code)
	}
	for _, code := range []string{"600036", "SH600036", "000001", "300001", "920943", "430047", "832566", "159915", "SZ159915", "161725", "SZ161725", "180101", "SZ180101", "510300", "SH510300", "SZ110059", "浦发转债"} {
		require.False(t, IsBondCode(code), code)
	}
	require.True(t, HasExplicitBondMarket("SH110011"))
	require.True(t, HasExplicitBondMarket("110011.SH"))
	require.False(t, HasExplicitBondMarket("110011"))
	require.False(t, HasExplicitBondMarket("OF110011"))
	require.False(t, HasExplicitBondMarket("SH600036"))
	require.False(t, HasExplicitBondMarket("SZ159915"))
	require.False(t, HasExplicitBondMarket("SZ161725"))
	require.False(t, HasExplicitBondMarket("SZ180101"))

	// UnderlyingExCode / UnderlyingDisplay 在 StockExCode 缺失时退回 StockCode 并补齐交易所前缀。
	fallbackBond := eastmoney.ConvertibleBond{Code: "117223", ExCode: "SZ117223", StockCode: "002352", StockName: "顺丰控股"}
	require.Equal(t, "SZ002352", UnderlyingExCode(fallbackBond))
	require.Equal(t, "SZ002352 顺丰控股", UnderlyingDisplay(fallbackBond))

	// 同简称/同 6 位代码冲突时优先保留未退市或上市日期更新的债券。
	dupList, err := BuildCBonds([]eastmoney.ConvertibleBond{
		{Code: "126002", ExCode: "SH126002", Name: "同名转债", ListingDate: "2006-01-01", DelistDate: "2012-01-01", Expired: true},
		{Code: "126002", ExCode: "SZ126002", Name: "同名转债", ListingDate: "2024-01-01"},
	}, time.Now())
	require.NoError(t, err)
	gotDup, ok := dupList.Find("126002")
	require.True(t, ok)
	require.Equal(t, "SZ126002", gotDup.ExCode, "优先保留在市债券")
	gotDup, ok = dupList.Find("同名转债")
	require.True(t, ok)
	require.Equal(t, "SZ126002", gotDup.ExCode)
}

func TestLookupCBond(t *testing.T) {
	industries := []swsresearch.Industry{
		{Code: "410000", L1: "公用事业"},
		{Code: "410100", L1: "公用事业", L2: "电力"},
		{Code: "410102", L1: "公用事业", L2: "电力", L3: "水力发电"},
		{Code: "410104", L1: "公用事业", L2: "电力", L3: "火力发电"},
		{Code: "480000", L1: "银行"},
		{Code: "480300", L1: "银行", L2: "股份制银行Ⅱ"},
		{Code: "480301", L1: "银行", L2: "股份制银行Ⅱ", L3: "股份制银行Ⅲ"},
	}
	assignments := []swsresearch.Assignment{
		{Stock: "600900", Start: day("2021-07-30"), Code: "410104"},
		{Stock: "600900", Start: day("2023-06-01"), Code: "410102"},
		{Stock: "600000", Start: day("2021-07-30"), Code: "480301"},
	}
	d, err := BuildSW(industries, assignments, time.Now())
	require.NoError(t, err)

	list, err := BuildCBonds(sampleCBonds(), time.Now())
	require.NoError(t, err)

	// 可交换债按标的股票在不同日期取当时归属。
	eb, _ := list.Find("132026")
	a, err := d.LookupCBond(eb, "2023-05-31")
	require.NoError(t, err)
	require.Equal(t, "410104", a.Code)
	require.Equal(t, "火力发电", a.Level(3))
	require.Equal(t, "长江电力", a.Name)

	a, err = d.LookupCBond(eb, "2023-06-01")
	require.NoError(t, err)
	require.Equal(t, "410102", a.Code)
	require.Equal(t, "水力发电", a.Level(3))

	// 已退市转债依然能查到正股行业。
	delisted, _ := list.Find("110059")
	a, err = d.LookupCBond(delisted, "2026-12-09")
	require.NoError(t, err)
	require.Equal(t, "银行", a.Level(1))
	require.Equal(t, "股份制银行Ⅲ", a.Level(3))

	// 正股在行业数据集里查不到时，说明是正股没有归属记录。
	missingStockRecord, _ := list.Find("113050")
	_, err = d.LookupCBond(missingStockRecord, "2026-12-09")
	require.ErrorIs(t, err, ErrNotFound)
	require.ErrorContains(t, err, "SH601009")
	require.ErrorContains(t, err, "南京银行")

	// 转债缺少正股代码时明确说明。
	noStock, _ := list.Find("125302")
	_, err = d.LookupCBond(noStock, "2026-12-09")
	require.ErrorIs(t, err, ErrNoUnderlying)
	require.ErrorContains(t, err, "茂炼转债")

	// 正股不是沪深北 A 股（老三板 .NQ）时明确说明。
	nq, _ := list.Find("404001")
	_, err = d.LookupCBond(nq, "2026-12-09")
	require.ErrorIs(t, err, ErrNonAShareUnderlying)
	require.ErrorContains(t, err, "NQ400194")
}

func TestCBondMembers(t *testing.T) {
	list, err := BuildCBonds(sampleCBonds(), time.Now())
	require.NoError(t, err)

	members := []Member{
		{Security: "600900", ExCode: "SH600900", Name: "长江电力", Code: "410102", StartDate: "2021-07-30"},
		{Security: "600000", ExCode: "SH600000", Name: "浦发银行", Code: "480301", StartDate: "2021-07-30"},
	}

	// 2026-12-09：G三峡EB2 在市，G三峡EB1 和 浦发转债 已退市。
	got := CBondMembers(list, members, "2026-12-09", false)
	require.Len(t, got, 1)
	require.Equal(t, "SH132026", got[0].Bond.ExCode)
	require.True(t, got[0].Active)

	// 2023-01-01：G三峡EB1、G三峡EB2 和 浦发转债 都处于存续期。
	got = CBondMembers(list, members, "2023-01-01", false)
	require.Len(t, got, 3)
	require.Equal(t, []string{"SH110059", "SH132018", "SH132026"}, []string{got[0].Bond.ExCode, got[1].Bond.ExCode, got[2].Bond.ExCode})

	// 2021-01-01：G三峡EB2 尚未上市（2022-06-08 上市），不出现，避免前视偏差。
	got = CBondMembers(list, members, "2021-01-01", false)
	require.Len(t, got, 2)
	require.Equal(t, []string{"SH110059", "SH132018"}, []string{got[0].Bond.ExCode, got[1].Bond.ExCode})

	// includeInactive=true 保留已退市债券并标记 Active=false。
	got = CBondMembers(list, members, "2026-12-09", true)
	require.Len(t, got, 3)
	require.False(t, got[0].Active, "SH110059 已退市")
	require.False(t, got[1].Active, "SH132018 已退市")
	require.True(t, got[2].Active, "SH132026 在市")
}

func TestStoreLoadCBonds(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	calls := 0
	var fetchErr error
	store := &Store{
		Dir: dir,
		Now: func() time.Time { return now },
		FetchCBonds: func(context.Context) ([]eastmoney.ConvertibleBond, error) {
			calls++
			if fetchErr != nil {
				return nil, fetchErr
			}
			return sampleCBonds(), nil
		},
	}

	// 首次拉取并落盘，有效期内复用缓存。
	list, err := store.LoadCBonds(context.Background())
	require.NoError(t, err)
	require.Len(t, list.Bonds, 6)
	require.Equal(t, 1, calls)

	now = now.Add(12 * time.Hour)
	list, err = store.LoadCBonds(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, calls, "24 小时有效期内直接读本地")

	// 过期后重新获取；上游失败时退回本地旧数据。
	now = now.Add(24 * time.Hour)
	fetchErr = errors.New("网络超时")
	list, err = store.LoadCBonds(context.Background())
	require.NoError(t, err)
	require.Len(t, list.Bonds, 6)
	require.Equal(t, 2, calls)

	// 强制刷新对同一个 Store 只生效一次。
	fetchErr = nil
	store.Refresh = true
	_, err = store.LoadCBonds(context.Background())
	require.NoError(t, err)
	require.Equal(t, 3, calls)
	_, err = store.LoadCBonds(context.Background())
	require.NoError(t, err)
	require.Equal(t, 3, calls, "同一 Store 的 Refresh 只刷新一次")

	// 本地缓存损坏时自动重新拉取。
	require.NoError(t, os.WriteFile(store.cbondsPath(), []byte("{broken"), 0o600))
	store.Refresh = false
	store.refreshedCBonds = false
	list, err = store.LoadCBonds(context.Background())
	require.NoError(t, err)
	require.Len(t, list.Bonds, 6)
	require.Equal(t, 4, calls)

	// 本地残留空列表且上游失败时报错，不能静默返回空列表。
	require.NoError(t, os.WriteFile(store.cbondsPath(), []byte(`{"fetched_at":"2026-12-09T10:00:00Z","bonds":[]}`), 0o600))
	fetchErr = errors.New("网络超时")
	_, err = store.LoadCBonds(context.Background())
	require.ErrorContains(t, err, "网络超时")
}
