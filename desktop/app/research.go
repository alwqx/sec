package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/alwqx/sec/provider/cninfo"
	"github.com/alwqx/sec/provider/eastmoney"
	quotehistory "github.com/alwqx/sec/provider/history"
	"github.com/alwqx/sec/provider/sina"
)

func requestPage(w http.ResponseWriter, r *http.Request) int {
	page, ok := pageParam(r)
	if !ok {
		writeError(w, http.StatusBadRequest, pageError)
		return 0
	}
	return page
}

// pageError 是页码无效时的提示。
const pageError = "页码必须在 1 到 10000 之间"

// pageParam 读取页码参数，不写响应：留空是第 1 页，无效时 ok 为 false。
func pageParam(r *http.Request) (int, bool) {
	value := r.URL.Query().Get("page")
	if value == "" {
		return 1, true
	}
	page, err := strconv.Atoi(value)
	if err != nil || page < 1 || page > 10000 {
		return 0, false
	}
	return page, true
}

func (s *desktopServer) handleIPO(w http.ResponseWriter, r *http.Request) {
	page := requestPage(w, r)
	if page == 0 {
		return
	}
	since, until := r.URL.Query().Get("since"), r.URL.Query().Get("until")
	if err := eastmoney.ValidateIPODates(since, until); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	var items []*eastmoney.IListing
	var total int
	var err error
	if since == "" && until == "" {
		items, total, err = eastmoney.ListIPO(ctx, &eastmoney.IPOListReq{PageNum: page, PageSize: 30})
	} else {
		items, total, err = eastmoney.ListIPOFiltered(ctx, since, until, page, 30)
	}
	if err != nil {
		slog.ErrorContext(ctx, "查询 IPO 失败", "error", err)
		writeError(w, http.StatusBadGateway, "新股列表获取失败，请稍后重试")
		return
	}
	if items == nil {
		items = []*eastmoney.IListing{}
	}
	writeJSON(w, map[string]any{"results": items, "total": total, "has_more": page*30 < total})
}

var titleTags = regexp.MustCompile(`<[^>]*>`)

// announcementItem 转为页面使用的公告字段，标题和名称去掉高亮标签。
// summarizable 表示链接是巨潮 PDF 原文，页面据此决定能否摘要，不在前端重复校验规则；
// annual_year > 0 表示该条为沪深北 A 股年度报告全文 PDF，前端可展示管理层讨论摘要与经营计划兑现对照。
func announcementItem(a *cninfo.Announcement) map[string]any {
	link := cninfo.AnnouncementURL(a)
	_, err := cninfo.DocumentURL(link)
	summarizable := err == nil
	item := map[string]any{
		"id": a.ID, "title": cninfo.CleanTitle(a.Title),
		"date": a.DateText(), "code": a.SecCode, "name": cninfo.CleanTitle(a.SecName), "url": link,
		"summarizable": summarizable,
	}
	if summarizable && !cninfo.IsHKCode(a.SecCode) {
		if year, ok := cninfo.AnnualReportYear(a.Title); ok {
			item["annual_year"] = year
		}
	}
	return item
}

const announcementPageSize = 30

// handleInsiderAnnouncements 返回当前证券的增减持公告。两个关键字的结果合并后排序，再在这里分页。
func (s *desktopServer) handleInsiderAnnouncements(w http.ResponseWriter, r *http.Request, page int) {
	// 两个关键字可能各翻 10 页，比普通公告查询需要更长时间。
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	code := companyCode(w, r)
	if code == "" {
		return
	}
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	if len(key) > 200 {
		writeError(w, http.StatusBadRequest, "公告关键字过长")
		return
	}
	org, _, err := cninfo.LookupOrgID(ctx, code)
	if err != nil {
		writeLookupOrgIDError(w, err)
		return
	}
	items, truncated, err := cninfo.QueryInsiderAnnouncements(ctx, code+","+org)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		slog.ErrorContext(ctx, "查询增减持公告失败", "code", code, "error", err)
		writeError(w, http.StatusBadGateway, "公告获取失败，请稍后重试")
		return
	}
	// 不区分大小写，空格分隔的词都要命中。
	terms := strings.Fields(strings.ToLower(key))
	matched := make([]*cninfo.Announcement, 0, len(items))
	for _, item := range items {
		title := strings.ToLower(cninfo.CleanTitle(item.Title))
		if !slices.ContainsFunc(terms, func(term string) bool { return !strings.Contains(title, term) }) {
			matched = append(matched, item)
		}
	}
	begin := min((page-1)*announcementPageSize, len(matched))
	end := min(begin+announcementPageSize, len(matched))
	results := make([]map[string]any, 0, end-begin)
	for _, item := range matched[begin:end] {
		results = append(results, announcementItem(item))
	}
	writeJSON(w, map[string]any{"results": results, "total": len(matched), "has_more": end < len(matched), "truncated": truncated})
}

// handleIPOAnnouncements 按公告日期查询 IPO 相关公告。公告日期不是申购日或上市日。
func (s *desktopServer) handleIPOAnnouncements(w http.ResponseWriter, r *http.Request) {
	page := requestPage(w, r)
	if page == 0 {
		return
	}
	since, until := r.URL.Query().Get("since"), r.URL.Query().Get("until")
	if err := eastmoney.ValidateIPODates(since, until); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// CNINFO 只有起止日期都提供时才按日期筛选，这里补齐另一端。
	if since != "" && until == "" {
		until = time.Now().In(cninfo.Beijing).Format("2006-01-02")
	}
	if until != "" && since == "" {
		since = "1990-01-01"
	}
	// 补齐后范围可能颠倒，例如开始日期晚于今天。
	if err := eastmoney.ValidateIPODates(since, until); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	response, err := cninfo.QueryAnnouncements(ctx, &cninfo.QueryRequest{Category: cninfo.CategoryIPO, PageNum: page, PageSize: announcementPageSize, StartDate: since, EndDate: until})
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		slog.ErrorContext(ctx, "查询 IPO 公告失败", "error", err)
		writeError(w, http.StatusBadGateway, "公告获取失败，请稍后重试")
		return
	}
	if response == nil {
		writeError(w, http.StatusBadGateway, "公告数据暂时不可用")
		return
	}
	results := make([]map[string]any, 0, len(response.Data))
	for _, a := range response.Data {
		if a != nil && a.ExistFlag == 0 && a.InvalidationFlag == 0 {
			results = append(results, announcementItem(a))
		}
	}
	writeJSON(w, map[string]any{"results": results, "total": response.Total, "has_more": response.HasMore || page < response.TotalPages})
}

func (s *desktopServer) handleAnnouncements(w http.ResponseWriter, r *http.Request) {
	page := requestPage(w, r)
	if page == 0 {
		return
	}
	// 港股公告没有类别字段，巨潮的类别代码和增减持关键字筛选都只适用于 A 股，只支持标题关键字。
	hk := hkCode.MatchString(strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("code"))))
	if hk && r.URL.Query().Get("type") != "" {
		writeError(w, http.StatusBadRequest, "港股公告不支持按类别筛选，可以搜索公告标题")
		return
	}
	if r.URL.Query().Get("type") == "insider" {
		s.handleInsiderAnnouncements(w, r, page)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	categories := map[string]string{"": "", "annual": cninfo.CategoryAnnual, "halfyear": cninfo.CategoryHalfYear, "q1": cninfo.CategoryQ1, "q3": cninfo.CategoryQ3}
	category, ok := categories[r.URL.Query().Get("type")]
	if !ok {
		writeError(w, http.StatusBadRequest, "公告类别必须为 annual、halfyear、q1 或 q3，留空查询全部")
		return
	}
	req := &cninfo.QueryRequest{PageNum: page, PageSize: 30, Category: category}
	if strings.TrimSpace(r.URL.Query().Get("code")) != "" {
		var code string
		if hk {
			code = strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("code")))[2:]
		} else if code = companyCode(w, r); code == "" {
			return
		}
		org, _, err := cninfo.LookupOrgID(ctx, code)
		if err != nil {
			writeLookupOrgIDError(w, err)
			return
		}
		req.StockCode = code + "," + org
	}
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	if len(key) > 200 {
		writeError(w, http.StatusBadRequest, "公告关键字过长")
		return
	}
	req.SearchKey = key
	response, err := cninfo.QueryAnnouncements(ctx, req)
	if err != nil {
		slog.ErrorContext(ctx, "查询公告失败", "error", err)
		writeError(w, http.StatusBadGateway, "公告获取失败，请稍后重试")
		return
	}
	results := make([]map[string]any, 0)
	if response == nil {
		writeError(w, http.StatusBadGateway, "公告数据暂时不可用")
		return
	}
	for _, a := range response.Data {
		if a == nil || a.ExistFlag != 0 || a.InvalidationFlag != 0 {
			continue
		}
		results = append(results, announcementItem(a))
	}
	writeJSON(w, map[string]any{"results": results, "total": response.Total, "has_more": response.HasMore || page < response.TotalPages})
}

func (s *desktopServer) handleFinancials(w http.ResponseWriter, r *http.Request) {
	code := companyCode(w, r)
	if code == "" {
		return
	}
	report := r.URL.Query().Get("report")
	if report == "" {
		report = "balance"
	}
	reportType, ok := eastmoney.ReportFromString(report)
	if !ok {
		writeError(w, http.StatusBadRequest, "不支持的财报类型")
		return
	}
	period := r.URL.Query().Get("period")
	periodCode := eastmoney.PeriodFromString(period)
	if period != "" && periodCode == "" {
		writeError(w, http.StatusBadRequest, "不支持的报告期")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	items, err := eastmoney.GetFinancialReport(ctx, &eastmoney.GetFinancialReportReq{Code: code, ReportType: reportType, Period: periodCode})
	if err != nil {
		slog.ErrorContext(ctx, "查询财报失败", "error", err)
		writeError(w, http.StatusBadGateway, "财报获取失败，请稍后重试")
		return
	}
	columns := make([]map[string]string, 0)
	for _, f := range eastmoney.KeyFields(reportType) {
		if f.API != "REPORT_DATE" {
			columns = append(columns, map[string]string{"key": f.API, "label": f.CN})
		}
	}
	results := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if item == nil {
			continue
		}
		results = append(results, map[string]any{"date": strings.Split(item.ReportDate, " ")[0], "fields": item.Fields})
	}
	writeJSON(w, map[string]any{"columns": columns, "results": results})
}

// historyQuery 是走势和技术分析共用的证券、日期和复权参数。
type historyQuery struct {
	symbol     string
	market     int
	begin, end time.Time
	fqt        eastmoney.FuQuanType
	freq       eastmoney.Freq
}

// cnHistoryCodeRE 匹配带交易所前缀的沪深代码，如 SH600519。
var cnHistoryCodeRE = regexp.MustCompile(`^(SH|SZ)[0-9]{6}$`)

func parseHistoryQuery(w http.ResponseWriter, r *http.Request) (historyQuery, bool) {
	code := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("code")))
	market := -1
	var symbol string
	if cnHistoryCodeRE.MatchString(code) {
		symbol = code[2:]
		market = 0
		if strings.HasPrefix(code, "SH") {
			market = 1
		}
	} else if hkCode.MatchString(code) {
		symbol = code[2:]
		market = 116
	} else if usTicker.MatchString(code) {
		// 美股先按纳斯达克查，纽交所的股票由 history 包换市场代码重试。
		symbol = strings.ToLower(code[1:])
		market = int(eastmoney.MarketTypeNasdaq)
	}
	if market < 0 {
		writeError(w, http.StatusBadRequest, "走势图暂支持沪深证券、港股和美股")
		return historyQuery{}, false
	}
	now := time.Now().In(time.FixedZone("CST", 8*3600))
	query := r.URL.Query()
	end := query.Get("end")
	if end == "" {
		end = now.Format("2006-01-02")
	}
	endTime, err := time.Parse("2006-01-02", end)
	if err != nil {
		writeError(w, 400, "结束日期格式无效，请使用 YYYY-MM-DD")
		return historyQuery{}, false
	}
	begin := query.Get("begin")
	if begin == "" {
		begin = endTime.AddDate(0, -3, 0).Format("2006-01-02")
	}
	beginTime, err := time.Parse("2006-01-02", begin)
	if err != nil {
		writeError(w, 400, "开始日期格式无效，请使用 YYYY-MM-DD")
		return historyQuery{}, false
	}
	freq, err := eastmoney.ParseFreq(query.Get("freq"))
	if err != nil {
		writeError(w, 400, err.Error())
		return historyQuery{}, false
	}
	// 周期越长，单次能看的年数越多，K 线根数大致不变。
	maxYears := map[eastmoney.Freq]int{eastmoney.FreqDay: 5, eastmoney.FreqWeek: 20, eastmoney.FreqMonth: 40}[freq]
	if beginTime.After(endTime) || beginTime.Year() < 1990 || end > now.Format("2006-01-02") || endTime.After(beginTime.AddDate(maxYears, 0, 0)) {
		writeError(w, 400, fmt.Sprintf("日期范围须在 1990 年至今日之间，开始不晚于结束，%s线单次最多 %d 年", freq.Label(), maxYears))
		return historyQuery{}, false
	}
	fq := query.Get("fq")
	fqt := eastmoney.QuoteFQTDefault
	switch fq {
	case "", "bfq":
	case "qfq":
		fqt = eastmoney.QuoteFQTFront
	case "ratio":
		fqt = eastmoney.QuoteFQTRatio
	case "hfq":
		fqt = eastmoney.QuoteFQTPost
	default:
		writeError(w, 400, "复权方式必须为 bfq、ratio、qfq 或 hfq")
		return historyQuery{}, false
	}
	return historyQuery{symbol, market, beginTime, endTime, fqt, freq}, true
}

// historyError 把历史行情错误换成状态码和提示。重试没有用的情况返回 404，页面不显示重新加载按钮；
// 只有复权行情失败时提示可以切换，备用数据源只有不复权行情。
func historyError(err error, fqt eastmoney.FuQuanType) (int, string) {
	switch {
	case errors.Is(err, sina.ErrNoAdjustFactors):
		return http.StatusNotFound, "新浪没有这只证券的复权因子（港股 ETF、港股指数等），不能等比前复权，可切换为前复权或不复权"
	case errors.Is(err, quotehistory.ErrAdjustMismatch):
		return http.StatusNotFound, "新浪复权因子和东方财富前复权对不上，等比前复权价格不可信，可切换为前复权或不复权"
	case errors.Is(err, quotehistory.ErrRangeNotCovered) && fqt == eastmoney.QuoteFQTRatio:
		return http.StatusBadGateway, "东方财富行情暂不可用，等比前复权改用新浪备用日线计算，备用数据只有最近 1023 根日线（约 4 年），请把开始日期改到近 4 年内，或切换为不复权"
	case errors.Is(err, quotehistory.ErrRangeNotCovered):
		return http.StatusBadGateway, "东方财富行情暂不可用，备用数据只有最近 1023 根 K 线，请缩短查询区间"
	case errors.Is(err, quotehistory.ErrAdjustedUnavailable) && fqt == eastmoney.QuoteFQTRatio:
		return http.StatusBadGateway, "东方财富行情暂不可用，无法核对新浪复权因子，等比前复权暂时获取失败，可稍后重试或切换为不复权"
	case errors.Is(err, quotehistory.ErrAdjustedUnavailable):
		return http.StatusBadGateway, "复权行情暂时获取失败，可切换为不复权"
	case fqt == eastmoney.QuoteFQTRatio:
		// 没有因子、对不上以外的失败（复权因子或核对用的前复权请求失败），重试可能有用。
		return http.StatusBadGateway, "等比前复权暂时获取失败，可稍后重试或切换为前复权、不复权"
	}
	return http.StatusBadGateway, "历史行情获取失败，请稍后重试"
}

// turnoverValue 在数据源没有成交额时返回 null，不返回 0。
func turnoverValue(item *eastmoney.Quote) any {
	if item.NoTurnover {
		return nil
	}
	return item.TurnOver
}

// handleHistory 按日期范围和复权方式返回日行情，默认最近三个月、不复权。
func (s *desktopServer) handleHistory(w http.ResponseWriter, r *http.Request) {
	query, ok := parseHistoryQuery(w, r)
	if !ok {
		return
	}
	beginTime, endTime := query.begin, query.end
	specs, err := parseOverlays(r.URL.Query().Get("ma"), r.URL.Query().Get("boll"))
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	fetched, err := quotehistory.GetFrom(ctx, &eastmoney.GetQuoteHistoryReq{
		Code: query.symbol, MarketCode: query.market, Begin: warmupBegin(beginTime, specs, query.freq).Format("20060102"), End: endTime.Format("20060102"), FQT: query.fqt, Freq: query.freq,
	}, beginTime.Format("20060102"))
	if err != nil {
		slog.ErrorContext(ctx, "查询历史行情失败", "error", err)
		status, message := historyError(err, query.fqt)
		writeError(w, status, message)
		return
	}
	quotes := make([]*eastmoney.Quote, 0, len(fetched.Quotes))
	for _, item := range fetched.Quotes {
		if item != nil {
			quotes = append(quotes, item)
		}
	}
	// 预热数据只用于计算指标，不进入结果。
	beginDay := beginTime.Format("2006-01-02")
	first := sort.Search(len(quotes), func(i int) bool { return quotes[i].Date.Format("2006-01-02") >= beginDay })
	results := make([]map[string]any, 0, len(quotes)-first)
	for _, item := range quotes[first:] {
		results = append(results, map[string]any{
			"date": item.Date.Format("2006-01-02"), "open": item.Open, "close": item.Close,
			"high": item.High, "low": item.Low,
			"volume": item.Volume, "turnover": turnoverValue(item),
		})
	}
	response := map[string]any{"results": results}
	if fetched.Note != "" {
		response["source_note"] = fetched.Note
	}
	if len(specs) > 0 {
		response["overlays"] = computeOverlays(quotes, first, specs)
	}
	writeJSON(w, response)
}

// writeLookupOrgIDError 把巨潮资讯证券查询的错误写成响应：列表里没有这个代码是 404（重试不会成功，界面不显示重试），
// 其他是上游故障 502。
func writeLookupOrgIDError(w http.ResponseWriter, err error) {
	if errors.Is(err, cninfo.ErrStockNotFound) {
		writeError(w, http.StatusNotFound, "巨潮资讯没有这只证券的公告信息")
		return
	}
	writeError(w, http.StatusBadGateway, "证券公告信息获取失败，请稍后重试")
}
