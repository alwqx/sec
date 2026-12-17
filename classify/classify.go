// Package classify 保存证券的行业分类，支持多套口径同时存在，并能按日期查询当时的归属。
//
// 数据模型对应两张表：
//
//   - classification(scheme, version, code, name, level, parent_code)：Dataset 的 Scheme、Version 加上 Industries；
//   - membership(scheme, security, code, start_date, end_date)：Dataset 的 Memberships，区间是 [start_date, end_date)，
//     end_date 为空表示至今仍有效。
//
// 目前的口径：申万 2021（sw2021，三级）、中证行业（csi，四级）、证监会行业（csrc，门类和大类）。
// 跨市场比较用 GICS 一级（gics.go）：美股 SIC、港股东方财富所属行业和申万、中证一级经静态映射表换算。
// 回测和历史聚类要按当时的归属取数（Lookup、Members 的 date 参数），不能用最新分类回填历史。
package classify

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/alwqx/sec/utils"
)

// Scheme 是分类口径。
type Scheme string

const (
	SW2021 Scheme = "sw2021" // 申万行业分类 2021 版
	CSI    Scheme = "csi"    // 中证行业分类
	CSRC   Scheme = "csrc"   // 证监会行业分类（中证指数官网结果里附带）
)

// Schemes 是全部口径，按展示顺序排列。
var Schemes = []Scheme{SW2021, CSI, CSRC}

// Label 返回口径的中文名称。
func (s Scheme) Label() string {
	switch s {
	case SW2021:
		return "申万2021"
	case CSI:
		return "中证"
	case CSRC:
		return "证监会"
	case GICS:
		return "GICS一级"
	case SIC:
		return "SIC"
	case HK:
		return "东财港股行业"
	}
	return string(s)
}

// ParseScheme 解析命令行输入的口径，接受 sw、sw2021、csi、csrc 和中文名称。
func ParseScheme(text string) (Scheme, error) {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "sw", "sw2021", "申万", "申万2021":
		return SW2021, nil
	case "csi", "中证":
		return CSI, nil
	case "csrc", "证监会":
		return CSRC, nil
	case "gics":
		return GICS, nil
	}
	return "", fmt.Errorf("不支持的分类口径 %q，可选 sw、csi、csrc、gics", text)
}

// ParseDate 解析查询日期，接受 YYYYMMDD 和 YYYY-MM-DD，为空时是北京时间今天。
func ParseDate(text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return utils.ShanghaiToday().Format(time.DateOnly), nil
	}
	for _, layout := range []string{"20060102", time.DateOnly} {
		if t, err := time.Parse(layout, text); err == nil {
			return t.Format(time.DateOnly), nil
		}
	}
	return "", fmt.Errorf("--date %q 格式不对，应为 YYYYMMDD 或 YYYY-MM-DD", text)
}

// Industry 是分类表的一行。ParentCode 为空表示一级行业。
type Industry struct {
	Code       string `json:"code"`
	Name       string `json:"name"`
	Level      int    `json:"level"`
	ParentCode string `json:"parent_code,omitempty"`
}

// Membership 是归属表的一行：Security 在 [StartDate, EndDate) 期间属于 Code。日期是 YYYY-MM-DD，EndDate 为空表示至今。
type Membership struct {
	Security  string `json:"security"`
	Code      string `json:"code"`
	StartDate string `json:"start_date"`
	EndDate   string `json:"end_date,omitempty"`
}

func (m Membership) covers(date string) bool {
	return m.StartDate <= date && (m.EndDate == "" || date < m.EndDate)
}

// Dataset 是一套口径的分类表和归属表。
type Dataset struct {
	Scheme  Scheme `json:"scheme"`
	Version string `json:"version"`
	Source  string `json:"source"`
	// FetchedAt 是最近一次从上游取数的时间（RFC 3339）。
	FetchedAt string `json:"fetched_at"`
	// DataDate 是上游数据的更新日期：申万是文件里最新的更新日期，中证是最近一次快照日期。
	DataDate string `json:"data_date"`
	// Since 是归属记录的起始日期，更早的日期没有本口径的数据：申万 2021 版自 2021-07-30 起实施；
	// 中证官网只给当前结果，历史从第一次快照开始积累。
	Since       string       `json:"since"`
	Industries  []Industry   `json:"industries"`
	Memberships []Membership `json:"memberships"`
	// Legacy 是申万 2021-07-30 之前的旧版行业代码归属，只有代码，没有可靠的名称。
	Legacy []Membership `json:"legacy,omitempty"`
	// Names 是证券简称（中证快照里带的），申万文件没有简称。
	Names map[string]string `json:"names,omitempty"`
	// UnknownCodes 是申万归属里出现、代码表里却没有的 2021 版行业代码（两个文件不同步时出现）。
	UnknownCodes []string `json:"unknown_codes,omitempty"`
	// Missing 是中证、证监会上一次快照里缺失、但还没有结束记录的证券 → 第一次缺失的快照日期。
	// 只缺一次可能是上游漏了，下一次快照仍然缺失才在第一次缺失的日期结束记录，避免历史里出现假的空档。
	Missing map[string]string `json:"missing,omitempty"`

	index *index
}

type index struct {
	industries map[string]Industry
	children   map[string][]string
	bySecurity map[string][]Membership
	legacy     map[string][]Membership
}

func groupBySecurity(rows []Membership) map[string][]Membership {
	out := map[string][]Membership{}
	for _, m := range rows {
		out[m.Security] = append(out[m.Security], m)
	}
	for _, list := range out {
		sort.Slice(list, func(i, j int) bool { return list[i].StartDate < list[j].StartDate })
	}
	return out
}

// reindex 重建查询索引，修改 Industries、Memberships 或 Legacy 后要调用。
func (d *Dataset) reindex() {
	idx := &index{industries: map[string]Industry{}, children: map[string][]string{}}
	for _, item := range d.Industries {
		idx.industries[item.Code] = item
		if item.ParentCode != "" {
			idx.children[item.ParentCode] = append(idx.children[item.ParentCode], item.Code)
		}
	}
	idx.bySecurity = groupBySecurity(d.Memberships)
	idx.legacy = groupBySecurity(d.Legacy)
	d.index = idx
}

func (d *Dataset) idx() *index {
	if d.index == nil {
		d.reindex()
	}
	return d.index
}

var (
	// ErrNotFound 表示证券在该日期没有归属记录（未上市、已退市或上游没有收录）。
	ErrNotFound = errors.New("没有行业归属记录")
	// ErrBeforeSince 表示日期早于本口径的归属记录起点。
	ErrBeforeSince = errors.New("没有更早的数据")
)

// Assignment 是一只证券在某天的行业归属。
type Assignment struct {
	Scheme   Scheme `json:"scheme"`
	Version  string `json:"version"`
	Security string `json:"security"`
	ExCode   string `json:"ex_code"`
	Name     string `json:"name,omitempty"`
	Date     string `json:"date"`
	Code     string `json:"code"`
	// Levels 是从一级到本级的行业。旧版代码（Legacy）没有名称，是空数组。
	Levels    []Industry `json:"levels"`
	StartDate string     `json:"start_date"`
	EndDate   string     `json:"end_date,omitempty"`
	// Legacy 表示这是申万 2021 版实施前的旧版代码，不能和 2021 版代码比较。
	Legacy bool `json:"legacy,omitempty"`
	// UnknownCode 表示代码不在分类表里，Levels 只有代码、没有名称。
	UnknownCode bool `json:"unknown_code,omitempty"`
}

// Level 返回第 n 级（从 1 开始）行业名称，没有时返回空字符串。
func (a Assignment) Level(n int) string {
	if n < 1 || n > len(a.Levels) {
		return ""
	}
	return a.Levels[n-1].Name
}

// Path 返回从一级到本级的行业代码链。代码不在分类表里时只有它自己（名称为空）。
func (d *Dataset) Path(code string) []Industry {
	idx := d.idx()
	var out []Industry
	for current, steps := code, 0; current != "" && steps < 8; steps++ {
		item, ok := idx.industries[current]
		if !ok {
			if len(out) == 0 {
				return []Industry{{Code: code}}
			}
			break
		}
		out = append(out, item)
		current = item.ParentCode
	}
	slices.Reverse(out)
	return out
}

// Lookup 返回证券在 date（YYYY-MM-DD）的行业归属。security 可以带交易所前缀或后缀。
func (d *Dataset) Lookup(security, date string) (Assignment, error) {
	code, ok := NormalizeSecurity(security)
	if !ok {
		return Assignment{}, fmt.Errorf("%s 不是 A 股代码", security)
	}
	result := Assignment{Scheme: d.Scheme, Version: d.Version, Security: code, ExCode: ExCode(code), Name: d.Names[code], Date: date, Levels: []Industry{}}
	idx := d.idx()
	if date < d.Since {
		for _, m := range idx.legacy[code] {
			if m.covers(date) {
				result.Code, result.StartDate, result.EndDate, result.Legacy = m.Code, m.StartDate, m.EndDate, true
				return result, nil
			}
		}
		if d.Scheme == SW2021 {
			return result, fmt.Errorf("%s 在 %s %w", code, date, ErrNotFound)
		}
		return result, fmt.Errorf("%s 早于%s行业的数据起点 %s：%w", date, d.Scheme.Label(), d.Since, ErrBeforeSince)
	}
	for _, m := range idx.bySecurity[code] {
		if m.covers(date) {
			result.Code, result.StartDate, result.EndDate = m.Code, m.StartDate, m.EndDate
			result.Levels = d.Path(m.Code)
			_, known := idx.industries[m.Code]
			result.UnknownCode = !known
			return result, nil
		}
	}
	return result, fmt.Errorf("%s 在 %s %w", code, date, ErrNotFound)
}

// FirstSeen 返回证券最早一条归属记录（含申万旧版代码）的开始日期，没有记录时返回空字符串。
func (d *Dataset) FirstSeen(security string) string {
	idx := d.idx()
	first := ""
	for _, list := range [][]Membership{idx.bySecurity[security], idx.legacy[security]} {
		if len(list) > 0 && (first == "" || list[0].StartDate < first) {
			first = list[0].StartDate
		}
	}
	return first
}

// Find 按代码或名称查找行业。名称在多个级别重复时取级别最高（数字最小）的，同级重名时报错。
func (d *Dataset) Find(query string) (Industry, error) {
	query = strings.TrimSpace(query)
	idx := d.idx()
	if item, ok := idx.industries[query]; ok {
		return item, nil
	}
	var matches []Industry
	for _, item := range d.Industries {
		if item.Name == query {
			matches = append(matches, item)
		}
	}
	if len(matches) == 0 {
		return Industry{}, fmt.Errorf("%s行业里没有 %q，可以用 sec industry list 查看全部行业", d.Scheme.Label(), query)
	}
	sort.SliceStable(matches, func(i, j int) bool { return matches[i].Level < matches[j].Level })
	if len(matches) > 1 && matches[0].Level == matches[1].Level {
		return Industry{}, fmt.Errorf("%s行业里有多个 %q（%s、%s），请改用行业代码", d.Scheme.Label(), query, matches[0].Code, matches[1].Code)
	}
	return matches[0], nil
}

// descendants 返回 code 自身和全部下级行业代码。
func (d *Dataset) descendants(code string) map[string]bool {
	idx := d.idx()
	out := map[string]bool{}
	queue := []string{code}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if out[current] {
			continue
		}
		out[current] = true
		queue = append(queue, idx.children[current]...)
	}
	return out
}

// Member 是行业在某天的一个成分股。
type Member struct {
	Security  string `json:"security"`
	ExCode    string `json:"ex_code"`
	Name      string `json:"name,omitempty"`
	Code      string `json:"code"`       // 成分股所属的末级行业
	StartDate string `json:"start_date"` // 归入该末级行业的日期
}

// Members 返回行业（含全部下级行业）在 date 的成分股，按代码排序。
func (d *Dataset) Members(code, date string) ([]Member, error) {
	if date < d.Since {
		return nil, fmt.Errorf("%s 早于%s行业的数据起点 %s：%w", date, d.Scheme.Label(), d.Since, ErrBeforeSince)
	}
	if _, ok := d.idx().industries[code]; !ok {
		return nil, fmt.Errorf("%s行业里没有代码 %s", d.Scheme.Label(), code)
	}
	codes := d.descendants(code)
	out := []Member{}
	for security, list := range d.idx().bySecurity {
		for _, m := range list {
			if m.covers(date) {
				if codes[m.Code] {
					out = append(out, Member{Security: security, ExCode: ExCode(security), Name: d.Names[security], Code: m.Code, StartDate: m.StartDate})
				}
				break
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Security < out[j].Security })
	return out, nil
}

// Level 返回某一级的全部行业，level 为 0 时返回全部，按代码排序。
func (d *Dataset) Level(level int) []Industry {
	out := []Industry{}
	for _, item := range d.Industries {
		if level == 0 || item.Level == level {
			out = append(out, item)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out
}

// MaxLevel 返回分类表的最大级数。
func (d *Dataset) MaxLevel() int {
	maxLevel := 0
	for _, item := range d.Industries {
		maxLevel = max(maxLevel, item.Level)
	}
	return maxLevel
}

// NormalizeSecurity 把 600036、SH600036、sh600036、600036.SH 统一成 6 位代码。
func NormalizeSecurity(text string) (string, bool) {
	code := strings.ToUpper(strings.TrimSpace(text))
	for _, ex := range []string{"SH", "SZ", "BJ"} {
		if strings.HasPrefix(code, ex) {
			code = code[2:]
			break
		}
		if strings.HasSuffix(code, "."+ex) {
			code = code[:len(code)-3]
			break
		}
	}
	if len(code) != 6 {
		return "", false
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	return code, true
}

// ExCode 按代码段推断交易所前缀：6 和 900 开头是上交所，0、2、3 开头是深交所，4、8、920 开头是北交所。
func ExCode(code string) string {
	switch {
	case strings.HasPrefix(code, "900"), strings.HasPrefix(code, "6"):
		return "SH" + code
	case strings.HasPrefix(code, "0"), strings.HasPrefix(code, "2"), strings.HasPrefix(code, "3"):
		return "SZ" + code
	case strings.HasPrefix(code, "4"), strings.HasPrefix(code, "8"), strings.HasPrefix(code, "9"):
		return "BJ" + code
	}
	return code
}
