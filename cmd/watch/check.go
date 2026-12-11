package watch

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/alwqx/sec/cmd/internal/termtable"
	"github.com/alwqx/sec/config"
	"github.com/alwqx/sec/provider/edgar"
	"github.com/alwqx/sec/quality"
	"github.com/alwqx/sec/utils"
	"github.com/alwqx/sec/watchlist"
	"github.com/alwqx/sec/watchlist/qualityref"
	"github.com/spf13/cobra"
)

// analyzeQuality 计算质量面板，供检查清单挂载参考指标；测试时替换。
var analyzeQuality = quality.Analyze

func newWatchCheckCLI() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "check [code]",
		Short: "View or edit business checklist for a watched security, with optional sec quality reference metrics",
		Args:  cobra.MaximumNArgs(1),
		RunE:  runWatchCheck,
	}
	cmd.Flags().Bool("template", false, "Show the built-in checklist template without querying a security")
	cmd.Flags().StringSliceP("check", "c", nil, "Mark checklist item(s) as checked (index 1..12 or item ID)")
	cmd.Flags().StringSliceP("uncheck", "u", nil, "Mark checklist item(s) as unchecked (index 1..12 or item ID)")
	cmd.Flags().String("item", "", "Checklist item (index 1..12 or ID) when setting a per-item note")
	cmd.Flags().StringP("note", "n", "", "Set or clear note on the checklist item specified by --item")
	cmd.Flags().Bool("reset", false, "Reset all checklist selections and item notes for the security")
	cmd.Flags().Bool("quality", false, "Attach sec quality factual reference metrics after updating")
	cmd.Flags().Bool("no-quality", false, "Skip querying sec quality reference metrics")
	return cmd
}

func runWatchCheck(cmd *cobra.Command, args []string) error {
	asJSON, _ := cmd.Flags().GetBool("json")
	showTemplate, _ := cmd.Flags().GetBool("template")
	checkTokens, _ := cmd.Flags().GetStringSlice("check")
	uncheckTokens, _ := cmd.Flags().GetStringSlice("uncheck")
	noteItem, _ := cmd.Flags().GetString("item")
	itemNote, _ := cmd.Flags().GetString("note")
	noteChanged := cmd.Flags().Changed("note")
	resetAll, _ := cmd.Flags().GetBool("reset")
	withQuality, _ := cmd.Flags().GetBool("quality")
	noQuality, _ := cmd.Flags().GetBool("no-quality")

	if withQuality && noQuality {
		return fmt.Errorf("--quality 与 --no-quality 不能同时使用")
	}

	hasMutation := len(checkTokens) > 0 || len(uncheckTokens) > 0 || strings.TrimSpace(noteItem) != "" || noteChanged || resetAll

	if showTemplate || len(args) == 0 {
		if showTemplate && len(args) > 0 {
			return fmt.Errorf("--template 不接受证券代码参数")
		}
		if hasMutation {
			return fmt.Errorf("修改检查清单时请指定自选证券代码")
		}
		if asJSON {
			return utils.PrintJSON(cmd.OutOrStdout(), map[string]any{
				"categories": watchlist.ChecklistCategories(),
				"items":      watchlist.DefaultChecklistTemplate(),
				"disclaimer": watchlist.ChecklistDisclaimer,
			})
		}
		printChecklistTemplate(cmd.OutOrStdout())
		return nil
	}

	if noteChanged && strings.TrimSpace(noteItem) == "" {
		return fmt.Errorf("使用 --note 设置检查项备注时请同时指定 --item <序号或ID>")
	}
	if !noteChanged && strings.TrimSpace(noteItem) != "" {
		return fmt.Errorf("指定 --item 时请配合 --note <备注>（传空字符串可清空）")
	}
	if resetAll && (len(checkTokens) > 0 || len(uncheckTokens) > 0 || noteChanged) {
		return fmt.Errorf("--reset 不能与 --check、--uncheck 或 --note 同时使用")
	}

	store, err := newWatchStore()
	if err != nil {
		return err
	}

	var item WatchItem
	if hasMutation {
		patch, err := buildChecklistPatch(checkTokens, uncheckTokens, noteItem, itemNote, noteChanged, resetAll)
		if err != nil {
			return err
		}
		item, _, err = store.Update(cmd.Context(), args[0], patch)
		if err != nil {
			return err
		}
	} else {
		items, err := store.List(cmd.Context())
		if err != nil {
			return fmt.Errorf("读取自选列表失败: %w", err)
		}
		index, err := watchlist.FindItem(items, args[0])
		if err != nil {
			return err
		}
		item = items[index]
	}

	view := watchlist.BuildChecklistView(item)
	// 查看模式默认附带 sec quality 参考指标（--no-quality 跳过）；更新模式默认仅写本地文件，显式传 --quality 时拉取。
	fetchQuality := (!hasMutation && !noQuality) || (hasMutation && withQuality)
	if fetchQuality {
		attachCLIQuality(cmd, view, item)
	}

	if asJSON {
		return utils.PrintJSON(cmd.OutOrStdout(), view)
	}
	printChecklistView(cmd.OutOrStdout(), view)
	return nil
}

func buildChecklistPatch(checkTokens, uncheckTokens []string, noteItem, itemNote string, noteChanged, resetAll bool) (watchlist.Patch, error) {
	if resetAll {
		empty := []watchlist.ChecklistState{}
		return watchlist.Patch{SetChecklist: &empty}, nil
	}
	checkedSet := make(map[string]bool)
	var patches []watchlist.ChecklistPatch
	tVal, fVal := true, false

	for _, token := range checkTokens {
		id, err := watchlist.ResolveChecklistID(token)
		if err != nil {
			return watchlist.Patch{}, err
		}
		checkedSet[id] = true
		patches = append(patches, watchlist.ChecklistPatch{ID: id, Checked: &tVal})
	}
	for _, token := range uncheckTokens {
		id, err := watchlist.ResolveChecklistID(token)
		if err != nil {
			return watchlist.Patch{}, err
		}
		if checkedSet[id] {
			return watchlist.Patch{}, fmt.Errorf("检查项 %s 不能同时在 --check 与 --uncheck 中指定", id)
		}
		patches = append(patches, watchlist.ChecklistPatch{ID: id, Checked: &fVal})
	}
	if noteChanged {
		id, err := watchlist.ResolveChecklistID(noteItem)
		if err != nil {
			return watchlist.Patch{}, err
		}
		note := itemNote
		patches = append(patches, watchlist.ChecklistPatch{ID: id, Note: &note})
	}
	return watchlist.Patch{PatchChecklist: patches}, nil
}

func attachCLIQuality(cmd *cobra.Command, view *watchlist.ChecklistView, item WatchItem) {
	if ok, _ := qualityref.CanAnalyze(item); !ok {
		qualityref.Attach(view, item, nil, nil)
		return
	}
	us := func(ctx context.Context) (*edgar.Client, func(context.Context, int) (*edgar.Facts, error), error) {
		cfg, err := config.LoadOrWarn(ctx, cmd.ErrOrStderr())
		if err != nil {
			return nil, nil, err
		}
		return &edgar.Client{Email: cfg.SECEmail}, nil, nil
	}
	res, err := analyzeQuality(cmd.Context(), item.ExCode, us)
	qualityref.Attach(view, item, res, err)
}

func printChecklistTemplate(out io.Writer) {
	items := watchlist.DefaultChecklistTemplate()
	fmt.Fprintf(out, "\n自选检查清单默认模板（共 %d 项，按 企业 / 管理 / 财务 / 市场 分类）\n\n", len(items))
	table := termtable.New(out, []string{"#", "ID", "分类", "检查问题", "来源依据"}, termtable.LeftHeader, termtable.Compact)
	for _, q := range items {
		table.Append([]string{strconv.Itoa(q.Index), q.ID, q.CategoryName, q.Question, q.Source})
	}
	table.Render()
	fmt.Fprintf(out, "\n%s\n\n", watchlist.ChecklistDisclaimer)
}

func printChecklistView(out io.Writer, view *watchlist.ChecklistView) {
	fmt.Fprintf(out, "\n%s %s — 检查清单（已勾选 %d / %d 项）\n", view.ExCode, view.Name, view.CheckedCount, view.TotalCount)
	if view.QualitySupported != nil && *view.QualitySupported && view.QualityFromYear != "" {
		fmt.Fprintf(out, "质量参考财年：%s–%s\n", view.QualityFromYear, view.QualityToYear)
	}
	if view.QualityNote != "" {
		fmt.Fprintf(out, "质量参考说明：%s\n", view.QualityNote)
	}

	for _, cat := range watchlist.ChecklistCategories() {
		fmt.Fprintf(out, "\n【%s】\n", cat.Name)
		for _, item := range view.Items {
			if item.Category != cat.Key {
				continue
			}
			mark := "[ ]"
			if item.Checked {
				mark = "[✓]"
			}
			fmt.Fprintf(out, "  %s %2d. %s（%s，%s）\n", mark, item.Index, item.Question, item.ID, item.Source)
			if item.Reference != nil && item.Reference.Summary != "" {
				fmt.Fprintf(out, "        参考：%s\n", item.Reference.Summary)
			}
			if item.Note != "" {
				fmt.Fprintf(out, "        备注：%s\n", item.Note)
			}
		}
	}
	fmt.Fprintf(out, "\n%s\n\n", view.Disclaimer)
}
