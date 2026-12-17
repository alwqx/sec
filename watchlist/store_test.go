package watchlist

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/telemetry"
	"github.com/alwqx/sec/types"
	"github.com/alwqx/sec/utils"
	"github.com/stretchr/testify/require"
)

func testStore(t *testing.T) Store {
	root := t.TempDir()
	return Store{Path: filepath.Join(root, "watchlist.json"), WorkspacePath: filepath.Join(root, "desktop", "workspace.json")}
}
func security(code string) sina.BasicSecurity {
	return sina.BasicSecurity{Code: code, ExCode: "SH" + code, Name: "证券" + code, SecurityType: types.SecurityTypeStock}
}

func TestMergeAndBackupLegacyWatchlists(t *testing.T) {
	s := testStore(t)
	cli := []byte(`[{"code":"600036","excode":"sh600036","name":"招商银行","added_at":"2024-01-01"}]`)
	desktop := []byte(`{"watchlist":[{"code":"600036","ex_code":"SH600036","name":"招商银行","exchange":"sse","security_type":"stock"},{"code":"510300","ex_code":"SH510300","name":"沪深300ETF","exchange":"sse","security_type":"fund"}],"settings":{"theme":"light","refresh_seconds":30,"download_directory":"/tmp/reports"}}`)
	require.NoError(t, os.WriteFile(s.Path, cli, 0600))
	require.NoError(t, os.MkdirAll(filepath.Dir(s.WorkspacePath), 0700))
	require.NoError(t, os.WriteFile(s.WorkspacePath, desktop, 0600))
	items, err := s.List(context.Background())
	require.NoError(t, err)
	require.Len(t, items, 2)
	require.Equal(t, "SH600036", items[0].ExCode)
	require.Equal(t, "2024-01-01", items[0].AddedAt)
	require.Equal(t, types.SecurityTypeFund, items[1].SecurityType)
	var state map[string]json.RawMessage
	data, err := os.ReadFile(s.WorkspacePath)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(data, &state))
	require.NotContains(t, state, "watchlist")
	require.JSONEq(t, `{"theme":"light","refresh_seconds":30,"download_directory":"/tmp/reports"}`, string(state["settings"]))
	for path, want := range map[string][]byte{s.Path: cli, s.WorkspacePath: desktop} {
		backups, err := filepath.Glob(path + ".pre-shared-*.bak")
		require.NoError(t, err)
		require.Len(t, backups, 1)
		data, err := os.ReadFile(backups[0])
		require.NoError(t, err)
		require.Equal(t, want, data)
	}
	_, _, err = s.Remove(context.Background(), "sh600036")
	require.NoError(t, err)
	// 即使中断留下旧列表，迁移标记也阻止已删除证券再次被导入。
	require.NoError(t, os.WriteFile(s.WorkspacePath, desktop, 0600))
	items, err = s.List(context.Background())
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "SH510300", items[0].ExCode)
}

func TestCorruptMigrationPreservesBothSources(t *testing.T) {
	for _, corruptCLI := range []bool{true, false} {
		s := testStore(t)
		cli, desktop := []byte(`[]`), []byte(`{"watchlist":[]}`)
		if corruptCLI {
			cli = []byte(`broken`)
		} else {
			desktop = []byte(`broken`)
		}
		require.NoError(t, os.WriteFile(s.Path, cli, 0600))
		require.NoError(t, os.MkdirAll(filepath.Dir(s.WorkspacePath), 0700))
		require.NoError(t, os.WriteFile(s.WorkspacePath, desktop, 0600))
		_, err := s.List(context.Background())
		require.Error(t, err)
		for path, want := range map[string][]byte{s.Path: cli, s.WorkspacePath: desktop} {
			got, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, want, got)
		}
	}
}

func TestSharedMutationsAndIdentity(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	_, added, err := s.Add(ctx, security("600036"))
	require.NoError(t, err)
	require.True(t, added)
	other := Store{Path: s.Path, WorkspacePath: s.WorkspacePath}
	sec := security("600036")
	sec.ExCode = "sh600036"
	items, added, err := other.Add(ctx, sec)
	require.NoError(t, err)
	require.False(t, added)
	require.Len(t, items, 1)
	sec.ExCode = "SZ600036"
	items, added, err = other.Add(ctx, sec)
	require.NoError(t, err)
	require.True(t, added)
	require.Len(t, items, 2)
	items, removed, err := s.Remove(ctx, "SH600036")
	require.NoError(t, err)
	require.Len(t, removed, 1)
	require.Len(t, items, 1)
	require.Equal(t, "SZ600036", items[0].ExCode)
}

func TestIndexWatchlistAndLegacyInference(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	for _, tc := range []struct {
		sec      sina.BasicSecurity
		exCode   string
		exchange string
	}{
		{sina.BasicSecurity{Code: "000001", ExCode: "SH000001", Name: "上证指数", SecurityType: types.SecurityTypeIndex}, "SH000001", types.ExChangeSse},
		{sina.BasicSecurity{Code: "399001", ExCode: "SZ399001", Name: "深证成指", SecurityType: types.SecurityTypeIndex}, "SZ399001", types.ExChangeSzse},
		{sina.BasicSecurity{Code: "899050", ExCode: "BJ899050", Name: "北证50", SecurityType: types.SecurityTypeIndex}, "BJ899050", types.ExChangeBse},
		{sina.BasicSecurity{Code: "hsi", ExCode: "HKhsi", Name: "恒生指数", SecurityType: types.SecurityTypeIndex}, "HKHSI", types.ExChangeHKex},
		{sina.BasicSecurity{Code: ".dji", ExCode: "$.DJI", Name: "道琼斯", SecurityType: types.SecurityTypeIndex}, "$.DJI", types.ExChangeNasdaq},
	} {
		items, added, err := s.Add(ctx, tc.sec)
		require.NoError(t, err, tc.sec.ExCode)
		require.True(t, added, tc.sec.ExCode)
		last := items[len(items)-1]
		require.Equal(t, tc.exCode, last.ExCode)
		require.Equal(t, tc.exchange, last.Exchange)
		require.Equal(t, types.SecurityTypeIndex, last.SecurityType)
	}

	_, _, err := s.Add(ctx, sina.BasicSecurity{Code: "600036", ExCode: "SH600036", Name: "招商银行", SecurityType: "bond"})
	require.ErrorIs(t, err, ErrInvalid)

	// 历史 CLI 记录缺少 security_type 时，按代码推断指数、基金与股票。
	legacyStore := testStore(t)
	legacy := []byte(`[
		{"code":"000001","excode":"sh000001","name":"上证指数"},
		{"code":"000001","excode":"sz000001","name":"平安银行"},
		{"code":"399001","excode":"sz399001","name":"深证成指"},
		{"code":"899050","excode":"bj899050","name":"北证50"},
		{"code":"hsi","excode":"hkhsi","name":"恒生指数"},
		{"code":".dji","excode":"$.dji","name":"道琼斯"}
	]`)
	require.NoError(t, os.WriteFile(legacyStore.Path, legacy, 0600))
	items, err := legacyStore.List(ctx)
	require.NoError(t, err)
	require.Len(t, items, 6)
	require.Equal(t, types.SecurityTypeIndex, items[0].SecurityType)
	require.Equal(t, types.SecurityTypeStock, items[1].SecurityType)
	require.Equal(t, types.SecurityTypeIndex, items[2].SecurityType)
	require.Equal(t, types.SecurityTypeIndex, items[3].SecurityType)
	require.Equal(t, types.SecurityTypeIndex, items[4].SecurityType)
	require.Equal(t, types.SecurityTypeIndex, items[5].SecurityType)

	// 已升级的 v1 共享自选文件中，旧版存成 stock 的指数记录在读取时自动修正为 index。
	v1Store := testStore(t)
	v1 := []byte(`{"version":1,"items":[
		{"code":"000001","excode":"SH000001","name":"上证指数","exchange":"sse","security_type":"stock"},
		{"code":"000001","excode":"SZ000001","name":"平安银行","exchange":"szse","security_type":"stock"},
		{"code":"399001","excode":"SZ399001","name":"深证成指","exchange":"szse","security_type":"stock"},
		{"code":"899050","excode":"BJ899050","name":"北证50","exchange":"bse","security_type":"stock"},
		{"code":"HSI","excode":"HKHSI","name":"恒生指数","exchange":"hkex","security_type":"stock"},
		{"code":".DJI","excode":"$.DJI","name":"道琼斯","exchange":"nasdaq","security_type":"stock"}
	]}`)
	require.NoError(t, os.WriteFile(v1Store.Path, v1, 0600))
	v1Items, err := v1Store.List(ctx)
	require.NoError(t, err)
	require.Len(t, v1Items, 6)
	require.Equal(t, types.SecurityTypeIndex, v1Items[0].SecurityType)
	require.Equal(t, types.SecurityTypeStock, v1Items[1].SecurityType)
	require.Equal(t, types.SecurityTypeIndex, v1Items[2].SecurityType)
	require.Equal(t, types.SecurityTypeIndex, v1Items[3].SecurityType)
	require.Equal(t, types.SecurityTypeIndex, v1Items[4].SecurityType)
	require.Equal(t, types.SecurityTypeIndex, v1Items[5].SecurityType)
}

func TestLockCancellation(t *testing.T) {
	s := testStore(t)
	unlock, err := utils.FileLock(context.Background(), s.Path)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err = s.List(ctx)
	require.Error(t, err)
	unlock()
	_, err = s.List(context.Background())
	require.NoError(t, err)
}

func TestMigrationPreservesOverLimitAndAllowsRemoval(t *testing.T) {
	s := testStore(t)
	legacy := make([]Item, 0, Limit+1)
	for index := 0; index <= Limit; index++ {
		legacy = append(legacy, FromSecurity(security(fmt.Sprintf("%06d", 600000+index))))
	}
	data, err := json.Marshal(legacy)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(s.Path, data, 0600))
	items, err := s.List(context.Background())
	require.NoError(t, err)
	require.Len(t, items, Limit+1)
	_, _, err = s.Add(context.Background(), security("688001"))
	require.ErrorIs(t, err, ErrLimit)
	_, _, err = s.Remove(context.Background(), "SH600000", "SH600001")
	require.NoError(t, err)
	items, added, err := s.Add(context.Background(), security("688001"))
	require.NoError(t, err)
	require.True(t, added)
	require.Len(t, items, Limit)
}

func TestWatchProcess(t *testing.T) {
	switch os.Getenv("SEC_WATCH_CHILD") {
	case "1":
		_, _, err := (Store{Path: os.Getenv("SEC_WATCH_PATH")}).Add(context.Background(), security(os.Getenv("SEC_WATCH_CODE")))
		require.NoError(t, err)
	case "patch":
		s := Store{Path: os.Getenv("SEC_WATCH_PATH")}
		kind := os.Getenv("SEC_WATCH_KIND")
		val := os.Getenv("SEC_WATCH_VAL")
		var patch Patch
		switch kind {
		case "thesis":
			patch.Thesis = &val
		case "note":
			patch.Note = &val
		case "tag":
			patch.AddTags = []string{val}
		case "shares":
			shares, err := strconv.ParseFloat(val, 64)
			require.NoError(t, err)
			patch.Shares = &shares
		case "check":
			tr := true
			note := "已核查 " + val
			patch.PatchChecklist = []ChecklistPatch{{ID: val, Checked: &tr, Note: &note}}
		default:
			t.Fatalf("unknown kind: %s", kind)
		}
		_, _, err := s.Update(context.Background(), "SH600519", patch)
		require.NoError(t, err)
	}
}

func TestConcurrentProcessesDoNotLoseUpdates(t *testing.T) {
	s := testStore(t)
	binary, err := os.Executable()
	require.NoError(t, err)
	var group sync.WaitGroup
	for index := 0; index < 6; index++ {
		group.Add(1)
		go func(index int) {
			defer group.Done()
			command := exec.Command(binary, "-test.run=^TestWatchProcess$")
			command.Env = append(os.Environ(), "SEC_WATCH_CHILD=1", "SEC_WATCH_PATH="+s.Path, "SEC_WATCH_CODE="+fmt.Sprintf("60000%d", index))
			output, err := command.CombinedOutput()
			if err != nil {
				t.Errorf("child: %v %s", err, output)
			}
		}(index)
	}
	group.Wait()
	items, err := s.List(context.Background())
	require.NoError(t, err)
	require.Len(t, items, 6)
}

func TestLegacyCompatibilityAndUpgradeWithThesisTagsChecklist(t *testing.T) {
	ctx := context.Background()

	// 1. 最早的纯数组格式 watchlist.json 读取后自动升级为 version 1，随后可正常写入逻辑、标签与检查清单。
	legacyArray := testStore(t)
	require.NoError(t, os.WriteFile(legacyArray.Path, []byte(`[{"code":"600519","excode":"sh600519","name":"贵州茅台","added_at":"2025-03-01"}]`), 0600))
	items, err := legacyArray.List(ctx)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "SH600519", items[0].ExCode)
	require.Empty(t, items[0].Thesis)
	require.Empty(t, items[0].Tags)
	require.Empty(t, items[0].Checklist)

	// 2. 不含新字段的旧版 version 1 文件可直接读取，更新后保留原有 added_at 和证券类型。
	v1Old := testStore(t)
	require.NoError(t, os.WriteFile(v1Old.Path, []byte(`{"version":1,"items":[{"code":"600519","excode":"SH600519","name":"贵州茅台","added_at":"2025-03-01","exchange":"sse","security_type":"stock"}]}`), 0600))
	thesis := "高端白酒品牌与渠道壁垒，高自由现金流"
	note := "年报披露后复核特别分红"
	tr := true
	updated, all, err := v1Old.Update(ctx, "600519", Patch{
		Thesis:         &thesis,
		Note:           &note,
		AddTags:        []string{"能力圈内", "消费"},
		PatchChecklist: []ChecklistPatch{{ID: "1", Checked: &tr}, {ID: "fin_roe", Checked: &tr}},
	})
	require.NoError(t, err)
	require.Len(t, all, 1)
	require.Equal(t, "2025-03-01", updated.AddedAt)
	require.Equal(t, thesis, updated.Thesis)
	require.Equal(t, note, updated.Note)
	require.Equal(t, []string{"能力圈内", "消费"}, updated.Tags)
	require.Equal(t, 2, updated.CheckedCount())
	require.NotEmpty(t, updated.UpdatedAt)

	// 清空全部新字段后，落盘 JSON 不留下空数组或空字符串。
	empty := ""
	emptyTags := []string{}
	emptyChecks := []ChecklistState{}
	cleared, _, err := v1Old.Update(ctx, "SH600519", Patch{
		Thesis:       &empty,
		Note:         &empty,
		SetTags:      &emptyTags,
		SetChecklist: &emptyChecks,
	})
	require.NoError(t, err)
	require.Empty(t, cleared.UpdatedAt)
	raw, err := os.ReadFile(v1Old.Path)
	require.NoError(t, err)
	for _, field := range []string{`"note"`, `"thesis"`, `"tags"`, `"checklist"`, `"updated_at"`} {
		require.NotContains(t, string(raw), field)
	}
}

func TestDefaultChecklistTemplateAndResolution(t *testing.T) {
	cats := ChecklistCategories()
	require.Equal(t, []ChecklistCategory{
		{Key: "business", Name: "企业"},
		{Key: "management", Name: "管理"},
		{Key: "financial", Name: "财务"},
		{Key: "market", Name: "市场"},
	}, cats)

	tpl := DefaultChecklistTemplate()
	require.Len(t, tpl, 12)
	seenIDs := map[string]bool{}
	catCounts := map[string]int{}
	for idx, q := range tpl {
		require.Equal(t, idx+1, q.Index)
		require.NotEmpty(t, q.ID)
		require.False(t, seenIDs[q.ID], "重复的检查项 ID: %s", q.ID)
		seenIDs[q.ID] = true
		require.NotEmpty(t, q.Question)
		require.NotEmpty(t, q.Source)
		catCounts[q.Category]++
	}
	for _, cat := range cats {
		require.Positive(t, catCounts[cat.Key], cat.Key)
	}

	id, err := ResolveChecklistID("1")
	require.NoError(t, err)
	require.Equal(t, "business_circle", id)

	id, err = ResolveChecklistID("FIN_ROE")
	require.NoError(t, err)
	require.Equal(t, "fin_roe", id)

	for _, bad := range []string{"", "0", "13", "-1", "unknown_item"} {
		_, err := ResolveChecklistID(bad)
		require.ErrorIs(t, err, ErrInvalid, bad)
	}

	view := BuildChecklistView(Item{
		ExCode:    "SH600519",
		Name:      "贵州茅台",
		Checklist: []ChecklistState{{ID: "fin_roe", Checked: true, Note: "长期大于 25%"}},
	})
	require.Equal(t, 1, view.CheckedCount)
	require.Equal(t, 12, view.TotalCount)
	require.Contains(t, view.Disclaimer, "不构成投资建议")
	var found bool
	for _, entry := range view.Items {
		if entry.ID == "fin_roe" {
			found = true
			require.True(t, entry.Checked)
			require.Equal(t, "长期大于 25%", entry.Note)
		} else {
			require.False(t, entry.Checked, "sec 不自动勾选未勾选项: %s", entry.ID)
		}
	}
	require.True(t, found)
}

func TestUpdateValidationTagsAndAmbiguousLookup(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	_, _, err := s.Add(ctx, sina.BasicSecurity{Code: "000001", ExCode: "SH000001", Name: "上证指数", SecurityType: types.SecurityTypeIndex})
	require.NoError(t, err)
	_, _, err = s.Add(ctx, sina.BasicSecurity{Code: "000001", ExCode: "SZ000001", Name: "平安银行", SecurityType: types.SecurityTypeStock})
	require.NoError(t, err)
	_, _, err = s.Add(ctx, sina.BasicSecurity{Code: "AAPL", ExCode: "$AAPL", Name: "苹果", SecurityType: types.SecurityTypeStock})
	require.NoError(t, err)

	// 简码 000001 同时匹配上证指数和平安银行，必须提示歧义。
	note := "测试"
	_, _, err = s.Update(ctx, "000001", Patch{Note: &note})
	require.ErrorIs(t, err, ErrAmbiguous)

	// 按名称或无前缀美股代码可唯一定位。
	_, _, err = s.Update(ctx, "平安银行", Patch{AddTags: []string{"金融", "银行"}})
	require.NoError(t, err)
	updated, items, err := s.Update(ctx, "AAPL", Patch{AddTags: []string{"US-Tech", "us-tech", "金融"}})
	require.NoError(t, err)
	require.Equal(t, []string{"US-Tech", "金融"}, updated.Tags, "英文大小写去重保留首次写法")
	require.True(t, updated.HasTag("us-tech"))

	summaries := SummarizeTags(items)
	require.Equal(t, "金融", summaries[0].Tag)
	require.Equal(t, 2, summaries[0].Count)

	// 未加入自选的证券返回 ErrNotFound。
	_, _, err = s.Update(ctx, "SH601318", Patch{Note: &note})
	require.ErrorIs(t, err, ErrNotFound)

	// 非法输入返回 ErrInvalid。
	badTag := "含换行\n标签"
	_, _, err = s.Update(ctx, "$AAPL", Patch{AddTags: []string{badTag}})
	require.ErrorIs(t, err, ErrInvalid)
}

func TestConcurrentProcessFieldUpdatesDoNotClobberEachOther(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	_, _, err := s.Add(ctx, sina.BasicSecurity{Code: "600519", ExCode: "SH600519", Name: "贵州茅台", SecurityType: types.SecurityTypeStock})
	require.NoError(t, err)

	binary, err := os.Executable()
	require.NoError(t, err)

	jobs := [][2]string{
		{"thesis", "高端白酒护城河稳固"},
		{"note", "跟踪批价与分红率"},
		{"tag", "能力圈内"},
		{"tag", "消费"},
		{"tag", "高ROE"},
		{"check", "business_circle"},
		{"check", "fin_roe"},
		{"check", "fin_retention"},
		{"shares", "100.5"},
	}
	var group sync.WaitGroup
	for _, job := range jobs {
		group.Add(1)
		go func(kind, val string) {
			defer group.Done()
			command := exec.Command(binary, "-test.run=^TestWatchProcess$")
			command.Env = append(os.Environ(),
				"SEC_WATCH_CHILD=patch",
				"SEC_WATCH_PATH="+s.Path,
				"SEC_WATCH_KIND="+kind,
				"SEC_WATCH_VAL="+val,
			)
			output, err := command.CombinedOutput()
			if err != nil {
				t.Errorf("child (%s=%s): %v %s", kind, val, err, output)
			}
		}(job[0], job[1])
	}
	group.Wait()

	items, err := s.List(ctx)
	require.NoError(t, err)
	require.Len(t, items, 1)
	got := items[0]
	require.Equal(t, "高端白酒护城河稳固", got.Thesis)
	require.Equal(t, "跟踪批价与分红率", got.Note)
	require.ElementsMatch(t, []string{"能力圈内", "消费", "高ROE"}, got.Tags)
	require.Equal(t, 3, got.CheckedCount())
	require.NotNil(t, got.Shares)
	require.Equal(t, 100.5, *got.Shares)
}

func TestSharesCompatibilityAndValidation(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	// 旧版 version 1 文件没有 shares 字段，直接读取；没有股数的证券写回时也不出现 shares。
	require.NoError(t, os.WriteFile(s.Path, []byte(`{"version":1,"items":[{"code":"600519","excode":"SH600519","name":"贵州茅台","added_at":"2025-03-01","exchange":"sse","security_type":"stock","tags":["消费"]},{"code":"000001","excode":"SH000001","name":"上证指数","added_at":"2025-03-01","exchange":"sse","security_type":"index"},{"code":"AAPL","excode":"$AAPL","name":"苹果","added_at":"2025-03-01","exchange":"nasdaq","security_type":"stock"}]}`), 0600))
	items, err := s.List(ctx)
	require.NoError(t, err)
	require.Len(t, items, 3)
	require.Nil(t, items[0].Shares)

	half := 0.25
	updated, _, err := s.Update(ctx, "AAPL", Patch{Shares: &half})
	require.NoError(t, err)
	require.Equal(t, 0.25, *updated.Shares, "美股零股")
	require.NotEmpty(t, updated.UpdatedAt)
	shares := 1000.0
	updated, _, err = s.Update(ctx, "SH600519", Patch{Shares: &shares})
	require.NoError(t, err)
	require.Equal(t, []string{"消费"}, updated.Tags, "设置股数不影响其他字段")
	data, err := os.ReadFile(s.Path)
	require.NoError(t, err)
	require.Equal(t, 2, strings.Count(string(data), `"shares"`))

	for _, bad := range []float64{0, -1, MaxShares * 2} {
		_, _, err = s.Update(ctx, "SH600519", Patch{Shares: &bad})
		require.ErrorIs(t, err, ErrInvalid)
	}
	_, _, err = s.Update(ctx, "SH000001", Patch{Shares: &shares})
	require.ErrorIs(t, err, ErrInvalid, "指数不能设置持仓股数")
	_, _, err = s.Update(ctx, "SH600519", Patch{Shares: &shares, ClearShares: true})
	require.ErrorIs(t, err, ErrInvalid)

	updated, _, err = s.Update(ctx, "AAPL", Patch{ClearShares: true})
	require.NoError(t, err)
	require.Nil(t, updated.Shares)
	require.Empty(t, updated.UpdatedAt, "清除后没有元数据时不保留更新日期")

	// 手工编辑留下的指数股数在读取时忽略，非法股数报错。
	require.NoError(t, os.WriteFile(s.Path, []byte(`{"version":1,"items":[{"code":"000001","excode":"SH000001","name":"上证指数","exchange":"sse","security_type":"index","shares":10}]}`), 0600))
	items, err = s.List(ctx)
	require.NoError(t, err)
	require.Nil(t, items[0].Shares)
	require.NoError(t, os.WriteFile(s.Path, []byte(`{"version":1,"items":[{"code":"600519","excode":"SH600519","name":"贵州茅台","exchange":"sse","security_type":"stock","shares":-5}]}`), 0600))
	_, err = s.List(ctx)
	require.ErrorIs(t, err, ErrInvalid)
}

func TestPatchChecklistKeepsUnknownFutureIDs(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	// 文件中带有将来版本模板的检查项，旧程序仍能勾选内置项，并原样保留未知项。
	require.NoError(t, os.WriteFile(s.Path, []byte(`{"version":1,"items":[{"code":"600519","excode":"SH600519","name":"贵州茅台","added_at":"2025-03-01","exchange":"sse","security_type":"stock","checklist":[{"id":"future.extra","checked":true,"note":"新版本的问题"}]}]}`), 0600))
	tr := true
	id := defaultTemplate[0].ID
	updated, _, err := s.Update(ctx, "600519", Patch{PatchChecklist: []ChecklistPatch{{ID: id, Checked: &tr}}})
	require.NoError(t, err)
	require.Equal(t, []ChecklistState{{ID: id, Checked: true}, {ID: "future.extra", Checked: true, Note: "新版本的问题"}}, updated.Checklist)
	require.Equal(t, 1, updated.CheckedCount())

	// 补丁本身的标识仍严格校验。
	_, _, err = s.Update(ctx, "600519", Patch{PatchChecklist: []ChecklistPatch{{ID: "future.other", Checked: &tr}}})
	require.ErrorIs(t, err, ErrInvalid)
}

func TestErrorsClassifiedByTelemetry(t *testing.T) {
	require.Equal(t, telemetry.ErrorNotFound, telemetry.ClassifyError(fmt.Errorf("%w: $AAPL", ErrNotFound)))
	require.Equal(t, telemetry.ErrorInvalidArg, telemetry.ClassifyError(fmt.Errorf("%w: SH600036", ErrInvalid)))
}
