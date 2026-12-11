package aitool

import (
	"context"
	"testing"

	"github.com/alwqx/sec/quality"
	"github.com/alwqx/sec/valuation"
	"gopkg.in/h2non/gock.v1"
)

// StubBuffettTools 给外部测试包（aitool_test）用：质量面板和估值换成固定的示例数据，新浪搜索返回贵州茅台。
func StubBuffettTools(t *testing.T) {
	t.Helper()
	savedQuality, savedPeers, savedA := analyzeQuality, loadQualityPeers, analyzeA
	t.Cleanup(func() { analyzeQuality, loadQualityPeers, analyzeA = savedQuality, savedPeers, savedA; gock.Off() })
	analyzeQuality = func(_ context.Context, exCode string) (*quality.Result, error) { return sampleQuality(exCode), nil }
	analyzeA = func(_ context.Context, _ string, params valuation.DCFParams) (*valuation.Result, error) {
		return sampleOwnerValuation(params), nil
	}
	suggestKey(".*").Persist().Reply(200).BodyString(`var suggestvalue="贵州茅台,11,600519,sh600519,贵州茅台,,贵州茅台,99,1,ESG,,,";`)
}

// StubPortfolio 给外部测试包用：共享自选换成临时文件，贵州茅台 100 股（有财报）、沪深300ETF 1000 股（未覆盖），取数换成示例数据。
func StubPortfolio(t *testing.T) {
	t.Helper()
	stubPortfolio(t, map[string]float64{"SH600519": 100, "SH510300": 1000})
}
