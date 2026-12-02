package pbc

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
)

const rrrNewsPath = "/goutongjiaoliu/113456/113469/index.html"

// RRRCoverageStart 是本采集器覆盖的人民币准备金率决策公告起点（按公布日）。
// 2004 年两篇公告网页公布日期与生效日相同且时间为零点，2003 年 9 月调整未收录，暂不纳入。
const RRRCoverageStart = "20060101"

type RRRRequest struct{ Begin, End string }

func (r RRRRequest) Validate() error {
	for _, date := range []string{r.Begin, r.End} {
		if len(date) != 8 {
			return fmt.Errorf("日期必须为 YYYYMMDD: %s", date)
		}
		if _, err := time.Parse("20060102", date); err != nil {
			return fmt.Errorf("无效日期: %s", date)
		}
	}
	if r.Begin > r.End {
		return fmt.Errorf("开始日期不能晚于结束日期")
	}
	if r.Begin < RRRCoverageStart {
		return fmt.Errorf("人民币存款准备金率调整公告当前覆盖自 %s 起", RRRCoverageStart)
	}
	return nil
}

// RRREvent 按生效日及适用机构拆分；幅度为有符号百分点，负值表示下调。
type RRREvent struct {
	EffectiveDate      string    `json:"effective_date"`
	EffectiveDateBasis string    `json:"effective_date_basis"`
	ScopeType          string    `json:"scope_type"`
	Scope              string    `json:"scope"`
	Exclusions         string    `json:"exclusions,omitempty"`
	Additional         bool      `json:"additional"`
	ChangePPLower      float64   `json:"change_percentage_points_lower"`
	ChangePPUpper      float64   `json:"change_percentage_points_upper"`
	TrancheIndex       int       `json:"tranche_index"`
	TrancheCount       int       `json:"tranche_count"`
	PublishedAt        string    `json:"published_at"`
	PublishedPrecision string    `json:"published_precision"`
	Title              string    `json:"title"`
	Source             string    `json:"source"`
	FetchedAt          time.Time `json:"fetched_at"`
	AnnouncementText   string    `json:"announcement_text"`
}

type RRRResult struct {
	Region                 string     `json:"region"`
	Currency               string     `json:"currency"`
	Indicator              string     `json:"indicator"`
	Unit                   string     `json:"unit"`
	Begin                  string     `json:"begin"`
	End                    string     `json:"end"`
	CoverageStart          string     `json:"coverage_start"`
	CoverageBasis          string     `json:"coverage_basis"`
	Events                 []RRREvent `json:"events"`
	ListSource             string     `json:"list_source"`
	ListFetchedAt          *time.Time `json:"list_fetched_at"`
	HistoryVerifiedThrough string     `json:"history_verified_through"`
	HistoryEventCount      int        `json:"history_event_count"`
	CachedUpdateCount      int        `json:"cached_update_count"`
	UpdatesCheckedThrough  string     `json:"updates_checked_through"`
	UpdateStatus           string     `json:"update_status"`
	ScannedPages           int        `json:"scanned_pages"`
	ScannedAnnouncements   int        `json:"scanned_announcements"`
	Note                   string     `json:"note"`
}

var rrrMainChange = regexp.MustCompile(`(下调|降低|上调|提高)([^。；;，,]*?)(?:存款)?准备金率([0-9.]+)(?:至([0-9.]+))?个百分点`)
var rrrDirectSubject = regexp.MustCompile(`(?:下调|降低|上调|提高)[^。；;，,]*?准备金率`)
var rrrReverseChange = regexp.MustCompile(`(?:^|[，,])([^，,：:]+?)(?:存款)?准备金率(下调|降低|上调|提高)([0-9.]+)(?:至([0-9.]+))?个百分点`)
var rrrPeerLevel = regexp.MustCompile(`对([^，,；;]+?)可执行较同类机构法定水平低([0-9.]+)个百分点的(?:存款)?准备金率`)
var rrrPayInTranches = regexp.MustCompile(`于(\d{4}年\d{1,2}月\d{1,2}日)和(\d{1,2})日分别按([0-9.]+)个百分点缴款`)
var rrrUnquantified = regexp.MustCompile(`^至[^0-9，,。；;]*水平`)
var rrrTrailingExemption = regexp.MustCompile(`^[，,]([^，,。；;]+?)(?:人民币)?(?:存款)?(?:准备金率)?暂不(?:上调|下调)`)
var rrrStandaloneExemption = regexp.MustCompile(`(?:^|[，,])([^，,。；;]+?)(?:的)?(?:人民币)?(?:存款)?(?:准备金率)?暂不(?:上调|下调)(?:$|[，,])`)
var rrrExceptClause = regexp.MustCompile(`除([^，,]+?)暂不(?:上调|下调)外[，,]$`)
var rrrPronounScope = regexp.MustCompile(`鼓励([^，,]+?)发挥`)
var rrrScopeExclusion = regexp.MustCompile(`^(.+)（(不含[^（）]+)）$`)
var rrrVerbParenthetical = regexp.MustCompile(`（[^（）]*(?:下调|降低|上调|提高)[^（）]*）`)
var rrrDecisionHeader = regexp.MustCompile(`^[^：:]*决定[^：:]*[：:]`)

// rrrBroadScopes 是公告中表示全部（存款类）金融机构的写法；仍可能另附豁免。
var rrrBroadScopes = map[string]bool{"金融机构": true, "金融机构人民币": true, "存款类金融机构": true, "存款类金融机构人民币": true, "各类存款类金融机构人民币": true}
var rrrTargetChange = regexp.MustCompile(`定向降准([0-9.]+)(?:至([0-9.]+))?个百分点`)
var rrrAdditionalChange = regexp.MustCompile(`对(.+?)[，,]在(?:下调|降低)存款准备金率([0-9.]+)个百分点的基础上[，,]再额外(?:多降|下调|降低)([0-9.]+)个百分点`)
var rrrPhasedChange = regexp.MustCompile(`每次(下调|降低|上调|提高)([0-9.]+)个百分点`)
var rrrMagnitude = regexp.MustCompile(`[0-9.]+(?:至[0-9.]+)?个百分点`)
var rrrDate = regexp.MustCompile(`(?:(\d{4})年)?(\d{1,2})月(\d{1,2})日`)
var rrrEffectiveDate = regexp.MustCompile(`(?:从|自|于)(?:(\d{4})年)?(\d{1,2})月(\d{1,2})日`)
var rrrSentence = regexp.MustCompile(`[。；;]`)
var rrrExclusion = regexp.MustCompile(`^[（(]([^）)]*)[）)]`)
var rrrTimestamp = regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$`)
var rrrPairedTranche = regexp.MustCompile(`其中[，,](\d{4}年\d{1,2}月\d{1,2}日)和(\d{1,2}月\d{1,2}日)分别下调([0-9.]+)个百分点`)

func isRRRDecision(title string) bool {
	return strings.HasPrefix(title, "中国人民银行决定") && !strings.Contains(title, "外汇") && (strings.Contains(title, "存款准备金率") || strings.Contains(title, "降准"))
}

func rrrDateValue(match []string, pubDate time.Time) (string, error) {
	year := pubDate.Year()
	if match[1] != "" {
		year, _ = strconv.Atoi(match[1])
	}
	month, _ := strconv.Atoi(match[2])
	day, _ := strconv.Atoi(match[3])
	date := fmt.Sprintf("%04d%02d%02d", year, month, day)
	if _, err := time.Parse("20060102", date); err != nil || (match[1] == "" && date < pubDate.Format("20060102")) {
		return "", fmt.Errorf("准备金率生效日期无效或省略年份有歧义: %s", date)
	}
	return date, nil
}

func rrrChange(action, lower, upper string) (float64, float64, error) {
	lo, err := strconv.ParseFloat(lower, 64)
	if err != nil || lo <= 0 || lo > 100 {
		return 0, 0, fmt.Errorf("准备金率调整幅度无效: %s", lower)
	}
	hi := lo
	if upper != "" {
		hi, err = strconv.ParseFloat(upper, 64)
		if err != nil || hi < lo || hi > 100 {
			return 0, 0, fmt.Errorf("准备金率调整幅度区间无效")
		}
	}
	if action == "下调" || action == "降低" {
		return -hi, -lo, nil
	}
	return lo, hi, nil
}

func rrrScopeBefore(prefix string) string {
	index := strings.LastIndex(prefix, "对")
	if index < 0 {
		return ""
	}
	scope := strings.TrimPrefix(prefix[index+len("对"):], "于")
	for _, suffix := range []string{"定向", "再额外", "额外", "再"} {
		scope = strings.TrimSuffix(scope, suffix)
	}
	return strings.Trim(scope, "，,：:")
}

// rrrStatement 保存原句和用于匹配的遮蔽句；两者字节长度一致，匹配位置可直接回取原文。
type rrrStatement struct{ text, match string }

// rrrStatements 按句号、分号切分正文，去掉“决定：”式总述前缀，
// 并遮蔽含调整动词的括注（如“不含已下调过准备金率的机构”），避免误识别为调整。
func rrrStatements(text string) []rrrStatement {
	var result []rrrStatement
	for _, sentence := range rrrSentence.Split(text, -1) {
		if header := rrrDecisionHeader.FindString(sentence); header != "" {
			sentence = sentence[len(header):]
		}
		if strings.HasPrefix(sentence, "此次") && !rrrEffectiveDate.MatchString(sentence) {
			continue // “此次存款准备金率提高……主要是为了”等是对决定的解释，不是新决定。
		}
		masked := rrrVerbParenthetical.ReplaceAllStringFunc(sentence, func(part string) string {
			var b strings.Builder
			for _, r := range part {
				switch n := len(string(r)); {
				case n == 3:
					b.WriteString("＊")
				default:
					b.WriteString(strings.Repeat("_", n))
				}
			}
			return b.String()
		})
		result = append(result, rrrStatement{text: sentence, match: masked})
	}
	return result
}

func rrrRelevant(statement string) bool {
	return strings.Contains(statement, "准备金率") || strings.Contains(statement, "定向降准")
}

func parseRRR(doc *goquery.Document, title string) ([]RRREvent, error) {
	body := doc.Find("#zoom")
	if body.Length() != 1 {
		return nil, fmt.Errorf("准备金率公告缺少唯一正文")
	}
	text := compact(body.Text())
	pub := doc.Find(`meta[name="PubDate"]`).AttrOr("content", "")
	if len(pub) < 10 {
		return nil, fmt.Errorf("准备金率公告缺少公布日期")
	}
	pub = pub[:10]
	pubDate, err := time.Parse("2006-01-02", pub)
	if err != nil {
		return nil, fmt.Errorf("准备金率公告公布日期无效")
	}
	base := RRREvent{Title: title, PublishedAt: pub, PublishedPrecision: "day", AnnouncementText: text, TrancheIndex: 1, TrancheCount: 1}
	stamp := strings.TrimSpace(doc.Find("#shijian").Text())
	if stamp == "" {
		doc.Find(`td.hui12[align="right"]`).Each(func(_ int, cell *goquery.Selection) {
			if value := strings.TrimSpace(cell.Text()); rrrTimestamp.MatchString(value) {
				stamp = value
			}
		})
	}
	if stamp != "" {
		if _, err := time.Parse("2006-01-02 15:04:05", stamp); err != nil || !strings.HasPrefix(stamp, pub) {
			return nil, fmt.Errorf("准备金率公告公布时间无效或日期不一致")
		}
		base.PublishedAt, base.PublishedPrecision = strings.Replace(stamp, " ", "T", 1)+"+08:00", "second"
	}
	// 央行2019年1月公告把总幅度写在前句，再在“其中”分句列出两次生效日及单次幅度。
	// 把该规范格式拆成两个明确事件，避免把总幅度错误地记作单日调整。
	if match := rrrPairedTranche.FindStringSubmatch(text); match != nil {
		main := rrrMainChange.FindStringSubmatch(text)
		if main != nil && strings.Contains(main[0], "金融机构存款准备金率") {
			total, totalErr := strconv.ParseFloat(main[3], 64)
			part, partErr := strconv.ParseFloat(match[3], 64)
			firstDate := rrrDate.FindStringSubmatch(match[1])
			secondDate := rrrDate.FindStringSubmatch(match[2])
			if totalErr == nil && partErr == nil && math.Abs(total-2*part) < 1e-8 && len(firstDate) > 0 && len(secondDate) > 0 {
				first, firstErr := rrrDateValue(firstDate, pubDate)
				secondDate = []string{secondDate[0], firstDate[1], secondDate[2], secondDate[3]}
				second, secondErr := rrrDateValue(secondDate, pubDate)
				if firstErr == nil && secondErr == nil {
					base.Scope, base.ScopeType = "金融机构", "broad"
					base.ChangePPLower, base.ChangePPUpper = -part, -part
					base.EffectiveDateBasis, base.TrancheCount = "explicit-phased-dates", 2
					firstEvent, secondEvent := base, base
					firstEvent.EffectiveDate, firstEvent.TrancheIndex = first, 1
					secondEvent.EffectiveDate, secondEvent.TrancheIndex = second, 2
					return []RRREvent{firstEvent, secondEvent}, nil
				}
			}
		}
	}
	statements := rrrStatements(text)
	// 先确定每句可用的生效日：明确日期优先；“自同日起”沿用前文最近的明确日期。
	statementDates := make([]string, len(statements))
	sharedDates := map[string]bool{}
	lastDate := ""
	for i, statement := range statements {
		relevant := rrrRelevant(statement.match) && !strings.Contains(statement.match, "分两次") && !rrrPayInTranches.MatchString(statement.match)
		matches := rrrEffectiveDate.FindAllStringSubmatch(statement.match, -1)
		for j, match := range matches {
			date, err := rrrDateValue(match, pubDate)
			if err != nil {
				if relevant {
					return nil, err
				}
				continue
			}
			if relevant {
				sharedDates[date] = true
			}
			if j == 0 {
				statementDates[i] = date
			}
			lastDate = date
		}
		if len(matches) == 0 && strings.Contains(statement.match, "同日起") && lastDate != "" {
			statementDates[i] = "same:" + lastDate
			if relevant {
				sharedDates[lastDate] = true
			}
		}
	}
	var events []RRREvent
	previousStart := -1
	for i, statement := range statements {
		s, orig := statement.match, statement.text
		// 紧跟调整句、不含幅度的“某机构暂不上调”独立句是对上一句调整的豁免；
		// 中间隔了其他说明句则不再回填，避免误挂到前文事件。
		start := previousStart
		previousStart = -1
		if match := rrrStandaloneExemption.FindStringSubmatchIndex(s); match != nil && start >= 0 && len(rrrMagnitude.FindAllString(s, -1)) == 0 {
			for j := start; j < len(events); j++ {
				if events[j].Exclusions == "" {
					events[j].Exclusions = orig[match[2]:match[3]]
				}
			}
			continue
		}
		if !rrrRelevant(s) || len(rrrMagnitude.FindAllString(s, -1)) == 0 {
			continue
		}
		effective, basis := "", "explicit-date"
		if date := statementDates[i]; strings.HasPrefix(date, "same:") {
			effective, basis = strings.TrimPrefix(date, "same:"), "same-day-as-preceding-decision"
		} else if date != "" {
			effective = date
		} else if strings.Contains(s, "即日起") {
			effective, basis = pubDate.Format("20060102"), "immediate-on-publication-date"
		} else if len(sharedDates) == 1 {
			for date := range sharedDates {
				effective = date
			}
			basis = "shared-announcement-effective-date"
		}
		if effective == "" {
			return nil, fmt.Errorf("准备金率调整缺少可确认的生效日期")
		}
		makeEvent := func(scope, action, lower, upper string, additional bool) (RRREvent, error) {
			event := base
			event.EffectiveDate, event.EffectiveDateBasis = effective, basis
			event.Scope, event.Additional, event.ScopeType = strings.Trim(scope, "，,：:"), additional, "targeted"
			if match := rrrScopeExclusion.FindStringSubmatch(event.Scope); match != nil {
				event.Scope, event.Exclusions = match[1], match[2]
			}
			if rrrBroadScopes[event.Scope] {
				event.ScopeType = "broad"
			}
			if event.Scope == "" {
				return event, fmt.Errorf("准备金率调整无法确认适用机构范围")
			}
			event.ChangePPLower, event.ChangePPUpper, err = rrrChange(action, lower, upper)
			return event, err
		}
		before := len(events)
		if match := rrrAdditionalChange.FindStringSubmatchIndex(s); match != nil {
			baseline, baselineErr := strconv.ParseFloat(s[match[4]:match[5]], 64)
			if baselineErr != nil || len(events) == 0 || events[0].ScopeType != "broad" || events[0].ChangePPLower != events[0].ChangePPUpper || math.Abs(events[0].ChangePPLower+baseline) > 1e-8 {
				return nil, fmt.Errorf("额外降准引用的全面降准幅度不一致")
			}
			event, err := makeEvent(rrrScopeBefore("对"+orig[match[2]:match[3]]), "下调", s[match[6]:match[7]], "", true)
			if err != nil {
				return nil, err
			}
			events = append(events, event)
			previousStart = before
			continue // 基础降幅已在全面调整中保存，不再计为本机构的额外降幅。
		}
		mainMatches := rrrMainChange.FindAllStringSubmatchIndex(s, -1)
		subjects := 0
		for _, subject := range rrrDirectSubject.FindAllStringIndex(s, -1) {
			if strings.Contains(s[subject[0]:subject[1]], "加权平均") || rrrUnquantified.MatchString(s[subject[1]:]) {
				continue // “下调至农信社水平”等未给出百分点幅度的调整不生成事件。
			}
			subjects++
		}
		if subjects != len(mainMatches) {
			return nil, fmt.Errorf("准备金率直接调整幅度未完整识别")
		}
		for _, match := range mainMatches {
			scope := orig[match[4]:match[5]]
			prefix := orig[:match[0]]
			switch scope {
			case "", "人民币":
				scope = rrrScopeBefore(prefix)
			case "其", "其人民币":
				scope = ""
				if found := rrrPronounScope.FindAllStringSubmatch(prefix, -1); len(found) > 0 {
					scope = found[len(found)-1][1]
				}
			}
			upper := ""
			if match[8] >= 0 {
				upper = s[match[8]:match[9]]
			}
			event, err := makeEvent(scope, s[match[2]:match[3]], s[match[6]:match[7]], upper, strings.Contains(prefix, "额外"))
			if err != nil {
				return nil, err
			}
			if exclusion := rrrExclusion.FindStringSubmatch(orig[match[1]:]); exclusion != nil && event.Exclusions == "" {
				event.Exclusions = exclusion[1]
			} else if exemption := rrrTrailingExemption.FindStringSubmatchIndex(s[match[1]:]); exemption != nil && event.Exclusions == "" {
				event.Exclusions = orig[match[1]+exemption[2] : match[1]+exemption[3]]
			}
			events = append(events, event)
		}
		// 早期公告存在“某机构存款准备金率下调X个百分点”的主谓倒装写法。
		for _, match := range rrrReverseChange.FindAllStringSubmatchIndex(s, -1) {
			scope := orig[match[2]:match[3]]
			upper := ""
			if match[8] >= 0 {
				upper = s[match[8]:match[9]]
			}
			event, err := makeEvent(scope, s[match[4]:match[5]], s[match[6]:match[7]], upper, false)
			if err != nil {
				return nil, err
			}
			if strings.HasPrefix(scope, "其他") {
				if except := rrrExceptClause.FindStringSubmatch(orig[:match[2]]); except != nil {
					event.Exclusions = except[1]
				}
			}
			events = append(events, event)
		}
		for _, match := range rrrPeerLevel.FindAllStringSubmatchIndex(s, -1) {
			event, err := makeEvent(orig[match[2]:match[3]], "下调", s[match[4]:match[5]], "", true)
			if err != nil {
				return nil, err
			}
			events = append(events, event)
		}
		for _, match := range rrrTargetChange.FindAllStringSubmatchIndex(s, -1) {
			prefix := orig[:match[0]]
			upper := ""
			if match[4] >= 0 {
				upper = s[match[4]:match[5]]
			}
			event, err := makeEvent(rrrScopeBefore(prefix), "下调", s[match[2]:match[3]], upper, strings.Contains(prefix, "额外"))
			if err != nil {
				return nil, err
			}
			events = append(events, event)
		}
		if payIn := rrrPayInTranches.FindStringSubmatch(s); payIn != nil {
			// 2008年6月公告：总幅度1个百分点，于两个日期分别按0.5个百分点缴款。
			if len(events)-before != 1 || len(rrrMagnitude.FindAllString(s, -1)) != 2 {
				return nil, fmt.Errorf("分批缴款日期或幅度无法识别")
			}
			total := events[before]
			action := "下调"
			if total.ChangePPLower > 0 {
				action = "上调"
			}
			lo, hi, err := rrrChange(action, payIn[3], "")
			if err != nil || math.Abs(lo*2-total.ChangePPLower) > 1e-8 || total.ChangePPLower != total.ChangePPUpper {
				return nil, fmt.Errorf("分批缴款幅度与总调整不一致")
			}
			first, err := rrrDateValue(rrrDate.FindStringSubmatch(payIn[1]), pubDate)
			if err != nil {
				return nil, err
			}
			day, _ := strconv.Atoi(payIn[2])
			second := fmt.Sprintf("%s%02d", first[:6], day)
			if _, err := time.Parse("20060102", second); err != nil || second <= first {
				return nil, fmt.Errorf("分批缴款日期无效: %s", second)
			}
			events = events[:before]
			for j, date := range []string{first, second} {
				event := total
				event.EffectiveDate, event.EffectiveDateBasis = date, "explicit-phased-dates"
				event.ChangePPLower, event.ChangePPUpper = lo, hi
				event.TrancheIndex, event.TrancheCount = j+1, 2
				events = append(events, event)
			}
		} else if strings.Contains(s, "分两次") {
			parts := rrrPhasedChange.FindAllStringSubmatch(s, -1)
			dates := rrrDate.FindAllStringSubmatch(s, -1)
			if len(events)-before != 1 || len(parts) != 1 || len(dates) != 2 || len(rrrMagnitude.FindAllString(s, -1)) != 2 {
				return nil, fmt.Errorf("分批降准日期或幅度无法识别")
			}
			total := events[before]
			lo, hi, err := rrrChange(parts[0][1], parts[0][2], "")
			if err != nil || math.Abs(lo*2-total.ChangePPLower) > 1e-8 || total.ChangePPLower != total.ChangePPUpper {
				return nil, fmt.Errorf("分批降准幅度与总调整不一致")
			}
			events = events[:before]
			for j, date := range dates {
				event := total
				event.EffectiveDate, err = rrrDateValue(date, pubDate)
				if err != nil {
					return nil, err
				}
				event.EffectiveDateBasis = "explicit-phased-dates"
				event.ChangePPLower, event.ChangePPUpper = lo, hi
				event.TrancheIndex, event.TrancheCount = j+1, 2
				events = append(events, event)
			}
		} else if len(events)-before != len(rrrMagnitude.FindAllString(s, -1)) {
			return nil, fmt.Errorf("准备金率调整语句未完整识别")
		}
		previousStart = before
	}
	if len(events) == 0 {
		return nil, fmt.Errorf("准备金率决策公告未识别到调整")
	}
	return events, nil
}

// scanRRR 只扫描检查点当日及之后发布的新决策；同日重扫以免漏掉稍后发布的公告。
func (c *Client) scanRRR(ctx context.Context, cutoff string, knownSources map[string]bool) (RRRResult, error) {
	result := RRRResult{Events: []RRREvent{}, ListSource: c.origin + rrrNewsPath}
	address := result.ListSource
	seenPages, seenLinks, seenEvents := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for source := range knownSources {
		seenLinks[source] = true
	}
	// 目录实时读取，避免分页缓存错位后仍推进持久检查点；只需检查最新的少量页面。
	listingClient := *c
	listingClient.Refresh = true
	for page := 0; page < 500; page++ {
		if seenPages[address] {
			return result, fmt.Errorf("准备金率新闻目录分页循环")
		}
		seenPages[address] = true
		doc, fetched, err := listingClient.get(ctx, address)
		if err != nil {
			return result, err
		}
		if page == 0 {
			result.ListFetchedAt = &fetched
		}
		result.ScannedPages = page + 1
		maxDate, count := "", 0
		var parseErr error
		doc.Find(".newslist_style a[href]").Each(func(_ int, a *goquery.Selection) {
			if parseErr != nil {
				return
			}
			date := strings.ReplaceAll(repoListingDate.FindString(a.Closest("td").Find(".hui12").Text()), "-", "")
			if _, err := time.Parse("20060102", date); err != nil {
				parseErr = fmt.Errorf("新闻目录缺少有效日期")
				return
			}
			count++
			if date > maxDate {
				maxDate = date
			}
			title := compact(a.AttrOr("title", a.Text()))
			if date < cutoff || !isRRRDecision(title) {
				return
			}
			source, err := c.resolve(address, a.AttrOr("href", ""))
			if err != nil {
				parseErr = err
				return
			}
			if seenLinks[source] {
				return
			}
			seenLinks[source] = true
			report, fetched, err := c.get(ctx, source)
			if err != nil {
				parseErr = err
				return
			}
			events, err := parseRRR(report, title)
			if err != nil {
				parseErr = fmt.Errorf("%s: %w", source, err)
				return
			}
			result.ScannedAnnouncements++
			for _, event := range events {
				event.Source, event.FetchedAt = source, fetched
				key := fmt.Sprintf("%s|%s|%s|%g|%g|%t", event.EffectiveDate, event.Scope, event.Exclusions, event.ChangePPLower, event.ChangePPUpper, event.Additional)
				if !seenEvents[key] {
					seenEvents[key] = true
					result.Events = append(result.Events, event)
				}
			}
		})
		if parseErr != nil {
			return result, parseErr
		}
		if count == 0 {
			return result, fmt.Errorf("新闻目录为空或版式变化")
		}
		// 全页均早于起点才停止，避免置顶旧新闻造成提前结束。
		if maxDate < cutoff {
			sort.SliceStable(result.Events, func(i, j int) bool { return result.Events[i].EffectiveDate < result.Events[j].EffectiveDate })
			return result, nil
		}
		next := ""
		var nextErr error
		doc.Find("a").Each(func(_ int, a *goquery.Selection) {
			if compact(a.Text()) == "下一页" {
				href := a.AttrOr("tagname", a.AttrOr("href", ""))
				if href != "" && !strings.HasPrefix(href, "[") {
					next, nextErr = c.resolve(address, href)
				}
			}
		})
		if nextErr != nil {
			return result, nextErr
		}
		if next == "" {
			return result, fmt.Errorf("新闻目录尚未越过增量检查点且缺少下一页")
		}
		address = next
	}
	return result, fmt.Errorf("准备金率新闻目录超过500页")
}
