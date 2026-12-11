// Package watchlist 为 CLI 与 Desktop 提供共享自选存储和增删规则。
package watchlist

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/types"
	"github.com/alwqx/sec/utils"
	"github.com/gofrs/flock"
)

const (
	Limit          = 500
	MaxNoteRunes   = 2000
	MaxThesisRunes = 4000
	MaxTagsPerItem = 20
	MaxTagRunes    = 40
	// MaxShares 是持仓股数上限，防止误输入（比如把金额当股数）。
	MaxShares = 1e12
)

var (
	ErrInvalid   = errors.New("自选证券无效")
	ErrLimit     = errors.New("已达到自选数量上限")
	ErrNotFound  = errors.New("证券不在自选列表中")
	ErrAmbiguous = errors.New("自选中存在多只匹配证券")
)

type Item struct {
	Code         string             `json:"code"`
	ExCode       string             `json:"excode"`
	Name         string             `json:"name"`
	AddedAt      string             `json:"added_at"`
	Exchange     string             `json:"exchange"`
	SecurityType types.SecurityType `json:"security_type"`
	Note         string             `json:"note,omitempty"`
	Thesis       string             `json:"thesis,omitempty"`
	Tags         []string           `json:"tags,omitempty"`
	Checklist    []ChecklistState   `json:"checklist,omitempty"`
	// Shares 是用户维护的当前持仓股数快照，允许小数（美股零股）；为 nil 时只是观察，不计入看透盈余。
	// 发生拆股、送转或加减仓后需要用户手动更新，sec 不记录交易流水。
	Shares    *float64 `json:"shares,omitempty"`
	UpdatedAt string   `json:"updated_at,omitempty"`
}

// Patch 描述对单只自选证券元数据的局部修改；为 nil 的指针字段保持原值不变，避免并发操作互相覆盖。
type Patch struct {
	Note           *string
	Thesis         *string
	SetTags        *[]string
	AddTags        []string
	RemoveTags     []string
	SetChecklist   *[]ChecklistState
	PatchChecklist []ChecklistPatch
	Shares         *float64 // 设置持仓股数，须为正数
	ClearShares    bool     // 清除持仓股数，与 Shares 同时指定时报错
}

// TagSummary 汇总一个标签关联的自选证券。
type TagSummary struct {
	Tag        string   `json:"tag"`
	Count      int      `json:"count"`
	Securities []string `json:"securities"`
}

type Store struct{ Path, WorkspacePath string }
type document struct {
	Version int    `json:"version"`
	Items   []Item `json:"items"`
}

func Default() (Store, error) {
	dir, err := utils.SecDir()
	if err != nil {
		return Store{}, err
	}
	return Store{Path: filepath.Join(dir, "watchlist.json"), WorkspacePath: filepath.Join(dir, "desktop", "workspace.json")}, nil
}

// FileLock 使用独立锁文件；进程退出自动释放操作系统锁，不删除锁文件以免锁住不同 inode。
func FileLock(ctx context.Context, path string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	lock := flock.New(path + ".lock")
	ok, err := lock.TryLockContext(ctx, 25*time.Millisecond)
	if err != nil {
		_ = lock.Close()
		return nil, err
	}
	if !ok {
		_ = lock.Close()
		return nil, ctx.Err()
	}
	return func() { _ = lock.Unlock(); _ = lock.Close() }, nil
}

func AtomicWrite(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".sec-write-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err = file.Write(data); err != nil {
		return err
	}
	if err = file.Sync(); err != nil {
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

var identifier = regexp.MustCompile(`^[A-Za-z0-9$._-]{1,40}$`)

func normalizeTags(tags []string, rejectEmpty bool) ([]string, error) {
	if len(tags) == 0 {
		return nil, nil
	}
	seen := make(map[string]bool, len(tags))
	out := make([]string, 0, len(tags))
	for _, raw := range tags {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			if rejectEmpty {
				return nil, fmt.Errorf("%w：标签不能为空", ErrInvalid)
			}
			continue
		}
		if strings.ContainsAny(tag, "\r\n\t") {
			return nil, fmt.Errorf("%w：标签不能包含换行或制表符", ErrInvalid)
		}
		if utf8.RuneCountInString(tag) > MaxTagRunes {
			return nil, fmt.Errorf("%w：单个标签不能超过 %d 字", ErrInvalid, MaxTagRunes)
		}
		fold := strings.ToLower(tag)
		if seen[fold] {
			continue
		}
		seen[fold] = true
		out = append(out, tag)
	}
	if len(out) > MaxTagsPerItem {
		return nil, fmt.Errorf("%w：单只证券最多添加 %d 个标签", ErrInvalid, MaxTagsPerItem)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func normalizeItem(item Item, strictChecklist bool) (Item, error) {
	item.ExCode = strings.ToUpper(strings.TrimSpace(item.ExCode))
	item.Code = strings.TrimSpace(item.Code)
	item.Name = strings.TrimSpace(item.Name)
	if !identifier.MatchString(item.ExCode) || !identifier.MatchString(item.Code) || item.Name == "" || len(item.Name) > 200 {
		return item, fmt.Errorf("%w：代码或名称无效", ErrInvalid)
	}
	switch {
	case strings.HasPrefix(item.ExCode, "SH"):
		item.Exchange = types.ExChangeSse
	case strings.HasPrefix(item.ExCode, "SZ"):
		item.Exchange = types.ExChangeSzse
	case strings.HasPrefix(item.ExCode, "BJ"):
		item.Exchange = types.ExChangeBse
	case strings.HasPrefix(item.ExCode, "HK"):
		item.Exchange = types.ExChangeHKex
	case strings.HasPrefix(item.ExCode, "OF"):
		item.Exchange = "of"
	case strings.HasPrefix(item.ExCode, "$"):
		if item.Exchange != types.ExChangeNyse {
			item.Exchange = types.ExChangeNasdaq
		}
	default:
		return item, fmt.Errorf("%w：不支持的证券标识", ErrInvalid)
	}
	prefix := 2
	if strings.HasPrefix(item.ExCode, "$") {
		prefix = 1
	}
	if !strings.EqualFold(item.Code, item.ExCode[prefix:]) {
		return item, fmt.Errorf("%w：代码与交易所标识不一致", ErrInvalid)
	}
	item.Code = item.ExCode[prefix:]
	if item.SecurityType == "" {
		item.SecurityType = types.SecurityTypeStock
		if strings.HasPrefix(item.ExCode, "OF") || strings.HasPrefix(item.ExCode, "SH5") || strings.HasPrefix(item.ExCode, "SZ15") || strings.HasPrefix(item.ExCode, "SZ16") {
			item.SecurityType = types.SecurityTypeFund
		}
	}
	if item.SecurityType == types.SecurityTypeStock && sina.IsIndexCode(item.ExCode) {
		item.SecurityType = types.SecurityTypeIndex
	}
	if item.SecurityType != types.SecurityTypeStock && item.SecurityType != types.SecurityTypeFund && item.SecurityType != types.SecurityTypeIndex {
		return item, fmt.Errorf("%w：证券类型无效", ErrInvalid)
	}

	item.Note = strings.TrimSpace(item.Note)
	if utf8.RuneCountInString(item.Note) > MaxNoteRunes {
		return item, fmt.Errorf("%w：备注不能超过 %d 字", ErrInvalid, MaxNoteRunes)
	}
	item.Thesis = strings.TrimSpace(item.Thesis)
	if utf8.RuneCountInString(item.Thesis) > MaxThesisRunes {
		return item, fmt.Errorf("%w：投资逻辑不能超过 %d 字", ErrInvalid, MaxThesisRunes)
	}
	tags, err := normalizeTags(item.Tags, false)
	if err != nil {
		return item, err
	}
	item.Tags = tags
	checklist, err := normalizeChecklist(item.Checklist, strictChecklist)
	if err != nil {
		return item, err
	}
	item.Checklist = checklist
	if item.Shares != nil {
		// 指数不能持有；手工编辑文件留下的股数忽略，不影响读取。
		if item.SecurityType == types.SecurityTypeIndex {
			item.Shares = nil
		} else if err := validateShares(*item.Shares); err != nil {
			return item, err
		}
	}
	item.UpdatedAt = strings.TrimSpace(item.UpdatedAt)
	return item, nil
}

// validateShares 校验持仓股数：有限的正数，不超过 MaxShares。
func validateShares(shares float64) error {
	if math.IsNaN(shares) || math.IsInf(shares, 0) || shares <= 0 {
		return fmt.Errorf("%w：持仓股数须为正数", ErrInvalid)
	}
	if shares > MaxShares {
		return fmt.Errorf("%w：持仓股数不能超过 %g", ErrInvalid, float64(MaxShares))
	}
	return nil
}

func normalize(item Item) (Item, error) {
	return normalizeItem(item, false)
}

func FromSecurity(sec sina.BasicSecurity) Item {
	return Item{Code: sec.Code, ExCode: sec.ExCode, Name: sec.Name, Exchange: sec.ExChange, SecurityType: sec.SecurityType}
}
func (i Item) Security() sina.BasicSecurity {
	return sina.BasicSecurity{Code: i.Code, ExCode: i.ExCode, Name: i.Name, ExChange: i.Exchange, SecurityType: i.SecurityType}
}

// HasTag 判断证券是否带有指定标签（忽略英文大小写）。
func (i Item) HasTag(tag string) bool {
	target := strings.TrimSpace(tag)
	if target == "" {
		return false
	}
	for _, existing := range i.Tags {
		if strings.EqualFold(existing, target) {
			return true
		}
	}
	return false
}

// FindItem 在自选列表中按完整代码（如 SH600519、$AAPL）、简码（如 600519、AAPL）或精确名称定位证券。
func FindItem(items []Item, key string) (int, error) {
	q := strings.TrimSpace(key)
	if q == "" {
		return -1, fmt.Errorf("%w：证券标识不能为空", ErrInvalid)
	}
	upper := strings.ToUpper(q)
	for i, item := range items {
		if item.ExCode == upper {
			return i, nil
		}
	}
	var matches []int
	for i, item := range items {
		if strings.EqualFold(item.Code, q) || item.Name == q {
			matches = append(matches, i)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		codes := make([]string, 0, len(matches))
		for _, idx := range matches {
			codes = append(codes, items[idx].ExCode)
		}
		return -1, fmt.Errorf("%w：%q 匹配到 %s，请使用完整代码", ErrAmbiguous, key, strings.Join(codes, "、"))
	}
	return -1, fmt.Errorf("%w：%s（请先使用 sec watch add 添加）", ErrNotFound, key)
}

// SummarizeTags 汇总自选列表中的全部标签及关联证券。
func SummarizeTags(items []Item) []TagSummary {
	type bucket struct {
		label      string
		securities []string
	}
	byFold := make(map[string]*bucket)
	for _, item := range items {
		for _, tag := range item.Tags {
			fold := strings.ToLower(tag)
			b, ok := byFold[fold]
			if !ok {
				b = &bucket{label: tag}
				byFold[fold] = b
			}
			b.securities = append(b.securities, item.ExCode)
		}
	}
	out := make([]TagSummary, 0, len(byFold))
	for _, b := range byFold {
		out = append(out, TagSummary{
			Tag:        b.label,
			Count:      len(b.securities),
			Securities: b.securities,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Tag < out[j].Tag
	})
	return out
}

func backup(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".pre-shared-*.bak")
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err = file.Write(data); err != nil {
		return err
	}
	return file.Sync()
}

// readLocked 在共享锁下合并旧 CLI 数组和 Desktop 列表。版本化文档充当一次性迁移标记。
// 先提交共享文档，再清除旧列表；中断后按标记仅清理，删除的证券不会被重新导入。
func (s Store) readLocked(ctx context.Context) ([]Item, error) {
	data, err := os.ReadFile(s.Path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	exists := err == nil
	doc := document{Items: []Item{}}
	migrated := false
	if exists {
		if json.Unmarshal(data, &doc) == nil && doc.Version >= 1 {
			migrated = true
		} else {
			if err = json.Unmarshal(data, &doc.Items); err != nil {
				return nil, fmt.Errorf("读取自选文件失败: %w", err)
			}
		}
	}
	for index, item := range doc.Items {
		normalized, err := normalize(item)
		if err != nil {
			return nil, err
		}
		doc.Items[index] = normalized
	}
	var unlock func()
	var old []byte
	var workspace map[string]json.RawMessage
	if s.WorkspacePath != "" {
		unlock, err = FileLock(ctx, s.WorkspacePath)
		if err != nil {
			return nil, err
		}
		defer unlock()
		old, err = os.ReadFile(s.WorkspacePath)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if err == nil {
			if err = json.Unmarshal(old, &workspace); err != nil {
				return nil, fmt.Errorf("读取旧 Desktop 自选失败: %w", err)
			}
		}
	}
	if !migrated {
		var legacy []sina.BasicSecurity
		if raw := workspace["watchlist"]; raw != nil {
			if err = json.Unmarshal(raw, &legacy); err != nil {
				return nil, err
			}
		}
		indices := map[string]int{}
		merged := []Item{}
		for _, item := range doc.Items {
			if _, found := indices[item.ExCode]; !found {
				indices[item.ExCode] = len(merged)
				merged = append(merged, item)
			}
		}
		for _, sec := range legacy {
			item, err := normalize(FromSecurity(sec))
			if err != nil {
				return nil, err
			}
			if index, found := indices[item.ExCode]; found {
				prev := merged[index]
				item.AddedAt = prev.AddedAt
				item.Note = prev.Note
				item.Thesis = prev.Thesis
				item.Tags = prev.Tags
				item.Checklist = prev.Checklist
				item.Shares = prev.Shares
				item.UpdatedAt = prev.UpdatedAt
				merged[index] = item
			} else {
				indices[item.ExCode] = len(merged)
				merged = append(merged, item)
			}
		}
		// 迁移不截断历史记录；超过上限时仍允许删除，禁止继续新增。
		if exists {
			if err = backup(s.Path, data); err != nil {
				return nil, err
			}
		}
		if len(old) > 0 && workspace["watchlist"] != nil {
			if err = backup(s.WorkspacePath, old); err != nil {
				return nil, err
			}
		}
		if err = s.write(merged); err != nil {
			return nil, err
		}
		doc.Items = merged
	}
	if workspace["watchlist"] != nil {
		delete(workspace, "watchlist")
		clean, err := json.MarshalIndent(workspace, "", "  ")
		if err != nil {
			return nil, err
		}
		if err = AtomicWrite(s.WorkspacePath, clean); err != nil {
			return nil, err
		}
	}
	if doc.Items == nil {
		doc.Items = []Item{}
	}
	return doc.Items, nil
}
func (s Store) write(items []Item) error {
	if items == nil {
		items = []Item{}
	}
	data, err := json.MarshalIndent(document{Version: 1, Items: items}, "", "  ")
	if err != nil {
		return err
	}
	return AtomicWrite(s.Path, data)
}
func (s Store) transaction(ctx context.Context, update func([]Item) ([]Item, error)) ([]Item, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	unlock, err := FileLock(ctx, s.Path)
	if err != nil {
		return nil, err
	}
	defer unlock()
	items, err := s.readLocked(ctx)
	if err != nil {
		return nil, err
	}
	if update == nil {
		return items, nil
	}
	items, err = update(items)
	if err != nil {
		return nil, err
	}
	if err = s.write(items); err != nil {
		return nil, err
	}
	return items, nil
}
func (s Store) List(ctx context.Context) ([]Item, error) { return s.transaction(ctx, nil) }
func (s Store) Add(ctx context.Context, security sina.BasicSecurity) ([]Item, bool, error) {
	item, err := normalize(FromSecurity(security))
	if err != nil {
		return nil, false, err
	}
	added := false
	items, err := s.transaction(ctx, func(items []Item) ([]Item, error) {
		for _, existing := range items {
			if existing.ExCode == item.ExCode {
				return items, nil
			}
		}
		if len(items) >= Limit {
			return nil, fmt.Errorf("%w，最多保存 %d 只", ErrLimit, Limit)
		}
		item.AddedAt = time.Now().Format("2006-01-02")
		added = true
		return append(items, item), nil
	})
	return items, added, err
}
func (s Store) Remove(ctx context.Context, keys ...string) ([]Item, []Item, error) {
	removed := []Item{}
	targets := map[string]bool{}
	for _, key := range keys {
		targets[strings.ToUpper(strings.TrimSpace(key))] = true
	}
	items, err := s.transaction(ctx, func(items []Item) ([]Item, error) {
		kept := []Item{}
		for _, item := range items {
			if targets[item.ExCode] || targets[item.Code] {
				removed = append(removed, item)
			} else {
				kept = append(kept, item)
			}
		}
		return kept, nil
	})
	return items, removed, err
}

func applyPatch(item Item, patch Patch) (Item, error) {
	if patch.ClearShares && patch.Shares != nil {
		return item, fmt.Errorf("%w：不能同时设置和清除持仓股数", ErrInvalid)
	}
	if patch.Shares != nil {
		if item.SecurityType == types.SecurityTypeIndex {
			return item, fmt.Errorf("%w：指数不能设置持仓股数", ErrInvalid)
		}
		if err := validateShares(*patch.Shares); err != nil {
			return item, err
		}
		shares := *patch.Shares
		item.Shares = &shares
	}
	if patch.ClearShares {
		item.Shares = nil
	}
	if patch.Note != nil {
		item.Note = *patch.Note
	}
	if patch.Thesis != nil {
		item.Thesis = *patch.Thesis
	}
	if patch.SetTags != nil {
		tags, err := normalizeTags(*patch.SetTags, true)
		if err != nil {
			return item, err
		}
		item.Tags = tags
	}
	if len(patch.AddTags) > 0 {
		added, err := normalizeTags(patch.AddTags, true)
		if err != nil {
			return item, err
		}
		merged, err := normalizeTags(append(append([]string(nil), item.Tags...), added...), false)
		if err != nil {
			return item, err
		}
		item.Tags = merged
	}
	if len(patch.RemoveTags) > 0 {
		drop := make(map[string]bool, len(patch.RemoveTags))
		for _, raw := range patch.RemoveTags {
			tag := strings.TrimSpace(raw)
			if tag == "" {
				return item, fmt.Errorf("%w：要移除的标签不能为空", ErrInvalid)
			}
			drop[strings.ToLower(tag)] = true
		}
		var kept []string
		for _, existing := range item.Tags {
			if !drop[strings.ToLower(existing)] {
				kept = append(kept, existing)
			}
		}
		item.Tags = kept
	}
	if patch.SetChecklist != nil {
		checklist, err := normalizeChecklist(*patch.SetChecklist, true)
		if err != nil {
			return item, err
		}
		item.Checklist = checklist
	}
	if len(patch.PatchChecklist) > 0 {
		byID := make(map[string]ChecklistState, len(item.Checklist))
		var order []string
		for _, entry := range item.Checklist {
			byID[entry.ID] = entry
			order = append(order, entry.ID)
		}
		for _, p := range patch.PatchChecklist {
			id, err := ResolveChecklistID(p.ID)
			if err != nil {
				return item, err
			}
			cur, exists := byID[id]
			if !exists {
				cur = ChecklistState{ID: id}
				order = append(order, id)
			}
			if p.Checked != nil {
				cur.Checked = *p.Checked
			}
			if p.Note != nil {
				cur.Note = *p.Note
			}
			byID[id] = cur
		}
		merged := make([]ChecklistState, 0, len(order))
		for _, id := range order {
			merged = append(merged, byID[id])
		}
		// 本次补丁的标识已在上面严格校验；合并结果按宽松模式规范化，保留文件中未来版本的检查项。
		checklist, err := normalizeChecklist(merged, false)
		if err != nil {
			return item, err
		}
		item.Checklist = checklist
	}

	normalized, err := normalizeItem(item, false)
	if err != nil {
		return item, err
	}
	if normalized.Note == "" && normalized.Thesis == "" && len(normalized.Tags) == 0 && len(normalized.Checklist) == 0 && normalized.Shares == nil {
		normalized.UpdatedAt = ""
	} else {
		normalized.UpdatedAt = time.Now().Format("2006-01-02")
	}
	return normalized, nil
}

// Update 在同一把文件锁内按 key 定位自选证券并执行局部修改，返回更新后的单只记录和完整列表。
func (s Store) Update(ctx context.Context, key string, patch Patch) (Item, []Item, error) {
	var updated Item
	items, err := s.transaction(ctx, func(items []Item) ([]Item, error) {
		index, err := FindItem(items, key)
		if err != nil {
			return nil, err
		}
		next, err := applyPatch(items[index], patch)
		if err != nil {
			return nil, err
		}
		items[index] = next
		updated = next
		return items, nil
	})
	if err != nil {
		return Item{}, nil, err
	}
	return updated, items, nil
}
