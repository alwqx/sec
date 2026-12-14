package fred

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

const (
	// FedTargetRateSeriesID 是 FRED 收录的美联储联邦基金单一目标利率历史序列（1982-09-27 至 2008-12-15，已停更）。
	FedTargetRateSeriesID = "DFEDTAR"
	// FedTargetRateRegime 显式标识该序列为 2008-12-16 之前的单一目标利率机制，区别于 provider/federalreserve 的目标区间（target_range）。
	FedTargetRateRegime = "single_target"
	// FedTargetRateStartDate 是 DFEDTAR 序列的历史起点（YYYY-MM-DD）。
	FedTargetRateStartDate = "1982-09-27"
	// FedTargetRateEndDate 是 DFEDTAR 序列的历史终点（YYYY-MM-DD）；次日（2008-12-16）起美联储切换为目标区间机制。
	FedTargetRateEndDate = "2008-12-15"
)

// FedTargetRateRequest 定义 DFEDTAR 单一目标利率查询的可选闭区间日期范围。
// 传入 nil 或字段留空时，按快照的实际有效覆盖区间返回全量历史；
// 非空日期支持 YYYYMMDD 或 YYYY-MM-DD 格式，且必须落在 1982-09-27 至 2008-12-15 之间。
type FedTargetRateRequest struct {
	Begin string `json:"begin,omitempty"`
	End   string `json:"end,omitempty"`
}

func parseFedTargetRateDate(raw string) (string, error) {
	for _, layout := range []string{"20060102", "2006-01-02"} {
		if parsed, err := time.Parse(layout, raw); err == nil && parsed.Format(layout) == raw {
			return parsed.Format("2006-01-02"), nil
		}
	}
	return "", fmt.Errorf("无效日期 %q，请使用YYYYMMDD或YYYY-MM-DD", raw)
}

func (r *FedTargetRateRequest) normalizedBounds() (beginDate, endDate string, err error) {
	if r == nil {
		return "", "", nil
	}
	if r.Begin != "" {
		beginDate, err = parseFedTargetRateDate(r.Begin)
		if err != nil {
			return "", "", err
		}
		if beginDate < FedTargetRateStartDate {
			return "", "", fmt.Errorf("DFEDTAR 单一目标利率最早支持%s", FedTargetRateStartDate)
		}
		if beginDate > FedTargetRateEndDate {
			return "", "", fmt.Errorf("DFEDTAR 单一目标利率截至%s，2008-12-16起已切换为目标区间机制", FedTargetRateEndDate)
		}
	}
	if r.End != "" {
		endDate, err = parseFedTargetRateDate(r.End)
		if err != nil {
			return "", "", err
		}
		if endDate < FedTargetRateStartDate {
			return "", "", fmt.Errorf("DFEDTAR 单一目标利率最早支持%s", FedTargetRateStartDate)
		}
		if endDate > FedTargetRateEndDate {
			return "", "", fmt.Errorf("DFEDTAR 单一目标利率截至%s，2008-12-16起已切换为目标区间机制", FedTargetRateEndDate)
		}
	}
	if beginDate != "" && endDate != "" && beginDate > endDate {
		return "", "", fmt.Errorf("开始日期不能晚于截至日期")
	}
	return beginDate, endDate, nil
}

// Validate 校验 DFEDTAR 查询请求的日期格式与 1982-09-27 ~ 2008-12-15 机制边界。
func (r *FedTargetRateRequest) Validate() error {
	_, _, err := r.normalizedBounds()
	return err
}

// FedTargetRateEvent 记录 DFEDTAR 单一目标利率序列中的起点或利率变更事件。
// EffectiveDate 为 FRED 的 observation_date（有效观测日），不推断 FOMC 声明公布时间（PublishedAt 恒为 nil）。
type FedTargetRateEvent struct {
	EffectiveDate         string     `json:"effective_date"`
	RatePercent           float64    `json:"rate_percent"`
	RawValue              string     `json:"raw_value"`
	PreviousEffectiveDate string     `json:"previous_effective_date,omitempty"`
	ChangeBasisPoints     *float64   `json:"change_basis_points"`
	PublishedAt           *time.Time `json:"published_at"`
}

// FedTargetRateResult 是美联储单一目标利率历史序列 DFEDTAR（1982-09-27 至 2008-12-15）的解析结果。
// Regime 恒为 "single_target"，显式区别于 provider/federalreserve 自 2008-12-16 起的 target_range 机制，禁止跨机制混拼。
type FedTargetRateResult struct {
	Region           string               `json:"region"`
	Indicator        string               `json:"indicator"`
	SeriesID         string               `json:"series_id"`
	Regime           string               `json:"regime"`
	Frequency        string               `json:"frequency"`
	DateBasis        string               `json:"date_basis"`
	Unit             string               `json:"unit"`
	Begin            string               `json:"begin"`
	End              string               `json:"end"`
	Publisher        string               `json:"publisher"`
	Source           string               `json:"source"`
	SourceURL        string               `json:"source_url"`
	SeriesSource     string               `json:"series_source"`
	FetchedAt        time.Time            `json:"fetched_at"`
	DataVersion      string               `json:"data_version"`
	PublishedAt      *time.Time           `json:"published_at"`
	RevisionID       *string              `json:"revision_id"`
	ObservationCount int                  `json:"observation_count"`
	Baseline         *FedTargetRateEvent  `json:"baseline,omitempty"`
	Current          *FedTargetRateEvent  `json:"current,omitempty"`
	Events           []FedTargetRateEvent `json:"events"`
	Note             string               `json:"note"`
}

type fedTargetRateSnapshot struct {
	firstDate  string
	lastDate   string
	validDates []string
	events     []FedTargetRateEvent
}

func (c *Client) targetRateEndpoint() string {
	if c != nil && c.fedTargetRateEndpoint != "" {
		return c.fedTargetRateEndpoint
	}
	return fredSeriesCSVURL(FedTargetRateSeriesID)
}

// FedTargetRate 拉取并解析 FRED 单一目标利率历史序列 DFEDTAR（1982-09-27 ~ 2008-12-15），提取利率变更事件。
// 零值 &Client{} 可直接调用并安全回退至默认 FRED 地址；CacheDir 为空时不读写本地磁盘缓存。
func (c *Client) FedTargetRate(ctx context.Context, req *FedTargetRateRequest) (*FedTargetRateResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	beginDate, endDate, err := req.normalizedBounds()
	if err != nil {
		return nil, err
	}
	if c == nil {
		c = &Client{}
	}
	endpoint := c.targetRateEndpoint()
	var snap *fedTargetRateSnapshot
	raw, fetched, err := c.csvSnapshot(ctx, endpoint, "dfedtar.json", func(raw string) error {
		parsed, parseErr := parseFedTargetRateCSV(raw)
		if parseErr != nil {
			return parseErr
		}
		snap = parsed
		return nil
	})
	if err != nil {
		return nil, err
	}
	if snap == nil {
		if snap, err = parseFedTargetRateCSV(raw); err != nil {
			return nil, err
		}
	}

	if beginDate == "" {
		beginDate = snap.firstDate
	}
	if endDate == "" {
		endDate = snap.lastDate
	}
	if beginDate > endDate {
		if req != nil && req.Begin != "" && req.End == "" {
			endDate = beginDate
		} else {
			beginDate = endDate
		}
	}

	result := &FedTargetRateResult{
		Region:       "US",
		Indicator:    "target-rate",
		SeriesID:     FedTargetRateSeriesID,
		Regime:       FedTargetRateRegime,
		Frequency:    "daily",
		DateBasis:    "observation-date",
		Unit:         "%",
		Begin:        beginDate,
		End:          endDate,
		Publisher:    "Board of Governors of the Federal Reserve System (US)",
		Source:       "FRED",
		SourceURL:    endpoint,
		SeriesSource: "https://fred.stlouisfed.org/series/" + FedTargetRateSeriesID,
		FetchedAt:    fetched,
		DataVersion:  "latest-available",
		Events:       []FedTargetRateEvent{},
		Note:         "DFEDTAR 为 FRED 收录的美联储单一目标利率历史序列（1982-09-27 至 2008-12-15，已停更），原始数据为 7 天/周日历日阶梯序列；本结果显式标记 regime=single_target 并按有效观测压缩提取利率变更事件（events），禁止与 provider/federalreserve 自 2008-12-16 起的目标区间（target_range）跨机制混拼。首条有效观测作为序列起点保留且不伪造前值或调息幅度（previous_effective_date 为空、change_basis_points=null）；缺失单元格（. 或空字符串）直接跳过而不产生虚假变更事件。effective_date 为 FRED observation_date（有效观测日），不推断 FOMC 声明公布时刻，published_at/revision_id 恒为 null。",
	}

	for _, d := range snap.validDates {
		if d < beginDate {
			continue
		}
		if d > endDate {
			break
		}
		result.ObservationCount++
	}

	for i := range snap.events {
		ev := snap.events[i]
		if ev.EffectiveDate > endDate {
			break
		}
		evCopy := cloneFedTargetRateEvent(ev)
		result.Current = &evCopy
		if ev.EffectiveDate < beginDate {
			baseCopy := cloneFedTargetRateEvent(ev)
			result.Baseline = &baseCopy
		} else {
			result.Events = append(result.Events, cloneFedTargetRateEvent(ev))
		}
	}

	return result, nil
}

func cloneFedTargetRateEvent(ev FedTargetRateEvent) FedTargetRateEvent {
	if ev.ChangeBasisPoints != nil {
		v := *ev.ChangeBasisPoints
		ev.ChangeBasisPoints = &v
	}
	if ev.PublishedAt != nil {
		t := *ev.PublishedAt
		ev.PublishedAt = &t
	}
	return ev
}

// parseFedTargetRateCSV 校验完整 DFEDTAR CSV 并提取利率变更事件：
// - 兼容 observation_date 与 DATE 表头（及 UTF-8 BOM），允许列顺序变化；
// - 严格校验列数、列名、严格升序合法 YYYY-MM-DD 日期与有限非负数值；
// - 跳过 "." 与空字符串缺失单元格，不因缺失产生虚假变更事件；
// - 首条有效观测作为序列起点，PreviousEffectiveDate 为空且 ChangeBasisPoints 为 nil；
// - 后续仅当利率变化时产出事件，基点变化保留 0.01 bp 精度以无损还原历史上 1/16%（6.25 bp）与 1/8%（12.5 bp）调整。
func parseFedTargetRateCSV(raw string) (*fedTargetRateSnapshot, error) {
	reader := csv.NewReader(strings.NewReader(raw))
	header, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("读取FRED %s CSV表头失败: %w", FedTargetRateSeriesID, err)
	}
	if len(header) != 2 {
		return nil, fmt.Errorf("FRED %s CSV列数异常", FedTargetRateSeriesID)
	}
	columns := map[string]int{}
	for i, name := range header {
		if i == 0 {
			name = strings.TrimPrefix(name, "\ufeff")
		}
		if name == "DATE" {
			name = "observation_date"
		}
		if name != "observation_date" && name != FedTargetRateSeriesID {
			return nil, fmt.Errorf("FRED %s 返回未知列: %s", FedTargetRateSeriesID, name)
		}
		if _, exists := columns[name]; exists {
			return nil, fmt.Errorf("FRED %s 返回重复列: %s", FedTargetRateSeriesID, name)
		}
		columns[name] = i
	}
	dateCol := columns["observation_date"]
	valCol := columns[FedTargetRateSeriesID]

	snap := &fedTargetRateSnapshot{
		validDates: []string{},
		events:     []FedTargetRateEvent{},
	}
	prevRowDate := ""
	hasPrevValid := false
	prevRate := 0.0
	prevEventDate := ""

	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("读取FRED %s CSV失败: %w", FedTargetRateSeriesID, err)
		}
		dateText := row[dateCol]
		parsedDate, err := time.Parse("2006-01-02", dateText)
		if err != nil || parsedDate.Format("2006-01-02") != dateText {
			return nil, fmt.Errorf("FRED %s 返回无效日期: %s", FedTargetRateSeriesID, dateText)
		}
		if prevRowDate != "" && dateText <= prevRowDate {
			return nil, fmt.Errorf("FRED %s 返回重复或乱序日期: %s", FedTargetRateSeriesID, dateText)
		}
		prevRowDate = dateText

		rawVal := row[valCol]
		trimmed := strings.TrimSpace(rawVal)
		if trimmed == "" || trimmed == "." {
			continue
		}
		if dateText < FedTargetRateStartDate || dateText > FedTargetRateEndDate {
			return nil, fmt.Errorf("FRED %s 返回超出单一目标利率区间(%s~%s)的有效观测日期: %s", FedTargetRateSeriesID, FedTargetRateStartDate, FedTargetRateEndDate, dateText)
		}
		rate, err := strconv.ParseFloat(trimmed, 64)
		if err != nil || math.IsNaN(rate) || math.IsInf(rate, 0) || rate < 0 || math.Signbit(rate) {
			return nil, fmt.Errorf("FRED %s 返回无效利率数值: %s %q", FedTargetRateSeriesID, dateText, rawVal)
		}

		if snap.firstDate == "" {
			snap.firstDate = dateText
		}
		snap.lastDate = dateText
		snap.validDates = append(snap.validDates, dateText)

		if !hasPrevValid {
			snap.events = append(snap.events, FedTargetRateEvent{
				EffectiveDate: dateText,
				RatePercent:   rate,
				RawValue:      rawVal,
			})
			hasPrevValid = true
			prevRate = rate
			prevEventDate = dateText
			continue
		}

		if rate != prevRate {
			// 与 provider/federalreserve 一致，保留 0.01 bp 精度以精确表达 1980s 的 6.25 bp / 12.5 bp 等分数基点调整。
			change := math.Round((rate-prevRate)*10000) / 100
			if change == 0 {
				change = 0
			}
			snap.events = append(snap.events, FedTargetRateEvent{
				EffectiveDate:         dateText,
				RatePercent:           rate,
				RawValue:              rawVal,
				PreviousEffectiveDate: prevEventDate,
				ChangeBasisPoints:     &change,
			})
			prevRate = rate
			prevEventDate = dateText
		}
	}

	if len(snap.events) == 0 {
		return nil, fmt.Errorf("FRED未返回 %s 的有效历史", FedTargetRateSeriesID)
	}
	return snap, nil
}
