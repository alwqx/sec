package classify

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/alwqx/sec/provider/csindex"
	"github.com/alwqx/sec/provider/swsresearch"
	"github.com/alwqx/sec/utils"
	"github.com/stretchr/testify/require"
)

func day(text string) time.Time {
	t, err := time.Parse(time.DateOnly, text)
	if err != nil {
		panic(err)
	}
	return t
}

func swIndustries() []swsresearch.Industry {
	return []swsresearch.Industry{
		{Code: "270000", L1: "电子"},
		{Code: "270100", L1: "电子", L2: "半导体"},
		{Code: "270101", L1: "电子", L2: "半导体", L3: "分立器件"},
		{Code: "270102", L1: "电子", L2: "半导体", L3: "半导体材料"},
		{Code: "430000", L1: "房地产"},
		{Code: "430100", L1: "房地产", L2: "房地产开发"},
		{Code: "430101", L1: "房地产", L2: "房地产开发", L3: "住宅开发"},
		{Code: "480000", L1: "银行"},
		{Code: "480300", L1: "银行", L2: "股份制银行Ⅱ"},
		{Code: "480301", L1: "银行", L2: "股份制银行Ⅱ", L3: "股份制银行Ⅲ"},
	}
}

func swAssignments() []swsresearch.Assignment {
	a := func(stock, start, code string) swsresearch.Assignment {
		return swsresearch.Assignment{Stock: stock, Start: day(start), Code: code, Updated: day("2026-12-04")}
	}
	return []swsresearch.Assignment{
		// 旧版代码 440101、480101，2021-07-30 换成新版代码。
		a("000001", "2014-02-21", "480101"), a("000001", "1991-04-03", "440101"), a("000001", "2021-07-30", "480301"),
		// 一条记录跨过 2021-07-30：之前算旧版，之后算新版。
		a("000002", "1991-01-29", "430101"),
		// 2023-01-01 起从半导体材料调到分立器件。
		a("600584", "2003-06-03", "270102"), a("600584", "2023-01-01", "270101"),
		// 2021 版实施后上市。
		a("688981", "2022-07-16", "270101"),
		// 跨过实施日期、但代码不在 2021 版代码表里：整段算旧版。
		a("000006", "2015-10-01", "210202"),
	}
}

func buildSW(t *testing.T) *Dataset {
	t.Helper()
	d, err := BuildSW(swIndustries(), swAssignments(), day("2026-12-08"))
	require.NoError(t, err)
	return d
}

func TestBuildSW(t *testing.T) {
	d := buildSW(t)
	require.Equal(t, SW2021, d.Scheme)
	require.Equal(t, "2026-12-04", d.DataDate)
	require.Equal(t, SW2021Since, d.Since)
	require.Equal(t, 3, d.MaxLevel())
	require.Equal(t, Industry{Code: "270101", Name: "分立器件", Level: 3, ParentCode: "270100"}, findIndustry(t, d, "270101"))
	require.Contains(t, d.Memberships, Membership{Security: "000002", Code: "430101", StartDate: SW2021Since})
	require.Contains(t, d.Legacy, Membership{Security: "000002", Code: "430101", StartDate: "1991-01-29", EndDate: SW2021Since})
	require.Contains(t, d.Legacy, Membership{Security: "000001", Code: "480101", StartDate: "2014-02-21", EndDate: SW2021Since})
	// 2021-07-30 起有效、代码表里却没有的代码：之前的部分算旧版，之后仍算 2021 版归属，并记下这个代码。
	require.Contains(t, d.Legacy, Membership{Security: "000006", Code: "210202", StartDate: "2015-10-01", EndDate: SW2021Since})
	require.Contains(t, d.Memberships, Membership{Security: "000006", Code: "210202", StartDate: SW2021Since})
	require.Equal(t, []string{"210202"}, d.UnknownCodes)
	require.Contains(t, d.Memberships, Membership{Security: "600584", Code: "270102", StartDate: SW2021Since, EndDate: "2023-01-01"})
}

func findIndustry(t *testing.T, d *Dataset, code string) Industry {
	t.Helper()
	item, err := d.Find(code)
	require.NoError(t, err)
	return item
}

func TestBuildSWRejectsBadTable(t *testing.T) {
	_, err := BuildSW(append(swIndustries(), swsresearch.Industry{Code: "480000", L1: "银行"}), swAssignments(), time.Now())
	require.ErrorContains(t, err, "重复")
	_, err = BuildSW([]swsresearch.Industry{{Code: "270101", L1: "电子", L2: "半导体", L3: "分立器件"}}, swAssignments(), time.Now())
	require.ErrorContains(t, err, "不在代码表里")
	_, err = BuildSW(swIndustries(), nil, time.Now())
	require.ErrorContains(t, err, "没有 2021 版")
}

func TestLookupByDate(t *testing.T) {
	d := buildSW(t)
	// 调整前一天还是半导体材料，调整当天起是分立器件。
	before, err := d.Lookup("SH600584", "2022-12-31")
	require.NoError(t, err)
	require.Equal(t, "270102", before.Code)
	require.Equal(t, []string{"电子", "半导体", "半导体材料"}, []string{before.Level(1), before.Level(2), before.Level(3)})
	require.Equal(t, "2023-01-01", before.EndDate)
	require.Equal(t, "SH600584", before.ExCode)

	on, err := d.Lookup("600584.SH", "2023-01-01")
	require.NoError(t, err)
	require.Equal(t, "270101", on.Code)
	require.Equal(t, "分立器件", on.Level(3))
	require.Equal(t, "", on.EndDate)
	require.Equal(t, "", on.Level(4))

	// 实施日当天就是新版代码，前一天是旧版代码。
	first, err := d.Lookup("000001", SW2021Since)
	require.NoError(t, err)
	require.Equal(t, "480301", first.Code)
	require.False(t, first.Legacy)
	legacy, err := d.Lookup("000001", "2021-07-29")
	require.NoError(t, err)
	require.True(t, legacy.Legacy)
	require.Equal(t, "480101", legacy.Code)
	require.Empty(t, legacy.Levels)
	legacy, err = d.Lookup("sz000001", "2000-01-01")
	require.NoError(t, err)
	require.Equal(t, "440101", legacy.Code)

	// 上市前没有记录。
	_, err = d.Lookup("688981", "2022-07-15")
	require.ErrorIs(t, err, ErrNotFound)
	_, err = d.Lookup("688981", "1990-01-01")
	require.ErrorIs(t, err, ErrNotFound)
	// 代码不在代码表里：返回代码，没有名称，标出 UnknownCode。
	unknown, err := d.Lookup("000006", "2026-01-01")
	require.NoError(t, err)
	require.True(t, unknown.UnknownCode)
	require.Equal(t, "210202", unknown.Code)
	require.Equal(t, []Industry{{Code: "210202"}}, unknown.Levels)
	require.False(t, first.UnknownCode)
	_, err = d.Lookup("HK00700", "2026-01-01")
	require.ErrorContains(t, err, "不是 A 股代码")
}

func TestMembersByDate(t *testing.T) {
	d := buildSW(t)
	semi, err := d.Find("半导体")
	require.NoError(t, err)
	require.Equal(t, "270100", semi.Code)

	members, err := d.Members("270100", "2022-12-31")
	require.NoError(t, err)
	require.Len(t, members, 2)
	require.Equal(t, "600584", members[0].Security)
	require.Equal(t, "270102", members[0].Code)
	require.Equal(t, "688981", members[1].Security)

	// 调整前后：分立器件在调整当天多了 600584，半导体材料少了它。
	members, err = d.Members("270101", "2022-12-31")
	require.NoError(t, err)
	require.Len(t, members, 1)
	members, err = d.Members("270101", "2023-01-01")
	require.NoError(t, err)
	require.Len(t, members, 2)
	members, err = d.Members("270102", "2023-01-01")
	require.NoError(t, err)
	require.Empty(t, members)

	// 一级行业包含全部下级。
	members, err = d.Members("270000", "2026-12-01")
	require.NoError(t, err)
	require.Len(t, members, 2)

	_, err = d.Members("270100", "2021-07-29")
	require.ErrorIs(t, err, ErrBeforeSince)
	_, err = d.Members("999999", "2026-12-01")
	require.ErrorContains(t, err, "没有代码")
}

func TestFind(t *testing.T) {
	d := buildSW(t)
	_, err := d.Find("不存在")
	require.ErrorContains(t, err, "没有")
	// 重名时取级别高的。
	d.Industries = append(d.Industries, Industry{Code: "480302", Name: "银行", Level: 3, ParentCode: "480300"})
	d.reindex()
	item, err := d.Find("银行")
	require.NoError(t, err)
	require.Equal(t, "480000", item.Code)
	// 同级重名时报错。
	d.Industries = append(d.Industries, Industry{Code: "490000", Name: "银行", Level: 1})
	d.reindex()
	_, err = d.Find("银行")
	require.ErrorContains(t, err, "多个")
	require.Len(t, d.Level(1), 4)
	require.Len(t, d.Level(0), len(d.Industries))
}

func csiRow(code, name, c1, c2, c3, c4, csrc1, csrc2 string) csindex.Classification {
	return csindex.Classification{SecurityCode: code, SecurityName: name,
		Cics1stCode: c1, Cics1stName: "一级" + c1, Cics2ndCode: c2, Cics2ndName: "二级" + c2,
		Cics3rdCode: c3, Cics3rdName: "三级" + c3, Cics4thCode: c4, Cics4thName: "四级" + c4,
		Csrc1stCode: csrc1, Csrc1stName: "门类" + csrc1, Csrc2ndCode: csrc2, Csrc2ndName: "大类" + csrc2}
}

func TestNewCSISnapshot(t *testing.T) {
	snap := NewCSISnapshot([]csindex.Classification{
		csiRow("000001", "平安银行", "40", "4010", "401010", "40101010", "J", "66"),
		csiRow("0700.HK", "腾讯控股", "50", "5020", "502010", "50201010", "NA", "NA"),
		csiRow("920001", "纬达光电", "20", "2010", "201010", "20101010", "NA", "NA"),
	}, "2026-12-08")
	require.Len(t, snap.Names, 2)
	require.Equal(t, "40101010", snap.CSI.current["000001"])
	require.Equal(t, Industry{Code: "401010", Name: "三级401010", Level: 3, ParentCode: "4010"}, snap.CSI.industries["401010"])
	require.Equal(t, "J66", snap.CSRC.current["000001"])
	require.Equal(t, Industry{Code: "J66", Name: "大类66", Level: 2, ParentCode: "J"}, snap.CSRC.industries["J66"])
	// 没有证监会行业的证券不进证监会口径。
	_, ok := snap.CSRC.current["920001"]
	require.False(t, ok)
}

func TestMergeSnapshotHistory(t *testing.T) {
	first := NewCSISnapshot([]csindex.Classification{
		csiRow("000001", "平安银行", "40", "4010", "401010", "40101010", "J", "66"),
		csiRow("600584", "长电科技", "45", "4530", "453010", "45301010", "C", "39"),
		csiRow("600000", "浦发银行", "40", "4010", "401010", "40101010", "J", "66"),
	}, "2026-06-01")
	d1, err := MergeSnapshot(nil, CSI, first, day("2026-06-01"))
	require.NoError(t, err)
	require.Equal(t, "2026-06-01", d1.Since)
	require.Equal(t, 4, d1.MaxLevel())

	// 第二次快照：600584 换了四级行业，600000 不见了（退市或上游漏了），新增 688981。
	second := NewCSISnapshot([]csindex.Classification{
		csiRow("000001", "平安银行", "40", "4010", "401010", "40101010", "J", "66"),
		csiRow("600584", "长电科技", "45", "4530", "453010", "45301020", "C", "39"),
		csiRow("688981", "中芯国际", "45", "4530", "453010", "45301020", "C", "39"),
	}, "2026-09-01")
	d2, err := MergeSnapshot(d1, CSI, second, day("2026-09-01"))
	require.NoError(t, err)
	require.Equal(t, "2026-06-01", d2.Since)
	require.Equal(t, "2026-09-01", d2.DataDate)
	require.Len(t, d1.Memberships, 3, "不修改 prev")

	a, err := d2.Lookup("600584", "2026-08-31")
	require.NoError(t, err)
	require.Equal(t, "45301010", a.Code)
	require.Equal(t, []string{"一级45", "二级4530", "三级453010", "四级45301010"}, []string{a.Level(1), a.Level(2), a.Level(3), a.Level(4)})
	a, err = d2.Lookup("600584", "2026-09-01")
	require.NoError(t, err)
	require.Equal(t, "45301020", a.Code)
	require.Equal(t, "长电科技", a.Name)
	a, err = d2.Lookup("000001", "2026-12-31")
	require.NoError(t, err)
	require.Equal(t, "2026-06-01", a.StartDate, "没变的记录保留原开始日期")

	// 只缺一次：先不结束记录，记进 Missing。
	_, err = d2.Lookup("600000", "2026-09-01")
	require.NoError(t, err)
	require.Equal(t, map[string]string{"600000": "2026-09-01"}, d2.Missing)
	_, err = d2.Lookup("688981", "2026-08-31")
	require.ErrorIs(t, err, ErrNotFound)
	_, err = d2.Lookup("000001", "2026-05-31")
	require.ErrorIs(t, err, ErrBeforeSince)

	members, err := d2.Members("4530", "2026-09-01")
	require.NoError(t, err)
	require.Len(t, members, 2)
	require.Equal(t, "中芯国际", members[1].Name)
	members, err = d2.Members("40", "2026-07-01")
	require.NoError(t, err)
	require.Len(t, members, 2)

	// 同一天再次快照，以最后一次为准：600584 改回原行业，当天开始的记录被丢掉，结束的记录恢复。
	again, err := MergeSnapshot(d2, CSI, NewCSISnapshot([]csindex.Classification{
		csiRow("000001", "平安银行", "40", "4010", "401010", "40101010", "J", "66"),
		csiRow("600584", "长电科技", "45", "4530", "453010", "45301010", "C", "39"),
		csiRow("688981", "中芯国际", "45", "4530", "453010", "45301020", "C", "39"),
	}, "2026-09-01"), day("2026-09-01"))
	require.NoError(t, err)
	var history []Membership
	for _, m := range again.Memberships {
		if m.Security == "600584" {
			history = append(history, m)
		}
	}
	require.Equal(t, []Membership{{Security: "600584", Code: "45301010", StartDate: "2026-06-01"}}, history)
	require.Equal(t, map[string]string{"600000": "2026-09-01"}, again.Missing, "同一天再次缺失不算确认")

	// 下一次快照仍然缺失：在第一次缺失的日期结束。
	third, err := MergeSnapshot(again, CSI, NewCSISnapshot([]csindex.Classification{
		csiRow("000001", "平安银行", "40", "4010", "401010", "40101010", "J", "66"),
	}, "2026-12-01"), day("2026-12-01"))
	require.NoError(t, err)
	_, err = third.Lookup("600000", "2026-09-01")
	require.ErrorIs(t, err, ErrNotFound)
	_, err = third.Lookup("600000", "2026-08-31")
	require.NoError(t, err)
	require.Equal(t, map[string]string{"600584": "2026-12-01", "688981": "2026-12-01"}, third.Missing)

	// 只缺一次后又出现：历史里没有空档。
	gap, err := MergeSnapshot(d1, CSI, NewCSISnapshot([]csindex.Classification{
		csiRow("600584", "长电科技", "45", "4530", "453010", "45301010", "C", "39"),
	}, "2026-07-01"), day("2026-07-01"))
	require.NoError(t, err)
	back, err := MergeSnapshot(gap, CSI, NewCSISnapshot([]csindex.Classification{
		csiRow("000001", "平安银行", "40", "4010", "401010", "40101010", "J", "66"),
		csiRow("600584", "长电科技", "45", "4530", "453010", "45301010", "C", "39"),
		csiRow("600000", "浦发银行", "40", "4010", "401010", "40101010", "J", "66"),
	}, "2026-08-01"), day("2026-08-01"))
	require.NoError(t, err)
	require.Empty(t, back.Missing)
	var cmb []Membership
	for _, m := range back.Memberships {
		if m.Security == "000001" {
			cmb = append(cmb, m)
		}
	}
	require.Equal(t, []Membership{{Security: "000001", Code: "40101010", StartDate: "2026-06-01"}}, cmb)

	// 证监会口径用同一次快照。
	csrc, err := MergeSnapshot(nil, CSRC, second, day("2026-09-01"))
	require.NoError(t, err)
	a, err = csrc.Lookup("600584", "2026-09-01")
	require.NoError(t, err)
	require.Equal(t, "C39", a.Code)
	require.Equal(t, []string{"门类C", "大类39"}, []string{a.Level(1), a.Level(2)})

	_, err = MergeSnapshot(d2, CSI, first, day("2026-06-01"))
	require.ErrorContains(t, err, "早于")
	_, err = MergeSnapshot(nil, SW2021, first, time.Now())
	require.Error(t, err)
	_, err = MergeSnapshot(nil, CSI, NewCSISnapshot(nil, "2026-06-01"), time.Now())
	require.ErrorContains(t, err, "空的")
}

func TestParseScheme(t *testing.T) {
	for text, want := range map[string]Scheme{"sw": SW2021, "SW2021": SW2021, "申万": SW2021, "csi": CSI, "中证": CSI, "csrc": CSRC, "证监会": CSRC, "gics": GICS} {
		got, err := ParseScheme(text)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	_, err := ParseScheme("hsics")
	require.Error(t, err)
	require.Equal(t, "申万2021", SW2021.Label())
}

func TestParseDate(t *testing.T) {
	today := utils.ShanghaiToday().Format(time.DateOnly)
	for _, text := range []string{"", "   "} {
		date, err := ParseDate(text)
		require.NoError(t, err)
		require.Equal(t, today, date)
	}
	for _, text := range []string{"20230101", "2023-01-01", " 2023-01-01 ", " 20230101 "} {
		date, err := ParseDate(text)
		require.NoError(t, err)
		require.Equal(t, "2023-01-01", date)
	}
	for _, text := range []string{"01/01/2023", "2023-13-01", "not-a-date"} {
		_, err := ParseDate(text)
		require.EqualError(t, err, "--date \""+text+"\" 格式不对，应为 YYYYMMDD 或 YYYY-MM-DD")
	}
}

func TestNormalizeSecurity(t *testing.T) {
	for _, text := range []string{"600036", "SH600036", "sh600036", "600036.SH", " 600036 "} {
		code, ok := NormalizeSecurity(text)
		require.True(t, ok, text)
		require.Equal(t, "600036", code)
	}
	for _, text := range []string{"HK00700", "AAPL", "60003", "6000361"} {
		_, ok := NormalizeSecurity(text)
		require.False(t, ok, text)
	}
	require.Equal(t, "SH600036", ExCode("600036"))
	require.Equal(t, "SZ000001", ExCode("000001"))
	require.Equal(t, "SZ300750", ExCode("300750"))
	require.Equal(t, "BJ920001", ExCode("920001"))
	require.Equal(t, "BJ430047", ExCode("430047"))
	require.Equal(t, "SH900901", ExCode("900901"))
}

// ---- Store：缓存、强制刷新、失败时退回本地数据 ----

type fakeUpstream struct {
	swCalls, csiCalls int
	swErr, csiErr     error
	csiRows           []csindex.Classification
}

func newTestStore(t *testing.T, up *fakeUpstream, now *time.Time) *Store {
	return &Store{
		Dir: t.TempDir(),
		Now: func() time.Time { return *now },
		FetchSW: func(context.Context) ([]swsresearch.Industry, []swsresearch.Assignment, error) {
			up.swCalls++
			if up.swErr != nil {
				return nil, nil, up.swErr
			}
			return swIndustries(), swAssignments(), nil
		},
		FetchCSI: func(context.Context) ([]csindex.Classification, error) {
			up.csiCalls++
			if up.csiErr != nil {
				return nil, up.csiErr
			}
			return up.csiRows, nil
		},
	}
}

func TestStoreSWCache(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	up := &fakeUpstream{}
	s := newTestStore(t, up, &now)

	d, err := s.Load(ctx, SW2021)
	require.NoError(t, err)
	require.Equal(t, 1, up.swCalls)
	require.FileExists(t, filepath.Join(s.Dir, "sw2021.json"))

	// 有效期内读本地文件，读回的数据可以查询。
	now = now.Add(23 * time.Hour)
	d2, err := s.Load(ctx, SW2021)
	require.NoError(t, err)
	require.Equal(t, 1, up.swCalls)
	require.Equal(t, d.Memberships, d2.Memberships)
	a, err := d2.Lookup("600584", "2023-01-01")
	require.NoError(t, err)
	require.Equal(t, "分立器件", a.Level(3))

	// 过期后重新获取。
	now = now.Add(2 * time.Hour)
	_, err = s.Load(ctx, SW2021)
	require.NoError(t, err)
	require.Equal(t, 2, up.swCalls)

	reopen := func(refresh bool) *Store {
		return &Store{Dir: s.Dir, Now: s.Now, FetchSW: s.FetchSW, FetchCSI: s.FetchCSI, Refresh: refresh}
	}
	// 强制刷新，同一个 Store 只刷新一次。
	s = reopen(true)
	_, err = s.Load(ctx, SW2021)
	require.NoError(t, err)
	require.Equal(t, 3, up.swCalls)
	_, err = s.Load(ctx, SW2021)
	require.NoError(t, err)
	require.Equal(t, 3, up.swCalls)

	// 刷新失败时退回本地数据。
	s = reopen(true)
	up.swErr = errors.New("网络错误")
	d3, err := s.Load(ctx, SW2021)
	require.NoError(t, err)
	require.Equal(t, 4, up.swCalls)
	require.NotEmpty(t, d3.Memberships)

	// 没有本地数据时报错。
	s = reopen(true)
	s.Dir = t.TempDir()
	_, err = s.Load(ctx, SW2021)
	require.ErrorContains(t, err, "网络错误")

	_, err = s.Load(ctx, Scheme("gics"))
	require.Error(t, err)
}

func TestStoreCorruptFile(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	up := &fakeUpstream{}
	s := newTestStore(t, up, &now)
	require.NoError(t, os.WriteFile(filepath.Join(s.Dir, "sw2021.json"), []byte("{bad"), 0o644))
	// 申万整体替换，损坏的文件直接重新获取。
	_, err := s.Load(ctx, SW2021)
	require.NoError(t, err)
	require.Equal(t, 1, up.swCalls)

	// 中证要在历史上合并，历史损坏时不能覆盖。
	up.csiRows = []csindex.Classification{csiRow("000001", "平安银行", "40", "4010", "401010", "40101010", "J", "66")}
	require.NoError(t, os.WriteFile(filepath.Join(s.Dir, "csi.json"), []byte("{bad"), 0o644))
	_, err = s.Load(ctx, CSI)
	require.ErrorContains(t, err, "损坏")
	data, err := os.ReadFile(filepath.Join(s.Dir, "csi.json"))
	require.NoError(t, err)
	require.Equal(t, "{bad", string(data))
}

func TestStoreCSIAccumulatesHistory(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 6, 1, 2, 0, 0, 0, time.UTC)
	up := &fakeUpstream{csiRows: []csindex.Classification{
		csiRow("600584", "长电科技", "45", "4530", "453010", "45301010", "C", "39"),
	}}
	s := newTestStore(t, up, &now)
	d, err := s.Load(ctx, CSI)
	require.NoError(t, err)
	require.Equal(t, "2026-06-01", d.Since)
	require.FileExists(t, filepath.Join(s.Dir, "csrc.json"))

	// 证监会口径和中证同一次取数，不再请求。
	_, err = s.Load(ctx, CSRC)
	require.NoError(t, err)
	require.Equal(t, 1, up.csiCalls)

	// 一周后重新获取，行业变了。快照日期按北京时间：UTC 2026-06-08 20:00 是北京时间 6 月 9 日。
	now = time.Date(2026, 6, 8, 20, 0, 0, 0, time.UTC)
	up.csiRows = []csindex.Classification{csiRow("600584", "长电科技", "45", "4530", "453010", "45301020", "C", "39")}
	d, err = s.Load(ctx, CSI)
	require.NoError(t, err)
	require.Equal(t, 2, up.csiCalls)
	a, err := d.Lookup("600584", "2026-06-08")
	require.NoError(t, err)
	require.Equal(t, "45301010", a.Code)
	a, err = d.Lookup("600584", "2026-06-09")
	require.NoError(t, err)
	require.Equal(t, "45301020", a.Code)

	// 获取失败时用本地数据，历史不受影响。
	now = now.Add(8 * 24 * time.Hour)
	up.csiErr = errors.New("超时")
	d, err = s.Load(ctx, CSI)
	require.NoError(t, err)
	require.Len(t, d.Memberships, 2)
}

// --refresh 时先读中证再读证监会，只取一次数。
func TestStoreRefreshFetchesCSIOnce(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 6, 1, 2, 0, 0, 0, time.UTC)
	up := &fakeUpstream{csiRows: []csindex.Classification{
		csiRow("600584", "长电科技", "45", "4530", "453010", "45301010", "C", "39"),
	}}
	s := newTestStore(t, up, &now)
	_, err := s.Load(ctx, CSI)
	require.NoError(t, err)
	s = &Store{Dir: s.Dir, Now: s.Now, FetchSW: s.FetchSW, FetchCSI: s.FetchCSI, Refresh: true}
	for _, scheme := range []Scheme{CSI, CSRC, CSI} {
		_, err = s.Load(ctx, scheme)
		require.NoError(t, err)
	}
	require.Equal(t, 2, up.csiCalls)
}

// 取数超时后用本地旧数据；没有本地数据时报超时。
func TestStoreFetchTimeout(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	up := &fakeUpstream{}
	s := newTestStore(t, up, &now)
	_, err := s.Load(ctx, SW2021)
	require.NoError(t, err)

	now = now.Add(48 * time.Hour)
	s.FetchTimeout = 20 * time.Millisecond
	s.FetchSW = func(ctx context.Context) ([]swsresearch.Industry, []swsresearch.Assignment, error) {
		<-ctx.Done()
		return nil, nil, ctx.Err()
	}
	d, err := s.Load(ctx, SW2021)
	require.NoError(t, err)
	require.NotEmpty(t, d.Memberships)

	s.Dir = t.TempDir()
	_, err = s.Load(ctx, SW2021)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}
