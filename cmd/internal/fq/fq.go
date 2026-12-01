// Package fq 把 sec kline、sec quote-history 等比复权失败的错误换成中文提示；-f 的解析见 history.ParseFQ。
package fq

import (
	"errors"
	"fmt"

	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/history"
	"github.com/alwqx/sec/provider/sina"
)

// Explain 把等比复权特有的错误换成能照着改的中文提示，其他错误原样返回。
func Explain(err error, fqt eastmoney.FuQuanType, exCode, name string) error {
	if err == nil || fqt != eastmoney.QuoteFQTRatio {
		return err
	}
	switch {
	case errors.Is(err, sina.ErrNoAdjustFactors):
		return fmt.Errorf("新浪没有 %s（%s）的复权因子（港股 ETF、港股指数等），不能等比复权，请改用 -f qfq（按金额前复权）或 -f bfq（不复权）", exCode, name)
	case errors.Is(err, history.ErrRangeNotCovered):
		return fmt.Errorf("东方财富暂不可用，等比复权改用新浪备用日线计算，备用数据只有最近 1023 根日线（约 4 年），请把开始日期改到近 4 年内，或改用 -f bfq：%w", err)
	case errors.Is(err, history.ErrAdjustedUnavailable):
		return fmt.Errorf("东方财富暂不可用，无法核对 %s（%s）的新浪复权因子，等比复权做不了，请稍后重试或改用 -f bfq：%w", exCode, name, err)
	case errors.Is(err, history.ErrAdjustMismatch):
		return fmt.Errorf("%s（%s）的新浪复权因子和东方财富前复权对不上，等比复权价格不可信，请改用 -f qfq 或 -f bfq：%w", exCode, name, err)
	case errors.Is(err, history.ErrRatioUnavailable):
		return fmt.Errorf("等比复权暂时不可用，可改用 -f qfq 或 -f bfq：%w", err)
	}
	return err
}
