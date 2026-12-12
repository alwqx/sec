package nea

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/PuerkitoBio/goquery"
)

// EarliestMonth 是国家能源局官网静态栏目列表中最早可稳定发现并解析的所属月份（2011年11月）。
// 更早的 2010—2011 年 10 月稿件未收录在官网静态栏目列表中。
const EarliestMonth = "201111"

// ElectricityRequest 查询国家能源局全社会用电量月度数据，月份格式 YYYYMM。
type ElectricityRequest struct {
	Begin   string
	End     string
	Sectors bool
}

func (r *ElectricityRequest) Validate() error {
	if r == nil {
		return fmt.Errorf("全社会用电量查询请求不能为空")
	}
	for _, p := range []string{r.Begin, r.End} {
		d, err := time.Parse("200601", p)
		if err != nil || d.Format("200601") != p {
			return fmt.Errorf("无效月份: %s", p)
		}
	}
	if r.Begin > r.End {
		return fmt.Errorf("开始月份不能晚于截至月份")
	}
	if r.Begin < EarliestMonth {
		return fmt.Errorf("国家能源局列表页可追溯的全社会用电量最早自 %s 起，更早历史未收录在官网静态栏目列表中", EarliestMonth)
	}
	if r.End > time.Now().In(time.FixedZone("CST", 8*3600)).Format("200601") {
		return fmt.Errorf("截至月份不能晚于当前北京时间月份")
	}
	return nil
}

// SectorMetric 是按第一/第二/第三产业及城乡居民生活拆分的用电量与同比增速。
type SectorMetric struct {
	Key   string   `json:"key"`
	Name  string   `json:"name"`
	Value *float64 `json:"value"`
	YoY   *float64 `json:"yoy_percent"`
}

// ElectricityObservation 是单个月份的全社会用电量观测结果，保留单月与年初累计两种所属期。
type ElectricityObservation struct {
	Period         string         `json:"period"`
	Value          *float64       `json:"value"`
	YoY            *float64       `json:"yoy_percent"`
	YTDPeriod      string         `json:"ytd_period"`
	YTDValue       *float64       `json:"ytd_value"`
	YTDGrowth      *float64       `json:"ytd_yoy_percent"`
	MonthlySectors []SectorMetric `json:"monthly_sectors,omitempty"`
	YTDSectors     []SectorMetric `json:"ytd_sectors,omitempty"`
	Source         string         `json:"source"`
	Title          string         `json:"title"`
	PublishedAt    *time.Time     `json:"published_at"`
	PublishedDate  string         `json:"published_date"`
	FetchedAt      *time.Time     `json:"fetched_at"`
	Status         string         `json:"status"`
	Note           string         `json:"note"`
}

// ElectricityResult 是国家能源局全社会用电量查询结果。
type ElectricityResult struct {
	Region             string                   `json:"region"`
	Frequency          string                   `json:"frequency"`
	Measurement        string                   `json:"measurement"`
	Unit               string                   `json:"unit"`
	GrowthUnit         string                   `json:"growth_unit"`
	PriceBasis         string                   `json:"price_basis"`
	SeasonallyAdjusted bool                     `json:"seasonally_adjusted"`
	Annualized         bool                     `json:"annualized"`
	DataVersion        string                   `json:"data_version"`
	Begin              string                   `json:"begin"`
	End                string                   `json:"end"`
	Sectors            bool                     `json:"sectors"`
	Observations       []ElectricityObservation `json:"observations"`
	Note               string                   `json:"note"`
}

// primaryChannels 覆盖 2023 年至今全部已发布月份以及 2014—2022 年绝大部分月份。
var primaryChannels = []string{
	"/sjzz/ghs/index.htm", // 发展规划司（主发布司局，2014-03 起）
	"/xwfb/index.htm",     // 新闻发布（2020-12 起）
}

// archiveChannels 用于补齐 2011-11 至 2022-12 期间规划司与新闻发布列表未收录的历史月份。
var archiveChannels = []string{
	"/news/jwzdt.htm",     // 局网站动态（补齐 2021-10、2022-06 等）
	"/sjzz/dls/index.htm", // 电力司（补齐 2017-06）
	"/policy/qt.htm",      // 政务公开-其他（覆盖 2012-02 至 2016-10）
	"/sjzz/zhs/index.htm", // 综合司（覆盖 2011-11 至 2014-03）
}

type release struct {
	Period        string
	Title         string
	URL           string
	PublishedDate string
}

type datasourceResponse struct {
	Datasource []datasourceItem `json:"datasource"`
}

type datasourceItem struct {
	Title       string `json:"title"`
	ShowTitle   string `json:"showTitle"`
	PublishURL  string `json:"publishUrl"`
	PublishTime string `json:"publishTime"`
}

var (
	htmlTagRE               = regexp.MustCompile(`<[^>]+>`)
	datasourceIDRE          = regexp.MustCompile(`^datasource:([0-9a-fA-F]+)$`)
	releaseTitleRE          = regexp.MustCompile(`^(?:国家能源局发布)?(?:(\d{4})年)?(?:(?:1[-—~～－至](\d{1,2})月份?)|(\d{1,2})月份?)?全社会用电量(?:$|等数据$|同比(?:增长|下降|减少|增加|持平)|(?:再|首)?破万亿|(?:达|达到|为|约)[0-9])`)
	releaseTitleCandidateRE = regexp.MustCompile(`^(?:国家能源局发布)?(?:(\d{4})年)?(?:(?:1[-—~～－至]\d{1,2}月份?)|\d{1,2}月份?)全社会用电量`)
	dateOnlyRE              = regexp.MustCompile(`(\d{4}-\d{2}-\d{2})`)
	sectorAmountRE          = regexp.MustCompile(`(第一产业|第二产业|第三产业|城乡居民生活)(?:用电量)?(?:为|达到|达)?([0-9]+(?:\.[0-9]+)?)亿千瓦时`)
	sectorGrowthRE          = regexp.MustCompile(`^[，,]?(?:同比)?(?:(增长|下降|减少|增加)([0-9]+(?:\.[0-9]+)?)(?:%|％)|(持平|基本持平))`)
	sectorGrowthHintMarkers = []string{"同比", "增长", "下降", "减少", "增加", "持平"}
	sectorStopMarkers       = []string{"；", ";", "。", "其中", "第一产业", "第二产业", "第三产业", "城乡居民生活"}
	sectorKeyByName         = map[string]string{
		"第一产业":   "primary",
		"第二产业":   "secondary",
		"第三产业":   "tertiary",
		"城乡居民生活": "residential",
	}
	sectorOrder = []struct{ key, name string }{
		{"primary", "第一产业"},
		{"secondary", "第二产业"},
		{"tertiary", "第三产业"},
		{"residential", "城乡居民生活"},
	}
	nonElectricityMarkers = []string{"发电设备", "利用小时", "装机容量", "电源新增", "电源工程", "全国电力工业统计数据"}
	commentaryMarkers     = []string{"占全社会用电量", "对全社会用电量", "全社会用电量指标"}
	subSectorMarkers      = []string{"第一产业", "第二产业", "第三产业", "城乡居民", "工业用电量", "高技术及装备制造业", "充换电", "互联网数据服务", "市场交易"}
)

const maxDateDrift = 30 * 24 * time.Hour

func compact(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if !unicode.IsSpace(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func stripHTML(s string) string {
	return strings.TrimSpace(htmlTagRE.ReplaceAllString(s, ""))
}

func titlePeriod(rawTitle, publishDate string) (string, bool) {
	title := compact(stripHTML(rawTitle))
	m := releaseTitleRE.FindStringSubmatch(title)
	if m == nil {
		return "", false
	}
	yearStr, ytdMonthStr, singleMonthStr := m[1], m[2], m[3]
	if yearStr == "" && ytdMonthStr == "" && singleMonthStr == "" {
		return "", false
	}
	pub, err := time.Parse("2006-01-02", publishDate)
	if err != nil {
		return "", false
	}
	var year, month int
	switch {
	case ytdMonthStr != "":
		month, _ = strconv.Atoi(ytdMonthStr)
	case singleMonthStr != "":
		month, _ = strconv.Atoi(singleMonthStr)
	default:
		month = 12
	}
	if month < 1 || month > 12 {
		return "", false
	}
	if yearStr != "" {
		year, _ = strconv.Atoi(yearStr)
	} else {
		year = pub.Year()
		if month > int(pub.Month()) {
			year--
		}
	}
	// 防止无关回顾稿件被误匹配：发布日期不应早于所属月份，也不应滞后超过 6 个月。
	periodStart := time.Date(year, time.Month(month), 1, 0, 0, 0, 0, time.UTC)
	if pub.Before(periodStart) || pub.After(periodStart.AddDate(0, 7, 0)) {
		return "", false
	}
	return fmt.Sprintf("%04d%02d", year, month), true
}

func extractDatasourceURL(doc *goquery.Document) (string, error) {
	var found string
	doc.Find(`ul[data^="datasource:"]`).EachWithBreak(func(_ int, ul *goquery.Selection) bool {
		dataAttr, _ := ul.Attr("data")
		m := datasourceIDRE.FindStringSubmatch(strings.TrimSpace(dataAttr))
		if m == nil {
			return true
		}
		preview, _ := ul.Attr("preview")
		if preview == "" {
			preview = "ds_"
		}
		found = "./" + preview + m[1] + ".json"
		return false
	})
	if found == "" {
		return "", fmt.Errorf("国家能源局栏目页缺少数据源标识")
	}
	return found, nil
}

func (c *Client) discoverChannel(ctx context.Context, channelPath string, strict bool) ([]release, error) {
	pageURL, err := c.resolve(c.base(), channelPath)
	if err != nil {
		return nil, err
	}
	var dsRel string
	doc, _, err := c.getDoc(ctx, c.base(), pageURL, func(doc *goquery.Document) error {
		rel, err := extractDatasourceURL(doc)
		if err != nil {
			return err
		}
		dsRel = rel
		return nil
	})
	if err != nil {
		return nil, err
	}
	if dsRel == "" {
		dsRel, err = extractDatasourceURL(doc)
		if err != nil {
			return nil, err
		}
	}
	var parsed datasourceResponse
	payload, err := c.fetchRaw(ctx, pageURL, dsRel, func(p cachedPayload) error {
		var tmp datasourceResponse
		if err := json.Unmarshal(p.Body, &tmp); err != nil {
			return fmt.Errorf("解析国家能源局栏目列表 JSON 失败: %w", err)
		}
		if len(tmp.Datasource) == 0 {
			return fmt.Errorf("国家能源局栏目列表为空: %s", channelPath)
		}
		parsed = tmp
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(parsed.Datasource) == 0 {
		if err := json.Unmarshal(payload.Body, &parsed); err != nil {
			return nil, fmt.Errorf("解析国家能源局栏目列表 JSON 失败: %w", err)
		}
	}
	out := []release{}
	for _, item := range parsed.Datasource {
		rawTitle := item.ShowTitle
		if rawTitle == "" {
			rawTitle = item.Title
		}
		cleanTitle := compact(stripHTML(rawTitle))
		if !strings.Contains(cleanTitle, "全社会用电量") {
			continue
		}
		pubDate := ""
		if len(item.PublishTime) >= 10 {
			pubDate = item.PublishTime[:10]
		}
		isCandidate := releaseTitleCandidateRE.MatchString(cleanTitle) || releaseTitleRE.MatchString(cleanTitle)
		period, ok := titlePeriod(cleanTitle, pubDate)
		if !ok {
			if strict && isCandidate {
				return nil, fmt.Errorf("国家能源局栏目出现未预期的全社会用电量标题或日期: %s (%s)", cleanTitle, item.PublishTime)
			}
			continue
		}
		if strings.TrimSpace(item.PublishURL) == "" {
			return nil, fmt.Errorf("国家能源局栏目条目缺少链接: %s", cleanTitle)
		}
		resolved, err := c.resolve(pageURL, strings.TrimSpace(item.PublishURL))
		if err != nil {
			return nil, err
		}
		out = append(out, release{
			Period:        period,
			Title:         cleanTitle,
			URL:           resolved,
			PublishedDate: pubDate,
		})
	}
	return out, nil
}

// ElectricityConsumption 查询国家能源局全社会用电量月度及累计数据。
func (c *Client) ElectricityConsumption(ctx context.Context, req *ElectricityRequest) (*ElectricityResult, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	type channelSpec struct {
		path   string
		strict bool
	}
	channels := make([]channelSpec, 0, len(primaryChannels)+len(archiveChannels))
	for _, ch := range primaryChannels {
		channels = append(channels, channelSpec{path: ch, strict: true})
	}
	if req.Begin < "202301" {
		for _, ch := range archiveChannels {
			channels = append(channels, channelSpec{path: ch, strict: false})
		}
	}
	releases := map[string]release{}
	for _, ch := range channels {
		list, err := c.discoverChannel(ctx, ch.path, ch.strict)
		if err != nil {
			return nil, err
		}
		for _, r := range list {
			if r.Period < req.Begin || r.Period > req.End {
				continue
			}
			if old, ok := releases[r.Period]; ok {
				if old.URL != r.URL {
					return nil, fmt.Errorf("国家能源局目录重复所属期 %s: %s 与 %s", r.Period, old.URL, r.URL)
				}
				// 同一链接在不同栏目中的日期可能略有差异，保留较早日期。
				if r.PublishedDate < old.PublishedDate {
					releases[r.Period] = r
				}
				continue
			}
			releases[r.Period] = r
		}
	}

	result := &ElectricityResult{
		Region:       "CN",
		Frequency:    "monthly",
		Measurement:  "electricity-consumption",
		Unit:         "亿千瓦时",
		GrowthUnit:   "%",
		PriceBasis:   "not_applicable",
		DataVersion:  "current-visible-release",
		Begin:        req.Begin,
		End:          req.End,
		Sectors:      req.Sectors,
		Observations: []ElectricityObservation{},
		Note: "全社会用电量（全口径），来自国家能源局官网月度发布稿，未季调；区别于国家统计局规模以上工业发电量。" +
			"1月不单独发布，2月部分年份（如2024、2026年）仅发布1—2月累计，12月仅公布全年累计，均保留空值不拆分、不插值。" +
			"官网静态栏目列表最早可追溯至2011年11月，其中2015年12月、2017年10月、2023年5月、2026年5月列表缺失保留空值。",
	}

	start, _ := time.Parse("200601", req.Begin)
	end, _ := time.Parse("200601", req.End)
	for d := start; !d.After(end); d = d.AddDate(0, 1, 0) {
		period := d.Format("200601")
		ytdPeriod := period[:4] + "01-" + period
		item := ElectricityObservation{
			Period:    period,
			YTDPeriod: ytdPeriod,
			Status:    "missing-release",
			Note:      "当前国家能源局官网栏目列表未检索到该所属期发布稿；保留空值",
		}
		if r, ok := releases[period]; ok {
			var parsed ElectricityObservation
			doc, fetched, err := c.getDoc(ctx, c.base(), r.URL, func(doc *goquery.Document) error {
				obs, err := parseRelease(doc, r)
				if err != nil {
					return fmt.Errorf("%s 全社会用电量发布稿解析失败: %w", r.Period, err)
				}
				parsed = obs
				return nil
			})
			if err != nil {
				return nil, err
			}
			if parsed.Period == "" {
				parsed, err = parseRelease(doc, r)
				if err != nil {
					return nil, fmt.Errorf("%s 全社会用电量发布稿解析失败: %w", r.Period, err)
				}
			}
			parsed.FetchedAt = &fetched
			item = parsed
		} else if period[4:] == "01" {
			item.Note = "1月不单独发布，1月数据并入1—2月累计"
		}
		result.Observations = append(result.Observations, item)
	}
	return result, nil
}

func parseSignedNumber(valStr, dir string) (*float64, error) {
	n, err := strconv.ParseFloat(valStr, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return nil, fmt.Errorf("非有限数值: %s", valStr)
	}
	if dir == "下降" || dir == "减少" {
		n = -n
	}
	return &n, nil
}

func parsePositiveNumber(valStr string) (*float64, error) {
	n, err := strconv.ParseFloat(valStr, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n <= 0 {
		return nil, fmt.Errorf("无效用电量数值: %s", valStr)
	}
	return &n, nil
}

func inDataTable(s *goquery.Selection) bool {
	isData := false
	s.ParentsFiltered("table").EachWithBreak(func(_ int, tbl *goquery.Selection) bool {
		// 旧版模板用单列 1×1 表格包裹正文；统计附表必然包含多行或多列单元格。
		rows := tbl.ChildrenFiltered("tr")
		if rows.Length() == 0 {
			rows = tbl.ChildrenFiltered("tbody,thead").ChildrenFiltered("tr")
		}
		if rows.Length() > 2 {
			isData = true
			return false
		}
		rows.EachWithBreak(func(_ int, tr *goquery.Selection) bool {
			if tr.ChildrenFiltered("td,th").Length() > 1 {
				isData = true
				return false
			}
			return true
		})
		return !isData
	})
	return isData
}

func containsAny(s string, subs []string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func parseRelease(doc *goquery.Document, r release) (ElectricityObservation, error) {
	item := ElectricityObservation{
		Period:        r.Period,
		YTDPeriod:     r.Period[:4] + "01-" + r.Period,
		Source:        r.URL,
		Title:         r.Title,
		PublishedDate: r.PublishedDate,
		Status:        "complete",
	}

	// 1. 校验发布稿标题与目录所属期一致。
	articleTitle, _ := doc.Find(`meta[name="ArticleTitle"]`).Attr("content")
	if strings.TrimSpace(articleTitle) == "" {
		articleTitle = doc.Find(".titles").First().Text()
	}
	articleTitle = compact(stripHTML(articleTitle))
	if articleTitle == "" {
		return item, fmt.Errorf("缺少文章标题")
	}
	if period, ok := titlePeriod(articleTitle, r.PublishedDate); !ok || period != r.Period {
		return item, fmt.Errorf("文章标题 %q 与目录所属期 %s 不符", articleTitle, r.Period)
	}
	item.Title = articleTitle

	// 2. 提取并核验公布时间。
	cst := time.FixedZone("CST", 8*3600)
	if pubText, ok := doc.Find(`meta[name="PubDate"]`).Attr("content"); ok && strings.TrimSpace(pubText) != "" {
		published, err := time.ParseInLocation("2006-01-02 15:04:05", strings.TrimSpace(pubText), cst)
		if err != nil {
			return item, fmt.Errorf("文章公布时间无效: %s", pubText)
		}
		if err := reconcileDate(&item, published.Format("2006-01-02"), r.PublishedDate); err != nil {
			return item, err
		}
		item.PublishedAt = &published
	} else {
		dateStr, _ := doc.Find(`meta[name="publishdate"]`).Attr("content")
		if strings.TrimSpace(dateStr) == "" {
			if m := dateOnlyRE.FindStringSubmatch(doc.Find(".times").First().Text()); m != nil {
				dateStr = m[1]
			}
		}
		dateStr = strings.TrimSpace(dateStr)
		if dateStr != "" {
			if _, err := time.Parse("2006-01-02", dateStr); err != nil {
				return item, fmt.Errorf("文章公布日期无效: %s", dateStr)
			}
			if err := reconcileDate(&item, dateStr, r.PublishedDate); err != nil {
				return item, err
			}
		}
	}

	// 3. 提取正文段落（排除附带统计表，避免表格单元污染正文正则解析）。
	container := doc.Find("#detailContent").First()
	if container.Length() == 0 {
		container = doc.Find(".article-content").First()
	}
	if container.Length() == 0 {
		container = doc.Find("#content").First()
	}
	if container.Length() == 0 {
		return item, fmt.Errorf("缺少正文容器")
	}
	paragraphs := []string{}
	container.Find("p").Each(func(_ int, p *goquery.Selection) {
		if inDataTable(p) {
			return
		}
		if text := compact(p.Text()); text != "" {
			paragraphs = append(paragraphs, text)
		}
	})
	if len(paragraphs) == 0 {
		return item, fmt.Errorf("缺少正文段落")
	}

	year := r.Period[:4]
	month, _ := strconv.Atoi(r.Period[4:])

	monthlyRE := regexp.MustCompile(fmt.Sprintf(
		`^(?:%s年)?%d月份?[，,、](?:我国经济(?:持续|保持)稳定恢复[，,])?(?:全国)?(?:全社会)?用电量(?:再破万亿[，,]?|持续(?:快速)?增长[，,]?)?(?:达到|达|为|约|共计|合计)?([0-9]+(?:\.[0-9]+)?)亿千瓦时[，,]?(?:同比)?(增长|下降|减少|增加)([0-9]+(?:\.[0-9]+)?)(?:%%|％)`,
		year, month,
	))
	var ytdPrefix string
	if month == 12 {
		ytdPrefix = fmt.Sprintf(`(?:(?:%s年)?(?:1[-—~～－至]12月份?|全年)|%s年)`, year, year)
	} else {
		ytdPrefix = fmt.Sprintf(`(?:%s年)?1[-—~～－至]%d月份?`, year, month)
	}
	ytdRE := regexp.MustCompile(fmt.Sprintf(
		`^%s[，,、](?:全国)?全社会用电量(?:累计)?(?:达到|达|为|约|共计|合计)?([0-9]+(?:\.[0-9]+)?)亿千瓦时[，,]?(?:同比)?(增长|下降|减少|增加)([0-9]+(?:\.[0-9]+)?)(?:%%|％)`,
		ytdPrefix,
	))
	monthLeadRE := regexp.MustCompile(fmt.Sprintf(`^(?:%s年)?%d月份?[，,、]`, year, month))
	ytdLeadRE := regexp.MustCompile(fmt.Sprintf(`^%s[，,、]`, ytdPrefix))

	scope := ""
	monthlySectors := map[string]SectorMetric{}
	ytdSectors := map[string]SectorMetric{}

	for _, para := range paragraphs {
		for _, sent := range strings.Split(para, "。") {
			if sent == "" {
				continue
			}
			if containsAny(sent, nonElectricityMarkers) {
				scope = ""
				continue
			}
			hasAmountUnit := strings.Contains(sent, "亿千瓦时") || strings.Contains(sent, "万亿千瓦时")

			if m := monthlyRE.FindStringSubmatch(sent); m != nil {
				if item.Value != nil {
					return item, fmt.Errorf("单月全社会用电量重复出现: %s", sent)
				}
				v, err := parsePositiveNumber(m[1])
				if err != nil {
					return item, err
				}
				g, err := parseSignedNumber(m[3], m[2])
				if err != nil {
					return item, err
				}
				item.Value = v
				item.YoY = g
				scope = "monthly"
			} else if m := ytdRE.FindStringSubmatch(sent); m != nil {
				if item.YTDValue != nil {
					return item, fmt.Errorf("累计全社会用电量重复出现: %s", sent)
				}
				v, err := parsePositiveNumber(m[1])
				if err != nil {
					return item, err
				}
				g, err := parseSignedNumber(m[3], m[2])
				if err != nil {
					return item, err
				}
				item.YTDValue = v
				item.YTDGrowth = g
				scope = "ytd"
			} else if hasAmountUnit && !containsAny(sent, commentaryMarkers) {
				// 任何包含全社会用电量金额或当月/累计开头用电量金额但未能匹配的句式，必须直接报错，不得静默跳过。
				if strings.Contains(sent, "全社会用电量") {
					return item, fmt.Errorf("出现未预期的全社会用电量句式: %s", sent)
				}
				if (monthLeadRE.MatchString(sent) || ytdLeadRE.MatchString(sent)) && strings.Contains(sent, "用电量") && !containsAny(sent, subSectorMarkers) {
					return item, fmt.Errorf("出现未预期的用电量句式: %s", sent)
				}
			}

			// 提取当前所属期（单月或累计）下的分产业与城乡居民生活用电量。
			if scope == "monthly" || scope == "ytd" {
				target := monthlySectors
				if scope == "ytd" {
					target = ytdSectors
				}
				for _, idx := range sectorAmountRE.FindAllStringSubmatchIndex(sent, -1) {
					name := sent[idx[2]:idx[3]]
					valStr := sent[idx[4]:idx[5]]
					key := sectorKeyByName[name]
					if _, exists := target[key]; exists {
						return item, fmt.Errorf("%s分产业用电量重复出现: %s", scope, name)
					}
					v, err := parsePositiveNumber(valStr)
					if err != nil {
						return item, err
					}
					clause := sectorTailClause(sent[idx[1]:])
					var g *float64
					if gm := sectorGrowthRE.FindStringSubmatch(clause); gm != nil {
						if gm[1] != "" {
							g, err = parseSignedNumber(gm[2], gm[1])
							if err != nil {
								return item, err
							}
						}
					} else if containsAny(clause, sectorGrowthHintMarkers) {
						return item, fmt.Errorf("%s分产业 %s 同比句式未预期: %s", scope, name, clause)
					}
					target[key] = SectorMetric{Key: key, Name: name, Value: v, YoY: g}
				}
			}
		}
	}

	// 4. 完整性与加总校验。
	if item.YTDValue == nil || item.YTDGrowth == nil {
		return item, fmt.Errorf("发布稿缺少累计全社会用电量或累计同比")
	}
	if item.Value == nil || item.YoY == nil {
		switch month {
		case 2:
			item.Status = "ytd-only"
			item.Note = "1—2月合并发布，未公布2月单月值"
		case 12:
			item.Status = "ytd-only"
			item.Note = "年度发布稿仅公布全年累计值，未公布12月单月值"
		default:
			return item, fmt.Errorf("发布稿缺少 %d 月单月全社会用电量或同比", month)
		}
	}

	var err error
	if item.MonthlySectors, err = finalizeSectors("单月", monthlySectors, item.Value); err != nil {
		return item, err
	}
	if item.YTDSectors, err = finalizeSectors("累计", ytdSectors, item.YTDValue); err != nil {
		return item, err
	}
	return item, nil
}

func sectorTailClause(tail string) string {
	end := len(tail)
	for _, stop := range sectorStopMarkers {
		if pos := strings.Index(tail, stop); pos >= 0 && pos < end {
			end = pos
		}
	}
	return tail[:end]
}

func reconcileDate(item *ElectricityObservation, articleDate, catalogDate string) error {
	if articleDate == catalogDate {
		return nil
	}
	a, err1 := time.Parse("2006-01-02", articleDate)
	c, err2 := time.Parse("2006-01-02", catalogDate)
	if err1 != nil || err2 != nil {
		return fmt.Errorf("公布日期格式无效: %s / %s", articleDate, catalogDate)
	}
	diff := c.Sub(a)
	if diff < 0 {
		diff = -diff
	}
	if diff > maxDateDrift {
		return fmt.Errorf("文章公布日期 %s 与目录日期 %s 相差过大", articleDate, catalogDate)
	}
	item.PublishedDate = articleDate
	return nil
}

func finalizeSectors(label string, found map[string]SectorMetric, total *float64) ([]SectorMetric, error) {
	if len(found) == 0 {
		return nil, nil
	}
	if len(found) != len(sectorOrder) {
		return nil, fmt.Errorf("%s分产业用电量不完整（仅解析到 %d/4 项）", label, len(found))
	}
	out := make([]SectorMetric, 0, len(sectorOrder))
	sum := 0.0
	for _, spec := range sectorOrder {
		m, ok := found[spec.key]
		if !ok || m.Value == nil {
			return nil, fmt.Errorf("%s缺少分产业用电量: %s", label, spec.name)
		}
		sum += *m.Value
		out = append(out, m)
	}
	// 四项均按亿千瓦时四舍五入取整，加总与全社会总量最多相差几亿千瓦时。
	if total != nil && math.Abs(sum-*total) > 5.0 {
		return nil, fmt.Errorf("%s分产业用电量加总 %.1f 与全社会总量 %.1f 偏差过大", label, sum, *total)
	}
	return out, nil
}
