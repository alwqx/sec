package classify

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/alwqx/sec/provider/eastmoney"
)

const cbondSource = "东方财富数据中心 datacenter-web.eastmoney.com（RPT_BOND_BS_INFO、RPT_BOND_CB_CLAUSE）"

var (
	// ErrNoUnderlying 表示可转债/可交换债在数据源里缺少正股（标的股票）代码。
	ErrNoUnderlying = errors.New("缺少正股代码")
	// ErrNonAShareUnderlying 表示正股（标的股票）不是沪深北 A 股（如老三板/新三板股票），无法查 A 股行业分类。
	ErrNonAShareUnderlying = errors.New("不是沪深北 A 股")
)

// CBondList 保存全部可转债与可交换债列表及其正股映射索引。
type CBondList struct {
	Source    string                      `json:"source"`
	FetchedAt string                      `json:"fetched_at"`
	DataDate  string                      `json:"data_date"`
	Bonds     []eastmoney.ConvertibleBond `json:"bonds"`

	byExCode map[string]int
	byCode   map[string]int
	byName   map[string]int
	byStock  map[string][]int
}

// BuildCBonds 从上游列表构建 CBondList 并建立查询索引。
func BuildCBonds(bonds []eastmoney.ConvertibleBond, fetchedAt time.Time) (*CBondList, error) {
	if len(bonds) == 0 {
		return nil, fmt.Errorf("可转债列表为空")
	}
	copied := make([]eastmoney.ConvertibleBond, len(bonds))
	copy(copied, bonds)
	sort.Slice(copied, func(i, j int) bool { return copied[i].ExCode < copied[j].ExCode })
	list := &CBondList{
		Source:    cbondSource,
		FetchedAt: fetchedAt.Format(time.RFC3339),
		DataDate:  fetchedAt.In(time.FixedZone("CST", 8*3600)).Format(time.DateOnly),
		Bonds:     copied,
	}
	list.reindex()
	return list, nil
}

func (l *CBondList) reindex() {
	l.byExCode = make(map[string]int, len(l.Bonds))
	l.byCode = make(map[string]int, len(l.Bonds))
	l.byName = make(map[string]int, len(l.Bonds))
	l.byStock = map[string][]int{}
	for i, b := range l.Bonds {
		if ex := strings.ToUpper(strings.TrimSpace(b.ExCode)); ex != "" {
			l.byExCode[ex] = i
		}
		if code := strings.TrimSpace(b.Code); code != "" {
			if prev, exists := l.byCode[code]; !exists || preferBond(b, l.Bonds[prev]) {
				l.byCode[code] = i
			}
		}
		if name := normalizeName(b.Name); name != "" {
			if prev, exists := l.byName[name]; !exists || preferBond(b, l.Bonds[prev]) {
				l.byName[name] = i
			}
		}
		if stockCode, err := UnderlyingAShareCode(b); err == nil {
			l.byStock[stockCode] = append(l.byStock[stockCode], i)
		}
	}
}

func (l *CBondList) ensureIndex() {
	if l.byExCode == nil {
		l.reindex()
	}
}

func normalizeName(name string) string {
	return strings.ToUpper(strings.TrimSpace(name))
}

// preferBond 在同代码或同简称冲突时决定是否用 candidate 覆盖 existing：
// 优先保留未退市/未到期的债券，其次保留上市日期更新的债券。
func preferBond(candidate, existing eastmoney.ConvertibleBond) bool {
	candEnded := candidate.DelistDate != "" || candidate.Expired
	existEnded := existing.DelistDate != "" || existing.Expired
	if candEnded != existEnded {
		return !candEnded
	}
	if candidate.ListingDate != existing.ListingDate {
		return candidate.ListingDate > existing.ListingDate
	}
	return false
}

// NormalizeBondExCode 把 SH113050、sh113050、113050.SH、NQ404001、404001.NQ 统一成带前缀的大写代码。
// 不带市场前缀/后缀或不是 6 位数字时返回 ("", false)。
func NormalizeBondExCode(text string) (string, bool) {
	s := strings.ToUpper(strings.TrimSpace(text))
	for _, ex := range []string{"SH", "SZ", "BJ", "NQ"} {
		if strings.HasPrefix(s, ex) {
			code := s[len(ex):]
			if isSixDigits(code) {
				return ex + code, true
			}
			return "", false
		}
		if strings.HasSuffix(s, "."+ex) {
			code := s[:len(s)-len(ex)-1]
			if isSixDigits(code) {
				return ex + code, true
			}
			return "", false
		}
	}
	return "", false
}

func isSixDigits(code string) bool {
	if len(code) != 6 {
		return false
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func isMarketBondCode(market, code string) bool {
	if !isSixDigits(code) {
		return false
	}
	switch market {
	case "SH":
		return strings.HasPrefix(code, "10") || strings.HasPrefix(code, "11") ||
			strings.HasPrefix(code, "13") || strings.HasPrefix(code, "14")
	case "SZ":
		return strings.HasPrefix(code, "115") || strings.HasPrefix(code, "117") ||
			strings.HasPrefix(code, "12")
	case "BJ":
		return strings.HasPrefix(code, "810")
	case "NQ":
		return strings.HasPrefix(code, "404") || strings.HasPrefix(code, "810")
	default:
		// 裸 6 位代码覆盖沪深北及股转系统的可转债/可交换债号段，明确排除深市基金号段 15/16/18。
		return strings.HasPrefix(code, "10") || strings.HasPrefix(code, "11") ||
			strings.HasPrefix(code, "12") || strings.HasPrefix(code, "13") ||
			strings.HasPrefix(code, "14") || strings.HasPrefix(code, "404") ||
			strings.HasPrefix(code, "810")
	}
}

// IsBondCode 报告输入的代码段是否属于可转债/可交换债代码（可带 SH/SZ/BJ/NQ 前缀或后缀）。
// 与沪深北 A 股股票号段及深市 ETF/LOF/REITs 号段（15/16/18）不重叠。
func IsBondCode(text string) bool {
	s := strings.ToUpper(strings.TrimSpace(text))
	if exCode, ok := NormalizeBondExCode(s); ok {
		return isMarketBondCode(exCode[:2], exCode[2:])
	}
	return isMarketBondCode("", s)
}

// HasExplicitBondMarket 报告输入是否同时带有明确市场前缀/后缀（SH/SZ/BJ/NQ）且属于对应市场的转债号段。
// 用于 sec info 区分 SH110011（歌华转债）和裸 110011（易方达基金 OF110011），同时不拦截 SZ159915 等深市基金。
func HasExplicitBondMarket(text string) bool {
	exCode, ok := NormalizeBondExCode(text)
	if !ok {
		return false
	}
	return isMarketBondCode(exCode[:2], exCode[2:])
}

// Find 按完整代码（SH113050 / 113050.SH）、6 位代码（113050）或简称（南银转债、G三峡EB2）查找可转债/可交换债。
func (l *CBondList) Find(query string) (eastmoney.ConvertibleBond, bool) {
	if l == nil {
		return eastmoney.ConvertibleBond{}, false
	}
	l.ensureIndex()
	q := strings.TrimSpace(query)
	if q == "" {
		return eastmoney.ConvertibleBond{}, false
	}
	if exCode, ok := NormalizeBondExCode(q); ok {
		if idx, found := l.byExCode[exCode]; found {
			return l.Bonds[idx], true
		}
		return eastmoney.ConvertibleBond{}, false
	}
	if isSixDigits(q) {
		if idx, found := l.byCode[q]; found {
			return l.Bonds[idx], true
		}
		return eastmoney.ConvertibleBond{}, false
	}
	if idx, found := l.byName[normalizeName(q)]; found {
		return l.Bonds[idx], true
	}
	return eastmoney.ConvertibleBond{}, false
}

// FindByExCode 仅在输入带有明确市场前缀/后缀时按 ExCode 查找债券。
func (l *CBondList) FindByExCode(query string) (eastmoney.ConvertibleBond, bool) {
	if l == nil {
		return eastmoney.ConvertibleBond{}, false
	}
	exCode, ok := NormalizeBondExCode(query)
	if !ok {
		return eastmoney.ConvertibleBond{}, false
	}
	l.ensureIndex()
	if idx, found := l.byExCode[exCode]; found {
		return l.Bonds[idx], true
	}
	return eastmoney.ConvertibleBond{}, false
}

// ForStock 返回正股（标的股票）为 stockCode 的全部可转债与可交换债，按 ExCode 排序。
func (l *CBondList) ForStock(stockCode string) []eastmoney.ConvertibleBond {
	if l == nil {
		return nil
	}
	code, ok := NormalizeSecurity(stockCode)
	if !ok {
		return nil
	}
	l.ensureIndex()
	indices := l.byStock[code]
	if len(indices) == 0 {
		return nil
	}
	out := make([]eastmoney.ConvertibleBond, 0, len(indices))
	for _, idx := range indices {
		out = append(out, l.Bonds[idx])
	}
	return out
}

func stockRole(b eastmoney.ConvertibleBond) string {
	if b.Exchangeable {
		return "标的股票"
	}
	return "正股"
}

// UnderlyingExCode 返回正股（标的股票）的展示代码：优先用 StockExCode，为空时对有效 A 股 6 位代码补上交易所前缀，否则返回 StockCode。
func UnderlyingExCode(b eastmoney.ConvertibleBond) string {
	if ex := strings.TrimSpace(b.StockExCode); ex != "" {
		return ex
	}
	raw := strings.TrimSpace(b.StockCode)
	if raw == "" {
		return ""
	}
	if code, ok := NormalizeSecurity(raw); ok && !IsBondCode(code) {
		return ExCode(code)
	}
	return raw
}

// UnderlyingDisplay 返回正股（标的股票）的代码和简称拼接文字（如 "SH600900 长江电力"），两者皆空时返回空字符串。
func UnderlyingDisplay(b eastmoney.ConvertibleBond) string {
	return strings.TrimSpace(UnderlyingExCode(b) + " " + strings.TrimSpace(b.StockName))
}

func stockDisplay(b eastmoney.ConvertibleBond) string {
	code := UnderlyingExCode(b)
	if b.StockName != "" {
		return fmt.Sprintf("%s（%s）", code, b.StockName)
	}
	return code
}

// UnderlyingAShareCode 返回债券对应的 6 位沪深北 A 股正股代码；缺少正股或正股不是沪深北 A 股时返回明确错误。
func UnderlyingAShareCode(b eastmoney.ConvertibleBond) (string, error) {
	if strings.TrimSpace(b.StockExCode) == "" && strings.TrimSpace(b.StockCode) == "" {
		return "", fmt.Errorf("%s %s（%s）%w，无法确定所属行业", b.TypeLabel(), b.ExCode, b.Name, ErrNoUnderlying)
	}
	target := b.StockExCode
	if target == "" {
		target = b.StockCode
	}
	code, ok := NormalizeSecurity(target)
	if !ok || IsBondCode(code) {
		return "", fmt.Errorf("%s %s%w，没有 A 股行业归属", stockRole(b), stockDisplay(b), ErrNonAShareUnderlying)
	}
	return code, nil
}

// LookupCBond 用债券对应的正股（可交换债为标的股票）查询 date（YYYY-MM-DD）时的行业归属。
//
// 正股缺失、正股不是沪深北 A 股、或正股在指定日期没有行业归属时，都会返回写明原因的错误。
func (d *Dataset) LookupCBond(b eastmoney.ConvertibleBond, date string) (Assignment, error) {
	stockCode, err := UnderlyingAShareCode(b)
	if err != nil {
		return Assignment{}, err
	}
	a, err := d.Lookup(stockCode, date)
	if err == nil {
		if a.Name == "" {
			a.Name = b.StockName
		}
		return a, nil
	}
	if errors.Is(err, ErrBeforeSince) {
		return a, err
	}
	if errors.Is(err, ErrNotFound) {
		return a, fmt.Errorf("%s %s 在 %s %w", stockRole(b), stockDisplay(b), date, ErrNotFound)
	}
	return a, err
}

// CBondMember 是按行业成分映射出的可转债或可交换债。
type CBondMember struct {
	Bond         eastmoney.ConvertibleBond
	IndustryCode string // 正股所属末级行业代码
	StartDate    string // 正股归入该末级行业的日期
	Active       bool   // 债券在查询日期是否处于上市存续期
}

// CBondMembers 从行业成分股集合中映射出对应的可转债与可交换债，按债券 ExCode 排序。
//
// includeInactive 为 false 时，只保留在 date 处于上市存续期 [ListingDate, EndDate) 的债券，
// 避免历史查询出现前视偏差，同时排除已退市或尚未上市的债券。
func CBondMembers(cbonds *CBondList, stockMembers []Member, date string, includeInactive bool) []CBondMember {
	if cbonds == nil || len(stockMembers) == 0 {
		return []CBondMember{}
	}
	cbonds.ensureIndex()
	seen := map[string]bool{}
	out := []CBondMember{}
	for _, m := range stockMembers {
		for _, idx := range cbonds.byStock[m.Security] {
			b := cbonds.Bonds[idx]
			if seen[b.ExCode] {
				continue
			}
			active := b.ActiveOn(date)
			if !includeInactive && !active {
				continue
			}
			seen[b.ExCode] = true
			out = append(out, CBondMember{
				Bond:         b,
				IndustryCode: m.Code,
				StartDate:    m.StartDate,
				Active:       active,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Bond.ExCode < out[j].Bond.ExCode })
	return out
}
