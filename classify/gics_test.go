package classify

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

// SIC 全部两位大类都要有结论：映射到某个板块，或明确无法映射（ErrUnmappedSIC）。
func TestSICMajorGroupsCovered(t *testing.T) {
	groups := SICMajorGroups()
	// SIC 1987 版共 83 个两位大类（含 99 无法分类）。
	require.Len(t, groups, 83)
	divisions := map[string]int{}
	unmapped := []int{}
	for _, g := range groups {
		div := SICDivision(g)
		require.NotEmpty(t, div, "大类 %02d 没有门类", g)
		divisions[div]++
		for _, code := range []string{fmt.Sprintf("%02d00", g), fmt.Sprintf("%02d99", g)} {
			s, err := SICToGICS(code)
			if err != nil {
				require.ErrorIs(t, err, ErrUnmappedSIC, "SIC %s", code)
				continue
			}
			_, ok := GICSSectorByCode(s.Code)
			require.True(t, ok, "SIC %s 映射到未知板块 %v", code, s)
		}
		if _, err := SICToGICS(fmt.Sprintf("%02d00", g)); err != nil {
			unmapped = append(unmapped, g)
		}
	}
	// 门类 A–K 全覆盖。
	for _, div := range []string{"A", "B", "C", "D", "E", "F", "G", "H", "I", "J", "K"} {
		require.Positive(t, divisions[div], "门类 %s 没有大类", div)
	}
	require.Equal(t, []int{86, 88, 91, 92, 93, 94, 95, 96, 97, 99}, unmapped)
}

func TestSICToGICSSamples(t *testing.T) {
	cases := map[string]GICSSector{
		"3571": GICSInfoTech,     // AAPL 电子计算机
		"7372": GICSInfoTech,     // MSFT 预装软件
		"3674": GICSInfoTech,     // NVDA 半导体
		"7370": GICSInfoTech,     // GOOGL、META：静态映射分不出互动媒体，归信息技术
		"7389": GICSIndustrials,  // V、MA、PYPL：SIC 分不出支付，归工业（官方 GICS 是金融，见文档局限）
		"3559": GICSInfoTech,     // LRCX 等半导体设备（35 机械大类默认工业）
		"3826": GICSHealthCare,   // A（安捷伦）实验室分析仪器（38 仪器大类默认信息技术）
		"3829": GICSInfoTech,     // TMO：通用测量仪器代码，和工业仪器共用，仍按 38 大类默认（见文档局限）
		"3827": GICSInfoTech,     // 光学仪器仍按 38 大类默认
		"2834": GICSHealthCare,   // JNJ 药品
		"3841": GICSHealthCare,   // 医疗器械
		"6324": GICSHealthCare,   // UNH 医疗保险计划
		"8731": GICSHealthCare,   // 生物研究
		"5331": GICSStaples,      // WMT、COST 折扣店
		"5311": GICSDiscretional, // 百货商店，先于 5310–5399
		"5411": GICSStaples,      // 超市
		"2080": GICSStaples,      // KO 饮料
		"2844": GICSStaples,      // 化妆品
		"2911": GICSEnergy,       // XOM 炼油
		"1311": GICSEnergy,       // 原油天然气开采
		"4922": GICSUtilities,    // 天然气输送（49 大类）
		"4911": GICSUtilities,    // NEE 电力
		"4953": GICSIndustrials,  // 垃圾处理
		"6021": GICSFinancials,   // JPM 国民银行
		"6798": GICSRealEstate,   // PLD REIT
		"6500": GICSRealEstate,   // 房地产
		"4813": GICSCommServices, // T 电话通信
		"7841": GICSCommServices, // NFLX
		"2711": GICSCommServices, // 报纸出版
		"2750": GICSIndustrials,  // 商业印刷
		"3711": GICSDiscretional, // TSLA 汽车
		"3714": GICSDiscretional, // 汽车零部件（37 大类默认）
		"3721": GICSIndustrials,  // BA 飞机
		"3531": GICSIndustrials,  // CAT 建筑机械
		"2810": GICSMaterials,    // LIN 工业气体
		"5961": GICSDiscretional, // AMZN 邮购零售
		"5812": GICSDiscretional, // MCD 餐馆
		"1531": GICSDiscretional, // 住宅建筑商
		"1600": GICSIndustrials,  // 重型建筑
		"5122": GICSHealthCare,   // 药品批发
		"5065": GICSInfoTech,     // 电子元器件批发
		"5000": GICSIndustrials,  // 批发
		"0100": GICSStaples,      // 农作物
		"7011": GICSDiscretional, // 酒店
		"811":  GICSMaterials,    // 不足 4 位按数字解析：0811 林业
	}
	for code, want := range cases {
		got, err := SICToGICS(code)
		require.NoError(t, err, code)
		require.Equal(t, want, got, "SIC %s", code)
	}
}

func TestSICToGICSUnmapped(t *testing.T) {
	for _, code := range []string{"6770", "9995", "9721", "8811", "8600", "9100"} {
		_, err := SICToGICS(code)
		require.ErrorIs(t, err, ErrUnmappedSIC, code)
	}
	for _, code := range []string{"", "abc", "12345", "0", "-100"} {
		_, err := SICToGICS(code)
		require.Error(t, err, code)
		require.False(t, errors.Is(err, ErrUnmappedSIC), code)
		require.ErrorContains(t, err, "格式不对", code)
	}
	// 不存在的大类。
	_, err := SICToGICS("0300")
	require.ErrorContains(t, err, "不在 SIC 代码表里")
	_, err = SICToGICS("9000")
	require.ErrorContains(t, err, "不在 SIC 代码表里")

	m, err := SICMapping("3571", "ELECTRONIC COMPUTERS")
	require.NoError(t, err)
	require.Equal(t, GICSMapping{Sector: GICSInfoTech, From: SIC, SourceCode: "3571", SourceName: "ELECTRONIC COMPUTERS"}, m)
}

// 申万 2021 一级 31 个，全部要有映射。
func TestSWToGICS(t *testing.T) {
	l1 := []Industry{
		{Code: "110000", Name: "农林牧渔"}, {Code: "220000", Name: "基础化工"}, {Code: "230000", Name: "钢铁"}, {Code: "240000", Name: "有色金属"},
		{Code: "270000", Name: "电子"}, {Code: "280000", Name: "汽车"}, {Code: "330000", Name: "家用电器"}, {Code: "340000", Name: "食品饮料"},
		{Code: "350000", Name: "纺织服饰"}, {Code: "360000", Name: "轻工制造"}, {Code: "370000", Name: "医药生物"}, {Code: "410000", Name: "公用事业"},
		{Code: "420000", Name: "交通运输"}, {Code: "430000", Name: "房地产"}, {Code: "450000", Name: "商贸零售"}, {Code: "460000", Name: "社会服务"},
		{Code: "480000", Name: "银行"}, {Code: "490000", Name: "非银金融"}, {Code: "510000", Name: "综合"}, {Code: "610000", Name: "建筑材料"},
		{Code: "620000", Name: "建筑装饰"}, {Code: "630000", Name: "电力设备"}, {Code: "640000", Name: "机械设备"}, {Code: "650000", Name: "国防军工"},
		{Code: "710000", Name: "计算机"}, {Code: "720000", Name: "传媒"}, {Code: "730000", Name: "通信"}, {Code: "740000", Name: "煤炭"},
		{Code: "750000", Name: "石油石化"}, {Code: "760000", Name: "环保"}, {Code: "770000", Name: "美容护理"},
	}
	require.Len(t, swL1ToGICS, 31)
	for _, item := range l1 {
		m, ok := SWToGICS([]Industry{item})
		require.True(t, ok, item.Name)
		require.Equal(t, item.Code, m.SourceCode)
		require.Equal(t, SW2021, m.From)
	}
	got := func(levels ...Industry) GICSSector {
		m, ok := SWToGICS(levels)
		require.True(t, ok)
		return m.Sector
	}
	require.Equal(t, GICSInfoTech, got(Industry{Code: "270000", Name: "电子"}))
	require.Equal(t, GICSCommServices, got(Industry{Code: "730000"}, Industry{Code: "730100", Name: "通信服务"}))
	require.Equal(t, GICSInfoTech, got(Industry{Code: "730000"}, Industry{Code: "730200", Name: "通信设备"}))
	require.Equal(t, GICSMaterials, got(Industry{Code: "360000"}, Industry{Code: "360100", Name: "造纸"}))
	require.Equal(t, GICSDiscretional, got(Industry{Code: "360000"}, Industry{Code: "360300", Name: "家居用品"}))
	require.Equal(t, GICSStaples, got(Industry{Code: "450000"}, Industry{Code: "450300"}, Industry{Code: "450302", Name: "超市"}))
	require.Equal(t, GICSDiscretional, got(Industry{Code: "450000"}, Industry{Code: "450300"}, Industry{Code: "450301", Name: "百货"}))
	m, _ := SWToGICS([]Industry{{Code: "770000", Name: "美容护理"}, {Code: "770300", Name: "医疗美容"}, {Code: "770301", Name: "医美耗材"}})
	require.Equal(t, GICSHealthCare, m.Sector)
	require.Equal(t, "美容护理 > 医疗美容", m.SourceName)

	_, ok := SWToGICS(nil)
	require.False(t, ok)
	_, ok = SWToGICS([]Industry{{Code: "999999"}})
	require.False(t, ok, "不认识的一级")
}

func TestCSIToGICSAndAssignment(t *testing.T) {
	for _, s := range GICSSectors {
		m, ok := CSIToGICS([]Industry{{Code: s.Code, Name: "x"}})
		require.True(t, ok)
		require.Equal(t, s, m.Sector, "中证一级和 GICS 代码相同")
	}
	_, ok := CSIToGICS([]Industry{{Code: "99"}})
	require.False(t, ok)

	a := Assignment{Scheme: CSI, Levels: []Industry{{Code: "35", Name: "医药卫生"}}}
	m, ok := AssignmentToGICS(a)
	require.True(t, ok)
	require.Equal(t, GICSHealthCare, m.Sector)
	a.Legacy = true
	_, ok = AssignmentToGICS(a)
	require.False(t, ok, "旧版代码不映射")
	_, ok = AssignmentToGICS(Assignment{Scheme: SW2021, UnknownCode: true, Levels: []Industry{{Code: "480301"}}})
	require.False(t, ok, "未知代码不映射")
	_, ok = AssignmentToGICS(Assignment{Scheme: CSRC, Levels: []Industry{{Code: "C"}}})
	require.False(t, ok, "证监会不映射")
}

func TestHKToGICS(t *testing.T) {
	// 2026-12 东方财富港股 F10 实测的 31 个所属行业全部要有映射。
	require.Len(t, HKIndustryNames(), 31)
	samples := map[string]GICSSector{
		"软件服务": GICSInfoTech, "半导体": GICSInfoTech, "银行": GICSFinancials, "地产": GICSRealEstate,
		"药品及生物科技": GICSHealthCare, "石油及天然气": GICSEnergy, "电讯": GICSCommServices, "公用事业": GICSUtilities,
		"食物饮品": GICSStaples, "汽车": GICSDiscretional, "工业工程": GICSIndustrials, "原材料": GICSMaterials,
	}
	for name, want := range samples {
		m, ok := HKToGICS(" " + name + " ")
		require.True(t, ok, name)
		require.Equal(t, want, m.Sector, name)
		require.Equal(t, HK, m.From)
	}
	_, ok := HKToGICS("")
	require.False(t, ok)
	_, ok = HKToGICS("新行业")
	require.False(t, ok)
}

func TestFindGICSSector(t *testing.T) {
	for _, q := range []string{"45", "信息技术", "information technology", " Information Technology "} {
		s, err := FindGICSSector(q)
		require.NoError(t, err, q)
		require.Equal(t, GICSInfoTech, s)
	}
	s, err := FindGICSSector("医药卫生")
	require.NoError(t, err)
	require.Equal(t, GICSHealthCare, s)
	_, err = FindGICSSector("99")
	require.ErrorContains(t, err, "没有")
	require.Len(t, GICSSectors, 11)
	scheme, err := ParseScheme("GICS")
	require.NoError(t, err)
	require.Equal(t, GICS, scheme)
}
