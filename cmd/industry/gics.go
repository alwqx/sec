package industry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/alwqx/sec/classify"
	"github.com/alwqx/sec/cmd/internal/termtable"
	"github.com/alwqx/sec/config"
	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/edgar"
	"github.com/alwqx/sec/utils"
	"github.com/spf13/cobra"
)

// usLookupBudget 是跨境 ETF 逐只查询美股 SIC 的最长时间。SEC 限制每秒 10 个请求，标普 500 第一次全部查完约 1 分钟；
// 超时后按已查到的持仓计算并说明覆盖比例，查到的结果会缓存，下次直接用。
var usLookupBudget = 30 * time.Second

// NewUSFetcher 返回按股票代码查询 SEC EDGAR SIC 的函数，测试时替换。
var NewUSFetcher = func(ctx context.Context) classify.USFetcher {
	cfg, err := config.Load(ctx)
	if err != nil {
		slog.DebugContext(ctx, "读取配置失败，使用默认 SEC 联系邮箱", "error", err)
		cfg = config.Default()
	}
	client := &edgar.Client{Email: cfg.SECEmail}
	return func(ctx context.Context, ticker string) (classify.USCompany, error) {
		company, err := client.Lookup(ctx, ticker)
		if errors.Is(err, edgar.ErrNotFound) {
			return classify.USCompany{}, fmt.Errorf("%w：%s", classify.ErrUSNotFound, ticker)
		}
		if err != nil {
			return classify.USCompany{}, err
		}
		profile, err := client.Profile(ctx, company.CIK)
		if err != nil {
			return classify.USCompany{}, err
		}
		return classify.USCompany{Ticker: ticker, CIK: company.CIK, Name: profile.Name, SIC: profile.SIC, SICDescription: profile.Industry}, nil
	}
}

// newGICSStore 返回带美股 SIC 查询的 Store。
func newGICSStore(ctx context.Context, refresh bool) (*classify.Store, error) {
	store, err := NewStore(refresh)
	if err != nil {
		return nil, err
	}
	store.FetchUS = NewUSFetcher(ctx)
	return store, nil
}

/* ----------------------------- sec info ----------------------------- */

// USGICS 返回美股 SIC 对应的 GICS 一级，供 sec info 使用。SIC 为空或无法映射时返回 nil 和原因。
func USGICS(sic, description string) (*classify.GICSMapping, string) {
	if strings.TrimSpace(sic) == "" {
		return nil, "SEC 没有这家公司的 SIC 代码"
	}
	m, err := classify.SICMapping(sic, description)
	if err != nil {
		return nil, err.Error()
	}
	return &m, ""
}

// GICSText 把映射结果写成“45 信息技术（由 SIC 3571 映射）”。
func GICSText(m *classify.GICSMapping) string {
	if m == nil {
		return ""
	}
	return fmt.Sprintf("%s %s（%s）", m.Sector.Code, m.Sector.Name, GICSSourceText(m))
}

// GICSSourceText 写明映射来源，如“由申万 电子映射”。
func GICSSourceText(m *classify.GICSMapping) string {
	from := ""
	switch m.From {
	case classify.SIC:
		from = "SIC " + m.SourceCode
	case classify.SW2021:
		from = "申万 " + m.SourceName
	case classify.CSI:
		from = "中证一级 " + m.SourceName
	case classify.HK:
		from = "东财港股行业 " + m.SourceName
	}
	return "由" + from + " 映射"
}

/* ----------------------------- 跨境 ETF ----------------------------- */

// classifyCrossBorderETF 按持仓计算跨境 ETF 的 GICS 一级暴露：A 股持仓用申万、港股用东方财富所属行业、美股用 SEC SIC。
func classifyCrossBorderETF(ctx context.Context, in classify.ETFInput) *classify.ETFClassification {
	fetchCtx, cancel := context.WithTimeout(ctx, infoFetchTimeout)
	report, holdingsErr := FetchFundHoldings(fetchCtx, in.Code)
	cancel()
	if holdingsErr != nil {
		slog.DebugContext(ctx, "查询 ETF 持仓明细失败", "code", in.Code, "error", holdingsErr)
	}
	if holdingsErr != nil || report == nil || len(report.Holdings) == 0 {
		return classify.ClassifyCrossBorderETF(in, report, holdingsErr, classify.GICSHoldingSources{}, "")
	}
	src, note := loadGICSSources(ctx, report)
	return classify.ClassifyCrossBorderETF(in, report, nil, src, note)
}

// loadGICSSources 按持仓涉及的市场加载行业数据：三个市场并行，美股按权重从大到小逐只查询 SIC，受 usLookupBudget 限制。
func loadGICSSources(ctx context.Context, report *eastmoney.FundHoldingsReport) (classify.GICSHoldingSources, string) {
	src := classify.GICSHoldingSources{Date: report.ReportDate}
	usTickers := classify.CrossBorderHoldingCodes(report, classify.HoldingMarketUS)
	hkCodes := classify.CrossBorderHoldingCodes(report, classify.HoldingMarketHK)
	aCodes := classify.CrossBorderHoldingCodes(report, classify.HoldingMarketA)

	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		notes []string
	)
	addNote := func(text string) {
		mu.Lock()
		notes = append(notes, text)
		mu.Unlock()
	}
	newStore := func() (*classify.Store, error) {
		store, err := newGICSStore(ctx, false)
		if err != nil {
			return nil, err
		}
		store.FetchTimeout = infoFetchTimeout
		return store, nil
	}
	if len(aCodes) > 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			store, err := newStore()
			if err == nil {
				src.SW, err = store.Load(ctx, classify.SW2021)
			}
			if err != nil {
				addNote("申万行业数据不可用，A 股持仓未匹配")
			}
		}()
	}
	if len(hkCodes) > 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			store, err := newStore()
			if err == nil {
				src.HK, err = store.LoadHK(ctx)
			}
			if err != nil {
				addNote("港股所属行业获取失败，港股持仓未匹配")
			}
		}()
	}
	if len(usTickers) > 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			store, err := newStore()
			if err != nil {
				addNote("美股 SIC 缓存不可用：" + err.Error())
				return
			}
			lookupCtx, cancel := context.WithTimeout(ctx, usLookupBudget)
			defer cancel()
			result, err := store.LookupUSSIC(lookupCtx, usTickers, false)
			if err != nil {
				addNote("美股 SIC 查询失败：" + err.Error())
				return
			}
			src.US = result.Companies
			// 写明未覆盖的净值占比：按权重从大到小查询，跳过的是尾部持仓，归一化后头部板块占比会偏高。
			if n := len(result.Skipped); n > 0 {
				addNote(fmt.Sprintf("%d 只美股持仓（占净值 %.2f%%）在 %s 内没来得及查询 SIC，暴露按已查到的持仓归一化，头部板块可能偏高；已查到的已缓存，再次查询会补全",
					n, holdingsWeight(report, result.Skipped), usLookupBudget))
			}
			if n := len(result.Errors); n > 0 {
				failed := make([]string, 0, n)
				for ticker := range result.Errors {
					failed = append(failed, ticker)
				}
				addNote(fmt.Sprintf("%d 只美股持仓（占净值 %.2f%%）在 SEC EDGAR 查不到 SIC", n, holdingsWeight(report, failed)))
			}
		}()
	}
	wg.Wait()
	sort.Strings(notes)
	return src, strings.Join(notes, "；")
}

// holdingsWeight 返回持仓里这些代码占净值的比例之和（%）。
func holdingsWeight(report *eastmoney.FundHoldingsReport, codes []string) float64 {
	set := make(map[string]bool, len(codes))
	for _, c := range codes {
		set[strings.ToUpper(strings.TrimSpace(c))] = true
	}
	total := 0.0
	for _, h := range report.Holdings {
		if h.Weight > 0 && set[strings.ToUpper(strings.TrimSpace(h.Code))] {
			total += h.Weight
		}
	}
	return total
}

/* ----------------------------- industry show（港股、美股） ----------------------------- */

// foreignShowOutput 是港股、美股的 sec industry show 输出。
type foreignShowOutput struct {
	Market   string `json:"market"` // hk 或 us
	Security string `json:"security"`
	ExCode   string `json:"ex_code"`
	Name     string `json:"name,omitempty"`
	// SIC、SICDescription 只有美股有。
	SIC            string `json:"sic,omitempty"`
	SICDescription string `json:"sic_description,omitempty"`
	// Industry 是港股的东方财富所属行业。
	Industry string                `json:"industry,omitempty"`
	GICS     *classify.GICSMapping `json:"gics"`
	Note     string                `json:"note,omitempty"`
}

func runForeignShow(cmd *cobra.Command, market, code, name string) error {
	refresh, _ := cmd.Flags().GetBool("refresh")
	store, err := newGICSStore(cmd.Context(), refresh)
	if err != nil {
		return err
	}
	result := foreignShowOutput{Market: market, Name: name}
	switch market {
	case classify.HoldingMarketHK:
		hkCode, _ := classify.NormalizeHKCode(code)
		result.Security, result.ExCode = hkCode, "HK"+hkCode
		list, err := store.LoadHK(cmd.Context())
		if err != nil {
			return fmt.Errorf("获取港股所属行业失败: %w", err)
		}
		item, ok := list.Lookup(hkCode)
		if !ok {
			return fmt.Errorf("东方财富港股资料里没有 %s 的所属行业（可能已退市，或是基金、权证）", result.ExCode)
		}
		if result.Name == "" {
			result.Name = item.Name
		}
		result.Industry = item.Industry
		if m, ok := classify.HKToGICS(item.Industry); ok {
			result.GICS = &m
		} else {
			result.Note = fmt.Sprintf("所属行业 %q 不在映射表里", item.Industry)
		}
	case classify.HoldingMarketUS:
		ticker := edgar.NormalizeTicker(code)
		result.Security, result.ExCode = ticker, ticker
		lookup, err := store.LookupUSSIC(cmd.Context(), []string{ticker}, false)
		if err != nil {
			return err
		}
		company, ok := lookup.Companies[ticker]
		if !ok {
			if err := lookup.Errors[ticker]; err != nil {
				return fmt.Errorf("查询 %s 的 SIC 失败: %w", ticker, err)
			}
			return fmt.Errorf("查询 %s 的 SIC 失败", ticker)
		}
		if result.Name == "" {
			result.Name = company.Name
		}
		result.SIC, result.SICDescription = company.SIC, company.SICDescription
		result.GICS, result.Note = USGICS(company.SIC, company.SICDescription)
	}
	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		return utils.PrintJSON(cmd.OutOrStdout(), result)
	}
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "%s %s\n", result.ExCode, result.Name)
	rows := [][]string{}
	if market == classify.HoldingMarketUS {
		rows = append(rows, []string{"SIC", strings.TrimSpace(result.SIC + " " + result.SICDescription)})
	} else {
		rows = append(rows, []string{"东财港股行业", result.Industry})
	}
	gics := "-"
	if result.GICS != nil {
		gics = result.GICS.Sector.Code + " " + result.GICS.Sector.Name + "（" + result.GICS.Sector.EnName + "）"
	}
	rows = append(rows, []string{"GICS一级", gics})
	if result.Note != "" {
		rows = append(rows, []string{"说明", result.Note})
	}
	table := termtable.New(out, []string{"口径", "行业"}, termtable.LeftHeader, termtable.Compact, termtable.NoWrap)
	table.AppendBulk(rows)
	table.Render()
	fmt.Fprintln(out, "GICS 一级由本项目维护的静态映射表换算，是近似归类，不是 MSCI/标普的官方归属。")
	return nil
}

// gicsShowItem 返回 A 股的 GICS 一级（由申万映射，申万查不到时用中证）。
func gicsShowItem(results []showItem) showItem {
	item := showItem{Scheme: classify.GICS, Label: "GICS一级"}
	for _, want := range []classify.Scheme{classify.SW2021, classify.CSI} {
		for _, r := range results {
			if r.Scheme != want || r.Assignment == nil {
				continue
			}
			if m, ok := classify.AssignmentToGICS(*r.Assignment); ok {
				item.Assignment = &classify.Assignment{Scheme: classify.GICS, Security: r.Assignment.Security, ExCode: r.Assignment.ExCode,
					Name: r.Assignment.Name, Date: r.Assignment.Date, Code: m.Sector.Code, Levels: []classify.Industry{m.Sector.Industry()}}
				item.Note = GICSSourceText(&m)
				item.GICS = &m
				return item
			}
		}
	}
	item.Note = "申万、中证都没有可映射的归属"
	return item
}

/* ----------------------------- industry list / members -s gics ----------------------------- */

func printGICSList(cmd *cobra.Command) error {
	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		return utils.PrintJSON(cmd.OutOrStdout(), struct {
			Scheme  classify.Scheme       `json:"scheme"`
			Results []classify.GICSSector `json:"results"`
		}{classify.GICS, classify.GICSSectors})
	}
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "GICS 一级板块 共 %d 个（A 股由申万/中证、港股由东财所属行业、美股由 SIC 映射）\n", len(classify.GICSSectors))
	rows := make([][]string, 0, len(classify.GICSSectors))
	for _, s := range classify.GICSSectors {
		rows = append(rows, []string{s.Code, s.Name, s.EnName})
	}
	table := termtable.New(out, []string{"代码", "名称", "英文名称"}, termtable.LeftHeader, termtable.Compact)
	table.AppendBulk(rows)
	table.Render()
	return nil
}

// gicsMember 是 GICS 一级板块的一个成分（A 股、港股或美股）。
type gicsMember struct {
	Market     string `json:"market"` // a、hk、us
	Security   string `json:"security"`
	ExCode     string `json:"ex_code"`
	Name       string `json:"name,omitempty"`
	SourceCode string `json:"source_code,omitempty"`
	// Source 是映射来源的行业：A 股是申万/中证行业，港股是东财所属行业，美股是 SIC 说明。
	Source string `json:"source"`
}

type gicsMembersOutput struct {
	Scheme  classify.Scheme     `json:"scheme"`
	Sector  classify.GICSSector `json:"sector"`
	Date    string              `json:"date"`
	Markets []string            `json:"markets"`
	Counts  map[string]int      `json:"counts"`
	Notes   []string            `json:"notes,omitempty"`
	Results []gicsMember        `json:"results"`
}

var marketLabels = map[string]string{classify.HoldingMarketA: "A股", classify.HoldingMarketHK: "港股", classify.HoldingMarketUS: "美股"}

func parseMarkets(text string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for _, part := range strings.Split(text, ",") {
		m := strings.ToLower(strings.TrimSpace(part))
		if m == "" {
			continue
		}
		if _, ok := marketLabels[m]; !ok {
			return nil, fmt.Errorf("--market 只支持 a、hk、us，收到 %q", part)
		}
		if !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("--market 不能为空")
	}
	return out, nil
}

// runGICSMembers 按 GICS 一级板块一起列出 A 股、港股和美股。
//
//   - A 股：申万（或 --a-scheme csi 的中证）在查询日的归属映射到 GICS，退市处理和 sec industry members 的申万一致（查询今天时用中证快照排除）；
//   - 港股：东方财富所属行业的当前快照，没有历史；
//   - 美股：本地 SIC 缓存（查过的美股、跨境 ETF 持仓）加上 --us 指定的代码。EDGAR 不能按 SIC 批量列出公司，所以不是全部美股。
func runGICSMembers(cmd *cobra.Command, query string) error {
	sector, err := classify.FindGICSSector(query)
	if err != nil {
		return err
	}
	dateText, _ := cmd.Flags().GetString("date")
	date, err := classify.ParseDate(dateText)
	if err != nil {
		return err
	}
	marketText, _ := cmd.Flags().GetString("market")
	markets, err := parseMarkets(marketText)
	if err != nil {
		return err
	}
	aSchemeText, _ := cmd.Flags().GetString("a-scheme")
	aScheme, err := classify.ParseScheme(aSchemeText)
	if err != nil || (aScheme != classify.SW2021 && aScheme != classify.CSI) {
		return fmt.Errorf("--a-scheme 只支持 sw、csi")
	}
	usExtra, _ := cmd.Flags().GetStringSlice("us")
	today := utils.ShanghaiToday().Format(time.DateOnly)

	result := gicsMembersOutput{Scheme: classify.GICS, Sector: sector, Date: date, Markets: markets, Counts: map[string]int{}, Results: []gicsMember{}}
	refresh, _ := cmd.Flags().GetBool("refresh")
	for _, market := range markets {
		switch market {
		case classify.HoldingMarketA:
			rows, note, err := gicsAShareMembers(cmd, aScheme, sector, date)
			if err != nil {
				return err
			}
			if note != "" {
				result.Notes = append(result.Notes, note)
			}
			result.Results = append(result.Results, rows...)
			result.Counts[market] = len(rows)
		case classify.HoldingMarketHK:
			if date != today {
				result.Notes = append(result.Notes, "港股所属行业只有当前快照，没有历史，按最新归属列出")
			}
			store, err := loadStore(cmd)
			if err != nil {
				return err
			}
			list, err := store.LoadHK(cmd.Context())
			if err != nil {
				result.Notes = append(result.Notes, "港股所属行业获取失败："+err.Error())
				continue
			}
			rows := []gicsMember{}
			for code, item := range list.Items {
				if m, ok := classify.HKToGICS(item.Industry); ok && m.Sector == sector {
					rows = append(rows, gicsMember{Market: market, Security: code, ExCode: "HK" + code, Name: item.Name, Source: item.Industry})
				}
			}
			result.Results = append(result.Results, rows...)
			result.Counts[market] = len(rows)
		case classify.HoldingMarketUS:
			if date != today {
				result.Notes = append(result.Notes, "美股 SIC 没有历史，按最新归属列出")
			}
			store, err := newGICSStore(cmd.Context(), refresh)
			if err != nil {
				return err
			}
			cache, err := store.ReadUSSIC()
			if err != nil {
				return err
			}
			tickers := cache.SortedTickers()
			for _, t := range usExtra {
				tickers = append(tickers, edgar.NormalizeTicker(t))
			}
			// 不刷新时缓存里的直接用（过期的也用），只查 --us 新增的，避免一次重查几百只。
			lookup, err := store.LookupUSSIC(cmd.Context(), tickers, !refresh)
			if err != nil {
				return err
			}
			failed := make([]string, 0, len(lookup.Errors))
			for ticker := range lookup.Errors {
				failed = append(failed, ticker)
			}
			sort.Strings(failed)
			for _, ticker := range failed {
				result.Notes = append(result.Notes, fmt.Sprintf("美股 %s 查询 SIC 失败：%v", ticker, lookup.Errors[ticker]))
			}
			rows := []gicsMember{}
			for ticker, company := range lookup.Companies {
				if s, err := classify.SICToGICS(company.SIC); err == nil && s == sector {
					rows = append(rows, gicsMember{Market: market, Security: ticker, ExCode: ticker, Name: company.Name, SourceCode: company.SIC, Source: company.SICDescription})
				}
			}
			result.Results = append(result.Results, rows...)
			result.Counts[market] = len(rows)
			if len(lookup.Companies) == 0 {
				result.Notes = append(result.Notes, "本地还没有美股 SIC 缓存，没有列出美股：用 --us AAPL,MSFT 指定代码，或先 sec industry show <美股代码>、sec info <跨境 ETF> 积累缓存")
			} else {
				result.Notes = append(result.Notes, fmt.Sprintf("美股范围是本地 SIC 缓存里的 %d 只（查过的美股和跨境 ETF 持仓，--us 可追加），不是全部美股", len(lookup.Companies)))
			}
		}
	}
	marketOrder := map[string]int{classify.HoldingMarketA: 0, classify.HoldingMarketHK: 1, classify.HoldingMarketUS: 2}
	sort.SliceStable(result.Results, func(i, j int) bool {
		a, b := result.Results[i], result.Results[j]
		if a.Market != b.Market {
			return marketOrder[a.Market] < marketOrder[b.Market]
		}
		return a.Security < b.Security
	})
	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		return utils.PrintJSON(cmd.OutOrStdout(), result)
	}
	printGICSMembers(cmd.OutOrStdout(), result)
	return nil
}

// gicsAShareMembers 返回 A 股里映射到 sector 的股票：遍历申万（或中证）全部一级行业，映射到 sector 的取成分股。
// 申万按二级、三级例外映射，所以逐只按完整行业链判断。
func gicsAShareMembers(cmd *cobra.Command, scheme classify.Scheme, sector classify.GICSSector, date string) ([]gicsMember, string, error) {
	d, err := loadDataset(cmd, scheme)
	if err != nil {
		return nil, "", err
	}
	rows := []gicsMember{}
	note := ""
	var listed map[string]bool
	var csi *classify.Dataset
	names := d.Names
	if scheme == classify.SW2021 {
		csi, err = loadDataset(cmd, classify.CSI)
		if err == nil && csi != nil {
			names = csi.Names
			if date == utils.ShanghaiToday().Format(time.DateOnly) {
				listed = currentSecurities(csi)
				note = fmt.Sprintf("A 股用 %s 的中证证券列表排除已不在市的股票", csi.DataDate)
			}
		}
	}
	for _, l1 := range d.Level(1) {
		members, err := d.Members(l1.Code, date)
		if err != nil {
			return nil, "", err
		}
		for _, m := range members {
			m2, ok := classify.AssignmentToGICS(classify.Assignment{Scheme: scheme, Levels: d.Path(m.Code)})
			if !ok || m2.Sector != sector {
				continue
			}
			if listed != nil && d.FirstSeen(m.Security) < csi.DataDate && !listed[m.Security] {
				continue
			}
			rows = append(rows, gicsMember{Market: classify.HoldingMarketA, Security: m.Security, ExCode: m.ExCode, Name: names[m.Security],
				SourceCode: m.Code, Source: scheme.Label() + " " + pathText(d.Path(m.Code))})
		}
	}
	return rows, note, nil
}

func printGICSMembers(out io.Writer, r gicsMembersOutput) {
	counts := make([]string, 0, len(r.Markets))
	for _, m := range r.Markets {
		counts = append(counts, fmt.Sprintf("%s %d 只", marketLabels[m], r.Counts[m]))
	}
	fmt.Fprintf(out, "GICS 一级 %s %s（%s）%s 成分 %d 只（%s）\n", r.Sector.Code, r.Sector.Name, r.Sector.EnName, r.Date, len(r.Results), strings.Join(counts, "，"))
	for _, note := range r.Notes {
		fmt.Fprintln(out, note)
	}
	rows := make([][]string, 0, len(r.Results))
	for _, m := range r.Results {
		rows = append(rows, []string{m.ExCode, m.Name, marketLabels[m.Market], m.Source})
	}
	table := termtable.New(out, []string{"代码", "名称", "市场", "映射来源"}, termtable.LeftHeader, termtable.Compact)
	table.AppendBulk(rows)
	table.Render()
}
