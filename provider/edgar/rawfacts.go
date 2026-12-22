package edgar

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

const (
	companyConceptURL = "https://data.sec.gov/api/xbrl/companyconcept/"
	framesURL         = "https://data.sec.gov/api/xbrl/frames/"

	taxonomyUSGAAP = "us-gaap"
	taxonomyIFRS   = "ifrs-full"
	taxonomyDEI    = "dei"
)

// taxonomy 返回会计准则在 companyfacts 里对应的 taxonomy 名称。
func (s Standard) taxonomy() string {
	if s == IFRS {
		return taxonomyIFRS
	}
	return taxonomyUSGAAP
}

// labelKey 是 Facts.labels 的键。
func labelKey(taxonomy, tag string) string { return taxonomy + ":" + tag }

// RawFact 是一条原始 XBRL 数值，与 SEC companyfacts / companyconcept 中的一条记录一一对应，不合并重述：
// 同一报告期在多份申报（首次披露、后续年报的比较数、重述）中出现几次就有几条，用 Filed、Accn 区分。
// Start 为空表示时点数。FY、FP 是所在申报的财年和期间（前期比较数也标成本次申报的 FY），
// Frame 是 SEC 给出的日历期间标识（如 CY2024Q4I），只有 SEC 认定最能代表该日历期间的那条记录才有。
type RawFact struct {
	Taxonomy string  `json:"taxonomy"`
	Tag      string  `json:"tag"`
	Label    string  `json:"label,omitempty"`
	Unit     string  `json:"unit"`
	Start    string  `json:"start,omitempty"`
	End      string  `json:"end"`
	Val      float64 `json:"val"`
	FY       int     `json:"fy,omitempty"`
	FP       string  `json:"fp,omitempty"`
	Form     string  `json:"form,omitempty"`
	Filed    string  `json:"filed,omitempty"`
	Accn     string  `json:"accn,omitempty"`
	Frame    string  `json:"frame,omitempty"`
}

// RawCompanyFacts 是一家公司 companyfacts 中全部 taxonomy（us-gaap、ifrs-full、dei、srt、invest 等）的全部原始数值，
// 按 Taxonomy、Tag、Unit、End、Start、Filed、Accn 排序（见 sortRawFacts），结果确定，不受 map 遍历顺序影响。
type RawCompanyFacts struct {
	CIK        int       `json:"cik"`
	EntityName string    `json:"entity_name"`
	Facts      []RawFact `json:"facts"`
}

// flexCIK 是 JSON 里的 CIK：兼容非负整数（320193）、数字字符串（"320193"、带前导零的 "0000320193"）以及 null、空串（记为 0），
// 拒绝负数和非数字。json.Number 会拒绝带前导零的字符串，所以不用它。
type flexCIK int

func (c *flexCIK) UnmarshalJSON(b []byte) error {
	s := string(b)
	if s == "null" {
		*c = 0
		return nil
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		s = s[1 : len(s)-1]
		if s == "" {
			*c = 0
			return nil
		}
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return fmt.Errorf("cik 无效：%s", b)
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return fmt.Errorf("cik 无效：%s", b)
	}
	*c = flexCIK(n)
	return nil
}

// rawFact 把 companyfacts 里的一条数值转成 RawFact。
func rawFact(taxonomy, tag, label, unit string, v fact) RawFact {
	return RawFact{
		Taxonomy: taxonomy, Tag: tag, Label: label, Unit: unit,
		Start: v.Start, End: v.End, Val: v.Val, FY: v.FY, FP: v.FP,
		Form: v.Form, Filed: v.Filed, Accn: v.Accn, Frame: v.Frame,
	}
}

// compareRawFacts 按 Taxonomy、Tag、Unit、End、Start、Filed、Accn 排序，其余字段只用于完全打平时保持确定的顺序。
func compareRawFacts(a, b RawFact) int {
	return cmp.Or(
		cmp.Compare(a.Taxonomy, b.Taxonomy),
		cmp.Compare(a.Tag, b.Tag),
		cmp.Compare(a.Unit, b.Unit),
		cmp.Compare(a.End, b.End),
		cmp.Compare(a.Start, b.Start),
		cmp.Compare(a.Filed, b.Filed),
		cmp.Compare(a.Accn, b.Accn),
		cmp.Compare(a.Form, b.Form),
		cmp.Compare(a.FP, b.FP),
		cmp.Compare(a.FY, b.FY),
		cmp.Compare(a.Frame, b.Frame),
		cmp.Compare(a.Val, b.Val),
	)
}

func sortRawFacts(facts []RawFact) { slices.SortStableFunc(facts, compareRawFacts) }

// appendUnits 把一个科目各单位下的数值追加到 out。
func appendUnits(out []RawFact, taxonomy, tag, label string, units map[string][]fact) []RawFact {
	for unit, values := range units {
		for _, v := range values {
			out = append(out, rawFact(taxonomy, tag, label, unit, v))
		}
	}
	return out
}

// ParseRawFacts 解析 companyfacts 接口返回的 JSON（也可以是 WalkCompanyFactsZipRaw 交付的原始字节），
// 保留全部 taxonomy 下的全部原始数值，包括同一报告期的多次申报与重述。和 ParseFacts 不同，
// 只有 dei 等封面信息、没有 US GAAP / IFRS 科目的公司也正常返回，不报 ErrNoXBRL。
// cik 小于等于 0 时使用 JSON 里的 cik。
func ParseRawFacts(cik int, body []byte) (*RawCompanyFacts, error) {
	var raw struct {
		CIK        flexCIK                           `json:"cik"`
		EntityName string                            `json:"entityName"`
		Facts      map[string]map[string]factConcept `json:"facts"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("SEC XBRL 数据格式无效：%w", err)
	}
	if cik <= 0 {
		cik = int(raw.CIK)
	}
	n := 0
	for _, concepts := range raw.Facts {
		for _, concept := range concepts {
			for _, values := range concept.Units {
				n += len(values)
			}
		}
	}
	out := &RawCompanyFacts{CIK: cik, EntityName: raw.EntityName, Facts: make([]RawFact, 0, n)}
	for taxonomy, concepts := range raw.Facts {
		for tag, concept := range concepts {
			out.Facts = appendUnits(out.Facts, taxonomy, tag, concept.Label, concept.Units)
		}
	}
	sortRawFacts(out.Facts)
	return out, nil
}

// RawCompanyFacts 下载公司的 companyfacts，返回全部 taxonomy 的全部原始数值，见 ParseRawFacts。
func (c *Client) RawCompanyFacts(ctx context.Context, cik int) (*RawCompanyFacts, error) {
	if cik <= 0 {
		return nil, fmt.Errorf("CIK 必须是正整数：%d", cik)
	}
	body, err := c.get(ctx, fmt.Sprintf("%sCIK%010d.json", companyFactsURL, cik))
	if err != nil {
		return nil, err
	}
	return ParseRawFacts(cik, body)
}

// RawFacts 返回 ParseFacts 保留的原始数值：主准则的 taxonomy（us-gaap 或 ifrs-full）、转用 IFRS 之前的 US GAAP 数据
// （有的话）和 dei，不合并重述，顺序同 ParseRawFacts。需要全部 taxonomy（如 srt、invest）时用 ParseRawFacts。
// 每次返回新的切片，不修改 Facts，可以对 FactsCache 共享的 *Facts 并发调用。
func (f *Facts) RawFacts() []RawFact {
	n := 0
	for _, concepts := range []map[string]map[string][]fact{f.concepts, f.dei} {
		for _, units := range concepts {
			for _, values := range units {
				n += len(values)
			}
		}
	}
	if f.legacy != nil {
		for _, units := range f.legacy.concepts {
			for _, values := range units {
				n += len(values)
			}
		}
	}
	out := make([]RawFact, 0, n)
	add := func(taxonomy string, concepts map[string]map[string][]fact) {
		for tag, units := range concepts {
			out = appendUnits(out, taxonomy, tag, f.labels[labelKey(taxonomy, tag)], units)
		}
	}
	add(f.Standard.taxonomy(), f.concepts)
	if f.legacy != nil {
		add(f.legacy.Standard.taxonomy(), f.legacy.concepts)
	}
	add(taxonomyDEI, f.dei)
	sortRawFacts(out)
	return out
}

// ConceptFacts 是 companyconcept 接口返回的一家公司一个科目的全部原始数值（全部单位、全部申报版本），顺序同 ParseRawFacts。
type ConceptFacts struct {
	CIK         int       `json:"cik"`
	EntityName  string    `json:"entity_name"`
	Taxonomy    string    `json:"taxonomy"`
	Tag         string    `json:"tag"`
	Label       string    `json:"label,omitempty"`
	Description string    `json:"description,omitempty"`
	Facts       []RawFact `json:"facts"`
}

// ParseCompanyConcept 解析 companyconcept 接口返回的 JSON。
func ParseCompanyConcept(body []byte) (*ConceptFacts, error) {
	var raw struct {
		CIK         flexCIK           `json:"cik"`
		Taxonomy    string            `json:"taxonomy"`
		Tag         string            `json:"tag"`
		Label       string            `json:"label"`
		Description string            `json:"description"`
		EntityName  string            `json:"entityName"`
		Units       map[string][]fact `json:"units"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("SEC companyconcept 数据格式无效：%w", err)
	}
	if raw.Taxonomy == "" || raw.Tag == "" {
		return nil, errors.New("SEC companyconcept 数据格式无效：缺少 taxonomy 或 tag")
	}
	out := &ConceptFacts{CIK: int(raw.CIK), EntityName: raw.EntityName, Taxonomy: raw.Taxonomy, Tag: raw.Tag, Label: raw.Label, Description: raw.Description}
	out.Facts = appendUnits(make([]RawFact, 0), raw.Taxonomy, raw.Tag, raw.Label, raw.Units)
	sortRawFacts(out.Facts)
	return out, nil
}

// CompanyConcept 读取一家公司一个科目的全部历史数值，例如 CompanyConcept(ctx, 320193, "us-gaap", "Revenues")。
func (c *Client) CompanyConcept(ctx context.Context, cik int, taxonomy, tag string) (*ConceptFacts, error) {
	if cik <= 0 {
		return nil, fmt.Errorf("CIK 必须是正整数：%d", cik)
	}
	tax, err := pathSegment("taxonomy", taxonomy)
	if err != nil {
		return nil, err
	}
	t, err := pathSegment("tag", tag)
	if err != nil {
		return nil, err
	}
	body, err := c.get(ctx, fmt.Sprintf("%sCIK%010d/%s/%s.json", companyConceptURL, cik, tax, t))
	if err != nil {
		return nil, err
	}
	return ParseCompanyConcept(body)
}

// Frame 是 frames 接口返回的全市场一个科目在一个日历期间的横截面：每家公司一条最能代表该期间的数值。
// CCP 是日历期间（如 CY2024、CY2024Q4、CY2024Q4I），UOM 是单位，Pts 是数据条数。
type Frame struct {
	Taxonomy    string       `json:"taxonomy"`
	Tag         string       `json:"tag"`
	CCP         string       `json:"ccp"`
	UOM         string       `json:"uom"`
	Label       string       `json:"label,omitempty"`
	Description string       `json:"description,omitempty"`
	Pts         int          `json:"pts"`
	Data        []FrameEntry `json:"data"`
}

// FrameEntry 是横截面中一家公司的数值。Loc 是公司所在地（如 US-CA），Start 为空表示时点数。
type FrameEntry struct {
	Accn       string  `json:"accn"`
	CIK        int     `json:"cik"`
	EntityName string  `json:"entity_name"`
	Loc        string  `json:"loc,omitempty"`
	Start      string  `json:"start,omitempty"`
	End        string  `json:"end"`
	Val        float64 `json:"val"`
}

// ParseFrame 解析 frames 接口返回的 JSON，Data 保持 SEC 返回的顺序。
func ParseFrame(body []byte) (*Frame, error) {
	var raw struct {
		Taxonomy    string `json:"taxonomy"`
		Tag         string `json:"tag"`
		CCP         string `json:"ccp"`
		UOM         string `json:"uom"`
		Label       string `json:"label"`
		Description string `json:"description"`
		Pts         int    `json:"pts"`
		Data        []struct {
			Accn       string  `json:"accn"`
			CIK        flexCIK `json:"cik"`
			EntityName string  `json:"entityName"`
			Loc        string  `json:"loc"`
			Start      string  `json:"start"`
			End        string  `json:"end"`
			Val        float64 `json:"val"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("SEC frames 数据格式无效：%w", err)
	}
	if raw.Taxonomy == "" || raw.Tag == "" {
		return nil, errors.New("SEC frames 数据格式无效：缺少 taxonomy 或 tag")
	}
	out := &Frame{Taxonomy: raw.Taxonomy, Tag: raw.Tag, CCP: raw.CCP, UOM: raw.UOM, Label: raw.Label, Description: raw.Description, Pts: raw.Pts, Data: make([]FrameEntry, 0, len(raw.Data))}
	for _, d := range raw.Data {
		out.Data = append(out.Data, FrameEntry{Accn: d.Accn, CIK: int(d.CIK), EntityName: d.EntityName, Loc: d.Loc, Start: d.Start, End: d.End, Val: d.Val})
	}
	return out, nil
}

// framePeriod 是 frames 接口的日历期间：CY2024（全年）、CY2024Q4（季度）、CY2024Q4I（季末时点）。
var framePeriod = regexp.MustCompile(`^CY[0-9]{4}(Q[1-4]I?)?$`)

// Frames 读取全市场一个科目在一个日历期间的横截面，例如 Frames(ctx, "us-gaap", "Revenues", "USD", "CY2024")。
// unit 可以写成 companyfacts 里的复合单位（如 USD/shares），会换成 frames 路径要求的 USD-per-shares。
func (c *Client) Frames(ctx context.Context, taxonomy, tag, unit, period string) (*Frame, error) {
	tax, err := pathSegment("taxonomy", taxonomy)
	if err != nil {
		return nil, err
	}
	t, err := pathSegment("tag", tag)
	if err != nil {
		return nil, err
	}
	u, err := frameUnit(unit)
	if err != nil {
		return nil, err
	}
	if !framePeriod.MatchString(period) {
		return nil, fmt.Errorf("frames 期间格式无效：%q，应为 CY2024、CY2024Q4 或 CY2024Q4I", period)
	}
	body, err := c.get(ctx, fmt.Sprintf("%s%s/%s/%s/%s.json", framesURL, tax, t, u, period))
	if err != nil {
		return nil, err
	}
	return ParseFrame(body)
}

// frameUnit 把单位换成 frames 路径段：A/B 换成 A-per-B（比如 USD/shares 换成 USD-per-shares），已经是 A-per-B 的不变。
func frameUnit(unit string) (string, error) {
	if strings.Contains(unit, "/") {
		parts := strings.Split(unit, "/")
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return "", fmt.Errorf("单位格式无效：%q", unit)
		}
		unit = parts[0] + "-per-" + parts[1]
	}
	return pathSegment("unit", unit)
}

// pathSegment 校验 XBRL 接口的一个路径段并转义：不能为空或 .，不能含 ..、空白、控制字符或路径分隔符等 URL 特殊字符。
func pathSegment(name, s string) (string, error) {
	if s == "" {
		return "", fmt.Errorf("%s 不能为空", name)
	}
	if s == "." || strings.Contains(s, "..") {
		return "", fmt.Errorf("%s 不能包含 ..：%q", name, s)
	}
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) || strings.ContainsRune(`/\?#%`, r) {
			return "", fmt.Errorf("%s 包含非法字符：%q", name, s)
		}
	}
	return url.PathEscape(s), nil
}
