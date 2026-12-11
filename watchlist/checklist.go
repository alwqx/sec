package watchlist

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	CategoryBusiness   = "business"
	CategoryManagement = "management"
	CategoryFinancial  = "financial"
	CategoryMarket     = "market"

	MaxChecklistNoteRunes = 1000

	// ChecklistDisclaimer 是检查清单无质量面板参考时的免责声明。
	ChecklistDisclaimer = "检查清单由用户自行判断和勾选，不计算总分，不构成投资建议。"
)

// ChecklistCategory 是检查清单的分类定义。
type ChecklistCategory struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// ChecklistQuestion 是内置检查清单模板中的一道问题。
type ChecklistQuestion struct {
	Index        int    `json:"index"`
	ID           string `json:"id"`
	Category     string `json:"category"`
	CategoryName string `json:"category_name"`
	Question     string `json:"question"`
	Source       string `json:"source"`
}

// ChecklistState 是持久化在 ~/.sec/watchlist.json 中的单项勾选记录。
// 仅在 Checked 为 true 或 Note 非空时落盘，未勾选且无备注的项自动省略。
type ChecklistState struct {
	ID      string `json:"id"`
	Checked bool   `json:"checked"`
	Note    string `json:"note,omitempty"`
}

// ChecklistPatch 对单个检查项执行局部更新。
type ChecklistPatch struct {
	ID      string  `json:"id"`
	Checked *bool   `json:"checked,omitempty"`
	Note    *string `json:"note,omitempty"`
}

// ChecklistMetric 是附在检查项下的单项确定性参考指标；无法计算或不适用时 Value 为 nil，并在 Note 中说明原因。
type ChecklistMetric struct {
	Key   string   `json:"key"`
	Label string   `json:"label"`
	Value *float64 `json:"value"`
	Unit  string   `json:"unit,omitempty"`
	Note  string   `json:"note,omitempty"`
}

// ChecklistReference 是来自 sec quality 的确定性参考数据。
type ChecklistReference struct {
	Short   bool              `json:"short,omitempty"`
	Summary string            `json:"summary"`
	Metrics []ChecklistMetric `json:"metrics"`
	Note    string            `json:"note,omitempty"`
}

// ChecklistViewItem 是合并内置模板、用户勾选记录与可选质量参考后的检查项视图。
type ChecklistViewItem struct {
	ChecklistQuestion
	Checked   bool                `json:"checked"`
	Note      string              `json:"note,omitempty"`
	Reference *ChecklistReference `json:"reference"`
}

// ChecklistView 是一只证券的完整检查清单视图。
type ChecklistView struct {
	ExCode           string              `json:"ex_code"`
	Name             string              `json:"name"`
	CheckedCount     int                 `json:"checked_count"`
	TotalCount       int                 `json:"total_count"`
	QualitySupported *bool               `json:"quality_supported"`
	QualityShort     bool                `json:"quality_short,omitempty"`
	QualityFromYear  string              `json:"quality_from_year,omitempty"`
	QualityToYear    string              `json:"quality_to_year,omitempty"`
	QualityNote      string              `json:"quality_note,omitempty"`
	Items            []ChecklistViewItem `json:"items"`
	Disclaimer       string              `json:"disclaimer"`
}

var defaultCategories = []ChecklistCategory{
	{Key: CategoryBusiness, Name: "企业"},
	{Key: CategoryManagement, Name: "管理"},
	{Key: CategoryFinancial, Name: "财务"},
	{Key: CategoryMarket, Name: "市场"},
}

// defaultTemplate 按“企业 / 管理 / 财务 / 市场”四类整理检查项（框架参考《巴菲特法则》，准则依据《巴菲特致股东的信》与《伯克希尔股东手册》）。
var defaultTemplate = []ChecklistQuestion{
	{
		Index:        1,
		ID:           "business_circle",
		Category:     CategoryBusiness,
		CategoryName: "企业",
		Question:     "业务是否简单易懂，且在自己的能力圈之内？",
		Source:       "巴菲特 1996 年致股东信",
	},
	{
		Index:        2,
		ID:           "business_history",
		Category:     CategoryBusiness,
		CategoryName: "企业",
		Question:     "是否有持续稳定的经营历史，主业清晰且不依赖频繁转型？",
		Source:       "巴菲特 1987 年致股东信",
	},
	{
		Index:        3,
		ID:           "business_moat",
		Category:     CategoryBusiness,
		CategoryName: "企业",
		Question:     "是否有持久的竞争优势（护城河），且维持竞争地位所需资本适度？",
		Source:       "巴菲特 2007 年致股东信",
	},
	{
		Index:        4,
		ID:           "mgmt_allocation",
		Category:     CategoryManagement,
		CategoryName: "管理",
		Question:     "管理层在资本配置（再投资、分红、回购）上是否理性？",
		Source:       "巴菲特 1984、1999、2011 年致股东信",
	},
	{
		Index:        5,
		ID:           "mgmt_candid",
		Category:     CategoryManagement,
		CategoryName: "管理",
		Question:     "管理层对股东是否坦诚，敢于直面经营失误而非粉饰报表？",
		Source:       "巴菲特 1989、2000、2002 年致股东信",
	},
	{
		Index:        6,
		ID:           "mgmt_independent",
		Category:     CategoryManagement,
		CategoryName: "管理",
		Question:     "管理层是否独立思考，抗拒盲目扩张与同业跟风？",
		Source:       "巴菲特 1989 年致股东信",
	},
	{
		Index:        7,
		ID:           "fin_roe",
		Category:     CategoryFinancial,
		CategoryName: "财务",
		Question:     "是否在不依赖高杠杆的前提下持续取得稳健的净资产收益率（ROE）？",
		Source:       "巴菲特 1979 年致股东信",
	},
	{
		Index:        8,
		ID:           "fin_owner_earnings",
		Category:     CategoryFinancial,
		CategoryName: "财务",
		Question:     "会计利润是否有真实经营现金流支撑（现金含量与主业成色）？",
		Source:       "巴菲特 1986 年致股东信附录",
	},
	{
		Index:        9,
		ID:           "fin_margins",
		Category:     CategoryFinancial,
		CategoryName: "财务",
		Question:     "利润率是否长期稳定（定价权与成本控制的代理指标）？",
		Source:       "巴菲特 1983、2007 年致股东信",
	},
	{
		Index:        10,
		ID:           "fin_retention",
		Category:     CategoryFinancial,
		CategoryName: "财务",
		Question:     "留存的每 1 元利润，长期是否至少创造了 1 元市值？",
		Source:       "巴菲特 1984 年致股东信、《伯克希尔股东手册》",
	},
	{
		Index:        11,
		ID:           "mkt_intrinsic_value",
		Category:     CategoryMarket,
		CategoryName: "市场",
		Question:     "能否基于保守假设估算企业的内在价值区间？",
		Source:       "《伯克希尔股东手册》、巴菲特 1992 年致股东信",
	},
	{
		Index:        12,
		ID:           "mkt_margin_of_safety",
		Category:     CategoryMarket,
		CategoryName: "市场",
		Question:     "当前价格相比保守估算的内在价值是否留有充足的安全边际？",
		Source:       "格雷厄姆《聪明的投资者》第 20 章、巴菲特 1992 年致股东信",
	},
}

// ChecklistCategories 返回内置检查清单的四个分类副本。
func ChecklistCategories() []ChecklistCategory {
	return append([]ChecklistCategory(nil), defaultCategories...)
}

// DefaultChecklistTemplate 返回内置检查清单模板副本。
func DefaultChecklistTemplate() []ChecklistQuestion {
	return append([]ChecklistQuestion(nil), defaultTemplate...)
}

// ChecklistTotal 返回内置检查清单的总项数。
func ChecklistTotal() int {
	return len(defaultTemplate)
}

// ResolveChecklistID 将 1..N 序号或检查项 ID 规范为模板中的标准 ID。
func ResolveChecklistID(token string) (string, error) {
	clean := strings.ToLower(strings.TrimSpace(token))
	if clean == "" {
		return "", fmt.Errorf("%w：检查项不能为空", ErrInvalid)
	}
	if n, err := strconv.Atoi(clean); err == nil {
		if n >= 1 && n <= len(defaultTemplate) {
			return defaultTemplate[n-1].ID, nil
		}
		return "", fmt.Errorf("%w：检查项序号 %d 超出范围（1–%d）", ErrInvalid, n, len(defaultTemplate))
	}
	for _, q := range defaultTemplate {
		if q.ID == clean {
			return q.ID, nil
		}
	}
	return "", fmt.Errorf("%w：未知的检查项 %q（可用序号 1–%d 或检查项 ID）", ErrInvalid, token, len(defaultTemplate))
}

func isKnownChecklistID(id string) bool {
	for _, q := range defaultTemplate {
		if q.ID == id {
			return true
		}
	}
	return false
}

// normalizeChecklist 校验并按内置模板顺序规范化检查清单记录；未勾选且无备注的项不落盘。
func normalizeChecklist(entries []ChecklistState, strict bool) ([]ChecklistState, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	if len(entries) > 100 {
		return nil, fmt.Errorf("%w：检查清单项数过多", ErrInvalid)
	}
	byID := make(map[string]ChecklistState, len(entries))
	var extras []string
	for _, entry := range entries {
		id := strings.ToLower(strings.TrimSpace(entry.ID))
		if strict {
			resolved, err := ResolveChecklistID(entry.ID)
			if err != nil {
				return nil, err
			}
			id = resolved
		} else if id == "" || len(id) > 64 {
			return nil, fmt.Errorf("%w：检查项标识无效", ErrInvalid)
		}
		note := strings.TrimSpace(entry.Note)
		if utf8.RuneCountInString(note) > MaxChecklistNoteRunes {
			return nil, fmt.Errorf("%w：检查项备注不能超过 %d 字", ErrInvalid, MaxChecklistNoteRunes)
		}
		if _, seen := byID[id]; !seen && !isKnownChecklistID(id) {
			extras = append(extras, id)
		}
		byID[id] = ChecklistState{ID: id, Checked: entry.Checked, Note: note}
	}
	var out []ChecklistState
	for _, q := range defaultTemplate {
		st, ok := byID[q.ID]
		if ok && (st.Checked || st.Note != "") {
			out = append(out, st)
		}
	}
	for _, id := range extras {
		st := byID[id]
		if st.Checked || st.Note != "" {
			out = append(out, st)
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// CheckedCount 返回该证券在内置模板中已勾选的项数。
func (i Item) CheckedCount() int {
	checked := make(map[string]bool, len(i.Checklist))
	for _, entry := range i.Checklist {
		if entry.Checked {
			checked[entry.ID] = true
		}
	}
	count := 0
	for _, q := range defaultTemplate {
		if checked[q.ID] {
			count++
		}
	}
	return count
}

// BuildChecklistView 将证券上保存的勾选记录与内置模板合并为完整清单视图。
func BuildChecklistView(item Item) *ChecklistView {
	byID := make(map[string]ChecklistState, len(item.Checklist))
	for _, entry := range item.Checklist {
		byID[entry.ID] = entry
	}
	views := make([]ChecklistViewItem, 0, len(defaultTemplate))
	checkedCount := 0
	for _, q := range defaultTemplate {
		st := byID[q.ID]
		if st.Checked {
			checkedCount++
		}
		views = append(views, ChecklistViewItem{
			ChecklistQuestion: q,
			Checked:           st.Checked,
			Note:              st.Note,
		})
	}
	return &ChecklistView{
		ExCode:       item.ExCode,
		Name:         item.Name,
		CheckedCount: checkedCount,
		TotalCount:   len(defaultTemplate),
		Items:        views,
		Disclaimer:   ChecklistDisclaimer,
	}
}
