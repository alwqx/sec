// Package industry 提供 sec industry 命令：查看 A 股及可转债/可交换债的行业分类（申万 2021、中证、证监会），
// 按行业列出成分股（可选包含可转债/可交换债），按日期查询证券当时所属的行业；港股、美股通过 GICS 一级和 A 股一起比较。
//
//	sec industry list     — 某套口径的行业列表
//	sec industry members  — 行业在某天的成分股（--include-cb 包含可转债/可交换债）
//	sec industry show     — 证券（A 股、可转债、可交换债）在某天所属的行业（三套口径）
package industry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alwqx/sec/classify"
	"github.com/alwqx/sec/cmd/internal/termtable"
	"github.com/alwqx/sec/provider/cninfo"
	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/types"
	"github.com/alwqx/sec/utils"
	"github.com/spf13/cobra"
)

// NewStore 创建读取行业数据的 Store，测试时替换。
var NewStore = classify.NewStore

// Resolve 用新浪搜索把名称或代码解析成证券，测试时替换。
var Resolve = sina.Resolve

func NewIndustryCLI() *cobra.Command {
	root := &cobra.Command{
		Use:   "industry",
		Short: "行业分类：A 股与可转债（申万 2021、中证、证监会，支持按日期查询），A 股、港股、美股按 GICS 一级跨市场比较",
		Long: "A 股与可转债/可交换债行业分类。申万 2021 来自申万宏源研究官网，带完整的历史调整记录；中证、证监会来自中证指数官网，" +
			"官网只有当前结果，历史从本机第一次获取开始积累；可转债与可交换债列表来自东方财富数据中心，按对应正股（标的股票）在查询日的归属确定行业。" +
			"港股（东方财富所属行业）、美股（SEC SIC）和 A 股经本项目维护的静态映射表换算到 GICS 一级（-s gics），是近似归类，不是官方 GICS 归属。" +
			"数据保存在 ~/.sec/classify/。",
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
		cmd.Flags().StringP("scheme", "s", "sw", "分类口径：sw（申万 2021）、csi（中证）、csrc（证监会）、gics（GICS 一级，跨市场）")
	}
}

type storeKey struct{}

// loadStore 获取本命令共用的 Store，--refresh 时每套口径与可转债列表只取一次数
// （中证一次取数同时更新中证和证监会，show 先后读两套口径不会重复取数）。
func loadStore(cmd *cobra.Command) (*classify.Store, error) {
	ctx := cmd.Context()
	if store, ok := ctx.Value(storeKey{}).(*classify.Store); ok {
		return store, nil
	}
	refresh, _ := cmd.Flags().GetBool("refresh")
	store, err := NewStore(refresh)
	if err != nil {
		return nil, err
	}
	cmd.SetContext(context.WithValue(ctx, storeKey{}, store))
	return store, nil
}

func loadDataset(cmd *cobra.Command, scheme classify.Scheme) (*classify.Dataset, error) {
	store, err := loadStore(cmd)
	if err != nil {
		return nil, err
	}
	return store.Load(cmd.Context(), scheme)
}

func loadCBonds(cmd *cobra.Command) (*classify.CBondList, error) {
	store, err := loadStore(cmd)
	if err != nil {
		return nil, err
	}
	return store.LoadCBonds(cmd.Context())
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
  sec industry list -s csi -l 0    # 中证全部四级行业
  sec industry list -s gics        # GICS 一级 11 个板块`,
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
	if scheme == classify.GICS {
		return printGICSList(cmd)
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
		Short: "列出行业在某天的成分股（含下级行业，可选包含可转债）",
		Long: "列出行业在某天的成分股，包含全部下级行业。行业可以是代码，也可以是名称（多个级别重名时取级别高的）。\n" +
			"申万的归属记录没有退市日期：查询今天时，用中证指数官网的当前证券列表排除已不在市的股票（--all 保留）；" +
			"查询过去的日期时不排除，结果里可能有当时已经退市的股票。\n" +
			"加 --include-cb 时一并列出正股（标的股票）属于该行业的可转债与可交换债，默认只保留在查询日处于上市存续期的债券（--all 保留全部）。",
		Example: `  sec industry members 半导体
  sec industry members 半导体 --include-cb
  sec industry members 270100 --date 20221231
  sec industry members 银行 -s csi --json
  sec industry members 信息技术 -s gics --us AAPL,MSFT,NVDA
  sec industry members 45 -s gics --market a,us`,
		Args: cobra.ExactArgs(1),
		RunE: runMembers,
	}
	addCommonFlags(cmd, true)
	cmd.Flags().String("date", "", "查询日期（YYYYMMDD），默认今天")
	cmd.Flags().Bool("all", false, "申万查询今天时也保留不在中证当前证券列表里的股票；配合 --include-cb 时也保留非存续期转债")
	cmd.Flags().Bool("include-cb", false, "包含对应正股属于该行业的可转债和可交换债")
	cmd.Flags().String("market", "a,hk,us", "-s gics 时列出的市场：a（A 股）、hk（港股）、us（美股），逗号分隔")
	cmd.Flags().String("a-scheme", "sw", "-s gics 时 A 股按哪套口径映射到 GICS：sw（申万 2021）、csi（中证）")
	cmd.Flags().StringSlice("us", nil, "-s gics 时追加查询的美股代码（逗号分隔），查到的 SIC 会缓存")
	return cmd
}

type memberRow struct {
	classify.Member
	IndustryName string `json:"industry_name"`
	// Type 仅在 --include-cb 时输出："stock"（股票）、"cb"（可转债）、"eb"（可交换债）。
	Type           string `json:"type,omitempty"`
	Private        bool   `json:"private,omitempty"`
	Underlying     string `json:"underlying,omitempty"`
	UnderlyingName string `json:"underlying_name,omitempty"`
	ListingDate    string `json:"listing_date,omitempty"`
	DelistDate     string `json:"delist_date,omitempty"`
	// Listed 在核对过在市状态时输出：股票用中证当前证券列表，转债按上市/退市/到期日期判断。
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
	Excluded  int         `json:"excluded"`
	IncludeCB bool        `json:"include_cb,omitempty"`
	BondCount *int        `json:"bond_count,omitempty"`
	Note      string      `json:"note,omitempty"`
	Results   []memberRow `json:"results"`

	csiDate string // 用来排除退市股票的中证快照日期，只用于文本输出
}

func runMembers(cmd *cobra.Command, args []string) error {
	scheme, err := schemeFlag(cmd)
	if err != nil {
		return err
	}
	if scheme == classify.GICS {
		return runGICSMembers(cmd, args[0])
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
	all, _ := cmd.Flags().GetBool("all")
	includeCB, _ := cmd.Flags().GetBool("include-cb")

	// 申万没有简称和退市日期，用中证快照补简称；查询今天时用它判断是否仍在市。
	names := d.Names
	var listed map[string]bool
	if scheme == classify.SW2021 {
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
		if includeCB {
			result.Results[i].Type = "stock"
		}
	}

	if includeCB {
		cbonds, err := loadCBonds(cmd)
		if err != nil {
			return err
		}
		retained := make([]classify.Member, len(result.Results))
		for i, row := range result.Results {
			retained[i] = row.Member
		}
		bondMembers := classify.CBondMembers(cbonds, retained, date, all)
		result.IncludeCB = true
		count := len(bondMembers)
		result.BondCount = &count
		for _, bm := range bondMembers {
			b := bm.Bond
			rowType := "cb"
			if b.Exchangeable {
				rowType = "eb"
			}
			active := bm.Active
			result.Results = append(result.Results, memberRow{
				Member: classify.Member{
					Security:  b.Code,
					ExCode:    b.ExCode,
					Name:      b.Name,
					Code:      bm.IndustryCode,
					StartDate: bm.StartDate,
				},
				IndustryName:   industryName(d, bm.IndustryCode),
				Type:           rowType,
				Private:        b.Private,
				Underlying:     classify.UnderlyingExCode(b),
				UnderlyingName: b.StockName,
				ListingDate:    b.ListingDate,
				DelistDate:     b.DelistDate,
				Listed:         &active,
			})
		}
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

func memberTypeLabel(m memberRow) string {
	switch m.Type {
	case "cb":
		if m.Private {
			return "私募可转债"
		}
		return "可转债"
	case "eb":
		if m.Private {
			return "私募可交换债"
		}
		return "可交换债"
	default:
		return "股票"
	}
}

func printMembers(out io.Writer, r membersOutput) {
	if r.IncludeCB {
		bonds := 0
		if r.BondCount != nil {
			bonds = *r.BondCount
		}
		stocks := len(r.Results) - bonds
		fmt.Fprintf(out, "%s行业 %s（%s，%d 级）%s 成分 %d 只（股票 %d 只，可转债/可交换债 %d 只）\n",
			r.Scheme.Label(), pathText(r.Path), r.Industry.Code, r.Industry.Level, r.Date, len(r.Results), stocks, bonds)
	} else {
		fmt.Fprintf(out, "%s行业 %s（%s，%d 级）%s 成分股 %d 只\n", r.Scheme.Label(), pathText(r.Path), r.Industry.Code, r.Industry.Level, r.Date, len(r.Results))
	}
	if r.Excluded > 0 {
		fmt.Fprintf(out, "另有 %d 只不在 %s 的中证证券列表里（多半已退市），没有列出，--all 显示\n", r.Excluded, r.csiDate)
	} else if r.Note != "" && r.csiDate == "" {
		fmt.Fprintln(out, r.Note)
	}
	rows := make([][]string, 0, len(r.Results))
	if r.IncludeCB {
		for _, m := range r.Results {
			underlying := strings.TrimSpace(m.Underlying + " " + m.UnderlyingName)
			if underlying == "" {
				underlying = "-"
			}
			rows = append(rows, []string{m.ExCode, m.Name, memberTypeLabel(m), m.IndustryName, underlying, m.StartDate})
		}
		table := termtable.New(out, []string{"代码", "名称", "类型", "所属行业", "正股", "计入日期"}, termtable.LeftHeader, termtable.Compact)
		table.AppendBulk(rows)
		table.Render()
		return
	}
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
		Short: "查看 A 股、可转债/可交换债在某天所属的行业（申万 2021、中证、证监会、GICS 一级），以及港股、美股的 GICS 一级",
		Example: `  sec industry show 600584
  sec industry show 长电科技 --date 20221231
  sec industry show 132026
  sec industry show 110059 --date 20240102
  sec industry show SZ000001 -s sw --json
  sec industry show AAPL                  # 美股：SIC 和对应的 GICS 一级
  sec industry show 00700                 # 港股：东方财富所属行业和对应的 GICS 一级`,
		Args: cobra.ExactArgs(1),
		RunE: runShow,
	}
	addCommonFlags(cmd, false)
	cmd.Flags().String("date", "", "查询日期（YYYYMMDD），默认今天")
	cmd.Flags().StringP("scheme", "s", "", "只查一套口径：sw、csi、csrc、gics，默认全部（A 股同时给出由申万映射的 GICS 一级）")
	return cmd
}

type showItem struct {
	Scheme     classify.Scheme      `json:"scheme"`
	Label      string               `json:"label"`
	Assignment *classify.Assignment `json:"assignment"`
	// Note 说明没有归属的原因。
	Note string `json:"note,omitempty"`
	// GICS 只在 GICS 一级这一项输出：映射来源（申万或中证）。
	GICS *classify.GICSMapping `json:"gics,omitempty"`
}

// bondMeta 是 sec industry show 查询可转债或可交换债时附带的正股和存续期信息。
type bondMeta struct {
	BondType     string `json:"bond_type,omitempty"`
	Exchangeable bool   `json:"exchangeable"`
	Private      bool   `json:"private,omitempty"`
	Status       string `json:"status"`
	ListingDate  string `json:"listing_date,omitempty"`
	DelistDate   string `json:"delist_date,omitempty"`
	ExpireDate   string `json:"expire_date,omitempty"`
	Expired      bool   `json:"expired,omitempty"`
	StockCode    string `json:"stock_code,omitempty"`
	StockExCode  string `json:"stock_ex_code,omitempty"`
	StockName    string `json:"stock_name,omitempty"`
}

type showOutput struct {
	Security string     `json:"security"`
	ExCode   string     `json:"ex_code"`
	Name     string     `json:"name"`
	Date     string     `json:"date"`
	Bond     *bondMeta  `json:"bond,omitempty"`
	Results  []showItem `json:"results"`
}

type resolvedTarget struct {
	code string
	name string
	bond *eastmoney.ConvertibleBond
	// market 是 hk 或 us 时按港股、美股查询 GICS 一级，空表示 A 股或可转债。
	market string
}

// resolveShowTarget 把代码或名称解析成 A 股股票或可转债/可交换债。
func resolveShowTarget(cmd *cobra.Command, text string) (resolvedTarget, error) {
	if classify.IsBondCode(text) {
		cbonds, err := loadCBonds(cmd)
		if err != nil {
			return resolvedTarget{}, err
		}
		bond, ok := cbonds.Find(text)
		if !ok {
			return resolvedTarget{}, fmt.Errorf("未找到可转债或可交换债: %s", text)
		}
		return resolvedTarget{code: bond.Code, name: bond.Name, bond: &bond}, nil
	}
	if code, ok := classify.NormalizeSecurity(text); ok {
		return resolvedTarget{code: code}, nil
	}
	if code, ok := classify.NormalizeHKCode(text); ok {
		return resolvedTarget{code: code, market: classify.HoldingMarketHK}, nil
	}
	secs, sinaErr := Resolve(cmd.Context(), text)
	if sinaErr == nil {
		// 新浪搜索也按拼音首字母匹配 A 股（AAPL 会搜到安培龙），代码和美股代码完全一致时优先按美股处理。
		for _, sec := range secs {
			if sec.SecurityType == types.SecurityTypeStock && types.IsMCode(sec.ExCode) && strings.EqualFold(sec.ExCode[1:], strings.TrimSpace(text)) {
				return resolvedTarget{code: sec.ExCode[1:], name: sec.Name, market: classify.HoldingMarketUS}, nil
			}
		}
		for _, sec := range secs {
			if code, ok := classify.NormalizeSecurity(sec.ExCode); ok && sec.SecurityType == types.SecurityTypeStock && !classify.IsBondCode(code) {
				return resolvedTarget{code: code, name: sec.Name}, nil
			}
		}
		// 没有 A 股时取第一个港股或美股（新浪美股代码以 $ 开头，港股以 hk 开头）。
		for _, sec := range secs {
			if sec.SecurityType != types.SecurityTypeStock {
				continue
			}
			switch {
			case types.IsHCode(sec.ExCode):
				return resolvedTarget{code: sec.ExCode[2:], name: sec.Name, market: classify.HoldingMarketHK}, nil
			case types.IsMCode(sec.ExCode):
				return resolvedTarget{code: sec.ExCode[1:], name: sec.Name, market: classify.HoldingMarketUS}, nil
			}
		}
	}
	cbonds, cbErr := loadCBonds(cmd)
	if cbErr == nil {
		if bond, ok := cbonds.Find(text); ok {
			return resolvedTarget{code: bond.Code, name: bond.Name, bond: &bond}, nil
		}
	}
	if sinaErr != nil && cbErr != nil {
		return resolvedTarget{}, fmt.Errorf("搜索证券失败: %w（同时获取可转债列表失败: %v）", sinaErr, cbErr)
	}
	if sinaErr != nil {
		return resolvedTarget{}, fmt.Errorf("搜索证券失败: %w", sinaErr)
	}
	if cbErr != nil {
		return resolvedTarget{}, fmt.Errorf("未找到 A 股 %q，且获取可转债列表失败: %w", text, cbErr)
	}
	return resolvedTarget{}, fmt.Errorf("未找到 A 股或可转债: %s", text)
}

func runShow(cmd *cobra.Command, args []string) error {
	dateText, _ := cmd.Flags().GetString("date")
	date, err := ParseDate(dateText)
	if err != nil {
		return err
	}
	schemes := classify.Schemes
	withGICS := true
	if text, _ := cmd.Flags().GetString("scheme"); text != "" {
		scheme, err := classify.ParseScheme(text)
		if err != nil {
			return err
		}
		schemes = []classify.Scheme{scheme}
		withGICS = scheme == classify.GICS
		if withGICS { // GICS 一级由申万（查不到时中证）映射
			schemes = []classify.Scheme{classify.SW2021, classify.CSI}
		}
	}
	target, err := resolveShowTarget(cmd, args[0])
	if err != nil {
		return err
	}
	if target.market != "" {
		return runForeignShow(cmd, target.market, target.code, target.name)
	}
	result := showOutput{Security: target.code, ExCode: classify.ExCode(target.code), Name: target.name, Date: date, Results: []showItem{}}
	if target.bond != nil {
		b := *target.bond
		result.ExCode = b.ExCode
		result.Bond = &bondMeta{
			BondType:     b.BondType,
			Exchangeable: b.Exchangeable,
			Private:      b.Private,
			Status:       b.StatusOn(date),
			ListingDate:  b.ListingDate,
			DelistDate:   b.DelistDate,
			ExpireDate:   b.ExpireDate,
			Expired:      b.Expired,
			StockCode:    b.StockCode,
			StockExCode:  classify.UnderlyingExCode(b),
			StockName:    b.StockName,
		}
	}

	var underlyingErr error
	if target.bond != nil {
		_, underlyingErr = classify.UnderlyingAShareCode(*target.bond)
	}

	failed := 0
	for _, scheme := range schemes {
		item := showItem{Scheme: scheme, Label: scheme.Label()}
		if underlyingErr != nil {
			item.Note = underlyingErr.Error()
			result.Results = append(result.Results, item)
			continue
		}
		d, err := loadDataset(cmd, scheme)
		if err != nil {
			item.Note = "获取行业数据失败：" + err.Error()
			failed++
			result.Results = append(result.Results, item)
			continue
		}
		var a classify.Assignment
		if target.bond != nil {
			a, err = d.LookupCBond(*target.bond, date)
		} else {
			a, err = d.Lookup(target.code, date)
		}
		switch {
		case err == nil:
			item.Assignment = &a
			if a.Legacy {
				item.Note = classify.SW2021Since + " 前的申万旧版代码"
			}
			if a.UnknownCode {
				item.Note = "代码不在行业代码表里（代码表和归属文件可能不同步），没有名称"
			}
			if result.Name == "" && target.bond == nil {
				result.Name = a.Name
			}
		case errors.Is(err, classify.ErrNotFound), errors.Is(err, classify.ErrBeforeSince),
			errors.Is(err, classify.ErrNoUnderlying), errors.Is(err, classify.ErrNonAShareUnderlying):
			item.Note = err.Error()
		default:
			return err
		}
		result.Results = append(result.Results, item)
	}
	if failed == len(schemes) {
		return errors.New(result.Results[0].Note)
	}
	if withGICS {
		item := gicsShowItem(result.Results)
		if text, _ := cmd.Flags().GetString("scheme"); text != "" {
			result.Results = nil // 只查 GICS 时不输出用来映射的申万、中证
		}
		result.Results = append(result.Results, item)
	}
	if result.Name == "" && target.bond == nil {
		if names, err := StockNames(cmd.Context()); err == nil {
			result.Name = names[target.code]
		}
	}
	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		return utils.PrintJSON(cmd.OutOrStdout(), result)
	}
	out := cmd.OutOrStdout()
	if target.bond != nil {
		b := *target.bond
		fmt.Fprintf(out, "%s %s（%s，%s）  %s\n", result.ExCode, result.Name, b.TypeLabel(), result.Bond.Status, result.Date)
		printShowBondHeader(out, b)
	} else {
		fmt.Fprintf(out, "%s %s  %s\n", result.ExCode, result.Name, result.Date)
	}
	rows := make([][]string, 0, len(result.Results))
	for _, item := range result.Results {
		if item.Assignment == nil {
			rows = append(rows, []string{item.Label, "-", "", "", item.Note})
			continue
		}
		a := item.Assignment
		if item.GICS != nil {
			rows = append(rows, []string{item.Label, item.GICS.Sector.Name, a.Code, "", item.Note})
			continue
		}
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

func printShowBondHeader(out io.Writer, b eastmoney.ConvertibleBond) {
	role := "正股"
	if b.Exchangeable {
		role = "标的股票"
	}
	parts := []string{}
	stock := classify.UnderlyingDisplay(b)
	if stock == "" {
		stock = "-（缺少正股代码）"
	}
	parts = append(parts, role+"："+stock)
	if b.ListingDate != "" {
		parts = append(parts, "上市："+b.ListingDate)
	}
	if b.DelistDate != "" {
		parts = append(parts, "退市："+b.DelistDate)
	} else if b.Expired && b.ExpireDate != "" {
		parts = append(parts, "到期："+b.ExpireDate)
	}
	fmt.Fprintln(out, strings.Join(parts, "  "))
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

// LookupCBond 在可转债与可交换债列表里查找证券，供 sec info 使用。未找到时返回 nil, nil。
func LookupCBond(ctx context.Context, query string, explicitMarketOnly bool) (*eastmoney.ConvertibleBond, error) {
	store, err := NewStore(false)
	if err != nil {
		return nil, err
	}
	store.FetchTimeout = infoFetchTimeout
	list, err := store.LoadCBonds(ctx)
	if err != nil {
		return nil, err
	}
	var (
		bond eastmoney.ConvertibleBond
		ok   bool
	)
	if explicitMarketOnly {
		bond, ok = list.FindByExCode(query)
	} else {
		bond, ok = list.Find(query)
	}
	if !ok {
		return nil, nil
	}
	return &bond, nil
}

// FetchFundHoldings 查询基金最新可用的股票持仓明细，测试时替换。
var FetchFundHoldings = eastmoney.GetFundHoldings

// ClassifyETF 为场内 ETF 打上类型标签并计算 A 股股票型 ETF 的行业暴露，供 sec info 使用。
// 非 ETF 返回 nil。持仓与申万行业并行拉取并受 infoFetchTimeout 限制，失败时自动退回跟踪指数推断。
func ClassifyETF(ctx context.Context, in classify.ETFInput) *classify.ETFClassification {
	if !classify.IsETF(in) {
		return nil
	}
	cat, _ := classify.ClassifyETFCategory(in)
	if cat == classify.ETFCategoryCrossBorder {
		return classifyCrossBorderETF(ctx, in)
	}
	if !cat.NeedsAShareExposure() {
		return classify.ClassifyETF(in, nil, nil, nil, nil)
	}

	var (
		wg          sync.WaitGroup
		report      *eastmoney.FundHoldingsReport
		holdingsErr error
		sw          *classify.Dataset
		swErr       error
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		fetchCtx, cancel := context.WithTimeout(ctx, infoFetchTimeout)
		defer cancel()
		report, holdingsErr = FetchFundHoldings(fetchCtx, in.Code)
		if holdingsErr != nil {
			slog.DebugContext(ctx, "查询 ETF 持仓明细失败", "code", in.Code, "error", holdingsErr)
		}
	}()
	go func() {
		defer wg.Done()
		store, err := NewStore(false)
		if err != nil {
			swErr = err
			return
		}
		store.FetchTimeout = infoFetchTimeout
		sw, swErr = store.Load(ctx, classify.SW2021)
		if swErr != nil {
			slog.DebugContext(ctx, "查询申万行业数据失败", "code", in.Code, "error", swErr)
		}
	}()
	wg.Wait()
	return classify.ClassifyETF(in, report, sw, holdingsErr, swErr)
}

// CBondSWAssignment 返回可转债/可交换债对应正股今天的申万 2021 行业，供 sec info 使用。
func CBondSWAssignment(ctx context.Context, bond eastmoney.ConvertibleBond) (*classify.Assignment, error) {
	if _, err := classify.UnderlyingAShareCode(bond); err != nil {
		return nil, err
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
	a, err := d.LookupCBond(bond, utils.ShanghaiToday().Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	return &a, nil
}
