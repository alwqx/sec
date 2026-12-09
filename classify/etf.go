package classify

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/utils"
)

// ETFCategory 是 ETF 的类型标签。
type ETFCategory string

const (
	ETFCategoryBroad       ETFCategory = "broad"        // 宽基
	ETFCategoryIndustry    ETFCategory = "industry"     // 行业
	ETFCategoryTheme       ETFCategory = "theme"        // 主题
	ETFCategoryCrossBorder ETFCategory = "cross_border" // 跨境
	ETFCategoryBond        ETFCategory = "bond"         // 债券
	ETFCategoryCommodity   ETFCategory = "commodity"    // 商品
	ETFCategoryMoney       ETFCategory = "money"        // 货币
)

// Label 返回 ETF 类型标签的中文名称。
func (c ETFCategory) Label() string {
	switch c {
	case ETFCategoryBroad:
		return "宽基"
	case ETFCategoryIndustry:
		return "行业"
	case ETFCategoryTheme:
		return "主题"
	case ETFCategoryCrossBorder:
		return "跨境"
	case ETFCategoryBond:
		return "债券"
	case ETFCategoryCommodity:
		return "商品"
	case ETFCategoryMoney:
		return "货币"
	}
	return string(c)
}

// ETFExposureSource 表示行业暴露的判断来源。
type ETFExposureSource string

const (
	ETFExposureHoldings      ETFExposureSource = "holdings"       // 持仓加权
	ETFExposureIndexInferred ETFExposureSource = "index_inferred" // 指数推断
)

// Label 返回行业暴露来源的中文名称。
func (s ETFExposureSource) Label() string {
	switch s {
	case ETFExposureHoldings:
		return "持仓加权"
	case ETFExposureIndexInferred:
		return "指数推断"
	}
	return string(s)
}

const (
	// ETFMultiIndustry 表示最大行业权重未超过 50% 时的主行业标签。
	ETFMultiIndustry = "多行业"
	// ETFReportScopeFull 表示半年报或年报的全部持仓。
	ETFReportScopeFull = "full"
	// ETFReportScopeTop10 表示季报前十大持仓。
	ETFReportScopeTop10 = "top10"
)

// ETFInput 是对基金做 ETF 识别和分类所需的元数据。
type ETFInput struct {
	Code        string
	Name        string
	FullName    string
	Type        string
	Tracking    string
	Benchmark   string
	Listed      bool
	MoneyMarket bool
}

// ETFHolding 是 ETF 披露的单只股票持仓。
type ETFHolding struct {
	Code   string  `json:"code"`
	Name   string  `json:"name,omitempty"`
	Weight float64 `json:"weight"` // 占基金净值比例（%，如 7.15）
}

// IndustryExposure 是行业暴露向量中的单个行业项。
type IndustryExposure struct {
	Code      string  `json:"code,omitempty"`
	Name      string  `json:"name"`
	Weight    float64 `json:"weight"`     // 归一化后的行业暴露比例（%，总和 100%）
	RawWeight float64 `json:"raw_weight"` // 该行业持仓占基金净值的原始权重之和（%）
}

// ETFIndustryExposure 是股票型 ETF 的行业暴露结果。
type ETFIndustryExposure struct {
	Scheme          Scheme             `json:"scheme,omitempty"`
	Source          ETFExposureSource  `json:"source"`
	ReportDate      string             `json:"report_date,omitempty"`
	ReportScope     string             `json:"report_scope,omitempty"`
	TotalWeight     float64            `json:"total_weight,omitempty"`
	CoveredWeight   float64            `json:"covered_weight,omitempty"`
	HoldingCount    int                `json:"holding_count,omitempty"`
	MatchedCount    int                `json:"matched_count,omitempty"`
	UnmatchedCount  int                `json:"unmatched_count,omitempty"`
	UnmatchedWeight float64            `json:"unmatched_weight,omitempty"`
	InferredIndex   string             `json:"inferred_index,omitempty"`
	PrimaryL1       string             `json:"primary_l1,omitempty"`
	PrimaryL1Code   string             `json:"primary_l1_code,omitempty"`
	PrimaryL2       string             `json:"primary_l2,omitempty"`
	PrimaryL2Code   string             `json:"primary_l2_code,omitempty"`
	Level1          []IndustryExposure `json:"level1,omitempty"`
	Level2          []IndustryExposure `json:"level2,omitempty"`
	Note            string             `json:"note,omitempty"`
}

// ETFClassification 是 ETF 的类型标签和行业暴露结果。
type ETFClassification struct {
	Category       ETFCategory          `json:"category"`
	CategoryLabel  string               `json:"category_label"`
	CategorySource string               `json:"category_source"` // override（覆盖表）或 rule（规则）
	Exposure       *ETFIndustryExposure `json:"exposure,omitempty"`
	ExposureNote   string               `json:"exposure_note,omitempty"`
}

// etfCategoryOverrides 是少量人工维护的类型覆盖表，用于处理上游基金类型或名称易歧义的典型 ETF。
// 键为 6 位基金代码。
var etfCategoryOverrides = map[string]ETFCategory{
	"511990": ETFCategoryMoney,       // 华宝添益ETF（东财 ISEXCHG=0，无跟踪标的）
	"511880": ETFCategoryMoney,       // 银华日利ETF（同上）
	"518880": ETFCategoryCommodity,   // 华安黄金ETF（东财类型“指数型-其他”，跟踪黄金9999）
	"159937": ETFCategoryCommodity,   // 博时黄金ETF
	"518800": ETFCategoryCommodity,   // 国泰黄金ETF
	"159985": ETFCategoryCommodity,   // 华夏豆粕期货ETF
	"159980": ETFCategoryCommodity,   // 大成有色金属期货ETF（简称“有色ETF”，易与股票型有色金属ETF混淆）
	"159981": ETFCategoryCommodity,   // 建信能源化工期货ETF
	"513090": ETFCategoryCrossBorder, // 易方达香港证券ETF（港股通，东财类型为“指数型-股票”）
	"513130": ETFCategoryCrossBorder, // 华泰柏瑞恒生科技ETF（港股通）
	"513180": ETFCategoryCrossBorder, // 华夏恒生科技ETF
	"513630": ETFCategoryCrossBorder, // 摩根港股红利指数ETF
	"517520": ETFCategoryCrossBorder, // 永赢沪深港黄金产业股票ETF（沪深港股票，非商品黄金）
	"512890": ETFCategoryTheme,       // 华泰柏瑞中证红利低波动ETF（策略/红利主题）
	"510880": ETFCategoryTheme,       // 华泰柏瑞上证红利ETF（红利主题）
	"515030": ETFCategoryTheme,       // 华夏中证新能源汽车ETF（跨行业产业链主题）
	"515790": ETFCategoryTheme,       // 华泰柏瑞中证光伏产业ETF（光伏产业链主题）
}

// IsETF 判断一只基金是否为场内 ETF（排除 ETF 联接基金、LOF 和普通场外基金）。
func IsETF(in ETFInput) bool {
	name := strings.TrimSpace(in.Name)
	fullName := strings.TrimSpace(in.FullName)
	upperName := strings.ToUpper(name)
	upperFull := strings.ToUpper(fullName)
	// 排除 ETF 联接基金与 LOF。
	if strings.Contains(name, "联接") || strings.Contains(fullName, "联接") {
		return false
	}
	if strings.Contains(upperName, "LOF") || strings.Contains(upperFull, "LOF") {
		return false
	}
	if strings.Contains(fullName, "交易型开放式") || strings.Contains(fullName, "交易型货币") {
		return true
	}
	if strings.Contains(upperName, "ETF") {
		return true
	}
	if in.Listed {
		code := normalizeFundCode(in.Code)
		// 上交所 519xxx 多为开放式场外基金（上证基金通），排除在 ETF 代码段之外。
		if len(code) == 6 && ((strings.HasPrefix(code, "51") && !strings.HasPrefix(code, "519")) ||
			strings.HasPrefix(code, "56") || strings.HasPrefix(code, "58") || strings.HasPrefix(code, "159")) {
			return true
		}
	}
	return false
}

// ClassifyETFCategory 给 ETF 打上类型标签，返回类型与判断来源（"override" 或 "rule"）。
func ClassifyETFCategory(in ETFInput) (ETFCategory, string) {
	code := normalizeFundCode(in.Code)
	if cat, ok := etfCategoryOverrides[code]; ok {
		return cat, "override"
	}
	return classifyETFCategoryByRule(in), "rule"
}

func classifyETFCategoryByRule(in ETFInput) ETFCategory {
	fundType := strings.TrimSpace(in.Type)
	tracking := cleanTrackingTarget(in.Tracking)
	name := strings.TrimSpace(in.Name)
	fullName := strings.TrimSpace(in.FullName)
	combined := strings.Join([]string{tracking, fullName, name}, " ")
	upperCombined := strings.ToUpper(combined)

	// 1. 货币
	if in.MoneyMarket || strings.HasPrefix(fundType, "货币") ||
		containsAny(combined, "交易型货币", "货币市场", "货币基金") {
		return ETFCategoryMoney
	}

	// 2. 商品（注意区分“黄金股/黄金产业股票”与黄金现货/上海金/期货商品 ETF）
	if strings.Contains(fundType, "商品") ||
		containsAny(upperCombined, "AU99", "SGE", "SHAU", "黄金9999", "上海金", "期货价格指数", "期货成份指数", "有色金属期货", "能源化工期货", "商品期货", "豆粕期货", "实物黄金") ||
		(!strings.Contains(fundType, "股票") && containsAny(combined, "黄金", "上海金", "白银", "豆粕", "原油", "能源化工", "有色金属期货")) {
		return ETFCategoryCommodity
	}

	// 3. 债券
	if containsAny(fundType, "固收", "债券") ||
		containsAny(tracking, "国债", "政金债", "地方债", "地方政府债", "城投债", "公司债", "信用债", "可转债", "可交换债", "短融", "同业存单", "中债", "国开债", "农发债", "进出口债", "基准做市", "债券指数", "债财富") ||
		(tracking == "" && containsAny(name+" "+cleanFundFullName(fullName), "国债", "政金债", "地方债", "城投债", "公司债", "信用债", "可转债", "短融", "债券")) {
		return ETFCategoryBond
	}

	// 4. 跨境（覆盖 QDII、港股通、沪港深及海外指数）
	if containsAny(fundType, "海外", "QDII") ||
		strings.Contains(upperCombined, "QDII") ||
		isCrossBorderText(tracking, fullName, name) {
		return ETFCategoryCrossBorder
	}

	// 5. A 股股票型 ETF：宽基 / 主题 / 行业
	target := resolveTargetText(in)
	if isBroadIndex(target) {
		return ETFCategoryBroad
	}
	if isThemeIndex(target) {
		return ETFCategoryTheme
	}
	if isIndustryIndex(target) {
		return ETFCategoryIndustry
	}
	return ETFCategoryTheme
}

func normalizeFundCode(code string) string {
	s := strings.ToUpper(strings.TrimSpace(code))
	for _, prefix := range []string{"OF", "SH", "SZ"} {
		if strings.HasPrefix(s, prefix) {
			s = s[len(prefix):]
			break
		}
	}
	for _, suffix := range []string{".OF", ".SH", ".SZ"} {
		if strings.HasSuffix(s, suffix) {
			s = s[:len(s)-len(suffix)]
			break
		}
	}
	return s
}

func cleanTrackingTarget(tracking string) string {
	s := strings.TrimSpace(tracking)
	if s == "" || strings.Trim(s, "-") == "" || strings.Contains(s, "无跟踪标的") {
		return ""
	}
	return s
}

// cleanBenchmarkTarget 截断业绩比较基准中的“+银行活期存款利率”等现金/利率成分，保留主指数部分。
func cleanBenchmarkTarget(benchmark string) string {
	s := strings.TrimSpace(benchmark)
	if s == "" {
		return ""
	}
	for _, sep := range []string{"+", "＋"} {
		if idx := strings.Index(s, sep); idx >= 0 {
			s = s[:idx]
		}
	}
	return strings.TrimSpace(s)
}

// cleanFundFullName 剥离基金全称末尾的通用法律名称（避免“证券投资基金”触发“证券”行业误判）。
func cleanFundFullName(fullName string) string {
	s := strings.TrimSpace(fullName)
	for _, suffix := range []string{
		"交易型开放式指数证券投资基金",
		"交易型开放式证券投资基金",
		"交易型货币市场基金",
		"开放式指数证券投资基金",
		"指数证券投资基金",
		"证券投资基金",
		"投资基金",
	} {
		s = strings.ReplaceAll(s, suffix, "")
	}
	return strings.TrimSpace(s)
}

// resolveTargetText 按优先级返回用于规则分类或指数推断的干净文本：
// 跟踪标的 > 清洗后的业绩基准 > 基金简称 > 剥离通用后缀后的基金全称。
func resolveTargetText(in ETFInput) string {
	if t := cleanTrackingTarget(in.Tracking); t != "" {
		return t
	}
	if b := cleanBenchmarkTarget(in.Benchmark); b != "" {
		return b
	}
	if n := strings.TrimSpace(in.Name); n != "" {
		return n
	}
	return cleanFundFullName(in.FullName)
}

func containsAny(text string, subs ...string) bool {
	for _, sub := range subs {
		if sub != "" && strings.Contains(text, sub) {
			return true
		}
	}
	return false
}

// containsASCIIWord 匹配独立英文缩写（前后不能紧邻 ASCII 字母），避免 "AI" 误命中 SHANGHAI / RETAIL 等词。
func containsASCIIWord(upperText, word string) bool {
	if word == "" {
		return false
	}
	for offset := 0; offset < len(upperText); {
		idx := strings.Index(upperText[offset:], word)
		if idx < 0 {
			return false
		}
		start := offset + idx
		end := start + len(word)
		leftOK := start == 0 || !isASCIILetter(upperText[start-1])
		rightOK := end == len(upperText) || !isASCIILetter(upperText[end])
		if leftOK && rightOK {
			return true
		}
		offset = start + 1
	}
	return false
}

func isASCIILetter(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

func isCrossBorderText(tracking, fullName, name string) bool {
	combined := strings.Join([]string{tracking, fullName, name}, " ")
	// 先剥离标普中国 A 股系列字样，避免“标普中国A股大盘红利低波50”“标普A股红利”等纯 A 股 ETF 被误判为跨境。
	sanitized := combined
	for _, domestic := range []string{"标普中国A股", "标普中国A", "标普A股", "标准普尔中国A股", "标准普尔中国A"} {
		sanitized = strings.ReplaceAll(sanitized, domestic, "")
	}
	upper := strings.ToUpper(sanitized)
	for _, domestic := range []string{"S&P CHINA A", "S&P A-SHARE"} {
		upper = strings.ReplaceAll(upper, domestic, "")
	}
	return containsAny(sanitized,
		"恒生", "港股", "香港", "H股", "海外", "中概", "沪港深", "沪深港", "港元",
		"纳斯达克", "纳指", "标普", "标准普尔", "道琼斯", "罗素", "费城半导体", "美国",
		"日经", "东证", "德国", "法兰克福", "法国", "英国", "富时100",
		"沙特", "印度", "越南", "东南亚", "新加坡", "亚太", "欧美", "全球", "新兴市场",
	) || containsAny(upper, "NASDAQ", "S&P", "NIKKEI", "TOPIX", "DAX", "CAC40", "CAC 40", "FTSE 100")
}

// broadIndexBases 是常见的 A 股宽基指数核心名称。
var broadIndexBases = []string{
	"沪深300", "上证50", "上证180", "上证380", "上证指数", "上证综指", "上证综合",
	"深证成指", "深证成份", "深证100", "深证50", "深证综指", "中小100", "中小板",
	"创业板指", "创业板50", "创业板200", "创业板中盘", "创业板综",
	"科创50", "科创板50", "科创100", "科创板100", "科创200", "科创板200", "科创综指", "科创板综合",
	"科创创业50", "双创50",
	"中证A50", "中证A100", "中证A500", "中证100", "中证200", "中证500", "中证800", "中证1000", "中证2000",
	"国证2000", "巨潮100", "北证50", "MSCI中国A", "富时中国A50", "富时中国A",
}

// broadExcludeQualifiers 排除宽基衍生出来的行业/主题/策略指数（如“沪深300医药卫生”、“沪深300红利低波”）。
var broadExcludeQualifiers = []string{
	"主题", "医药", "医疗", "金融", "银行", "证券", "非银", "半导体", "芯片", "电子",
	"消费", "食品", "酒", "军工", "科技", "信息", "通信", "计算机", "传媒",
	"新能源", "光伏", "汽车", "电力", "公用", "能源", "材料", "工业", "机械",
	"化工", "有色", "煤炭", "钢铁", "地产", "基建", "农业",
	"红利", "低波", "股息", "价值", "成长", "质量", "动量", "现金流", "基本面",
	"ESG", "碳中和", "绿色", "机器人", "人工智能", "创新药", "生物", "算力", "央企", "国企",
}

func isBroadIndex(target string) bool {
	if target == "" {
		return false
	}
	// 仅精确“中证全指”宽基才算宽基，排除“中证全指半导体”“中证全指证券公司”等行业指数。
	cleaned := strings.TrimSpace(target)
	cleaned = strings.TrimSuffix(cleaned, "收益率")
	cleaned = strings.TrimSuffix(cleaned, "指数")
	if cleaned == "中证全指" {
		return true
	}
	if !containsAny(target, broadIndexBases...) {
		return false
	}
	upper := strings.ToUpper(target)
	for _, q := range broadExcludeQualifiers {
		if strings.Contains(upper, strings.ToUpper(q)) {
			return false
		}
	}
	return true
}

// themeKeywords 是跨行业主题、产业链与风格/策略类指数的关键词。
var themeKeywords = []string{
	"主题",
	"新能源汽车", "新能源车", "智能汽车", "智能驾驶", "车联网",
	"人工智能", "机器人", "人形机器人", "低空经济", "算力", "大数据", "云计算", "信创", "物联网", "5G", "元宇宙", "数字经济",
	"碳中和", "低碳", "ESG", "绿色", "光伏", "风电", "储能", "氢能", "新能源", "电池", "锂电", "稀土",
	"工业母机", "高端制造", "智能制造", "专精特新", "科技龙头", "科技", "新经济", "卫星", "商业航天",
	"养老", "一带一路", "央企", "国企", "民企", "长三角", "大湾区",
	"红利", "低波", "股息", "现金流", "基本面", "价值", "成长", "质量", "动量", "高贝塔",
	"游戏", "动漫", "影视", "消费电子", "线上消费", "在线消费",
}

func isThemeIndex(target string) bool {
	upper := strings.ToUpper(target)
	if containsASCIIWord(upper, "AI") || containsASCIIWord(upper, "ESG") || containsAny(upper, "5G") {
		return true
	}
	return containsAny(target, themeKeywords...)
}

// industryKeywords 是覆盖申万 31 个一级行业与主要二级行业的常见行业指数关键词。
var industryKeywords = []string{
	"半导体", "芯片", "电子",
	"银行", "证券", "券商", "保险", "非银金融", "金融",
	"白酒", "酒", "食品饮料", "食品", "主要消费", "可选消费", "消费",
	"家电", "家用电器",
	"医药", "医疗", "创新药", "生物医药", "中药", "制药",
	"军工", "国防",
	"有色", "金属", "黄金股", "黄金产业",
	"煤炭", "钢铁", "石油", "石化", "油气", "能源", "化工", "材料",
	"房地产", "地产", "建材", "建筑材料", "建筑", "基建",
	"公用事业", "电力", "交运", "交通运输", "物流", "航空", "航运", "环保",
	"汽车", "机械", "电气设备", "电力设备",
	"通信", "计算机", "软件", "信息", "传媒",
	"农林牧渔", "农业", "畜牧", "养殖",
	"纺织", "服装", "轻工", "家居", "商贸", "零售", "旅游", "酒店", "社会服务", "美容护理", "美护",
}

func isIndustryIndex(target string) bool {
	return containsAny(target, industryKeywords...)
}

// IndustryLookup 把股票代码映射到某口径下的一级和二级行业（二级可为空）。
// 独立成回调函数，方便后续跨市场（如美股/港股 GICS 一级）直接复用同一套持仓加权汇总逻辑。
type IndustryLookup func(code string) (l1 Industry, l2 Industry, ok bool)

// AggregateETFExposure 按持仓权重汇总一级与二级行业暴露，得到归一化后的暴露向量。
// 规则：
//   - 忽略权重 <= 0 的持仓（如新股获配 0.00%）；
//   - 按匹配到行业的持仓权重之和（CoveredWeight）做归一化，使暴露向量总和为 100%；
//   - 最大行业归一化权重严格超过 50% 时标为该行业，否则标为“多行业”；
//   - 若全部持仓都无法匹配行业（CoveredWeight <= 0），返回 nil，由调用方退回指数推断。
func AggregateETFExposure(scheme Scheme, holdings []ETFHolding, reportDate, reportScope string, lookup IndustryLookup) *ETFIndustryExposure {
	if len(holdings) == 0 || lookup == nil {
		return nil
	}
	type bucket struct {
		ind    Industry
		weight float64
	}
	l1Map := map[string]*bucket{}
	l2Map := map[string]*bucket{}

	var (
		totalWeight     float64
		coveredWeight   float64
		l2CoveredWeight float64
		unmatchedWeight float64
		holdingCount    int
		matchedCount    int
		unmatchedCount  int
	)

	for _, h := range holdings {
		if h.Weight <= 0 {
			continue
		}
		holdingCount++
		totalWeight += h.Weight
		l1, l2, ok := lookup(h.Code)
		if !ok || l1.Name == "" {
			unmatchedCount++
			unmatchedWeight += h.Weight
			continue
		}
		matchedCount++
		coveredWeight += h.Weight
		key1 := l1.Code
		if key1 == "" {
			key1 = l1.Name
		}
		if b, exists := l1Map[key1]; exists {
			b.weight += h.Weight
		} else {
			l1Map[key1] = &bucket{ind: l1, weight: h.Weight}
		}
		if l2.Name != "" {
			l2CoveredWeight += h.Weight
			key2 := l2.Code
			if key2 == "" {
				key2 = l2.Name
			}
			if b, exists := l2Map[key2]; exists {
				b.weight += h.Weight
			} else {
				l2Map[key2] = &bucket{ind: l2, weight: h.Weight}
			}
		}
	}

	if coveredWeight <= 0 {
		return nil
	}

	buildVector := func(m map[string]*bucket, denom float64) ([]IndustryExposure, string, string) {
		if len(m) == 0 || denom <= 0 {
			return nil, "", ""
		}
		items := make([]*bucket, 0, len(m))
		for _, b := range m {
			items = append(items, b)
		}
		sort.Slice(items, func(i, j int) bool {
			if items[i].weight != items[j].weight {
				return items[i].weight > items[j].weight
			}
			if items[i].ind.Code != items[j].ind.Code {
				return items[i].ind.Code < items[j].ind.Code
			}
			return items[i].ind.Name < items[j].ind.Name
		})
		vec := make([]IndustryExposure, 0, len(items))
		for _, b := range items {
			vec = append(vec, IndustryExposure{
				Code:      b.ind.Code,
				Name:      b.ind.Name,
				Weight:    round2(b.weight / denom * 100),
				RawWeight: round2(b.weight),
			})
		}
		primaryName := ETFMultiIndustry
		primaryCode := ""
		if items[0].weight/denom*100 > 50 {
			primaryName = items[0].ind.Name
			primaryCode = items[0].ind.Code
		}
		return vec, primaryName, primaryCode
	}

	l1Vec, primaryL1, primaryL1Code := buildVector(l1Map, coveredWeight)
	l2Vec, primaryL2, primaryL2Code := buildVector(l2Map, l2CoveredWeight)

	exp := &ETFIndustryExposure{
		Scheme:          scheme,
		Source:          ETFExposureHoldings,
		ReportDate:      reportDate,
		ReportScope:     reportScope,
		TotalWeight:     round2(totalWeight),
		CoveredWeight:   round2(coveredWeight),
		HoldingCount:    holdingCount,
		MatchedCount:    matchedCount,
		UnmatchedCount:  unmatchedCount,
		UnmatchedWeight: round2(unmatchedWeight),
		PrimaryL1:       primaryL1,
		PrimaryL1Code:   primaryL1Code,
		PrimaryL2:       primaryL2,
		PrimaryL2Code:   primaryL2Code,
		Level1:          l1Vec,
		Level2:          l2Vec,
	}
	if unmatchedCount > 0 {
		exp.Note = fmt.Sprintf("%d 只持仓股票未查到行业（占净值 %.2f%%）", unmatchedCount, exp.UnmatchedWeight)
	}
	return exp
}

// CalcETFExposure 使用申万 2021 数据集按报告期日期汇总股票型 ETF 的申万一级、二级行业暴露。
// reportDate 为空时退回北京时间今天。
func (d *Dataset) CalcETFExposure(holdings []ETFHolding, reportDate, reportScope string) *ETFIndustryExposure {
	if d == nil || len(holdings) == 0 {
		return nil
	}
	date := strings.TrimSpace(reportDate)
	if date == "" {
		date = utils.ShanghaiToday().Format(time.DateOnly)
	}
	return AggregateETFExposure(d.Scheme, holdings, reportDate, reportScope, func(code string) (Industry, Industry, bool) {
		a, err := d.Lookup(code, date)
		if err != nil || a.Legacy || a.UnknownCode || len(a.Levels) == 0 {
			return Industry{}, Industry{}, false
		}
		l1 := a.Levels[0]
		var l2 Industry
		if len(a.Levels) >= 2 {
			l2 = a.Levels[1]
		}
		return l1, l2, true
	})
}

type indexIndustryRule struct {
	keywords []string
	l1       string
	l2       string
}

// multiIndustryThemeKeywords 表示明确跨多个申万一级行业的主题指数，兜底推断时标为“多行业”。
// 不放裸词“消费”，避免遮蔽更具体的“消费电子”。
var multiIndustryThemeKeywords = []string{
	"新能源汽车", "新能源车", "人工智能", "碳中和", "低碳", "ESG",
	"红利", "低波", "股息", "现金流", "基本面", "价值", "成长", "质量", "动量",
	"一带一路", "央企", "国企", "民企", "专精特新", "高端制造", "智能制造",
	"数字经济", "物联网", "元宇宙", "低空经济", "养老", "科技龙头", "新经济",
	"主要消费", "可选消费", "消费龙头", "线上消费", "在线消费", "必选消费", "新兴消费",
}

// indexIndustryRules 按从细到粗顺序把跟踪指数名称映射到申万 2021 一级/二级行业名称。
// 更具体的复合词必须排在短词前面（如“电力设备”先于“电力”、“酒店”先于“酒”、“消费电子”不被“消费”遮蔽）。
// 具体行业代码在运行时从用户本机的 Dataset 查出，不在源码中内嵌申万代码表。
var indexIndustryRules = []indexIndustryRule{
	{keywords: []string{"半导体", "芯片"}, l1: "电子", l2: "半导体"},
	{keywords: []string{"消费电子"}, l1: "电子", l2: "消费电子"},
	{keywords: []string{"证券", "券商"}, l1: "非银金融", l2: "证券Ⅱ"},
	{keywords: []string{"保险"}, l1: "非银金融", l2: "保险Ⅱ"},
	{keywords: []string{"白酒"}, l1: "食品饮料", l2: "白酒Ⅱ"},
	{keywords: []string{"光伏"}, l1: "电力设备", l2: "光伏设备"},
	{keywords: []string{"电池", "锂电"}, l1: "电力设备", l2: "电池"},
	{keywords: []string{"电网"}, l1: "电力设备", l2: "电网设备"},
	{keywords: []string{"电力设备", "电气设备", "新能源", "风电", "储能"}, l1: "电力设备"},
	{keywords: []string{"医疗器械"}, l1: "医药生物", l2: "医疗器械"},
	{keywords: []string{"中药"}, l1: "医药生物", l2: "中药Ⅱ"},
	{keywords: []string{"化学制药"}, l1: "医药生物", l2: "化学制药"},
	{keywords: []string{"生物医药", "创新药", "生物制品"}, l1: "医药生物", l2: "生物制品"},
	{keywords: []string{"医疗"}, l1: "医药生物"},
	{keywords: []string{"医药"}, l1: "医药生物"},
	{keywords: []string{"煤炭"}, l1: "煤炭", l2: "煤炭开采"},
	{keywords: []string{"房地产", "地产"}, l1: "房地产", l2: "房地产开发"},
	{keywords: []string{"游戏"}, l1: "传媒", l2: "游戏Ⅱ"},
	{keywords: []string{"软件", "大数据", "云计算", "信创"}, l1: "计算机", l2: "软件开发"},
	{keywords: []string{"旅游", "酒店", "社会服务"}, l1: "社会服务"},
	{keywords: []string{"银行"}, l1: "银行"},
	{keywords: []string{"非银金融", "非银"}, l1: "非银金融"},
	{keywords: []string{"酒", "食品饮料", "食品"}, l1: "食品饮料"},
	{keywords: []string{"军工", "国防"}, l1: "国防军工"},
	{keywords: []string{"有色", "稀土", "黄金股", "黄金产业"}, l1: "有色金属"},
	{keywords: []string{"钢铁"}, l1: "钢铁"},
	{keywords: []string{"石油", "石化", "油气"}, l1: "石油石化"},
	{keywords: []string{"化工"}, l1: "基础化工"},
	{keywords: []string{"建材", "建筑材料"}, l1: "建筑材料"},
	{keywords: []string{"基建", "建筑装饰", "建筑"}, l1: "建筑装饰"},
	{keywords: []string{"电力", "公用事业"}, l1: "公用事业"},
	{keywords: []string{"5G", "通信"}, l1: "通信"},
	{keywords: []string{"计算机"}, l1: "计算机"},
	{keywords: []string{"传媒", "影视", "动漫"}, l1: "传媒"},
	{keywords: []string{"家电", "家用电器"}, l1: "家用电器"},
	{keywords: []string{"汽车"}, l1: "汽车"},
	{keywords: []string{"机械", "工业母机", "机器人"}, l1: "机械设备"},
	{keywords: []string{"电子"}, l1: "电子"},
	{keywords: []string{"农业", "农林牧渔", "畜牧", "养殖"}, l1: "农林牧渔"},
	{keywords: []string{"交运", "交通运输", "物流", "航空", "航运"}, l1: "交通运输"},
	{keywords: []string{"环保"}, l1: "环保"},
	{keywords: []string{"商贸", "零售"}, l1: "商贸零售"},
	{keywords: []string{"纺织", "服装"}, l1: "纺织服饰"},
	{keywords: []string{"轻工", "家居"}, l1: "轻工制造"},
	{keywords: []string{"美容护理", "美护"}, l1: "美容护理"},
}

// InferETFExposure 在拿不到持仓或持仓无法匹配行业时，按跟踪指数（名称 → 指数 → 行业）推断主行业。
// 返回结果的 Source 固定为 ETFExposureIndexInferred（指数推断）。无法推断时返回 nil。
func InferETFExposure(in ETFInput, d *Dataset, reason string) *ETFIndustryExposure {
	indexName := resolveTargetText(in)
	if indexName == "" {
		return nil
	}

	note := "按跟踪指数推断"
	if reason != "" {
		note = reason + "，按跟踪指数推断"
	}

	resolveCode := func(name string) string {
		if d == nil || name == "" {
			return ""
		}
		if ind, err := d.Find(name); err == nil {
			return ind.Code
		}
		return ""
	}

	// 1. 宽基指数直接推断为“多行业”。
	if isBroadIndex(indexName) {
		return &ETFIndustryExposure{
			Scheme:        SW2021,
			Source:        ETFExposureIndexInferred,
			InferredIndex: indexName,
			PrimaryL1:     ETFMultiIndustry,
			Note:          note,
		}
	}

	// 2. 明确的跨行业主题指数推断为“多行业”（须放在通用行业词之前，避免“新能源汽车”命中“汽车”）。
	upperIdx := strings.ToUpper(indexName)
	if containsASCIIWord(upperIdx, "AI") || containsASCIIWord(upperIdx, "ESG") || containsAny(indexName, multiIndustryThemeKeywords...) {
		return &ETFIndustryExposure{
			Scheme:        SW2021,
			Source:        ETFExposureIndexInferred,
			InferredIndex: indexName,
			PrimaryL1:     ETFMultiIndustry,
			Note:          note,
		}
	}

	// 3. 按行业关键词映射申万一级（及可选二级）行业。
	for _, rule := range indexIndustryRules {
		if containsAny(indexName, rule.keywords...) || containsAny(upperIdx, rule.keywords...) {
			return &ETFIndustryExposure{
				Scheme:        SW2021,
				Source:        ETFExposureIndexInferred,
				InferredIndex: indexName,
				PrimaryL1:     rule.l1,
				PrimaryL1Code: resolveCode(rule.l1),
				PrimaryL2:     rule.l2,
				PrimaryL2Code: resolveCode(rule.l2),
				Note:          note,
			}
		}
	}

	return nil
}

// NeedsAShareExposure 报告该类型 ETF 是否需要计算 A 股申万行业暴露（仅宽基、行业、主题）。
func (c ETFCategory) NeedsAShareExposure() bool {
	return c == ETFCategoryBroad || c == ETFCategoryIndustry || c == ETFCategoryTheme
}

// ClassifyETF 组合类型标签、持仓加权行业暴露和指数推断兜底，生成完整的 ETF 分类结果。跨境 ETF 只打标签，
// 它的 GICS 一级暴露由 ClassifyCrossBorderETF 计算。
func ClassifyETF(in ETFInput, report *eastmoney.FundHoldingsReport, sw *Dataset, holdingsErr, swErr error) *ETFClassification {
	cat, source := ClassifyETFCategory(in)
	res := &ETFClassification{
		Category:       cat,
		CategoryLabel:  cat.Label(),
		CategorySource: source,
	}
	if cat == ETFCategoryCrossBorder {
		res.ExposureNote = "跨境 ETF 不计算申万行业暴露（按持仓计算 GICS 一级暴露）"
		return res
	}
	if !cat.NeedsAShareExposure() {
		return res
	}

	if report != nil && len(report.Holdings) > 0 && sw != nil {
		holdings := make([]ETFHolding, 0, len(report.Holdings))
		for _, h := range report.Holdings {
			holdings = append(holdings, ETFHolding{
				Code:   h.Code,
				Name:   h.Name,
				Weight: h.Weight,
			})
		}
		scope := ETFReportScopeTop10
		if report.Full {
			scope = ETFReportScopeFull
		}
		if exp := sw.CalcETFExposure(holdings, report.ReportDate, scope); exp != nil {
			res.Exposure = exp
			return res
		}
	}

	// 拿不到持仓、申万数据不可用或持仓均无法匹配行业时，退回跟踪指数推断。
	reason := fallbackReason(report, holdingsErr, swErr)
	if inferred := InferETFExposure(in, sw, reason); inferred != nil {
		res.Exposure = inferred
		return res
	}
	res.ExposureNote = reason + "，且无法从跟踪标的推断行业"
	return res
}

func fallbackReason(report *eastmoney.FundHoldingsReport, holdingsErr, swErr error) string {
	switch {
	case holdingsErr != nil:
		return "持仓获取失败"
	case report == nil || len(report.Holdings) == 0:
		return "未获取到持仓明细"
	case swErr != nil:
		return "申万行业数据不可用"
	default:
		return "持仓股票均未匹配到申万行业"
	}
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

// 持仓证券的市场，用于跨境 ETF 按市场选择映射口径。
const (
	HoldingMarketA  = "a"  // 6 位数字：沪深北 A 股
	HoldingMarketHK = "hk" // 1–5 位数字：港股
	HoldingMarketUS = "us" // 字母开头：美股代码
)

// HoldingMarket 按天天基金持仓表里的证券代码判断市场，认不出时返回空字符串。
func HoldingMarket(code string) string {
	code = strings.ToUpper(strings.TrimSpace(code))
	if code == "" {
		return ""
	}
	if _, ok := NormalizeSecurity(code); ok && len(code) == 6 {
		return HoldingMarketA
	}
	if _, ok := NormalizeHKCode(code); ok {
		return HoldingMarketHK
	}
	if code[0] >= 'A' && code[0] <= 'Z' {
		for _, r := range code {
			if !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '/') {
				return ""
			}
		}
		return HoldingMarketUS
	}
	return ""
}

// GICSHoldingSources 是跨境 ETF 计算 GICS 一级暴露时按市场使用的行业数据，任一项为 nil 时该市场的持仓记为未匹配。
type GICSHoldingSources struct {
	SW   *Dataset             // A 股：申万 2021 → GICS
	HK   *HKIndustryList      // 港股：东方财富所属行业 → GICS
	US   map[string]USCompany // 美股：SEC SIC → GICS，键是大写股票代码
	Date string               // A 股按这一天的申万归属（报告期截止日）
}

// Lookup 返回按市场把持仓映射到 GICS 一级的 IndustryLookup（只有一级，二级为空）。
func (src GICSHoldingSources) Lookup() IndustryLookup {
	return func(code string) (Industry, Industry, bool) {
		m, ok := src.Map(code)
		if !ok {
			return Industry{}, Industry{}, false
		}
		return m.Sector.Industry(), Industry{}, true
	}
}

// Map 把一只持仓映射到 GICS 一级。
func (src GICSHoldingSources) Map(code string) (GICSMapping, bool) {
	switch HoldingMarket(code) {
	case HoldingMarketA:
		if src.SW == nil {
			return GICSMapping{}, false
		}
		date := src.Date
		if date == "" {
			date = utils.ShanghaiToday().Format(time.DateOnly)
		}
		a, err := src.SW.Lookup(code, date)
		if err != nil {
			return GICSMapping{}, false
		}
		return AssignmentToGICS(a)
	case HoldingMarketHK:
		item, ok := src.HK.Lookup(code)
		if !ok {
			return GICSMapping{}, false
		}
		return HKToGICS(item.Industry)
	case HoldingMarketUS:
		company, ok := src.US[strings.ToUpper(strings.TrimSpace(code))]
		if !ok {
			return GICSMapping{}, false
		}
		m, err := SICMapping(company.SIC, company.SICDescription)
		return m, err == nil
	}
	return GICSMapping{}, false
}

// ClassifyCrossBorderETF 用持仓加权计算跨境 ETF 的 GICS 一级暴露，复用 AggregateETFExposure 的汇总规则
// （按覆盖权重归一化，最大板块超过 50% 时标为该板块，否则“多行业”）。note 追加在暴露结果的说明里（如未来得及查询的持仓）。
// 非跨境 ETF 返回 nil。
func ClassifyCrossBorderETF(in ETFInput, report *eastmoney.FundHoldingsReport, holdingsErr error, src GICSHoldingSources, note string) *ETFClassification {
	cat, source := ClassifyETFCategory(in)
	if cat != ETFCategoryCrossBorder {
		return nil
	}
	res := &ETFClassification{Category: cat, CategoryLabel: cat.Label(), CategorySource: source}
	switch {
	case holdingsErr != nil:
		res.ExposureNote = "持仓获取失败，无法计算 GICS 一级暴露"
		return res
	case report == nil || len(report.Holdings) == 0:
		res.ExposureNote = "未获取到股票持仓明细（可能通过联接或其他基金间接持有），无法计算 GICS 一级暴露"
		return res
	}
	holdings := make([]ETFHolding, 0, len(report.Holdings))
	for _, h := range report.Holdings {
		holdings = append(holdings, ETFHolding{Code: h.Code, Name: h.Name, Weight: h.Weight})
	}
	scope := ETFReportScopeTop10
	if report.Full {
		scope = ETFReportScopeFull
	}
	if src.Date == "" {
		src.Date = report.ReportDate
	}
	exp := AggregateETFExposure(GICS, holdings, report.ReportDate, scope, src.Lookup())
	if exp == nil {
		res.ExposureNote = "持仓股票均未匹配到 GICS 一级板块"
		if note != "" {
			res.ExposureNote += "（" + note + "）"
		}
		return res
	}
	exp.Note = strings.Join(nonEmpty(exp.Note, note), "；")
	res.Exposure = exp
	return res
}

// CrossBorderHoldingCodes 返回持仓里按权重从大到小排列的美股代码，用于按优先级查询 SIC。
func CrossBorderHoldingCodes(report *eastmoney.FundHoldingsReport, market string) []string {
	if report == nil {
		return nil
	}
	items := make([]eastmoney.FundHolding, 0, len(report.Holdings))
	for _, h := range report.Holdings {
		if h.Weight > 0 && HoldingMarket(h.Code) == market {
			items = append(items, h)
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Weight > items[j].Weight })
	out := make([]string, 0, len(items))
	for _, h := range items {
		out = append(out, strings.ToUpper(strings.TrimSpace(h.Code)))
	}
	return out
}

func nonEmpty(items ...string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		if item != "" {
			out = append(out, item)
		}
	}
	return out
}
