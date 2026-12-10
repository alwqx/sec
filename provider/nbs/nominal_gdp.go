package nbs

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

// NominalGDPObservation 是一个季度的现价（名义）GDP。
type NominalGDPObservation struct {
	Period string `json:"period"`
	// Value 是现价当季值（亿元），YTDValue 是现价累计值（亿元）；缺失为 null。
	Value    *float64 `json:"value"`
	YTDValue *float64 `json:"ytd_value"`
	Status   string   `json:"status"`
}

// NominalGDPResult 是国家统计局季度发布库「国内生产总值（现价）」的当季值与累计值。
type NominalGDPResult struct {
	Region       string                  `json:"region"`
	Frequency    string                  `json:"frequency"`
	PriceBasis   string                  `json:"price_basis"`
	Begin        string                  `json:"begin"`
	End          string                  `json:"end"`
	ValueUnit    string                  `json:"value_unit"`
	DataVersion  string                  `json:"data_version"`
	Series       []GDPSeries             `json:"series"`
	Observations []NominalGDPObservation `json:"observations"`
	Note         string                  `json:"note"`
}

const nominalGDPCatalog = "国内生产总值(现价)"

var nominalGDPIndicators = []gdpIndicator{{"nominal-value", "国内生产总值当季值(亿元)", "亿元"}, {"nominal-ytd-value", "国内生产总值累计值(亿元)", "亿元"}}

// NominalGDP 查询季度现价 GDP 的当季值和累计值。数值是查询时可见的最新修订版本，历史期次可能经过年度核实修订。
func (c *Client) NominalGDP(ctx context.Context, req *GDPRequest) (*NominalGDPResult, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	group, catalogs, err := c.accountsCatalogs(ctx)
	if err != nil {
		return nil, err
	}
	catalog, err := findNode(catalogs, nominalGDPCatalog)
	if err != nil {
		return nil, err
	}
	var metadata struct {
		Data struct {
			Total int `json:"total"`
			List  []struct {
				series
				Annotation string `json:"i_annotation"`
			} `json:"list"`
		} `json:"data"`
	}
	if _, err := c.request(ctx, "/new/queryIndicatorsByCid", url.Values{"cid": {catalog.ID}, "pageSize": {"1000"}}, nil, &metadata); err != nil {
		return nil, err
	}
	if metadata.Data.Total > len(metadata.Data.List) {
		return nil, fmt.Errorf("现价GDP指标列表不完整")
	}
	result := &NominalGDPResult{Region: "CN", Frequency: "quarterly", PriceBasis: "nominal", Begin: req.Begin, End: req.End, ValueUnit: "亿元", DataVersion: "latest-available", Series: []GDPSeries{}, Observations: []NominalGDPObservation{},
		Note: "现价（名义）GDP，按当年价格计算，累计值由当季值相加得到。数值为查询时可见的最新修订版本，历史期次可能经过年度最终核实修订；接口不提供逐期公布日期。缺失为null，不以不变价金额代替。"}
	ids := []string{}
	for _, indicator := range nominalGDPIndicators {
		var found *GDPSeries
		for _, s := range metadata.Data.List {
			if compact(s.Name) != indicator.name {
				continue
			}
			if found != nil || s.ID == "" {
				return nil, fmt.Errorf("现价GDP指标重复或标识为空: %s", indicator.name)
			}
			found = &GDPSeries{Key: indicator.key, CatalogID: catalog.ID, SeriesID: s.ID, SeriesName: s.Name, Unit: indicator.unit, Annotation: s.Annotation, Source: baseURL + "/stream/esData"}
		}
		if found == nil {
			return nil, fmt.Errorf("现价GDP缺少指标: %s", indicator.name)
		}
		result.Series = append(result.Series, *found)
		ids = append(ids, found.SeriesID)
	}
	begin, _ := quarterOrdinal(req.Begin)
	end, _ := quarterOrdinal(req.End)
	byPeriod := map[string]*NominalGDPObservation{}
	for q := begin; q <= end; q++ {
		result.Observations = append(result.Observations, NominalGDPObservation{Period: quarterPeriod(q)})
	}
	for i := range result.Observations {
		byPeriod[result.Observations[i].Period] = &result.Observations[i]
	}
	code := func(q string) string { return q[:4] + "0" + q[5:] + "SS" }
	body := map[string]any{"cid": catalog.ID, "rootId": group.ID, "indicatorIds": ids, "daCatalogId": "", "das": []map[string]string{{"text": "全国", "value": "000000000000"}}, "dts": []string{code(req.Begin) + "-" + code(req.End)}, "showType": 1}
	var response struct {
		Data []valueRow `json:"data"`
	}
	fetched, err := c.request(ctx, "/stream/esData", nil, body, &response)
	if err != nil {
		return nil, err
	}
	if err := mergeNominalGDP(response.Data, result.Series, byPeriod); err != nil {
		return nil, err
	}
	for i := range result.Series {
		result.Series[i].FetchedAt = fetched
	}
	for i := range result.Observations {
		item := &result.Observations[i]
		item.Status = "complete"
		if item.Value == nil || item.YTDValue == nil {
			item.Status = "missing-values"
		}
	}
	return result, nil
}

// accountsCatalogs 返回季度数据「国民经济核算」分组及其下的目录。
func (c *Client) accountsCatalogs(ctx context.Context) (node, []node, error) {
	tree := func(parent string) ([]node, error) {
		var response struct {
			Data []node `json:"data"`
		}
		params := url.Values{"code": {"2"}}
		if parent != "" {
			params.Set("pid", parent)
		}
		_, err := c.request(ctx, "/new/queryIndexTreeAsync", params, nil, &response)
		return response.Data, err
	}
	roots, err := tree("")
	if err != nil {
		return node{}, nil, err
	}
	quarterly, err := findNode(roots, "季度数据")
	if err != nil {
		return node{}, nil, err
	}
	groups, err := tree(quarterly.ID)
	if err != nil {
		return node{}, nil, err
	}
	group, err := findNode(groups, "国民经济核算")
	if err != nil {
		return node{}, nil, err
	}
	catalogs, err := tree(group.ID)
	return group, catalogs, err
}

func mergeNominalGDP(rows []valueRow, selected []GDPSeries, items map[string]*NominalGDPObservation) error {
	seen := map[string]bool{}
	for _, row := range rows {
		if len(row.Code) != 8 || !strings.HasSuffix(row.Code, "SS") || row.Code[4] != '0' {
			return fmt.Errorf("无效的GDP季度编码: %s", row.Code)
		}
		period := row.Code[:4] + "Q" + row.Code[5:6]
		if _, err := quarterOrdinal(period); err != nil {
			return err
		}
		if seen[period] {
			return fmt.Errorf("现价GDP返回重复季度: %s", period)
		}
		seen[period] = true
		item := items[period]
		if item == nil {
			continue
		}
		for _, s := range selected {
			found := false
			for _, v := range row.Values {
				if v.ID != s.SeriesID || v.Area != "000000000000" {
					continue
				}
				if found {
					return fmt.Errorf("现价GDP返回重复观测值: %s %s", period, s.SeriesName)
				}
				found = true
				n, err := parseNumber(v.Value)
				if err != nil {
					return fmt.Errorf("%s %s: %w", period, s.SeriesName, err)
				}
				if n != nil && *n <= 0 {
					return fmt.Errorf("现价GDP非正: %s", period)
				}
				switch s.Key {
				case "nominal-value":
					item.Value = n
				case "nominal-ytd-value":
					item.YTDValue = n
				}
			}
		}
	}
	return nil
}
