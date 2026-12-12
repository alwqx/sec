package nbs

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
)

// VolumeRequest 查询实物量月度指标（铁路货运量、发电量），月份为 YYYYMM。
type VolumeRequest struct{ Begin, End string }

func (r VolumeRequest) Validate() error { return validateMonths(r.Begin, r.End) }

// VolumeObservation 保留官方当月值、年初累计值及两种增速，不用累计值推算缺失的单月值。
type VolumeObservation struct {
	Indicator          string    `json:"indicator"`
	Region             string    `json:"region"`
	Period             string    `json:"period"`
	YTDPeriod          string    `json:"ytd_period"`
	Value              *float64  `json:"value"`
	YTDValue           *float64  `json:"ytd_value"`
	YoY                *float64  `json:"yoy_percent"`
	YTDGrowth          *float64  `json:"ytd_growth_percent"`
	ValueUnit          string    `json:"value_unit"`
	GrowthUnit         string    `json:"growth_unit"`
	SeasonallyAdjusted bool      `json:"seasonally_adjusted"`
	CatalogID          string    `json:"catalog_id"`
	ValueSeriesID      string    `json:"value_series_id"`
	YTDValueSeriesID   string    `json:"ytd_value_series_id"`
	YoYSeriesID        string    `json:"yoy_series_id"`
	YTDGrowthSeriesID  string    `json:"ytd_growth_series_id"`
	Source             string    `json:"source"`
	FetchedAt          time.Time `json:"fetched_at"`
	Note               string    `json:"note,omitempty"`
}

// volumeSpec 描述一个实物量指标在发布库中的目录路径（按名称逐级查找）与四项系列名称。
type volumeSpec struct {
	indicator, title, unit string
	// path 从“月度数据”下一级开始，最后一项是指标所在的叶子目录；第一项作为 esData 的 rootId。
	path []string
	// names 依次为当期值、累计值、同比增长、累计增长，去掉空白后匹配 i_showname。
	names []string
}

var volumeSpecs = map[string]volumeSpec{
	"rail-freight": {
		indicator: "rail-freight", title: "铁路货运量", unit: "万吨",
		path:  []string{"交通运输", "货物运输量"},
		names: []string{"铁路货运量_当期值(万吨)", "铁路货运量_累计值(万吨)", "铁路货运量_同比增长(%)", "铁路货运量_累计增长(%)"},
	},
	"power-generation": {
		indicator: "power-generation", title: "发电量", unit: "亿千瓦时",
		path:  []string{"能源", "能源主要产品产量", "发电量"},
		names: []string{"发电量当期值(亿千瓦时)", "发电量累计值(亿千瓦时)", "发电量同比增长(%)", "发电量累计增长(%)"},
	},
}

const (
	volumeJanNote = "1月未单独发布，1月数据并入2月累计值"
	volumeFebNote = "1—2月合并累计，不是2月单月值"
)

// RailFreight 采集国家统计局发布库的铁路货运量（数据由国铁集团提供）；不混入公路、水运、民航货运量。
func (c *Client) RailFreight(ctx context.Context, req VolumeRequest) ([]VolumeObservation, error) {
	return c.volume(ctx, volumeSpecs["rail-freight"], req)
}

// PowerGeneration 采集国家统计局发布库的规模以上工业发电量；不混入火电、水电等分项。
func (c *Client) PowerGeneration(ctx context.Context, req VolumeRequest) ([]VolumeObservation, error) {
	return c.volume(ctx, volumeSpecs["power-generation"], req)
}

func (c *Client) volume(ctx context.Context, spec volumeSpec, req VolumeRequest) ([]VolumeObservation, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	roots, err := c.tree(ctx, "")
	if err != nil {
		return nil, err
	}
	current, err := findNode(roots, "月度数据")
	if err != nil {
		return nil, err
	}
	var group node
	for i, name := range spec.path {
		children, err := c.tree(ctx, current.ID)
		if err != nil {
			return nil, err
		}
		if current, err = findNode(children, name); err != nil {
			return nil, err
		}
		if i == 0 {
			group = current
		}
	}
	catalog := current
	var metadata struct {
		Data struct {
			Total int      `json:"total"`
			List  []series `json:"list"`
		} `json:"data"`
	}
	if _, err := c.request(ctx, "/new/queryIndicatorsByCid", url.Values{"cid": {catalog.ID}, "pageSize": {"1000"}}, nil, &metadata); err != nil {
		return nil, err
	}
	if metadata.Data.Total > len(metadata.Data.List) {
		return nil, fmt.Errorf("%s指标列表不完整", spec.title)
	}
	selected := make([]series, len(spec.names))
	ids := make([]string, len(spec.names))
	seenIDs := map[string]bool{}
	for i, name := range spec.names {
		for _, s := range metadata.Data.List {
			if compact(s.Name) != name {
				continue
			}
			if selected[i].ID != "" {
				return nil, fmt.Errorf("%s指标重复: %s", spec.title, name)
			}
			selected[i] = s
		}
		if selected[i].ID == "" {
			return nil, fmt.Errorf("%s缺少指标: %s，可能已调整接口", spec.title, name)
		}
		if seenIDs[selected[i].ID] {
			return nil, fmt.Errorf("%s指标 ID 重复", spec.title)
		}
		seenIDs[selected[i].ID] = true
		ids[i] = selected[i].ID
	}
	// 截至月为 1 月时多取同年 2 月，用 2 月累计值判断 1 月是否并入合并发布；多取的月份不输出。
	queryEnd := req.End
	if queryEnd[4:] == "01" {
		queryEnd = queryEnd[:4] + "02"
	}
	body := map[string]any{"cid": catalog.ID, "rootId": group.ID, "indicatorIds": ids, "daCatalogId": "", "das": []map[string]string{{"text": "全国", "value": "000000000000"}}, "dts": []string{req.Begin + "MM-" + queryEnd + "MM"}, "showType": 1}
	var response struct {
		Data []valueRow `json:"data"`
	}
	fetched, err := c.request(ctx, "/stream/esData", nil, body, &response)
	if err != nil {
		return nil, err
	}
	return parseVolume(response.Data, spec, req, catalog.ID, selected, fetched)
}

func parseVolume(rows []valueRow, spec volumeSpec, req VolumeRequest, catalog string, selected []series, fetched time.Time) ([]VolumeObservation, error) {
	if len(selected) != 4 {
		return nil, fmt.Errorf("%s指标元数据不完整", spec.title)
	}
	var items []VolumeObservation
	seen := map[string]bool{}
	// febYTD 记录各年 2 月是否有累计值：只有 2 月累计已发布时，1 月空值才是并入合并发布，否则是一般缺失。
	febYTD := map[string]bool{}
	for _, row := range rows {
		month := strings.TrimSuffix(row.Code, "MM")
		if _, err := time.Parse("200601", month); err != nil || len(month) != 6 {
			return nil, fmt.Errorf("无效的%s月份: %s", spec.title, row.Code)
		}
		if month < req.Begin || (month > req.End && month != req.End[:4]+"02") {
			continue
		}
		if seen[month] {
			return nil, fmt.Errorf("%s返回重复月份: %s", spec.title, month)
		}
		seen[month] = true
		item := VolumeObservation{Indicator: spec.indicator, Region: "CN", Period: month, YTDPeriod: month[:4] + "01-" + month, ValueUnit: spec.unit, GrowthUnit: "%", CatalogID: catalog, ValueSeriesID: selected[0].ID, YTDValueSeriesID: selected[1].ID, YoYSeriesID: selected[2].ID, YTDGrowthSeriesID: selected[3].ID, Source: baseURL + "/stream/esData", FetchedAt: fetched}
		fields := []**float64{&item.Value, &item.YTDValue, &item.YoY, &item.YTDGrowth}
		for i, s := range selected {
			found := false
			for _, v := range row.Values {
				if v.ID != s.ID || v.Area != "000000000000" {
					continue
				}
				if found {
					return nil, fmt.Errorf("%s返回重复观测值: %s %s", spec.title, month, s.Name)
				}
				found = true
				n, err := parseNumber(v.Value)
				if err != nil {
					return nil, fmt.Errorf("%s %s: %w", month, s.Name, err)
				}
				if i < 2 && n != nil && *n < 0 {
					return nil, fmt.Errorf("%s不能为负: %s", spec.title, month)
				}
				*fields[i] = n
			}
		}
		// 1、2 月常合并发布：只标注，不用累计值拆分或插值补齐单月值。
		if month[4:] == "02" {
			febYTD[month[:4]] = item.YTDValue != nil || item.YTDGrowth != nil
			if item.Value == nil && item.YoY == nil && febYTD[month[:4]] {
				item.Note = volumeFebNote
			}
		}
		if month > req.End {
			continue
		}
		items = append(items, item)
	}
	for i := range items {
		item := &items[i]
		if item.Period[4:] == "01" && item.Value == nil && item.YTDValue == nil && item.YoY == nil && item.YTDGrowth == nil && febYTD[item.Period[:4]] {
			item.Note = volumeJanNote
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Period < items[j].Period })
	return items, nil
}
