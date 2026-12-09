package eastmoney

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"sort"
	"strings"
)

const (
	reportBondInfo     = "RPT_BOND_BS_INFO"
	reportBondCBClause = "RPT_BOND_CB_CLAUSE"
	cbondPageSize      = 500
	cbondMaxPages      = 20

	// cbondInfoColumns 是可转债/可交换债基础信息字段。
	cbondInfoColumns = "SECUCODE,SECURITY_CODE,BOND_NAME_ABBR,BOND_NAME,BOND_TYPE,ISSUE_NAME,LISTING_DATE,DELIST_DATE,EXPIRE_DATE,IS_EXPIRE,BOND_RATING,ISSUE_SCALE,REMAINVOL_F"
	// cbondClauseColumns 是转股/换股条款表里的正股（标的股票）与转股价格字段。
	cbondClauseColumns = "SECUCODE,SECURITY_CODE,BOND_NAME_ABBR,CONVERT_SECURITY_CODE,CONVERT_SECUCODE,CONVERT_SECUNAME,TRANSFER_PRICE"
	// cbondFilter 只取可转债和可交换债（含公募、私募），不包含利率债、信用债和分离交易债。
	cbondFilter = `(F9_BOND_TYPE="KZHZ")`
)

// ConvertibleBond 是一只可转债或可交换债的基础信息与正股（标的股票）映射。
type ConvertibleBond struct {
	Code          string   `json:"code"`                     // 6 位债券代码，如 113050、132026
	ExCode        string   `json:"ex_code"`                  // 带市场前缀的债券代码，如 SH113050、SZ127085、BJ810011、NQ404001
	Name          string   `json:"name"`                     // 债券简称，如 南银转债、G三峡EB2
	FullName      string   `json:"full_name,omitempty"`      // 债券全称
	BondType      string   `json:"bond_type,omitempty"`      // 东财分类：可转债-普通可转债、可转债-私募可转债、可交换债券-普通可交换债、可交换债券-可交换私募债
	Exchangeable  bool     `json:"exchangeable,omitempty"`   // 是否为可交换债（EB）
	Private       bool     `json:"private,omitempty"`        // 是否为私募（定向可转债或私募可交换债）
	Issuer        string   `json:"issuer,omitempty"`         // 发行人名称（可交换债的发行人通常是大股东）
	StockCode     string   `json:"stock_code,omitempty"`     // 6 位正股/标的股票代码，如 600900
	StockExCode   string   `json:"stock_ex_code,omitempty"`  // 带市场前缀的正股/标的股票代码，如 SH600900、NQ400194
	StockName     string   `json:"stock_name,omitempty"`     // 正股/标的股票简称，如 长江电力
	ListingDate   string   `json:"listing_date,omitempty"`   // 上市日期 YYYY-MM-DD（未上市或未挂牌时为空）
	DelistDate    string   `json:"delist_date,omitempty"`    // 退市日期 YYYY-MM-DD（在市时为空）
	ExpireDate    string   `json:"expire_date,omitempty"`    // 到期日期 YYYY-MM-DD
	Expired       bool     `json:"expired,omitempty"`        // 上游标记是否已到期（部分违约债或私募债没有退市日期但已到期）
	Rating        string   `json:"rating,omitempty"`         // 债项评级
	IssueScale    *float64 `json:"issue_scale,omitempty"`    // 发行规模（亿元）
	Balance       *float64 `json:"balance,omitempty"`        // 债券余额（亿元）
	TransferPrice *float64 `json:"transfer_price,omitempty"` // 当前转股/换股价格（元）
}

// EndDate 返回债券存续期的结束日期（YYYY-MM-DD）：优先用退市日期，没有退市日期但已到期时用到期日期；仍在市时返回空字符串。
func (b ConvertibleBond) EndDate() string {
	if b.DelistDate != "" {
		return b.DelistDate
	}
	if b.Expired && b.ExpireDate != "" {
		return b.ExpireDate
	}
	return ""
}

// ActiveOn 报告债券在 date（YYYY-MM-DD）是否处于上市存续期 [ListingDate, EndDate)。
// 未上市或没有上市日期的私募债返回 false。
func (b ConvertibleBond) ActiveOn(date string) bool {
	if b.ListingDate == "" || date < b.ListingDate {
		return false
	}
	if end := b.EndDate(); end != "" {
		return date < end
	}
	return !b.Expired
}

// StatusOn 返回债券在 date（YYYY-MM-DD）的状态文字：在市、已退市、已到期、未上市。
func (b ConvertibleBond) StatusOn(date string) string {
	if b.ListingDate != "" && date < b.ListingDate {
		return "未上市"
	}
	if b.DelistDate != "" && date >= b.DelistDate {
		return "已退市"
	}
	if b.DelistDate == "" && b.Expired && (b.ExpireDate == "" || date >= b.ExpireDate) {
		return "已到期"
	}
	if b.ListingDate == "" {
		return "未上市"
	}
	return "在市"
}

// TypeLabel 返回简短的中文债券类型名称。
func (b ConvertibleBond) TypeLabel() string {
	switch {
	case b.Exchangeable && b.Private:
		return "私募可交换债"
	case b.Exchangeable:
		return "可交换债"
	case b.Private:
		return "私募可转债"
	default:
		return "可转债"
	}
}

// GetConvertibleBonds 从东方财富数据中心获取全部可转债与可交换债列表（含在市和已退市）及其正股/标的股票映射。
//
// 只保留沪深北交易所与股转系统（SH、SZ、BJ、NQ）的证券，过滤掉区域股权交易中心的私募债（其 6 位代码可能与 A 股重号）。
func GetConvertibleBonds(ctx context.Context) ([]ConvertibleBond, error) {
	infoRows, err := datacenterAllRows(ctx, reportBondInfo, cbondInfoColumns, cbondFilter, "SECUCODE", "1", cbondPageSize)
	if err != nil {
		return nil, fmt.Errorf("获取东方财富可转债基础信息失败: %w", err)
	}
	clauseRows, err := datacenterAllRows(ctx, reportBondCBClause, cbondClauseColumns, "", "SECUCODE", "1", cbondPageSize)
	if err != nil {
		return nil, fmt.Errorf("获取东方财富可转债转股条款失败: %w", err)
	}
	if len(clauseRows) == 0 {
		return nil, fmt.Errorf("东方财富可转债转股条款列表为空")
	}
	return parseConvertibleBonds(infoRows, clauseRows)
}

func parseConvertibleBonds(infoRows, clauseRows []map[string]any) ([]ConvertibleBond, error) {
	clauses := make(map[string]map[string]any, len(clauseRows))
	for _, row := range clauseRows {
		if sc := strings.ToUpper(strings.TrimSpace(rowString(row, "SECUCODE"))); sc != "" {
			clauses[sc] = row
		}
	}

	byExCode := make(map[string]ConvertibleBond, len(infoRows))
	for _, row := range infoRows {
		secuCode := strings.ToUpper(strings.TrimSpace(rowString(row, "SECUCODE")))
		code, market, ok := parseSecuCode(secuCode)
		if !ok || !isExchangeBondMarket(market) {
			continue
		}
		bondType := rowString(row, "BOND_TYPE")
		b := ConvertibleBond{
			Code:         code,
			ExCode:       market + code,
			Name:         rowString(row, "BOND_NAME_ABBR"),
			FullName:     rowString(row, "BOND_NAME"),
			BondType:     bondType,
			Exchangeable: strings.Contains(bondType, "可交换"),
			Private:      strings.Contains(bondType, "私募"),
			Issuer:       rowString(row, "ISSUE_NAME"),
			ListingDate:  rowDate(row, "LISTING_DATE"),
			DelistDate:   rowDate(row, "DELIST_DATE"),
			ExpireDate:   rowDate(row, "EXPIRE_DATE"),
			Expired:      rowString(row, "IS_EXPIRE") == "1",
			Rating:       rowString(row, "BOND_RATING"),
			IssueScale:   RowNumber(row, "ISSUE_SCALE"),
			Balance:      RowNumber(row, "REMAINVOL_F"),
		}
		if cl, ok := clauses[secuCode]; ok {
			b.StockName = rowString(cl, "CONVERT_SECUNAME")
			b.TransferPrice = RowNumber(cl, "TRANSFER_PRICE")
			if stCode, stMarket, ok := parseSecuCode(strings.ToUpper(strings.TrimSpace(rowString(cl, "CONVERT_SECUCODE")))); ok {
				b.StockCode = stCode
				b.StockExCode = stMarket + stCode
			} else if raw := strings.TrimSpace(rowString(cl, "CONVERT_SECURITY_CODE")); raw != "" {
				b.StockCode = raw
			}
			if b.Name == "" {
				b.Name = rowString(cl, "BOND_NAME_ABBR")
			}
		}
		byExCode[b.ExCode] = b
	}

	if len(byExCode) == 0 {
		return nil, fmt.Errorf("东方财富可转债列表为空")
	}
	out := make([]ConvertibleBond, 0, len(byExCode))
	for _, b := range byExCode {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ExCode < out[j].ExCode })
	return out, nil
}

// parseSecuCode 把 "113050.SH" 拆成 ("113050", "SH", true)。
func parseSecuCode(secuCode string) (code, market string, ok bool) {
	code, market, ok = strings.Cut(secuCode, ".")
	if !ok || code == "" || market == "" {
		return "", "", false
	}
	return code, market, true
}

func isExchangeBondMarket(market string) bool {
	switch market {
	case "SH", "SZ", "BJ", "NQ":
		return true
	}
	return false
}

func rowString(row map[string]any, key string) string {
	text, _ := row[key].(string)
	return strings.TrimSpace(text)
}

// datacenterAllRows 分页拉取整张数据中心报表。
func datacenterAllRows(ctx context.Context, report, columns, filter, sortColumn, sortType string, pageSize int) ([]map[string]any, error) {
	var all []map[string]any
	totalPages := 1
	for page := 1; page <= totalPages; page++ {
		if page > cbondMaxPages {
			return nil, fmt.Errorf("%s 分页超过上限 %d 页", report, cbondMaxPages)
		}
		params := url.Values{}
		params.Set("reportName", report)
		params.Set("columns", columns)
		if filter != "" {
			params.Set("filter", filter)
		}
		params.Set("sortColumns", sortColumn)
		params.Set("sortTypes", sortType)
		params.Set("pageSize", fmt.Sprint(pageSize))
		params.Set("pageNumber", fmt.Sprint(page))
		reqURL := datacenterAPIBase + "?" + params.Encode()
		slog.DebugContext(ctx, "datacenterAllRows", "report", report, "page", page)
		body, err := getBody(ctx, reqURL)
		if err != nil {
			slog.ErrorContext(ctx, "failed request", "url", reqURL, "error", err)
			return nil, err
		}
		jsonData, err := stripJSONP(body)
		if err != nil {
			return nil, fmt.Errorf("strip JSONP: %w", err)
		}
		var data finReportResponse
		if err := json.Unmarshal(jsonData, &data); err != nil {
			return nil, fmt.Errorf("unmarshal response: %w", err)
		}
		if data.Code == datacenterEmptyCode {
			break
		}
		if !data.Success {
			message := data.Message
			if message == "" {
				message = "unknown error"
			}
			return nil, fmt.Errorf("API error: %s", message)
		}
		if data.Result == nil {
			break
		}
		if data.Result.Pages > cbondMaxPages {
			return nil, fmt.Errorf("%s 分页总数 %d 超过上限 %d 页", report, data.Result.Pages, cbondMaxPages)
		}
		if data.Result.Pages > totalPages {
			totalPages = data.Result.Pages
		}
		all = append(all, data.Result.Data...)
	}
	return all, nil
}
