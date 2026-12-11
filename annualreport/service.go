package annualreport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/alwqx/sec/provider/cninfo"
	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/types"
	"github.com/alwqx/sec/utils"
	"github.com/alwqx/sec/watchlist"
)

const (
	annualPagesCacheVersion = "cninfo-annual-pages-v1"
	defaultPlanYears        = 3
	maxPlanYears            = 10
	pdfFetchConcurrency     = 2
)

// Service 封装巨潮年报列表查询、PDF 页面缓存、章节提取与东方财富财报实际值对照。
// 字段均可注入以便离线单测，零值使用默认线上实现。
type Service struct {
	CacheDir     string
	LookupOrgID  func(ctx context.Context, code string) (orgID, name string, err error)
	QueryFilings func(ctx context.Context, stockParam string, maxPages int) ([]cninfo.AnnualReportFiling, error)
	ReadPDF      func(ctx context.Context, rawURL string) (*cninfo.Document, error)
	FetchActuals func(ctx context.Context, code string) (map[int]*AnnualActuals, error)
}

// DefaultCacheDir 返回年报 PDF 解析页面的本地缓存目录（~/.sec/cache/cninfo-annual）。
func DefaultCacheDir() string {
	dir, err := utils.SecDir("cache", "cninfo-annual")
	if err != nil {
		return ""
	}
	return dir
}

// NewService 返回带默认线上数据源和本地页面缓存的 Service。
func NewService() *Service {
	return &Service{CacheDir: DefaultCacheDir()}
}

// NormalizeAShareStock 校验并规范化沪深北 A 股上市公司股票代码（支持 600519、SH600519、600519.SH 等写法）。
// 明确拒绝港股、美股、公募基金（OF）、指数（如 SH000001、SZ399001、BJ899050）、场内 ETF/基金、可转债及 B 股，
// 避免将上证指数 SH000001 误改写为深市股票 SZ000001。
func NormalizeAShareStock(raw, name string) (exCode, code6 string, err error) {
	upper := strings.ToUpper(strings.TrimSpace(raw))
	if upper == "" {
		return "", "", fmt.Errorf("%w：证券代码为空", ErrInvalidCode)
	}
	label := upper
	if name != "" && name != upper {
		label = fmt.Sprintf("%s（%s）", name, upper)
	}
	switch {
	case types.IsHCode(upper) || cninfo.IsHKCode(strings.TrimPrefix(upper, "HK")):
		return "", "", fmt.Errorf("%w：%s 是港股，港股年报章节提取与经营计划对照暂不支持，可以用 sec announcements %s 查看公告", ErrUnsupported, label, upper)
	case strings.HasPrefix(upper, "$"):
		ticker := strings.TrimPrefix(upper, "$")
		return "", "", fmt.Errorf("%w：%s 是美股，巨潮 A 股年报功能不适用（美国本土上市美股 10-K 摘要与风险对比请用 sec filings %s --form 10-K --summary 1；美股外国公司 20-F 暂不支持）", ErrUnsupported, label, ticker)
	case strings.HasPrefix(upper, "OF") && len(upper) > 2 && isDigits(upper[2:]):
		return "", "", fmt.Errorf("%w：%s 是公募基金，无 A 股上市公司年度报告，暂不支持", ErrUnsupported, label)
	}

	explicitEx := ""
	digits := upper
	for _, ex := range []string{"SH", "SZ", "BJ"} {
		if strings.HasPrefix(upper, ex) {
			explicitEx = ex
			digits = upper[2:]
			break
		}
		if strings.HasSuffix(upper, "."+ex) {
			explicitEx = ex
			digits = upper[:len(upper)-3]
			break
		}
	}
	if len(digits) != 6 || !isDigits(digits) {
		return "", "", fmt.Errorf("%w：%s 不是有效的沪深北 A 股证券代码", ErrInvalidCode, label)
	}

	inferredEx := inferAShareStockExchange(digits)
	if inferredEx == "" || (explicitEx != "" && explicitEx != inferredEx) {
		return "", "", fmt.Errorf("%w：%s 不是沪深北 A 股上市公司股票（指数、基金、债券或 B 股暂不支持）", ErrUnsupported, label)
	}
	return inferredEx + digits, digits, nil
}

// ValidateAShareCode 校验是否为带交易所前缀的沪深北 A 股上市公司股票代码（如 SH600519、SZ000858、BJ920982）。
func ValidateAShareCode(exCode, name string) (code6 string, err error) {
	upper := strings.ToUpper(strings.TrimSpace(exCode))
	normEx, digits, err := NormalizeAShareStock(upper, name)
	if err != nil {
		return "", err
	}
	if upper != normEx {
		label := upper
		if name != "" && name != upper {
			label = fmt.Sprintf("%s（%s）", name, upper)
		}
		return "", fmt.Errorf("%w：%s 不是带交易所前缀的沪深北 A 股股票代码", ErrInvalidCode, label)
	}
	return digits, nil
}

func isDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return len(s) > 0
}

// inferAShareStockExchange 按沪深北 A 股上市公司股票号段推断交易所前缀；
// 指数（SH000xxx、SZ399xxx、BJ899xxx）、场内基金/ETF（5xxxxx、15xxxx/16xxxx/18xxxx）、
// 可转债（11xxxx、12xxxx）及 B 股（900xxx、200xxx）返回空字符串。
func inferAShareStockExchange(code6 string) string {
	switch {
	case strings.HasPrefix(code6, "600"),
		strings.HasPrefix(code6, "601"),
		strings.HasPrefix(code6, "603"),
		strings.HasPrefix(code6, "605"),
		strings.HasPrefix(code6, "688"),
		strings.HasPrefix(code6, "689"):
		return "SH"
	case strings.HasPrefix(code6, "000"),
		strings.HasPrefix(code6, "001"),
		strings.HasPrefix(code6, "002"),
		strings.HasPrefix(code6, "003"),
		strings.HasPrefix(code6, "004"),
		strings.HasPrefix(code6, "300"),
		strings.HasPrefix(code6, "301"),
		strings.HasPrefix(code6, "302"):
		return "SZ"
	case strings.HasPrefix(code6, "920"),
		strings.HasPrefix(code6, "83"),
		strings.HasPrefix(code6, "87"),
		strings.HasPrefix(code6, "88"),
		strings.HasPrefix(code6, "43"):
		return "BJ"
	default:
		return ""
	}
}

func (s *Service) lookupOrg(ctx context.Context, code string) (string, string, error) {
	if s.LookupOrgID != nil {
		return s.LookupOrgID(ctx, code)
	}
	return cninfo.LookupOrgID(ctx, code)
}

func (s *Service) queryFilings(ctx context.Context, stockParam string, maxPages int) ([]cninfo.AnnualReportFiling, error) {
	if s.QueryFilings != nil {
		return s.QueryFilings(ctx, stockParam, maxPages)
	}
	return cninfo.QueryAnnualReports(ctx, stockParam, maxPages)
}

func (s *Service) fetchActuals(ctx context.Context, code string) (map[int]*AnnualActuals, error) {
	if s.FetchActuals != nil {
		return s.FetchActuals(ctx, code)
	}
	return FetchAnnualActuals(ctx, code)
}

// ReadDocument 读取并按不可变文档 ID 缓存巨潮年报 PDF 的页面文本。
func (s *Service) ReadDocument(ctx context.Context, rawURL string) (*cninfo.Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	meta, err := cninfo.DocumentURL(rawURL)
	if err != nil {
		return nil, err
	}
	cacheKey := pageCacheKey(s.CacheDir, meta.ID, meta.URL)
	if cached := readPageCache(s.CacheDir, cacheKey, meta); cached != nil {
		return cached, nil
	}
	read := s.ReadPDF
	if read == nil {
		read = cninfo.ReadAnnualReport
	}
	doc, err := read(ctx, meta.URL)
	if err != nil {
		return nil, err
	}
	writePageCache(s.CacheDir, cacheKey, doc)
	return doc, nil
}

// ExtractURL 直接从巨潮年报 PDF 原文链接提取章节与经营计划。
func (s *Service) ExtractURL(ctx context.Context, rawURL string, reportYear int, title string) (*ExtractedReport, error) {
	doc, err := s.ReadDocument(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	return Extract(doc, reportYear, title)
}

// FindFilingByCode 查询指定 A 股的最新（reportYear == 0）或指定报告年度的年报全文元数据（不下载 PDF）。
func (s *Service) FindFilingByCode(ctx context.Context, exCode, secName string, reportYear int) (*cninfo.AnnualReportFiling, error) {
	normEx, code6, err := NormalizeAShareStock(exCode, secName)
	if err != nil {
		return nil, err
	}
	orgID, cnName, err := s.lookupOrg(ctx, code6)
	if err != nil {
		return nil, fmt.Errorf("查询巨潮证券代码失败: %w", err)
	}
	if secName == "" {
		secName = cnName
	}
	maxPages := 2
	if reportYear > 0 {
		maxPages = 4
	}
	filings, err := s.queryFilings(ctx, code6+","+orgID, maxPages)
	if err != nil {
		return nil, fmt.Errorf("查询年报列表失败: %w", err)
	}
	if len(filings) == 0 {
		return nil, fmt.Errorf("%w：未找到 %s（%s）的年度报告全文 PDF", ErrNotFound, secName, normEx)
	}

	var chosen *cninfo.AnnualReportFiling
	if reportYear <= 0 {
		chosen = &filings[0]
	} else {
		for i := range filings {
			if filings[i].Year == reportYear {
				chosen = &filings[i]
				break
			}
		}
		if chosen == nil {
			return nil, fmt.Errorf("%w：未找到 %s（%s）%d 年年度报告全文（可用报告年度：%s）",
				ErrNotFound, secName, normEx, reportYear, availableYearsText(filings))
		}
	}
	if chosen.Name == "" {
		cp := *chosen
		cp.Name = secName
		chosen = &cp
	}
	return chosen, nil
}

// ExtractByCode 查询指定 A 股的最新（reportYear == 0）或指定报告年度的年报全文并提取章节。
func (s *Service) ExtractByCode(ctx context.Context, exCode, secName string, reportYear int) (*ExtractedReport, *cninfo.AnnualReportFiling, error) {
	chosen, err := s.FindFilingByCode(ctx, exCode, secName, reportYear)
	if err != nil {
		return nil, nil, err
	}
	extracted, err := s.ExtractURL(ctx, chosen.URL, chosen.Year, chosen.Title)
	if err != nil {
		return nil, chosen, err
	}
	return extracted, chosen, nil
}

// ComparePlans 对照管理层历年的「下一年经营计划」与财报实际结果。
//   - targetYear > 0 时：对照 targetYear-1 年报中的 targetYear 经营计划与 targetYear 实际财报，
//     并附上 targetYear 年报（优先使用 currentURL）中的 targetYear+1 经营计划。
//   - targetYear == 0 时：对照最近 yearsCount 个已披露年报年度（默认 3 年），并附上最新年报的下一年度经营计划。
func (s *Service) ComparePlans(ctx context.Context, exCode, secName string, targetYear, yearsCount int, currentURL string) (*PlanReport, error) {
	normEx, code6, err := NormalizeAShareStock(exCode, secName)
	if err != nil {
		return nil, err
	}
	if yearsCount <= 0 {
		yearsCount = defaultPlanYears
	}
	if yearsCount > maxPlanYears {
		return nil, fmt.Errorf("对照年数最多为 %d 年", maxPlanYears)
	}
	if currentURL != "" {
		doc, err := cninfo.DocumentURL(currentURL)
		if err != nil {
			return nil, err
		}
		currentURL = doc.URL
	}

	orgID, cnName, err := s.lookupOrg(ctx, code6)
	if err != nil {
		return nil, fmt.Errorf("查询巨潮证券代码失败: %w", err)
	}
	if secName == "" {
		secName = cnName
	}

	maxPages := 3
	if yearsCount > 4 || targetYear > 0 {
		maxPages = 5
	}

	var (
		filings    []cninfo.AnnualReportFiling
		actuals    map[int]*AnnualActuals
		filingsErr error
		actualsErr error
		wg         sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		filings, filingsErr = s.queryFilings(ctx, code6+","+orgID, maxPages)
	}()
	go func() {
		defer wg.Done()
		actuals, actualsErr = s.fetchActuals(ctx, code6)
	}()
	wg.Wait()

	if filingsErr != nil {
		return nil, fmt.Errorf("查询年报列表失败: %w", filingsErr)
	}
	if len(filings) == 0 {
		return nil, fmt.Errorf("%w：未找到 %s（%s）的年度报告全文 PDF", ErrNotFound, secName, normEx)
	}

	requestedYears := yearsCount
	if targetYear > 0 {
		requestedYears = 1
	}
	report := &PlanReport{
		Code:           normEx,
		Name:           secName,
		Currency:       "CNY",
		RequestedYears: requestedYears,
		Comparisons:    []YearPlanComparison{},
		Notes:          []string{},
		Disclaimer:     Disclaimer,
	}
	if actualsErr != nil {
		slog.WarnContext(ctx, "查询东方财富年报利润表失败", "code", exCode, "error", actualsErr)
		report.Notes = append(report.Notes, "财务报表数据获取失败（"+actualsErr.Error()+"），实际结果暂缺。")
		actuals = map[int]*AnnualActuals{}
	}

	byYear := map[int]cninfo.AnnualReportFiling{}
	for _, f := range filings {
		byYear[f.Year] = f
	}

	var targetYears []int
	var latestYearForNext int

	if targetYear > 0 {
		targetYears = []int{targetYear}
		latestYearForNext = targetYear
		if currentURL != "" {
			if existing, ok := byYear[targetYear]; ok {
				existing.URL = currentURL
				byYear[targetYear] = existing
			} else {
				byYear[targetYear] = cninfo.AnnualReportFiling{
					Code:  code6,
					Name:  secName,
					Title: fmt.Sprintf("%d年年度报告", targetYear),
					Year:  targetYear,
					URL:   currentURL,
				}
			}
		}
		if _, hasPrev := byYear[targetYear-1]; !hasPrev {
			report.Short = true
			report.Notes = append(report.Notes, fmt.Sprintf("样本不足：未找到 %d 年年度报告全文，缺少上一年度年报进行 %d 年经营计划兑现对照。", targetYear-1, targetYear))
		}
	} else {
		latestYearForNext = filings[0].Year
		if len(filings) < 2 {
			report.Short = true
			report.Notes = append(report.Notes, "样本不足：仅找到 1 份可用年报，缺少上一年度年报进行计划兑现对照，仅列出最新年报的下一年度经营计划。")
		} else {
			for i := 0; i < len(filings)-1 && len(targetYears) < yearsCount; i++ {
				y := filings[i].Year
				if _, hasPrev := byYear[y-1]; hasPrev {
					targetYears = append(targetYears, y)
				}
			}
			if len(targetYears) < yearsCount {
				report.Short = true
				report.Notes = append(report.Notes, fmt.Sprintf("样本不足：请求对照最近 %d 个报告年度，实际可用 %d 个年度（巨潮收录年报共 %d 份）。",
					yearsCount, len(targetYears), len(filings)))
			}
		}
	}

	// 收集需要下载并提取的年报年份：每个 targetYear 需要 targetYear-1 年报，另外读取 latestYearForNext 年报展示新一年的经营计划。
	neededSet := map[int]bool{}
	for _, y := range targetYears {
		if _, ok := byYear[y-1]; ok {
			neededSet[y-1] = true
		}
	}
	if _, ok := byYear[latestYearForNext]; ok {
		neededSet[latestYearForNext] = true
	}
	neededYears := make([]int, 0, len(neededSet))
	for y := range neededSet {
		neededYears = append(neededYears, y)
	}
	slices.Sort(neededYears)

	type extractOutcome struct {
		extracted *ExtractedReport
		err       error
	}
	outcomes := make(map[int]extractOutcome, len(neededYears))
	var mu sync.Mutex
	sem := make(chan struct{}, pdfFetchConcurrency)
	var extractWG sync.WaitGroup
	for _, y := range neededYears {
		filing := byYear[y]
		extractWG.Add(1)
		go func(f cninfo.AnnualReportFiling) {
			defer extractWG.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				mu.Lock()
				outcomes[f.Year] = extractOutcome{err: ctx.Err()}
				mu.Unlock()
				return
			}
			ext, extErr := s.ExtractURL(ctx, f.URL, f.Year, f.Title)
			mu.Lock()
			outcomes[f.Year] = extractOutcome{extracted: ext, err: extErr}
			mu.Unlock()
		}(filing)
	}
	extractWG.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	for _, y := range targetYears {
		var prevFilingPtr *cninfo.AnnualReportFiling
		if pf, ok := byYear[y-1]; ok {
			prevFilingPtr = &pf
		}
		out := outcomes[y-1]
		comp := CompareYearPlan(y, prevFilingPtr, out.extracted, out.err, actuals[y], actuals[y-1])
		report.Comparisons = append(report.Comparisons, comp)
	}

	if curFiling, ok := byYear[latestYearForNext]; ok {
		curOut := outcomes[latestYearForNext]
		report.NextPlan = buildNextYearPlan(curFiling, curOut.extracted, curOut.err, actuals[latestYearForNext+1])
	}

	report.Notes = append(report.Notes,
		"实际财务数据来自东方财富 A 股年报利润表（人民币元），计划目标数字仅由年报“经营计划 / 未来发展展望”原文按固定规则确定性提取，不经过 AI 推算。")
	return report, nil
}

func buildNextYearPlan(filing cninfo.AnnualReportFiling, ext *ExtractedReport, extErr error, nextActual *AnnualActuals) *NextYearPlan {
	np := &NextYearPlan{
		ReportYear: filing.Year,
		TargetYear: filing.Year + 1,
		SourceURL:  filing.URL,
		Targets:    []PlanTarget{},
		Notes:      []string{},
	}
	if extErr != nil {
		np.Notes = append(np.Notes, fmt.Sprintf("%d 年年度报告章节提取失败：%v", filing.Year, extErr))
		return np
	}
	if ext == nil {
		return nil
	}
	np.Targets = ext.Targets
	switch {
	case ext.Plan != nil:
		np.Heading = ext.Plan.Title
		sp, ep := ext.Plan.StartPage, ext.Plan.EndPage
		np.StartPage, np.EndPage = &sp, &ep
		np.Excerpt = PlanExcerpt(ext.Plan.Text, 240)
	case ext.Outlook != nil:
		np.Heading = ext.Outlook.Title
		sp, ep := ext.Outlook.StartPage, ext.Outlook.EndPage
		np.StartPage, np.EndPage = &sp, &ep
		np.Excerpt = PlanExcerpt(ext.Outlook.Text, 240)
	default:
		np.Notes = append(np.Notes, fmt.Sprintf("%d 年年度报告未检出“经营计划 / 未来发展展望”小节。", filing.Year))
		return np
	}
	if len(np.Targets) == 0 {
		np.Notes = append(np.Notes, fmt.Sprintf("%d 年年报对 %d 年的经营计划为定性表述，未披露具体营收或利润数字目标。", filing.Year, filing.Year+1))
	}
	if nextActual == nil {
		np.Notes = append(np.Notes, fmt.Sprintf("%d 年度财报尚未披露，待年报披露后可核对兑现情况。", filing.Year+1))
	}
	return np
}

// FetchAnnualActuals 查询东方财富 A 股历年年报利润表，返回以年份为键的实际财务指标（单位：元）。
func FetchAnnualActuals(ctx context.Context, code6 string) (map[int]*AnnualActuals, error) {
	items, err := eastmoney.GetFinancialReport(ctx, &eastmoney.GetFinancialReportReq{
		Code:       code6,
		ReportType: eastmoney.ReportIncome,
		Period:     eastmoney.PeriodAnnual,
	})
	if err != nil {
		return nil, err
	}
	result := make(map[int]*AnnualActuals, len(items))
	for _, item := range items {
		if item == nil || len(item.ReportDate) < 4 {
			continue
		}
		date := strings.Split(item.ReportDate, " ")[0]
		year, err := strconv.Atoi(date[:4])
		if err != nil || year < 1990 {
			continue
		}
		if _, exists := result[year]; exists {
			continue
		}
		rev := floatField(item.Fields, "TOTAL_OPERATE_INCOME")
		if rev == nil {
			rev = floatField(item.Fields, "OPERATE_INCOME")
		}
		result[year] = &AnnualActuals{
			Year:            year,
			ReportDate:      date,
			Revenue:         rev,
			OperatingProfit: floatField(item.Fields, "OPERATE_PROFIT"),
			TotalProfit:     floatField(item.Fields, "TOTAL_PROFIT"),
			NetProfit:       floatField(item.Fields, "NETPROFIT"),
			ParentNetProfit: floatField(item.Fields, "PARENT_NETPROFIT"),
			DeductNetProfit: floatField(item.Fields, "DEDUCT_PARENT_NETPROFIT"),
			RDExpense:       floatField(item.Fields, "RESEARCH_EXPENSE"),
		}
	}
	return result, nil
}

func floatField(fields map[string]any, key string) *float64 {
	if fields == nil {
		return nil
	}
	raw, ok := fields[key]
	if !ok || raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case float64:
		return &v
	case json.Number:
		if f, err := v.Float64(); err == nil {
			return &f
		}
	}
	return nil
}

func availableYearsText(filings []cninfo.AnnualReportFiling) string {
	var years []string
	for i := 0; i < min(8, len(filings)); i++ {
		years = append(years, strconv.Itoa(filings[i].Year))
	}
	if len(filings) > 8 {
		years = append(years, "…")
	}
	return strings.Join(years, "、")
}

func pageCacheKey(dir, id, url string) string {
	if dir == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(strings.Join([]string{id, url, annualPagesCacheVersion}, "\x00")))
	return hex.EncodeToString(sum[:])
}

func readPageCache(dir, key string, meta *cninfo.Document) *cninfo.Document {
	if dir == "" || key == "" {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(dir, key+".json"))
	if err != nil {
		return nil
	}
	var doc cninfo.Document
	if json.Unmarshal(data, &doc) != nil || doc.ID != meta.ID || doc.URL != meta.URL || len(doc.Pages) == 0 {
		return nil
	}
	return &doc
}

func writePageCache(dir, key string, doc *cninfo.Document) {
	if dir == "" || key == "" || doc == nil || len(doc.Pages) == 0 {
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	if data, err := json.Marshal(doc); err == nil {
		_ = watchlist.AtomicWrite(filepath.Join(dir, key+".json"), data)
	}
}

// IsSectionError 判断错误是否属于年报章节提取失败（非下载/网络错误）。
func IsSectionError(err error) bool {
	return errors.Is(err, ErrSection)
}
