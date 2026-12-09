package classify

import (
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"time"

	"github.com/alwqx/sec/provider/csindex"
	"github.com/alwqx/sec/provider/swsresearch"
)

const (
	// SW2021Since 是申万行业分类 2021 版的实施日期，申万文件里在这一天集中写入了新版代码。
	SW2021Since = "2021-07-30"

	swSource  = "申万宏源研究 www.swsresearch.com（SwClassCode_2021.xls、StockClassifyUse_stock.xls）"
	csiSource = "中证指数 www.csindex.com.cn 行业分类查询"
)

// swParent 按申万代码规则推出上级：三级 xxyy zz 的上级是 xxyy00，二级 xxyy00 的上级是 xx0000。
func swParent(code string, level int) string {
	switch level {
	case 3:
		return code[:4] + "00"
	case 2:
		return code[:2] + "0000"
	}
	return ""
}

// BuildSW 用申万代码表和个股归属历史生成 sw2021 数据集。
//
// 归属历史里同一只股票的下一条记录的计入日期就是上一条的结束日期。2021-07-30 之前的记录是 2014 版及更早的代码，
// 有的旧代码和 2021 版代码数字相同但含义不同，所以只把 2021-07-30 起（或之后开始）的部分当成 2021 版归属，
// 之前的部分放进 Legacy，只给代码不给名称。
//
// 2021-07-30 起有效、代码却不在代码表里的记录（代码表和归属文件不同步）仍算 2021 版归属，查询时返回代码、
// 不给名称并标出 UnknownCode；这些代码记在 UnknownCodes 里，并记录警告。
func BuildSW(industries []swsresearch.Industry, assignments []swsresearch.Assignment, fetchedAt time.Time) (*Dataset, error) {
	d := &Dataset{Scheme: SW2021, Version: "2021", Source: swSource, FetchedAt: fetchedAt.Format(time.RFC3339), Since: SW2021Since,
		Industries: make([]Industry, 0, len(industries)), Memberships: []Membership{}}
	known := map[string]bool{}
	for _, item := range industries {
		if known[item.Code] {
			return nil, fmt.Errorf("申万行业代码 %s 重复", item.Code)
		}
		known[item.Code] = true
		d.Industries = append(d.Industries, Industry{Code: item.Code, Name: item.Name(), Level: item.Level(), ParentCode: swParent(item.Code, item.Level())})
	}
	for _, item := range d.Industries {
		if item.ParentCode != "" && !known[item.ParentCode] {
			return nil, fmt.Errorf("申万行业 %s %s 的上级 %s 不在代码表里", item.Code, item.Name, item.ParentCode)
		}
	}

	byStock := map[string][]swsresearch.Assignment{}
	var updated time.Time
	for _, a := range assignments {
		byStock[a.Stock] = append(byStock[a.Stock], a)
		if a.Updated.After(updated) {
			updated = a.Updated
		}
	}
	if !updated.IsZero() {
		d.DataDate = updated.Format(time.DateOnly)
	}
	stocks := make([]string, 0, len(byStock))
	for stock := range byStock {
		stocks = append(stocks, stock)
	}
	sort.Strings(stocks)
	for _, stock := range stocks {
		list := byStock[stock]
		sort.SliceStable(list, func(i, j int) bool { return list[i].Start.Before(list[j].Start) })
		for i, a := range list {
			start := a.Start.Format(time.DateOnly)
			end := ""
			if i+1 < len(list) {
				end = list[i+1].Start.Format(time.DateOnly)
			}
			if start == end {
				// 同一天两条记录，以后一条为准。
				continue
			}
			current := end == "" || end > SW2021Since
			if !current {
				d.Legacy = append(d.Legacy, Membership{Security: stock, Code: a.Code, StartDate: start, EndDate: end})
				continue
			}
			if !known[a.Code] && !slices.Contains(d.UnknownCodes, a.Code) {
				d.UnknownCodes = append(d.UnknownCodes, a.Code)
			}
			if start < SW2021Since {
				d.Legacy = append(d.Legacy, Membership{Security: stock, Code: a.Code, StartDate: start, EndDate: SW2021Since})
				start = SW2021Since
			}
			d.Memberships = append(d.Memberships, Membership{Security: stock, Code: a.Code, StartDate: start, EndDate: end})
		}
	}
	if len(d.Memberships) == 0 {
		return nil, fmt.Errorf("申万个股行业归属里没有 2021 版的记录")
	}
	if len(d.UnknownCodes) > 0 {
		sort.Strings(d.UnknownCodes)
		slog.Warn("申万个股归属里有代码表没有的行业代码，代码表和归属文件可能不同步", "codes", d.UnknownCodes)
	}
	d.reindex()
	return d, nil
}

// CSISnapshot 把中证官网的一次查询结果拆成中证、证监会两套口径的当前归属。只保留 A 股。
type CSISnapshot struct {
	Date  string // 快照日期 YYYY-MM-DD
	Names map[string]string
	CSI   snapshot
	CSRC  snapshot
}

type snapshot struct {
	industries map[string]Industry
	current    map[string]string // 证券 → 末级行业代码
}

func newSnapshot() snapshot {
	return snapshot{industries: map[string]Industry{}, current: map[string]string{}}
}

func (s snapshot) add(security string, levels ...Industry) {
	var leaf string
	for i, item := range levels {
		if item.Code == "" || item.Code == "NA" {
			break
		}
		item.Level = i + 1
		if i > 0 {
			item.ParentCode = levels[i-1].Code
		}
		s.industries[item.Code] = item
		leaf = item.Code
	}
	if leaf != "" {
		s.current[security] = leaf
	}
}

// NewCSISnapshot 整理中证官网结果。证监会大类代码在官网结果里是两位数字，前面拼上门类字母，与官方代码（如 J66）一致。
func NewCSISnapshot(rows []csindex.Classification, date string) *CSISnapshot {
	snap := &CSISnapshot{Date: date, Names: map[string]string{}, CSI: newSnapshot(), CSRC: newSnapshot()}
	for _, row := range rows {
		if !row.IsAShare() {
			continue
		}
		snap.Names[row.SecurityCode] = row.SecurityName
		snap.CSI.add(row.SecurityCode,
			Industry{Code: row.Cics1stCode, Name: row.Cics1stName},
			Industry{Code: row.Cics2ndCode, Name: row.Cics2ndName},
			Industry{Code: row.Cics3rdCode, Name: row.Cics3rdName},
			Industry{Code: row.Cics4thCode, Name: row.Cics4thName})
		csrc2 := row.Csrc2ndCode
		if csrc2 != "" && csrc2 != "NA" && row.Csrc1stCode != "NA" {
			csrc2 = row.Csrc1stCode + csrc2
		}
		snap.CSRC.add(row.SecurityCode,
			Industry{Code: row.Csrc1stCode, Name: row.Csrc1stName},
			Industry{Code: csrc2, Name: row.Csrc2ndName})
	}
	return snap
}

// MergeSnapshot 把一次快照并入已有的数据集（可以为 nil），返回新的数据集，不修改 prev。
//
// 规则：快照里归属没变的证券保留原记录；变了的把原记录在快照日期结束，从快照日期开始新记录。快照里没有的证券
// （退市或不再收录）先记进 Missing、记录不结束，因为只缺一次可能是上游漏了；下一次（不同日期的）快照仍然缺失时，
// 在第一次缺失的快照日期结束，重新出现时清除，历史里不会出现假的空档。同一天多次快照时以最后一次为准。官网不提供调整日期，所以记录的开始、结束日期
// 是观察到变化的快照日期，精度取决于刷新频率；第一次快照的日期就是数据起点 Since。
func MergeSnapshot(prev *Dataset, scheme Scheme, snap *CSISnapshot, fetchedAt time.Time) (*Dataset, error) {
	var part snapshot
	switch scheme {
	case CSI:
		part = snap.CSI
	case CSRC:
		part = snap.CSRC
	default:
		return nil, fmt.Errorf("口径 %s 不是快照数据", scheme)
	}
	if len(part.current) == 0 {
		return nil, fmt.Errorf("%s行业快照是空的", scheme.Label())
	}
	d := &Dataset{Scheme: scheme, Version: "current", Source: csiSource, FetchedAt: fetchedAt.Format(time.RFC3339), DataDate: snap.Date, Since: snap.Date, Names: map[string]string{}, Missing: map[string]string{}}
	industries := map[string]Industry{}
	if prev != nil {
		if prev.DataDate > snap.Date {
			return nil, fmt.Errorf("快照日期 %s 早于已有数据的日期 %s", snap.Date, prev.DataDate)
		}
		d.Since = prev.Since
		for _, item := range prev.Industries {
			industries[item.Code] = item
		}
		for k, v := range prev.Names {
			d.Names[k] = v
		}
	}
	for code, item := range part.industries {
		industries[code] = item // 名称以最新为准
	}
	for k, v := range snap.Names {
		d.Names[k] = v
	}

	open := map[string]bool{}
	if prev != nil {
		for _, m := range prev.Memberships {
			code, listed := part.current[m.Security]
			if m.EndDate == snap.Date && listed && code == m.Code && !open[m.Security] {
				// 当天较早的快照结束了这条记录，较晚的快照又恢复原样：撤销结束。
				m.EndDate = ""
			}
			if m.EndDate != "" {
				d.Memberships = append(d.Memberships, m)
				continue
			}
			firstMissing, wasMissing := prev.Missing[m.Security]
			switch {
			case listed && code == m.Code:
				d.Memberships = append(d.Memberships, m)
				open[m.Security] = true
			case m.StartDate == snap.Date:
				// 当天开始的记录被当天更新的快照取代，直接丢掉。
			case listed:
				m.EndDate = snap.Date
				d.Memberships = append(d.Memberships, m)
			case !wasMissing || firstMissing == snap.Date:
				// 第一次缺失（或同一天再次缺失）：先不结束，等下一次快照确认。
				if !wasMissing {
					firstMissing = snap.Date
				}
				d.Missing[m.Security] = firstMissing
				d.Memberships = append(d.Memberships, m)
			default:
				// 连续两次快照缺失：在第一次缺失的日期结束。
				m.EndDate = firstMissing
				d.Memberships = append(d.Memberships, m)
			}
		}
	}
	for security, code := range part.current {
		if !open[security] {
			d.Memberships = append(d.Memberships, Membership{Security: security, Code: code, StartDate: snap.Date})
		}
	}
	sort.Slice(d.Memberships, func(i, j int) bool {
		a, b := d.Memberships[i], d.Memberships[j]
		if a.Security != b.Security {
			return a.Security < b.Security
		}
		return a.StartDate < b.StartDate
	})
	d.Industries = make([]Industry, 0, len(industries))
	for _, item := range industries {
		d.Industries = append(d.Industries, item)
	}
	sort.Slice(d.Industries, func(i, j int) bool { return d.Industries[i].Code < d.Industries[j].Code })
	d.reindex()
	return d, nil
}
