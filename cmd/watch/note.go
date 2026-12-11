package watch

import (
	"fmt"
	"io"
	"strings"

	"github.com/alwqx/sec/cmd/internal/termtable"
	"github.com/alwqx/sec/utils"
	"github.com/alwqx/sec/watchlist"
	"github.com/spf13/cobra"
)

type watchNoteJSON struct {
	ExCode    string   `json:"ex_code"`
	Name      string   `json:"name"`
	Thesis    string   `json:"thesis"`
	Note      string   `json:"note"`
	Tags      []string `json:"tags"`
	UpdatedAt string   `json:"updated_at,omitempty"`
}

func newWatchNoteJSON(item WatchItem) watchNoteJSON {
	tags := item.Tags
	if tags == nil {
		tags = []string{}
	}
	return watchNoteJSON{
		ExCode:    item.ExCode,
		Name:      item.Name,
		Thesis:    item.Thesis,
		Note:      item.Note,
		Tags:      tags,
		UpdatedAt: item.UpdatedAt,
	}
}

func newWatchNoteCLI() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "note [code] [note]",
		Short: "View or edit investment thesis and notes for watched securities",
		Args:  cobra.MaximumNArgs(2),
		RunE:  runWatchNote,
	}
	cmd.Flags().StringP("thesis", "t", "", "Set investment thesis (buying rationale)")
	cmd.Flags().StringP("note", "n", "", "Set general note")
	cmd.Flags().Bool("clear-thesis", false, "Clear investment thesis")
	cmd.Flags().Bool("clear-note", false, "Clear general note")
	cmd.Flags().Bool("clear", false, "Clear both investment thesis and general note")
	return cmd
}

func runWatchNote(cmd *cobra.Command, args []string) error {
	asJSON, _ := cmd.Flags().GetBool("json")
	thesisFlag, _ := cmd.Flags().GetString("thesis")
	noteFlag, _ := cmd.Flags().GetString("note")
	clearThesis, _ := cmd.Flags().GetBool("clear-thesis")
	clearNote, _ := cmd.Flags().GetBool("clear-note")
	clearAll, _ := cmd.Flags().GetBool("clear")
	thesisChanged := cmd.Flags().Changed("thesis")
	noteChanged := cmd.Flags().Changed("note")

	hasMutation := len(args) == 2 || thesisChanged || noteChanged || clearThesis || clearNote || clearAll

	if len(args) == 0 {
		if hasMutation {
			return fmt.Errorf("修改投资逻辑或备注时请指定自选证券代码")
		}
		store, err := newWatchStore()
		if err != nil {
			return err
		}
		items, err := store.List(cmd.Context())
		if err != nil {
			return fmt.Errorf("读取自选列表失败: %w", err)
		}
		if asJSON {
			results := make([]watchNoteJSON, 0, len(items))
			for _, item := range items {
				results = append(results, newWatchNoteJSON(item))
			}
			return utils.PrintJSON(cmd.OutOrStdout(), map[string]any{"results": results})
		}
		printWatchNoteList(cmd.OutOrStdout(), items)
		return nil
	}

	if len(args) == 2 && noteChanged {
		return fmt.Errorf("不能同时使用位置参数备注与 --note")
	}
	if clearAll && (thesisChanged || noteChanged || len(args) == 2) {
		return fmt.Errorf("--clear 不能与 --thesis 或备注同时指定")
	}
	if clearThesis && thesisChanged {
		return fmt.Errorf("--clear-thesis 不能与 --thesis 同时指定")
	}
	if clearNote && (noteChanged || len(args) == 2) {
		return fmt.Errorf("--clear-note 不能与备注同时指定")
	}

	store, err := newWatchStore()
	if err != nil {
		return err
	}

	if !hasMutation {
		items, err := store.List(cmd.Context())
		if err != nil {
			return fmt.Errorf("读取自选列表失败: %w", err)
		}
		index, err := watchlist.FindItem(items, args[0])
		if err != nil {
			return err
		}
		item := items[index]
		if asJSON {
			return utils.PrintJSON(cmd.OutOrStdout(), newWatchNoteJSON(item))
		}
		printWatchNoteDetail(cmd.OutOrStdout(), item)
		return nil
	}

	var patch watchlist.Patch
	empty := ""
	if clearAll {
		patch.Thesis = &empty
		patch.Note = &empty
	} else {
		if clearThesis {
			patch.Thesis = &empty
		} else if thesisChanged {
			patch.Thesis = &thesisFlag
		}
		if clearNote {
			patch.Note = &empty
		} else if noteChanged {
			patch.Note = &noteFlag
		} else if len(args) == 2 {
			noteVal := args[1]
			patch.Note = &noteVal
		}
	}

	updated, _, err := store.Update(cmd.Context(), args[0], patch)
	if err != nil {
		return err
	}
	if asJSON {
		return utils.PrintJSON(cmd.OutOrStdout(), newWatchNoteJSON(updated))
	}
	printWatchNoteDetail(cmd.OutOrStdout(), updated)
	return nil
}

func dashOrText(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

func printWatchNoteList(out io.Writer, items []WatchItem) {
	if len(items) == 0 {
		fmt.Fprintln(out, "自选列表为空。使用 sec watch add <代码> 添加证券")
		return
	}
	fmt.Fprintf(out, "\n自选投资逻辑与备注 (%d 只)\n\n", len(items))
	table := termtable.New(out, []string{"代码", "名称", "标签", "投资逻辑", "备注", "更新日期"}, termtable.LeftHeader, termtable.Compact)
	for _, item := range items {
		tags := "—"
		if len(item.Tags) > 0 {
			tags = strings.Join(item.Tags, ", ")
		}
		table.Append([]string{
			item.ExCode,
			item.Name,
			tags,
			dashOrText(item.Thesis),
			dashOrText(item.Note),
			dashOrText(item.UpdatedAt),
		})
	}
	table.Render()
	fmt.Fprintln(out)
}

func printWatchNoteDetail(out io.Writer, item WatchItem) {
	tags := "—"
	if len(item.Tags) > 0 {
		tags = strings.Join(item.Tags, ", ")
	}
	fmt.Fprintf(out, "%s %s\n", item.ExCode, item.Name)
	fmt.Fprintf(out, "能力圈标签：%s\n", tags)
	fmt.Fprintf(out, "投资逻辑：%s\n", dashOrText(item.Thesis))
	fmt.Fprintf(out, "备注：%s\n", dashOrText(item.Note))
	if item.UpdatedAt != "" {
		fmt.Fprintf(out, "更新日期：%s\n", item.UpdatedAt)
	}
}
