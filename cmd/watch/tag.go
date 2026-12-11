package watch

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/alwqx/sec/cmd/internal/termtable"
	"github.com/alwqx/sec/utils"
	"github.com/alwqx/sec/watchlist"
	"github.com/spf13/cobra"
)

func newWatchTagCLI() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "tag [code] [tags...]",
		Short: "View or edit circle-of-competence tags for watched securities",
		RunE:  runWatchTag,
	}
	cmd.Flags().BoolP("remove", "r", false, "Remove specified tag(s) from the security")
	cmd.Flags().Bool("set", false, "Replace all tags on the security with the specified tag(s)")
	cmd.Flags().Bool("clear", false, "Clear all tags on the security")
	return cmd
}

func runWatchTag(cmd *cobra.Command, args []string) error {
	asJSON, _ := cmd.Flags().GetBool("json")
	removeMode, _ := cmd.Flags().GetBool("remove")
	setMode, _ := cmd.Flags().GetBool("set")
	clearMode, _ := cmd.Flags().GetBool("clear")

	modes := 0
	for _, on := range []bool{removeMode, setMode, clearMode} {
		if on {
			modes++
		}
	}
	if modes > 1 {
		return fmt.Errorf("--remove、--set 与 --clear 不能同时使用")
	}

	store, err := newWatchStore()
	if err != nil {
		return err
	}

	if len(args) == 0 {
		if modes > 0 {
			return fmt.Errorf("修改标签时请指定自选证券代码")
		}
		items, err := store.List(cmd.Context())
		if err != nil {
			return fmt.Errorf("读取自选列表失败: %w", err)
		}
		summaries := watchlist.SummarizeTags(items)
		if asJSON {
			return utils.PrintJSON(cmd.OutOrStdout(), map[string]any{"results": summaries})
		}
		printTagSummaries(cmd.OutOrStdout(), summaries)
		return nil
	}

	code := args[0]
	tags := args[1:]

	if clearMode {
		if len(tags) > 0 {
			return fmt.Errorf("--clear 不接受额外标签参数")
		}
		empty := []string{}
		updated, _, err := store.Update(cmd.Context(), code, watchlist.Patch{SetTags: &empty})
		if err != nil {
			return err
		}
		return outputItemTags(cmd.OutOrStdout(), updated, asJSON)
	}

	if removeMode {
		if len(tags) == 0 {
			return fmt.Errorf("--remove 需要指定至少一个要移除的标签")
		}
		updated, _, err := store.Update(cmd.Context(), code, watchlist.Patch{RemoveTags: tags})
		if err != nil {
			return err
		}
		return outputItemTags(cmd.OutOrStdout(), updated, asJSON)
	}

	if setMode {
		updated, _, err := store.Update(cmd.Context(), code, watchlist.Patch{SetTags: &tags})
		if err != nil {
			return err
		}
		return outputItemTags(cmd.OutOrStdout(), updated, asJSON)
	}

	if len(tags) == 0 {
		items, err := store.List(cmd.Context())
		if err != nil {
			return fmt.Errorf("读取自选列表失败: %w", err)
		}
		index, err := watchlist.FindItem(items, code)
		if err != nil {
			return err
		}
		return outputItemTags(cmd.OutOrStdout(), items[index], asJSON)
	}

	updated, _, err := store.Update(cmd.Context(), code, watchlist.Patch{AddTags: tags})
	if err != nil {
		return err
	}
	return outputItemTags(cmd.OutOrStdout(), updated, asJSON)
}

func outputItemTags(out io.Writer, item WatchItem, asJSON bool) error {
	tags := item.Tags
	if tags == nil {
		tags = []string{}
	}
	if asJSON {
		return utils.PrintJSON(out, map[string]any{
			"ex_code": item.ExCode,
			"name":    item.Name,
			"tags":    tags,
		})
	}
	if len(tags) == 0 {
		fmt.Fprintf(out, "%s %s：暂无标签\n", item.ExCode, item.Name)
		return nil
	}
	fmt.Fprintf(out, "%s %s 标签：%s\n", item.ExCode, item.Name, strings.Join(tags, ", "))
	return nil
}

func printTagSummaries(out io.Writer, summaries []watchlist.TagSummary) {
	if len(summaries) == 0 {
		fmt.Fprintln(out, "暂无能力圈标签。使用 sec watch tag <代码> <标签...> 添加标签")
		return
	}
	fmt.Fprintf(out, "\n自选标签汇总 (%d 个)\n\n", len(summaries))
	table := termtable.New(out, []string{"标签", "证券数", "证券"}, termtable.LeftHeader, termtable.Compact)
	for _, s := range summaries {
		table.Append([]string{s.Tag, strconv.Itoa(s.Count), strings.Join(s.Securities, ", ")})
	}
	table.Render()
	fmt.Fprintln(out)
}
