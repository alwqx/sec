package eastmoney

import (
	"context"
	"strings"
)

// HKIndustry 是港股的所属行业，来自东方财富港股 F10（RPT_HKF10_INFO_ORGPROFILE 的 BELONG_INDUSTRY）。
type HKIndustry struct {
	Code     string `json:"code"`     // 5 位港股代码，如 00700
	Name     string `json:"name"`     // 证券简称
	Industry string `json:"industry"` // 所属行业，如 软件服务
}

// hkIndustryPageSize 是批量取港股所属行业的分页大小：全部约 7,000 行（含已退市、没有行业的证券），14 页、几秒取完。
const hkIndustryPageSize = 500

// GetHKIndustries 批量查询全部港股的所属行业，跳过没有所属行业的行（基金、权证、部分已退市证券）。
func GetHKIndustries(ctx context.Context) ([]HKIndustry, error) {
	rows, err := datacenterAllRows(ctx, "RPT_HKF10_INFO_ORGPROFILE", "SECUCODE,SECURITY_NAME_ABBR,BELONG_INDUSTRY", "", "SECUCODE", "1", hkIndustryPageSize)
	if err != nil {
		return nil, err
	}
	return parseHKIndustries(rows), nil
}

func parseHKIndustries(rows []map[string]any) []HKIndustry {
	out := make([]HKIndustry, 0, len(rows))
	for _, row := range rows {
		code := strings.TrimSuffix(rowText(row, "SECUCODE"), ".HK")
		industry := rowText(row, "BELONG_INDUSTRY")
		if len(code) != 5 || industry == "" {
			continue
		}
		out = append(out, HKIndustry{Code: code, Name: rowText(row, "SECURITY_NAME_ABBR"), Industry: industry})
	}
	return out
}
