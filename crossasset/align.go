package crossasset

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/alwqx/sec/provider/macrodata"
)

// RevisionNote 说明宏观值不是 point-in-time 版本，所有对齐结果都附带。
const RevisionNote = "宏观数值是抓取时可见的最新修订值（data_version=current_visible_revision），本工具不保存历史版本：" +
	"历史交易日上的宏观值可能与当时首次公布的数值不同（修订值不是 point-in-time），只有公布时点按当时可得判断"

// Point 是资产某个交易日（当地日期 YYYY-MM-DD）的数值。
type Point struct {
	Date  string  `json:"date"`
	Value float64 `json:"value"`
}

// Asset 是一条资产日序列，Market 决定其交易日历与观测时刻。
type Asset struct {
	ID     string  `json:"id"`
	Label  string  `json:"label"`
	Kind   string  `json:"kind"`
	Unit   string  `json:"unit"`
	Source string  `json:"source"`
	Market string  `json:"market"`
	Note   string  `json:"note,omitempty"`
	Points []Point `json:"-"`
}

// MacroSeries 是一条宏观序列和它的观测（已经过 macrodata.ResolvePublication）。
type MacroSeries struct {
	ID           string
	Region       string
	Command      string
	Series       macrodata.Series
	Observations []macrodata.Observation
}

// Request 是一次对齐请求：第一个资产是锚，行即锚资产在 [Begin, End] 内的交易日。
// Now 是计算时刻：观测时刻晚于它的资产点（如盘中尚未收盘的当日 K 线）不参与对齐；为零值时不过滤。
type Request struct {
	Begin, End string // YYYY-MM-DD，含首尾
	Assets     []Asset
	Macros     []MacroSeries
	Now        time.Time
}

// ErrAmbiguousSeries 表示一条宏观序列在同一所属期有多条数值（多个事件或适用范围），无法给出唯一的单元格值。
var ErrAmbiguousSeries = errors.New("宏观序列同一所属期有多条数值")

// Release 是一个宏观观测按公布时点相对锚市场的生效情况。
type Release struct {
	Period              string     `json:"period"`
	Value               float64    `json:"value"`
	PublishedDate       *string    `json:"published_date"`
	PublishedDateStatus string     `json:"published_date_status"`
	AvailableAt         *time.Time `json:"available_at,omitempty"`
	AvailableAtBasis    string     `json:"available_at_basis,omitempty"`
	Session             string     `json:"session,omitempty"`
	EffectiveDate       string     `json:"effective_date,omitempty"`
	Aligned             bool       `json:"aligned"`
	ExcludedReason      string     `json:"excluded_reason,omitempty"`
	Preliminary         bool       `json:"preliminary,omitempty"`
	RevisionIndicator   string     `json:"revision_indicator,omitempty"`
	DataVersion         string     `json:"data_version,omitempty"`
}

// MacroInfo 描述一条参与对齐的宏观序列。PointInTime 恒为 false，见 RevisionNote。
type MacroInfo struct {
	ID               string    `json:"id"`
	Region           string    `json:"region"`
	Command          string    `json:"command"`
	SeriesID         string    `json:"series_id"`
	Definition       string    `json:"definition"`
	Unit             string    `json:"unit"`
	Frequency        string    `json:"frequency"`
	PublicationBasis string    `json:"publication_basis,omitempty"`
	PointInTime      bool      `json:"point_in_time"`
	RevisionNote     string    `json:"revision_note"`
	AlignedCount     int       `json:"aligned_count"`
	ExcludedCount    int       `json:"excluded_count"`
	ExcludedReasons  []string  `json:"excluded_reasons,omitempty"`
	Releases         []Release `json:"releases"`
}

// MarketInfo 是参与对齐的市场及其日历覆盖情况。
type MarketInfo struct {
	Market
	// FallbackYears 是对齐区间内不在休市安排表中、只按周末判断的年份。
	FallbackYears []int `json:"fallback_years,omitempty"`
}

// AssetCell 是某行上一条资产的值：取观测时刻不晚于行时刻的最新一天，Date 为该值所属的当地交易日。
type AssetCell struct {
	AssetID string   `json:"asset_id"`
	Value   *float64 `json:"value"`
	Date    string   `json:"date,omitempty"`
	Lag     int      `json:"lag_days,omitempty"`
}

// MacroCell 是某行上一条宏观序列的值：行时刻之前已经公开的最新一期。
type MacroCell struct {
	MacroID       string   `json:"macro_id"`
	Value         *float64 `json:"value"`
	Period        string   `json:"period,omitempty"`
	PublishedDate string   `json:"published_date,omitempty"`
	EffectiveDate string   `json:"effective_date,omitempty"`
	Preliminary   bool     `json:"preliminary,omitempty"`
}

// Row 是锚资产的一个交易日。ObservedAt 是锚市场当日观测时刻（UTC），所有值都按这个时刻取当时已知的最新值。
type Row struct {
	Date       string      `json:"date"`
	ObservedAt time.Time   `json:"observed_at"`
	Assets     []AssetCell `json:"assets"`
	Macros     []MacroCell `json:"macros"`
}

// Result 是对齐结果。
type Result struct {
	Begin   string       `json:"begin"`
	End     string       `json:"end"`
	Anchor  string       `json:"anchor"`
	Markets []MarketInfo `json:"markets"`
	Assets  []Asset      `json:"assets"`
	Macros  []MacroInfo  `json:"macros"`
	Rows    []Row        `json:"rows"`
	Notes   []string     `json:"notes"`
}

type stamped struct {
	at    time.Time
	point Point
}

// Align 按可得时刻把资产和宏观序列对齐到锚资产的交易日上。
// 资产按「观测时刻不晚于行时刻」取最新值，宏观按「available_at 严格早于行时刻」取最新已公开的一期；
// 公布日未知或没有可得时刻的宏观观测不参与对齐，在 releases 中写明原因。
func Align(req Request) (*Result, error) {
	if len(req.Assets) == 0 {
		return nil, fmt.Errorf("至少需要一条资产序列作为对齐的锚")
	}
	anchor, err := FindMarket(req.Assets[0].Market)
	if err != nil {
		return nil, err
	}
	begin, err := anchor.Day(req.Begin)
	if err != nil {
		return nil, fmt.Errorf("无效开始日期 %q", req.Begin)
	}
	end, err := anchor.Day(req.End)
	if err != nil {
		return nil, fmt.Errorf("无效结束日期 %q", req.End)
	}
	if begin.After(end) {
		return nil, fmt.Errorf("开始日期不能晚于结束日期")
	}
	result := &Result{Begin: req.Begin, End: req.End, Anchor: req.Assets[0].ID, Assets: req.Assets, Rows: []Row{}, Macros: []MacroInfo{}, Notes: []string{}}
	seenIDs := map[string]bool{}
	seenMarkets := map[string]bool{}
	series := make([][]stamped, len(req.Assets))
	for i, asset := range req.Assets {
		if asset.ID == "" || seenIDs[asset.ID] {
			return nil, fmt.Errorf("资产 ID 为空或重复：%q", asset.ID)
		}
		seenIDs[asset.ID] = true
		market, err := FindMarket(asset.Market)
		if err != nil {
			return nil, err
		}
		if !seenMarkets[market.ID] {
			seenMarkets[market.ID] = true
			result.Markets = append(result.Markets, MarketInfo{Market: market})
		}
		pending := 0
		for _, p := range asset.Points {
			day, err := market.Day(p.Date)
			if err != nil {
				return nil, fmt.Errorf("资产 %s 日期无效：%q", asset.ID, p.Date)
			}
			at := market.ObservedAt(day)
			if !req.Now.IsZero() && at.After(req.Now) {
				pending++
				continue
			}
			series[i] = append(series[i], stamped{at: at, point: p})
		}
		if pending > 0 {
			result.Notes = append(result.Notes, fmt.Sprintf("%s 有 %d 个交易日尚未到%s观测时刻（盘中或未收盘），不作为收盘价参与对齐", asset.ID, pending, market.Name))
		}
		sort.SliceStable(series[i], func(a, b int) bool { return series[i][a].at.Before(series[i][b].at) })
	}
	macros := make([][]Release, len(req.Macros))
	for i, m := range req.Macros {
		info, releases, err := buildMacro(m, anchor, end)
		if err != nil {
			return nil, err
		}
		result.Macros = append(result.Macros, info)
		macros[i] = releases
	}
	for _, s := range series[0] {
		day, _ := anchor.Day(s.point.Date)
		if day.Before(begin) || day.After(end) {
			continue
		}
		row := Row{Date: s.point.Date, ObservedAt: s.at.UTC()}
		for i, asset := range req.Assets {
			row.Assets = append(row.Assets, assetCell(asset, series[i], s.at, day))
		}
		for i, m := range req.Macros {
			row.Macros = append(row.Macros, macroCell(result.Macros[i].ID, m, macros[i], s.at))
		}
		result.Rows = append(result.Rows, row)
	}
	years := map[int]bool{}
	for year := begin.Year(); year <= end.Year(); year++ {
		years[year] = true
	}
	// 回看期里早于开始日生效的公布不影响行值（行值只按 available_at 判断），只提示区间内及跨到下一年的生效日。
	for _, m := range result.Macros {
		for _, r := range m.Releases {
			if day, err := anchor.Day(r.EffectiveDate); err == nil && !day.Before(begin) {
				years[day.Year()] = true
			}
		}
	}
	for i := range result.Markets {
		result.Markets[i].FallbackYears = fallbackYears(result.Markets[i].Market, years)
	}
	result.Notes = append(notes(result, anchor), result.Notes...)
	return result, nil
}

func fallbackYears(m Market, years map[int]bool) []int {
	var out []int
	for year := range years {
		if m.Coverage(year) == CoverageWeekday {
			out = append(out, year)
		}
	}
	sort.Ints(out)
	return out
}

func assetCell(asset Asset, points []stamped, at, rowDay time.Time) AssetCell {
	cell := AssetCell{AssetID: asset.ID}
	index := sort.Search(len(points), func(i int) bool { return points[i].at.After(at) }) - 1
	if index < 0 {
		return cell
	}
	p := points[index].point
	value := p.Value
	cell.Value, cell.Date = &value, p.Date
	if day, err := time.Parse(time.DateOnly, p.Date); err == nil {
		row := time.Date(rowDay.Year(), rowDay.Month(), rowDay.Day(), 0, 0, 0, 0, time.UTC)
		cell.Lag = int(row.Sub(day).Hours() / 24)
	}
	return cell
}

func macroCell(id string, m MacroSeries, releases []Release, at time.Time) MacroCell {
	cell := MacroCell{MacroID: id}
	var best *Release
	for i := range releases {
		r := &releases[i]
		if !r.Aligned || !r.AvailableAt.Before(at) {
			continue
		}
		// 取已公开的最新所属期：旧期的值可能取自更晚的文档（公布日以当前值所在文档为准），不能因此退回旧期。
		if best == nil || r.Period > best.Period || (r.Period == best.Period && r.AvailableAt.After(*best.AvailableAt)) {
			best = r
		}
	}
	if best == nil {
		return cell
	}
	value := best.Value
	cell.Value, cell.Period, cell.EffectiveDate, cell.Preliminary = &value, best.Period, best.EffectiveDate, best.Preliminary
	if best.PublishedDate != nil {
		cell.PublishedDate = *best.PublishedDate
	}
	return cell
}

// periodAfter 判断所属期是否晚于 end 当日所在的日、月或季度；公布日未知的观测按所属期裁剪（所属期晚于结束日的不可能已公布）。
func periodAfter(period string, end time.Time) bool {
	switch {
	case len(period) == 8:
		return period > end.Format("20060102")
	case len(period) == 6 && period[4] == 'Q':
		return period > fmt.Sprintf("%dQ%d", end.Year(), (int(end.Month())-1)/3+1)
	case len(period) == 6:
		return period > end.Format("200601")
	}
	return false
}

// buildMacro 只保留结束日（锚市场当地）结束前已公开的观测：事件型序列会取到今天，区间之后的公布不列出、不计数。
// 结束日收盘后公开、生效日跨到下一交易日的仍保留。
func buildMacro(m MacroSeries, anchor Market, end time.Time) (MacroInfo, []Release, error) {
	cutoff := end.AddDate(0, 0, 1)
	info := MacroInfo{ID: m.ID, Region: m.Region, Command: m.Command, SeriesID: m.Series.ID, Definition: m.Series.Definition, Unit: m.Series.Unit,
		Frequency: m.Series.Frequency, PublicationBasis: m.Series.PublicationBasis, PointInTime: false, RevisionNote: RevisionNote, Releases: []Release{}}
	reasons := map[string]bool{}
	periods := map[string]bool{}
	for _, o := range m.Observations {
		if o.SeriesID != m.Series.ID || o.Value == nil {
			continue
		}
		if periods[o.Period] {
			return info, nil, fmt.Errorf("%w：%s 在 %s 有多条数值（多个事件或适用范围），不能按单一序列对齐", ErrAmbiguousSeries, m.ID, o.Period)
		}
		periods[o.Period] = true
		if (o.AvailableAt != nil && !o.AvailableAt.Before(cutoff)) || (o.AvailableAt == nil && periodAfter(o.Period, end)) {
			continue
		}
		r := Release{Period: o.Period, Value: *o.Value, PublishedDate: o.PublishedDate, PublishedDateStatus: o.PublishedDateStatus,
			AvailableAt: o.AvailableAt, AvailableAtBasis: o.AvailableAtBasis, RevisionIndicator: o.RevisionIndicator, DataVersion: o.DataVersion,
			Preliminary: (o.Preliminary != nil && *o.Preliminary) || (o.DerivedFromPreliminary != nil && *o.DerivedFromPreliminary)}
		switch {
		case o.PublishedDateStatus != macrodata.PublishedReported && o.PublishedDateStatus != macrodata.PublishedConvention:
			r.ExcludedReason = "公布日未知，不参与对齐"
			if o.PublishedDateNote != nil && *o.PublishedDateNote != "" {
				r.ExcludedReason += "：" + *o.PublishedDateNote
			}
		case o.AvailableAt == nil:
			r.ExcludedReason = "缺少可得时刻（available_at），不参与对齐"
		default:
			session, effective := anchor.Effective(*o.AvailableAt)
			r.Session, r.EffectiveDate, r.Aligned = session, effective.Format(time.DateOnly), true
		}
		if r.Aligned {
			info.AlignedCount++
		} else {
			info.ExcludedCount++
			if !reasons[r.ExcludedReason] {
				reasons[r.ExcludedReason] = true
				info.ExcludedReasons = append(info.ExcludedReasons, r.ExcludedReason)
			}
		}
		info.Releases = append(info.Releases, r)
	}
	sort.SliceStable(info.Releases, func(a, b int) bool { return info.Releases[a].Period < info.Releases[b].Period })
	return info, info.Releases, nil
}

func notes(result *Result, anchor Market) []string {
	out := []string{
		fmt.Sprintf("行是锚资产 %s 的交易日，每行按%s当日观测时刻（%s %s）取当时已知的最新值；其他资产取观测时刻不晚于该时刻的最近一天，date 与 lag_days 标明实际所属日",
			result.Anchor, anchor.Name, anchor.Zone, anchor.ObservationTime),
		"宏观数据按公布时点而不是所属期对齐：available_at 严格早于锚市场当日收盘（或定盘）时刻才在当日生效，否则从下一交易日生效；只知道公布日不知道时刻的按公布日当地 23:59:59 计（偏保守）",
		RevisionNote,
	}
	for _, m := range result.Markets {
		if len(m.FallbackYears) > 0 {
			years := make([]string, 0, len(m.FallbackYears))
			for _, y := range m.FallbackYears {
				years = append(years, fmt.Sprint(y))
			}
			out = append(out, fmt.Sprintf("%s %s 年不在休市安排表内，只按周末判断交易日，effective_date 可能落在节假日；对齐行仍以实际数据日期为准", m.Name, strings.Join(years, "、")))
		}
	}
	for _, m := range result.Macros {
		if m.AlignedCount == 0 && m.ExcludedCount > 0 {
			out = append(out, fmt.Sprintf("%s 的观测全部没有可靠公布日，不参与对齐：%s", m.ID, strings.Join(m.ExcludedReasons, "；")))
		}
	}
	return out
}
