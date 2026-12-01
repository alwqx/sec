package types

import (
	"strings"
)

type SecurityType string

const (
	SecurityTypeFund  SecurityType = "fund"  // 基金
	SecurityTypeStock SecurityType = "stock" // 股票
	SecurityTypeIndex SecurityType = "index" // 指数

	// 交易所
	ExChangeSse    = "sse"    // 上交所
	ExChangeSzse   = "szse"   // 深交所
	ExChangeBse    = "bse"    // 北交所
	ExChangeHKex   = "hk"     // 香港交所
	ExChangeNyse   = "ny"     // 纽约交所
	ExChangeNasdaq = "nasdaq" // 纳斯达克
)

type InfoOptions struct {
	Code     string // 证券代码 600036
	ExCode   string // 带交易所前缀的证券代码  SH600036
	Dividend bool   // 是否显示分红送转信息，true显示，false不显示
}

// IsACode 判断证券代码是否是 A 股
func IsACode(exCode string) (res bool) {
	lowCode := strings.ToLower(exCode)
	res = strings.HasPrefix(lowCode, "sh") || strings.HasPrefix(lowCode, "sz") || strings.HasPrefix(lowCode, "bj")
	return
}

// IsHCode 判断证券代码是否是 h 股
func IsHCode(exCode string) (res bool) {
	lowCode := strings.ToLower(exCode)
	res = strings.HasPrefix(lowCode, "hk")
	return
}

// IsMCode 判断证券代码是否是美股
func IsMCode(exCode string) (res bool) {
	lowCode := strings.ToLower(exCode)
	res = strings.HasPrefix(lowCode, "$")
	return
}

// 行情时间所在的时区。
const (
	TimezoneShanghai = "Asia/Shanghai"
	TimezoneHongKong = "Asia/Hong_Kong"
	TimezoneNewYork  = "America/New_York"
)
