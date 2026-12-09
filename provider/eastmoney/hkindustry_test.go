package eastmoney

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseHKIndustries(t *testing.T) {
	rows := []map[string]any{
		{"SECUCODE": "00700.HK", "SECURITY_NAME_ABBR": "腾讯控股", "BELONG_INDUSTRY": "软件服务"},
		{"SECUCODE": "00001.HK", "SECURITY_NAME_ABBR": "长和", "BELONG_INDUSTRY": " 综合企业 "},
		{"SECUCODE": "02800.HK", "SECURITY_NAME_ABBR": "盈富基金", "BELONG_INDUSTRY": nil}, // 基金没有所属行业
		{"SECUCODE": "BAD", "BELONG_INDUSTRY": "银行"},
	}
	require.Equal(t, []HKIndustry{
		{Code: "00700", Name: "腾讯控股", Industry: "软件服务"},
		{Code: "00001", Name: "长和", Industry: "综合企业"},
	}, parseHKIndustries(rows))
}
