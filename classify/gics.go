package classify

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// GICS 是跨市场比较用的 GICS 一级（11 个板块）口径。只用 GICS 公开的板块名称和代码，
// 不使用 MSCI / 标普的成分数据：美股由 SEC 的 SIC 代码、A 股由申万一级（部分二级）或中证一级、
// 港股由东方财富的所属行业，经本包自己维护的静态映射表换算得到，属于近似归类，不是官方 GICS 归属。
const GICS Scheme = "gics"

// GICSSector 是 GICS 一级板块。
type GICSSector struct {
	Code   string `json:"code"`    // 10、15……60
	Name   string `json:"name"`    // 中文名称
	EnName string `json:"en_name"` // 英文名称
}

// Industry 把板块转成分类表的一行（一级行业）。
func (s GICSSector) Industry() Industry {
	return Industry{Code: s.Code, Name: s.Name, Level: 1}
}

// GICS 一级板块，按代码排序。
var (
	GICSEnergy       = GICSSector{"10", "能源", "Energy"}
	GICSMaterials    = GICSSector{"15", "原材料", "Materials"}
	GICSIndustrials  = GICSSector{"20", "工业", "Industrials"}
	GICSDiscretional = GICSSector{"25", "可选消费", "Consumer Discretionary"}
	GICSStaples      = GICSSector{"30", "主要消费", "Consumer Staples"}
	GICSHealthCare   = GICSSector{"35", "医疗保健", "Health Care"}
	GICSFinancials   = GICSSector{"40", "金融", "Financials"}
	GICSInfoTech     = GICSSector{"45", "信息技术", "Information Technology"}
	GICSCommServices = GICSSector{"50", "通信服务", "Communication Services"}
	GICSUtilities    = GICSSector{"55", "公用事业", "Utilities"}
	GICSRealEstate   = GICSSector{"60", "房地产", "Real Estate"}

	GICSSectors = []GICSSector{GICSEnergy, GICSMaterials, GICSIndustrials, GICSDiscretional, GICSStaples, GICSHealthCare,
		GICSFinancials, GICSInfoTech, GICSCommServices, GICSUtilities, GICSRealEstate}
)

// GICSSectorByCode 按两位代码返回板块。
func GICSSectorByCode(code string) (GICSSector, bool) {
	for _, s := range GICSSectors {
		if s.Code == code {
			return s, true
		}
	}
	return GICSSector{}, false
}

// FindGICSSector 按代码、中文名称或英文名称（不区分大小写）查找板块。中证一级的“医药卫生”也认作医疗保健。
func FindGICSSector(query string) (GICSSector, error) {
	q := strings.TrimSpace(query)
	if q == "医药卫生" {
		return GICSHealthCare, nil
	}
	for _, s := range GICSSectors {
		if q == s.Code || q == s.Name || strings.EqualFold(q, s.EnName) {
			return s, nil
		}
	}
	return GICSSector{}, fmt.Errorf("GICS 一级里没有 %q，可以用 sec industry list -s gics 查看全部板块", query)
}

// GICSMapping 是把某个来源口径的行业映射到 GICS 一级的结果。
type GICSMapping struct {
	Sector GICSSector `json:"sector"`
	// From 是映射的来源：sic、sw2021、csi、hk。
	From Scheme `json:"from"`
	// SourceCode、SourceName 是来源口径里的行业代码和名称，比如 SIC 3571、申万一级 270000 电子。
	SourceCode string `json:"source_code,omitempty"`
	SourceName string `json:"source_name,omitempty"`
}

// 映射来源口径。
const (
	SIC Scheme = "sic" // 美国 SEC 的标准行业分类代码（Standard Industrial Classification）
	HK  Scheme = "hk"  // 东方财富港股 F10 的所属行业（BELONG_INDUSTRY）
)

/* ------------------------------- SIC → GICS ------------------------------- */

// ErrUnmappedSIC 表示 SIC 代码没有对应的 GICS 板块：公共管理（91–97）、无法分类（99，SEC 的 9995 非经营实体）、
// 私人家庭（88）、会员组织（86）以及空白支票公司（6770，SPAC，尚无主营业务）。
var ErrUnmappedSIC = errors.New("SIC 代码没有对应的 GICS 一级板块")

// sicRange 是一段 4 位 SIC 代码 [lo, hi] 到板块的映射，nil 表示无法映射。
type sicRange struct {
	lo, hi int
	sector *GICSSector
}

func sic(lo, hi int, s GICSSector) sicRange { return sicRange{lo, hi, &s} }
func sicNone(lo, hi int) sicRange           { return sicRange{lo: lo, hi: hi} }

// sicOverrides 是大类内部需要单独处理的 4 位代码区间，优先于 sicMajorGroups。
// 依据 GICS 板块定义按主营业务归类，参考 SEC EDGAR 上常见公司的 SIC（如 AAPL 3571、MSFT 7372、JNJ 2834、UNH 6324、
// WMT 5331、COST 5331、T 4813、DIS 7990、NFLX 7841、PLD 6798）。
var sicOverrides = []sicRange{
	sic(1520, 1531, GICSDiscretional), // 住宅建筑承包商、经营性建筑商（住宅建筑）
	sic(2451, 2452, GICSDiscretional), // 活动房屋、预制木屋
	sic(2711, 2741, GICSCommServices), // 报纸、期刊、图书出版
	sic(2750, 2796, GICSIndustrials),  // 商业印刷、制版
	sic(2833, 2836, GICSHealthCare),   // 药品、生物制品、诊断试剂
	sic(2840, 2844, GICSStaples),      // 肥皂、洗涤剂、化妆品
	sic(3011, 3011, GICSDiscretional), // 轮胎
	sic(3021, 3021, GICSDiscretional), // 橡胶鞋
	sic(3559, 3559, GICSInfoTech),     // 其他专用机械：EDGAR 上主要是半导体设备（LRCX 等），按 GICS 半导体设备归信息技术
	sic(3570, 3579, GICSInfoTech),     // 计算机及办公设备
	sic(3600, 3629, GICSIndustrials),  // 输配电设备、电气设备
	sic(3630, 3639, GICSDiscretional), // 家用电器
	sic(3640, 3648, GICSIndustrials),  // 照明及布线设备
	sic(3651, 3652, GICSDiscretional), // 家用音视频设备、唱片
	sic(3690, 3699, GICSIndustrials),  // 其他电气设备（电池等）
	sic(3711, 3711, GICSDiscretional), // 汽车整车
	sic(3713, 3713, GICSIndustrials),  // 卡车车身
	sic(3715, 3715, GICSIndustrials),  // 卡车挂车
	sic(3716, 3716, GICSDiscretional), // 房车
	sic(3720, 3729, GICSIndustrials),  // 航空器及零部件
	sic(3730, 3732, GICSIndustrials),  // 船舶
	sic(3740, 3743, GICSIndustrials),  // 铁路设备
	sic(3760, 3769, GICSIndustrials),  // 导弹、航天器
	sic(3790, 3799, GICSDiscretional), // 其他运输设备（全地形车、高尔夫球车等）
	sic(3812, 3812, GICSIndustrials),  // 搜索、探测、导航设备（国防电子）
	sic(3826, 3826, GICSHealthCare),   // 实验室分析仪器（A 等，GICS 生命科学工具与服务）；TMO 3829、DHR 3823 是通用测量仪器代码，不改
	sic(3840, 3851, GICSHealthCare),   // 医疗器械、牙科、眼科
	sic(3873, 3873, GICSDiscretional), // 钟表
	sic(4724, 4725, GICSDiscretional), // 旅行社、旅游经营
	sic(4950, 4959, GICSIndustrials),  // 环卫、废物处理
	sic(5045, 5045, GICSInfoTech),     // 计算机及软件批发
	sic(5047, 5047, GICSHealthCare),   // 医疗器械批发
	sic(5065, 5065, GICSInfoTech),     // 电子元器件批发
	sic(5122, 5122, GICSHealthCare),   // 药品批发
	sic(5140, 5149, GICSStaples),      // 食品杂货批发
	sic(5171, 5172, GICSEnergy),       // 石油产品批发
	sic(5180, 5182, GICSStaples),      // 酒类批发
	sic(5194, 5194, GICSStaples),      // 烟草批发
	sic(5311, 5311, GICSDiscretional), // 百货商店（先于 5310–5399 匹配）
	sic(5310, 5399, GICSStaples),      // 折扣店、仓储会员店等综合零售（GICS 主要消费品零售）
	sic(5400, 5499, GICSStaples),      // 食品店、超市
	sic(5912, 5912, GICSStaples),      // 药店
	sic(6324, 6324, GICSHealthCare),   // 医疗保险计划（管理式医疗）
	sic(6500, 6599, GICSRealEstate),   // 房地产
	sicNone(6770, 6770),               // 空白支票公司（SPAC）
	sic(6798, 6798, GICSRealEstate),   // 房地产投资信托（REIT）
	sic(7310, 7319, GICSCommServices), // 广告
	sic(7370, 7379, GICSInfoTech),     // 计算机编程、软件、数据处理（互联网平台也在这里，见文档说明）
	sic(7812, 7841, GICSCommServices), // 影视制作、发行、院线、录像租赁/流媒体
	sic(8731, 8731, GICSHealthCare),   // 商业物理与生物研究（多为生物科技、CRO）
}

// sicMajorGroups 是 SIC 两位大类（major group）的默认板块，nil 表示无法映射。覆盖 SIC 1987 版的全部大类。
var sicMajorGroups = map[int]*GICSSector{
	// A 农林牧渔
	1: &GICSStaples, 2: &GICSStaples, 7: &GICSStaples, 8: &GICSMaterials, 9: &GICSStaples,
	// B 采矿
	10: &GICSMaterials, 12: &GICSEnergy, 13: &GICSEnergy, 14: &GICSMaterials,
	// C 建筑
	15: &GICSIndustrials, 16: &GICSIndustrials, 17: &GICSIndustrials,
	// D 制造
	20: &GICSStaples, 21: &GICSStaples, 22: &GICSDiscretional, 23: &GICSDiscretional, 24: &GICSMaterials,
	25: &GICSDiscretional, 26: &GICSMaterials, 27: &GICSCommServices, 28: &GICSMaterials, 29: &GICSEnergy,
	30: &GICSMaterials, 31: &GICSDiscretional, 32: &GICSMaterials, 33: &GICSMaterials, 34: &GICSIndustrials,
	35: &GICSIndustrials, 36: &GICSInfoTech, 37: &GICSDiscretional, 38: &GICSInfoTech, 39: &GICSDiscretional,
	// E 交通运输、通信、电力燃气和环卫
	40: &GICSIndustrials, 41: &GICSIndustrials, 42: &GICSIndustrials, 43: &GICSIndustrials, 44: &GICSIndustrials,
	45: &GICSIndustrials, 46: &GICSEnergy, 47: &GICSIndustrials, 48: &GICSCommServices, 49: &GICSUtilities,
	// F 批发
	50: &GICSIndustrials, 51: &GICSIndustrials,
	// G 零售
	52: &GICSDiscretional, 53: &GICSDiscretional, 54: &GICSStaples, 55: &GICSDiscretional, 56: &GICSDiscretional,
	57: &GICSDiscretional, 58: &GICSDiscretional, 59: &GICSDiscretional,
	// H 金融、保险、房地产
	60: &GICSFinancials, 61: &GICSFinancials, 62: &GICSFinancials, 63: &GICSFinancials, 64: &GICSFinancials,
	65: &GICSRealEstate, 67: &GICSFinancials,
	// I 服务
	70: &GICSDiscretional, 72: &GICSDiscretional, 73: &GICSIndustrials, 75: &GICSDiscretional, 76: &GICSIndustrials,
	78: &GICSCommServices, 79: &GICSDiscretional, 80: &GICSHealthCare, 81: &GICSIndustrials, 82: &GICSDiscretional,
	83: &GICSHealthCare, 84: &GICSDiscretional, 86: nil, 87: &GICSIndustrials, 88: nil, 89: &GICSIndustrials,
	// J 公共管理
	91: nil, 92: nil, 93: nil, 94: nil, 95: nil, 96: nil, 97: nil,
	// K 无法分类（SEC 用 9995 表示非经营实体）
	99: nil,
}

// SICMajorGroups 返回全部 SIC 两位大类，测试和文档用。
func SICMajorGroups() []int {
	out := make([]int, 0, len(sicMajorGroups))
	for g := range sicMajorGroups {
		out = append(out, g)
	}
	slices.Sort(out)
	return out
}

// SICDivision 返回 SIC 大类所属的门类字母（A–K），不认识的大类返回空字符串。
func SICDivision(majorGroup int) string {
	switch {
	case majorGroup >= 1 && majorGroup <= 9:
		return "A"
	case majorGroup >= 10 && majorGroup <= 14:
		return "B"
	case majorGroup >= 15 && majorGroup <= 17:
		return "C"
	case majorGroup >= 20 && majorGroup <= 39:
		return "D"
	case majorGroup >= 40 && majorGroup <= 49:
		return "E"
	case majorGroup >= 50 && majorGroup <= 51:
		return "F"
	case majorGroup >= 52 && majorGroup <= 59:
		return "G"
	case majorGroup >= 60 && majorGroup <= 67:
		return "H"
	case majorGroup >= 70 && majorGroup <= 89:
		return "I"
	case majorGroup >= 91 && majorGroup <= 97:
		return "J"
	case majorGroup == 99:
		return "K"
	}
	return ""
}

// SICToGICS 把 4 位 SIC 代码映射到 GICS 一级板块。先查 4 位区间的例外表，再按两位大类。
// 代码格式不对或大类不存在时返回错误；公共管理、无法分类等没有对应板块的返回 ErrUnmappedSIC。
func SICToGICS(code string) (GICSSector, error) {
	code = strings.TrimSpace(code)
	n, err := strconv.Atoi(code)
	if err != nil || n <= 0 || n > 9999 || len(code) > 4 {
		return GICSSector{}, fmt.Errorf("SIC 代码 %q 格式不对，应为 4 位数字", code)
	}
	for _, r := range sicOverrides {
		if n >= r.lo && n <= r.hi {
			if r.sector == nil {
				return GICSSector{}, fmt.Errorf("SIC %04d：%w", n, ErrUnmappedSIC)
			}
			return *r.sector, nil
		}
	}
	sector, ok := sicMajorGroups[n/100]
	if !ok {
		return GICSSector{}, fmt.Errorf("SIC %04d 的大类 %02d 不在 SIC 代码表里", n, n/100)
	}
	if sector == nil {
		return GICSSector{}, fmt.Errorf("SIC %04d：%w", n, ErrUnmappedSIC)
	}
	return *sector, nil
}

/* --------------------------- 申万、中证 → GICS --------------------------- */

// swL1ToGICS 是申万 2021 一级行业（31 个）到 GICS 一级的映射。
var swL1ToGICS = map[string]GICSSector{
	"110000": GICSStaples,      // 农林牧渔
	"220000": GICSMaterials,    // 基础化工
	"230000": GICSMaterials,    // 钢铁
	"240000": GICSMaterials,    // 有色金属
	"270000": GICSInfoTech,     // 电子
	"280000": GICSDiscretional, // 汽车
	"330000": GICSDiscretional, // 家用电器
	"340000": GICSStaples,      // 食品饮料
	"350000": GICSDiscretional, // 纺织服饰
	"360000": GICSDiscretional, // 轻工制造（造纸、包装印刷见二级例外）
	"370000": GICSHealthCare,   // 医药生物
	"410000": GICSUtilities,    // 公用事业
	"420000": GICSIndustrials,  // 交通运输
	"430000": GICSRealEstate,   // 房地产
	"450000": GICSDiscretional, // 商贸零售
	"460000": GICSDiscretional, // 社会服务
	"480000": GICSFinancials,   // 银行
	"490000": GICSFinancials,   // 非银金融
	"510000": GICSIndustrials,  // 综合
	"610000": GICSMaterials,    // 建筑材料
	"620000": GICSIndustrials,  // 建筑装饰
	"630000": GICSIndustrials,  // 电力设备
	"640000": GICSIndustrials,  // 机械设备
	"650000": GICSIndustrials,  // 国防军工
	"710000": GICSInfoTech,     // 计算机
	"720000": GICSCommServices, // 传媒
	"730000": GICSCommServices, // 通信（通信设备见二级例外）
	"740000": GICSEnergy,       // 煤炭
	"750000": GICSEnergy,       // 石油石化
	"760000": GICSIndustrials,  // 环保
	"770000": GICSStaples,      // 美容护理（医疗美容见二级例外）
}

// swSubToGICS 是申万一级跨 GICS 板块时按二级、三级单独处理的例外，优先于 swL1ToGICS，级别低的优先。
var swSubToGICS = map[string]GICSSector{
	"360100": GICSMaterials,   // 轻工制造 > 造纸
	"360200": GICSMaterials,   // 轻工制造 > 包装印刷
	"450200": GICSIndustrials, // 商贸零售 > 贸易Ⅱ（贸易公司与经销商）
	"450302": GICSStaples,     // 商贸零售 > 一般零售 > 超市（主要消费品零售）
	"450304": GICSRealEstate,  // 商贸零售 > 一般零售 > 商业物业经营
	"730200": GICSInfoTech,    // 通信 > 通信设备
	"770300": GICSHealthCare,  // 美容护理 > 医疗美容
}

// SWToGICS 按申万 2021 行业链（从一级开始）映射到 GICS 一级，二级、三级例外优先。
func SWToGICS(levels []Industry) (GICSMapping, bool) {
	if len(levels) == 0 {
		return GICSMapping{}, false
	}
	for i := len(levels) - 1; i >= 1; i-- {
		if s, ok := swSubToGICS[levels[i].Code]; ok {
			names := make([]string, 0, i+1)
			for _, item := range levels[:i+1] {
				names = append(names, item.Name)
			}
			return GICSMapping{Sector: s, From: SW2021, SourceCode: levels[i].Code, SourceName: strings.Join(names, " > ")}, true
		}
	}
	l1 := levels[0]
	s, ok := swL1ToGICS[l1.Code]
	if !ok {
		return GICSMapping{}, false
	}
	return GICSMapping{Sector: s, From: SW2021, SourceCode: l1.Code, SourceName: l1.Name}, true
}

// csiL1ToGICS 是中证一级（11 个）到 GICS 一级：中证 2021 版一级和 GICS 板块一一对应，代码也相同。
var csiL1ToGICS = map[string]GICSSector{
	"10": GICSEnergy, "15": GICSMaterials, "20": GICSIndustrials, "25": GICSDiscretional, "30": GICSStaples,
	"35": GICSHealthCare, "40": GICSFinancials, "45": GICSInfoTech, "50": GICSCommServices, "55": GICSUtilities,
	"60": GICSRealEstate,
}

// CSIToGICS 按中证行业链（从一级开始）映射到 GICS 一级。
func CSIToGICS(levels []Industry) (GICSMapping, bool) {
	if len(levels) == 0 {
		return GICSMapping{}, false
	}
	s, ok := csiL1ToGICS[levels[0].Code]
	if !ok {
		return GICSMapping{}, false
	}
	return GICSMapping{Sector: s, From: CSI, SourceCode: levels[0].Code, SourceName: levels[0].Name}, true
}

// AssignmentToGICS 把申万或中证的归属映射到 GICS 一级。旧版代码、未知代码不映射。
func AssignmentToGICS(a Assignment) (GICSMapping, bool) {
	if a.Legacy || a.UnknownCode {
		return GICSMapping{}, false
	}
	switch a.Scheme {
	case SW2021:
		return SWToGICS(a.Levels)
	case CSI:
		return CSIToGICS(a.Levels)
	}
	return GICSMapping{}, false
}

/* ------------------------------- 港股 → GICS ------------------------------- */

// hkToGICS 是东方财富港股 F10 所属行业（BELONG_INDUSTRY，按恒生行业分类的行业层命名，2026-12 实测 31 个取值）到 GICS 一级。
var hkToGICS = map[string]GICSSector{
	"石油及天然气":   GICSEnergy,
	"煤炭":       GICSEnergy,
	"原材料":      GICSMaterials,
	"一般金属及矿石":  GICSMaterials,
	"黄金及贵金属":   GICSMaterials,
	"工业工程":     GICSIndustrials,
	"工用运输":     GICSIndustrials,
	"工用支援":     GICSIndustrials,
	"支援服务":     GICSIndustrials,
	"建筑":       GICSIndustrials,
	"综合企业":     GICSIndustrials,
	"汽车":       GICSDiscretional,
	"家庭电器及用品":  GICSDiscretional,
	"纺织及服饰":    GICSDiscretional,
	"旅游及消闲设施":  GICSDiscretional,
	"专业零售":     GICSDiscretional,
	"消费者主要零售商": GICSStaples,
	"食物饮品":     GICSStaples,
	"农业产品":     GICSStaples,
	"药品及生物科技":  GICSHealthCare,
	"其他医疗保健":   GICSHealthCare,
	"银行":       GICSFinancials,
	"保险":       GICSFinancials,
	"其他金融":     GICSFinancials,
	"软件服务":     GICSInfoTech,
	"资讯科技器材":   GICSInfoTech,
	"半导体":      GICSInfoTech,
	"电讯":       GICSCommServices,
	"媒体及娱乐":    GICSCommServices,
	"公用事业":     GICSUtilities,
	"地产":       GICSRealEstate,
}

// HKIndustryNames 返回映射表里的全部港股所属行业，按名称排序，测试和文档用。
func HKIndustryNames() []string {
	out := make([]string, 0, len(hkToGICS))
	for name := range hkToGICS {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// HKToGICS 把东方财富港股所属行业映射到 GICS 一级。为空或不认识的行业返回 false。
func HKToGICS(industry string) (GICSMapping, bool) {
	industry = strings.TrimSpace(industry)
	s, ok := hkToGICS[industry]
	if !ok {
		return GICSMapping{}, false
	}
	return GICSMapping{Sector: s, From: HK, SourceName: industry}, true
}

// SICMapping 把 SIC 代码和说明映射到 GICS 一级。
func SICMapping(code, description string) (GICSMapping, error) {
	s, err := SICToGICS(code)
	if err != nil {
		return GICSMapping{}, err
	}
	return GICSMapping{Sector: s, From: SIC, SourceCode: strings.TrimSpace(code), SourceName: description}, nil
}
