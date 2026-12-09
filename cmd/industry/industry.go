// Package industry 提供 sec industry 命令：查看 A 股行业分类（申万 2021、中证、证监会），按行业列出成分股，
// 按日期查询证券当时所属的行业。
//
//	sec industry list     — 某套口径的行业列表
//	sec industry members  — 行业在某天的成分股
//	sec industry show     — 证券在某天所属的行业（三套口径）
package industry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/alwqx/sec/classify"
	"github.com/alwqx/sec/cmd/internal/termtable"
	"github.com/alwqx/sec/provider/cninfo"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/types"
	"github.com/alwqx/sec/utils"
	"github.com/spf13/cobra"
)

// NewStore 创建读取行业数据的 Store，测试时替换。
var NewStore = classify.NewStore

func NewIndustryCLI() *cobra.Command {
	root := &cobra.Command{
		Use:   "industry",
		Short: "A 股行业分类：申万 2021、中证、证监会，支持按日期查询",
		Long: "A 股行业分类。申万 2021 来自申万宏源研究官网，带完整的历史调整记录；中证、证监会来自中证指数官网，" +
			"官网只有当前结果，历史从本机第一次获取开始积累。数据保存在 ~/.sec/classify/。",
		SilenceUsage:      true,
		SilenceErrors:     true,
		CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true},
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}
	root.AddCommand(newListCmd(), newMembersCmd(), newShowCmd())
	return root
}

func addCommonFlags(cmd *cobra.Command, withScheme bool) {
	cmd.Flags().BoolP("debug", "D", false, "Enable debug mode")
	cmd.Flags().Bool("json", false, "Output JSON")
	cmd.Flags().Bool("refresh", false, "重新获取行业数据并更新本地文件")
	if withScheme {
		cmd.Flags().StringP("scheme", "s", "sw", "分类口径：sw（申万 2021）、csi（中证）、csrc（证监会）")
	}
}

type storeKey struct{}

// loadDataset 读取一套口径。同一条命令共用一个 Store，--refresh 时每套口径只取一次数
// （中证一次取数同时更新中证和证监会，show 先后读两套口径不会重复取数）。
func loadDataset(cmd *cobra.Command, scheme classify.Scheme) (*classify.Dataset, error) {
	ctx := cmd.Context()
	store, ok := ctx.Value(storeKey{}).(*classify.Store)
	if !ok {
		refresh, _ := cmd.Flags().GetBool("refresh")
		var err error
		if store, err = NewStore(refresh); err != nil {
			return nil, err
		}
		cmd.SetContext(context.WithValue(ctx, storeKey{}, store))
	}
	return store.Load(cmd.Context(), scheme)
}

func schemeFlag(cmd *cobra.Command) (classify.Scheme, error) {
	text, _ := cmd.Flags().GetString("scheme")
	return classify.ParseScheme(text)
}

// ParseDate 解析 --date，接受 YYYYMMDD 和 YYYY-MM-DD，为空时是北京时间今天。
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

// pathText 把行业链写成“一级 > 二级 > 三级”。
func pathText(levels []classify.Industry) string {
	names := make([]string, 0, len(levels))
	for _, item := range levels {
		names = append(names, item.Name)
	}
	return strings.Join(names, " > ")
}

/* ----------------------------- industry list ----------------------------- */

func newListCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "列出行业",
		Example: `  sec industry list                # 申万一级行业
  sec industry list -l 2           # 申万二级行业
  sec industry list -s csi -l 0    # 中证全部四级行业`,
		Args: cobra.NoArgs,
		RunE: runList,
	}
	addCommonFlags(cmd, true)
	cmd.Flags().IntP("level", "l", 1, "行业级别，0 表示全部")
	return cmd
}

type listOutput struct {
	Scheme   classify.Scheme     `json:"scheme"`
	Version  string              `json:"version"`
	Source   string              `json:"source"`
	DataDate string              `json:"data_date"`
	Since    string              `json:"since"`
	Results  []classify.Industry `json:"results"`
}

func runList(cmd *cobra.Command, _ []string) error {
	scheme, err := schemeFlag(cmd)
	if err != nil {
		return err
	}
	level, _ := cmd.Flags().GetInt("level")
	if level < 0 {
		return fmt.Errorf("--level 不能小于 0")
	}
	d, err := loadDataset(cmd, scheme)
	if err != nil {
		return err
	}
	if level > d.MaxLevel() {
		return fmt.Errorf("%s行业只有 %d 级", scheme.Label(), d.MaxLevel())
	}
	items := d.Level(level)
	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		return utils.PrintJSON(cmd.OutOrStdout(), listOutput{scheme, d.Version, d.Source, d.DataDate, d.Since, items})
	}
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "%s行业 共 %d 个（数据日期 %s）\n", scheme.Label(), len(items), d.DataDate)
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		rows = append(rows, []string{item.Code, item.Name, strconv.Itoa(item.Level), pathText(d.Path(item.ParentCode))})
	}
	table := termtable.New(out, []string{"代码", "名称", "级别", "上级"}, termtable.LeftHeader, termtable.Compact)
	table.AppendBulk(rows)
	table.Render()
	return nil
}

/* ----------------------------- industry members ----------------------------- */

func newMembersCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "members <行业代码或名称>",
		Short: "列出行业在某天的成分股（含下级行业）",
		Long: "列出行业在某天的成分股，包含全部下级行业。行业可以是代码，也可以是名称（多个级别重名时取级别高的）。\n" +
			"申万的归属记录没有退市日期：查询今天时，用中证指数官网的当前证券列表排除已不在市的股票（--all 保留）；" +
			"查询过去的日期时不排除，结果里可能有当时已经退市的股票。",
		Example: `  sec industry members 半导体
  sec industry members 270100 --date 20221231
  sec industry members 银行 -s csi --json`,
		Args: cobra.ExactArgs(1),
		RunE: runMembers,
	}
	addCommonFlags(cmd, true)
	cmd.Flags().String("date", "", "查询日期（YYYYMMDD），默认今天")
	cmd.Flags().Bool("all", false, "申万查询今天时也保留不在中证当前证券列表里的股票")
	return cmd
}

type memberRow struct {
	classify.Member
	IndustryName string `json:"industry_name"`
	// Listed 只在用中证当前证券列表核对过时输出：false 表示不在列表里（多半已退市）。
	Listed *bool `json:"listed,omitempty"`
}

type membersOutput struct {
	Scheme   classify.Scheme     `json:"scheme"`
	Version  string              `json:"version"`
	Date     string              `json:"date"`
	DataDate string              `json:"data_date"`
	Industry classify.Industry   `json:"industry"`
	Path     []classify.Industry `json:"path"`
	// Excluded 是因为不在中证当前证券列表里而没有列出的股票数。
	Excluded int         `json:"excluded"`
	Note     string      `json:"note,omitempty"`
	Results  []memberRow `json:"results"`

	csiDate string // 用来排除退市股票的中证快照日期，只用于文本输出
}

func runMembers(cmd *cobra.Command, args []string) error {
	scheme, err := schemeFlag(cmd)
	if err != nil {
		return err
	}
	dateText, _ := cmd.Flags().GetString("date")
	date, err := ParseDate(dateText)
	if err != nil {
		return err
	}
	d, err := loadDataset(cmd, scheme)
	if err != nil {
		return err
	}
	industry, err := d.Find(args[0])
	if err != nil {
		return err
	}
	members, err := d.Members(industry.Code, date)
	if err != nil {
		return err
	}
	result := membersOutput{Scheme: scheme, Version: d.Version, Date: date, DataDate: d.DataDate, Industry: industry, Path: d.Path(industry.Code), Results: []memberRow{}}

	// 申万没有简称和退市日期，用中证快照补简称；查询今天时用它判断是否仍在市。
	names := d.Names
	var listed map[string]bool
	if scheme == classify.SW2021 {
		all, _ := cmd.Flags().GetBool("all")
		csi, err := loadDataset(cmd, classify.CSI)
		if csi == nil {
			csi = &classify.Dataset{}
		}
		if err != nil {
			result.Note = "中证证券列表获取失败，没有简称，也没有排除已退市的股票：" + err.Error()
		} else {
			names = csi.Names
			if date == utils.ShanghaiToday().Format(time.DateOnly) {
				listed = currentSecurities(csi)
				result.csiDate = csi.DataDate
				result.Note = fmt.Sprintf("用 %s 的中证证券列表排除已不在市的股票，之后上市的新股保留", csi.DataDate)
				if all {
					result.Note = fmt.Sprintf("用 %s 的中证证券列表标出不在市的股票（listed 为 false），之后上市的新股不标", csi.DataDate)
				}
			} else {
				result.Note = "申万归属记录没有退市日期，结果里可能有当时已经退市的股票"
			}
		}
		for _, m := range members {
			row := memberRow{Member: m}
			row.Name = names[m.Security]
			// 快照日期之后才进入申万的股票（新股）不在快照里是正常的，不当成退市；listed 留空。
			if listed != nil && d.FirstSeen(m.Security) < csi.DataDate {
				ok := listed[m.Security]
				row.Listed = &ok
				if !ok && !all {
					result.Excluded++
					continue
				}
			}
			result.Results = append(result.Results, row)
		}
	} else {
		for _, m := range members {
			result.Results = append(result.Results, memberRow{Member: m})
		}
	}
	fillNames(cmd.Context(), result.Results)
	for i := range result.Results {
		result.Results[i].IndustryName = industryName(d, result.Results[i].Code)
	}

	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		return utils.PrintJSON(cmd.OutOrStdout(), result)
	}
	printMembers(cmd.OutOrStdout(), result)
	return nil
}

// StockNames 返回巨潮资讯的 A 股简称表（含已退市股票），测试时替换。
var StockNames = func(ctx context.Context) (map[string]string, error) {
	stocks, err := cninfo.GetStockList(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(stocks))
	for _, stock := range stocks {
		if stock != nil {
			out[stock.Code] = stock.Name
		}
	}
	return out, nil
}

// fillNames 用巨潮资讯的证券列表补上中证快照里没有的简称（已退市的股票、中证快照获取失败时的全部股票）。补不上时留空。
func fillNames(ctx context.Context, rows []memberRow) {
	missing := false
	for _, row := range rows {
		missing = missing || row.Name == ""
	}
	if !missing {
		return
	}
	names, err := StockNames(ctx)
	if err != nil {
		slog.WarnContext(ctx, "获取巨潮资讯证券列表失败，部分股票没有简称", "error", err)
		return
	}
	for i := range rows {
		if rows[i].Name == "" {
			rows[i].Name = names[rows[i].Security]
		}
	}
}

func industryName(d *classify.Dataset, code string) string {
	path := d.Path(code)
	return path[len(path)-1].Name
}

// currentSecurities 返回中证最近一次快照里的证券。
func currentSecurities(d *classify.Dataset) map[string]bool {
	out := map[string]bool{}
	for _, m := range d.Memberships {
		if m.EndDate == "" {
			out[m.Security] = true
		}
	}
	return out
}

func printMembers(out io.Writer, r membersOutput) {
	fmt.Fprintf(out, "%s行业 %s（%s，%d 级）%s 成分股 %d 只\n", r.Scheme.Label(), pathText(r.Path), r.Industry.Code, r.Industry.Level, r.Date, len(r.Results))
	if r.Excluded > 0 {
		fmt.Fprintf(out, "另有 %d 只不在 %s 的中证证券列表里（多半已退市），没有列出，--all 显示\n", r.Excluded, r.csiDate)
	} else if r.Note != "" && r.csiDate == "" {
		fmt.Fprintln(out, r.Note)
	}
	rows := make([][]string, 0, len(r.Results))
	for _, m := range r.Results {
		rows = append(rows, []string{m.ExCode, m.Name, m.IndustryName, m.StartDate})
	}
	table := termtable.New(out, []string{"代码", "名称", "所属行业", "计入日期"}, termtable.LeftHeader, termtable.Compact)
	table.AppendBulk(rows)
	table.Render()
}

/* ----------------------------- industry show ----------------------------- */

func newShowCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "show <证券代码或名称>",
		Short: "查看 A 股在某天所属的行业（申万 2021、中证、证监会）",
		Example: `  sec industry show 600584
  sec industry show 长电科技 --date 20221231
  sec industry show SZ000001 -s sw --json`,
		Args: cobra.ExactArgs(1),
		RunE: runShow,
	}
	addCommonFlags(cmd, false)
	cmd.Flags().String("date", "", "查询日期（YYYYMMDD），默认今天")
	cmd.Flags().StringP("scheme", "s", "", "只查一套口径：sw、csi、csrc，默认全部")
	return cmd
}

type showItem struct {
	Scheme     classify.Scheme      `json:"scheme"`
	Label      string               `json:"label"`
	Assignment *classify.Assignment `json:"assignment"`
	// Note 说明没有归属的原因。
	Note string `json:"note,omitempty"`
}

type showOutput struct {
	Security string     `json:"security"`
	ExCode   string     `json:"ex_code"`
	Name     string     `json:"name"`
	Date     string     `json:"date"`
	Results  []showItem `json:"results"`
}

// resolveAShare 把代码或名称解析成 6 位 A 股代码和简称。代码直接用，名称用新浪搜索。
func resolveAShare(ctx context.Context, text string) (string, string, error) {
	if code, ok := classify.NormalizeSecurity(text); ok {
		return code, "", nil
	}
	secs, err := sina.Resolve(ctx, text)
	if err != nil {
		return "", "", fmt.Errorf("搜索证券失败: %w", err)
	}
	for _, sec := range secs {
		if code, ok := classify.NormalizeSecurity(sec.ExCode); ok && sec.SecurityType == types.SecurityTypeStock {
			return code, sec.Name, nil
		}
	}
	return "", "", fmt.Errorf("未找到 A 股: %s", text)
}

func runShow(cmd *cobra.Command, args []string) error {
	dateText, _ := cmd.Flags().GetString("date")
	date, err := ParseDate(dateText)
	if err != nil {
		return err
	}
	schemes := classify.Schemes
	if text, _ := cmd.Flags().GetString("scheme"); text != "" {
		scheme, err := classify.ParseScheme(text)
		if err != nil {
			return err
		}
		schemes = []classify.Scheme{scheme}
	}
	code, name, err := resolveAShare(cmd.Context(), args[0])
	if err != nil {
		return err
	}
	result := showOutput{Security: code, ExCode: classify.ExCode(code), Name: name, Date: date, Results: []showItem{}}
	failed := 0
	for _, scheme := range schemes {
		item := showItem{Scheme: scheme, Label: scheme.Label()}
		d, err := loadDataset(cmd, scheme)
		if err != nil {
			item.Note = "获取行业数据失败：" + err.Error()
			failed++
			result.Results = append(result.Results, item)
			continue
		}
		a, err := d.Lookup(code, date)
		switch {
		case err == nil:
			item.Assignment = &a
			if a.Legacy {
				item.Note = classify.SW2021Since + " 前的申万旧版代码"
			}
			if a.UnknownCode {
				item.Note = "代码不在行业代码表里（代码表和归属文件可能不同步），没有名称"
			}
			if result.Name == "" {
				result.Name = a.Name
			}
		case errors.Is(err, classify.ErrNotFound), errors.Is(err, classify.ErrBeforeSince):
			item.Note = err.Error()
		default:
			return err
		}
		result.Results = append(result.Results, item)
	}
	if failed == len(schemes) {
		return errors.New(result.Results[0].Note)
	}
	if result.Name == "" {
		if names, err := StockNames(cmd.Context()); err == nil {
			result.Name = names[code]
		}
	}
	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		return utils.PrintJSON(cmd.OutOrStdout(), result)
	}
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "%s %s  %s\n", result.ExCode, result.Name, result.Date)
	rows := make([][]string, 0, len(result.Results))
	for _, item := range result.Results {
		if item.Assignment == nil {
			rows = append(rows, []string{item.Label, "-", "", "", item.Note})
			continue
		}
		a := item.Assignment
		industry := pathText(a.Levels)
		if a.Legacy {
			industry = "旧版代码"
		}
		if a.UnknownCode {
			industry = "未知代码"
		}
		rows = append(rows, []string{item.Label, industry, a.Code, a.StartDate, item.Note})
	}
	table := termtable.New(out, []string{"口径", "行业", "代码", "计入日期", "说明"}, termtable.LeftHeader, termtable.Compact, termtable.NoWrap)
	table.AppendBulk(rows)
	table.Render()
	return nil
}

// infoFetchTimeout 是 sec info 更新申万数据的最长时间：行业只是附加信息，网络慢时用本地旧数据，不拖住整个命令。
// 申万两个文件正常几秒下载完。
const infoFetchTimeout = 10 * time.Second

// SWAssignment 返回 A 股今天的申万 2021 行业，供 sec info 使用。exCode 不是 A 股代码时返回 nil, nil。
func SWAssignment(ctx context.Context, exCode string) (*classify.Assignment, error) {
	if _, ok := classify.NormalizeSecurity(exCode); !ok {
		return nil, nil
	}
	store, err := NewStore(false)
	if err != nil {
		return nil, err
	}
	store.FetchTimeout = infoFetchTimeout
	d, err := store.Load(ctx, classify.SW2021)
	if err != nil {
		return nil, err
	}
	a, err := d.Lookup(exCode, utils.ShanghaiToday().Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	return &a, nil
}
