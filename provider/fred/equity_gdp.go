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
	// EquitySeriesID 是美联储金融账户（Z.1）表 L.103/B.103 的非金融企业部门公司股票负债（市值），百万美元，季末水平，未季调。
	EquitySeriesID = "NCBEILQ027S"
	// NominalGDPSeriesID 是 BEA 名义 GDP，十亿美元，季调折年率。
	NominalGDPSeriesID = "GDP"
	// EquityGDPEarliest 是最早可计算比值的季度：名义 GDP 自 1947Q1 起，满四个季度后才有滚动合计；Z.1 早期只有年末值。
	EquityGDPEarliest = "1947Q4"
)

func fredSeriesCSVURL(id string) string {
	return "https://fred.stlouisfed.org/graph/fredgraph.csv?id=" + id
}

// QuarterValue 是 FRED 单条季度序列的一个值，保留源字符串。
type QuarterValue struct {
	Period   string   `json:"period"`
	Value    *float64 `json:"value"`
	RawValue string   `json:"raw_value"`
}

// EquityGDPSeries 说明一条序列的口径与来源。
type EquityGDPSeries struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Unit      string    `json:"unit"`
	Publisher string    `json:"publisher"`
	Source    string    `json:"source"`
	FetchedAt time.Time `json:"fetched_at"`
}

// EquityGDPResult 是非金融企业股票市值与名义 GDP 的完整历史（按季度排序），由调用方按窗口选取并计算比值。
type EquityGDPResult struct {
	Equity     EquityGDPSeries `json:"equity"`
	GDP        EquityGDPSeries `json:"gdp"`
	EquityRows []QuarterValue  `json:"equity_rows"`
	GDPRows    []QuarterValue  `json:"gdp_rows"`
}

// EquityGDP 读取 NCBEILQ027S 与 GDP 两条季度序列的完整历史（两次 CSV 请求：两者的 FRED 聚合方式不同，合并下载会返回压缩包）。
func (c *Client) EquityGDP(ctx context.Context) (*EquityGDPResult, error) {
	result := &EquityGDPResult{
		Equity: EquityGDPSeries{ID: EquitySeriesID, Title: "Nonfinancial Corporate Business; Corporate Equities; Liability, Level", Unit: "百万美元", Publisher: "美国联邦储备委员会（Federal Reserve Board）Z.1 金融账户", Source: c.equityEndpoint},
		GDP:    EquityGDPSeries{ID: NominalGDPSeriesID, Title: "Gross Domestic Product", Unit: "十亿美元（季调折年率）", Publisher: "美国经济分析局（BEA）", Source: c.nominalGDPEndpoint},
	}
	for _, target := range []struct {
		series *EquityGDPSeries
		rows   *[]QuarterValue
		file   string
	}{{&result.Equity, &result.EquityRows, "equity-ncbeilq027s.json"}, {&result.GDP, &result.GDPRows, "nominal-gdp.json"}} {
		id := target.series.ID
		var rows []QuarterValue
		raw, fetched, err := c.csvSnapshot(ctx, target.series.Source, target.file, func(raw string) error {
			parsed, err := parseQuarterCSV(raw, id)
			rows = parsed
			return err
		})
		if err != nil {
			return nil, err
		}
		if rows == nil {
			if rows, err = parseQuarterCSV(raw, id); err != nil {
				return nil, err
			}
		}
		target.series.FetchedAt = fetched
		*target.rows = rows
	}
	return result, nil
}

// parseQuarterCSV 解析单列季度 CSV；"."、空单元格为缺失，负值、非季初日期、重复季度和未知列报错。
// 只用于名义 GDP、股票市值这类不会为负的水平值；复用于可为负的序列（如净额、差额）时需要放开负值校验。
func parseQuarterCSV(raw, id string) ([]QuarterValue, error) {
	reader := csv.NewReader(strings.NewReader(raw))
	header, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("读取FRED %s CSV表头失败: %w", id, err)
	}
	if len(header) != 2 {
		return nil, fmt.Errorf("FRED %s CSV列数异常", id)
	}
	date := strings.TrimPrefix(header[0], "\ufeff")
	if (date != "observation_date" && date != "DATE") || header[1] != id {
		return nil, fmt.Errorf("FRED返回未知列: %s", strings.Join(header, ","))
	}
	rows := []QuarterValue{}
	seen := map[string]bool{}
	valid := 0
	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("读取FRED %s CSV失败: %w", id, err)
		}
		parsed, err := time.Parse("2006-01-02", row[0])
		if err != nil || parsed.Format("2006-01-02") != row[0] || parsed.Day() != 1 || (int(parsed.Month())-1)%3 != 0 {
			return nil, fmt.Errorf("FRED %s 返回无效季度日期: %s", id, row[0])
		}
		period := fmt.Sprintf("%04dQ%d", parsed.Year(), (int(parsed.Month())-1)/3+1)
		if seen[period] {
			return nil, fmt.Errorf("FRED %s 返回重复季度: %s", id, period)
		}
		seen[period] = true
		item := QuarterValue{Period: period, RawValue: row[1]}
		if text := strings.TrimSpace(row[1]); text != "" && text != "." {
			n, err := strconv.ParseFloat(text, 64)
			if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 {
				return nil, fmt.Errorf("FRED %s 返回无效数值: %s %q", id, period, row[1])
			}
			item.Value = &n
			valid++
		}
		rows = append(rows, item)
	}
	if valid == 0 {
		return nil, fmt.Errorf("FRED未返回 %s 的有效历史", id)
	}
	return rows, nil
}
