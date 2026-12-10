package valuation

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/alwqx/sec/provider/eastmoney"
)

// TestMain 让测试默认不请求年报现金流量表和国债收益率，需要时由测试替换。
func TestMain(m *testing.M) {
	getAShareCashFlows = func(context.Context, string, eastmoney.CompanyType) ([]CashFlowYear, error) {
		return nil, errors.New("测试中不读取现金流量表")
	}
	getTreasury10Y = func(context.Context, string, time.Time) (*TreasuryYield, error) {
		return nil, errors.New("测试中不读取国债收益率")
	}
	os.Exit(m.Run())
}
