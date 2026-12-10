package eastmoney

import (
	"context"
	"fmt"
)

// reportBuyback 是数据中心的股票回购报表，每条记录是一次回购方案（董事会预案到实施完成）。
const reportBuyback = "RPTA_WEB_GETHGLIST_NEW"

// Buyback 是一次股份回购方案。Amount、Shares 是截至最新进展已回购的金额和股数（元、股），还没有实施时为 nil。
type Buyback struct {
	NoticeDate  string   // 首次公告日 YYYY-MM-DD
	StartDate   string   // 回购起始日
	EndDate     string   // 回购期限截止日
	FinishDate  string   // 实施完成日，未完成时为空
	UpdateDate  string   // 最新进展日
	Progress    string   // 进度代码，见 BuybackProgress
	Amount      *float64 // 已回购金额
	Shares      *float64 // 已回购股数
	PriceHigh   *float64 // 已回购最高价
	PriceLow    *float64 // 已回购最低价
	AmountLimit *float64 // 计划回购金额上限
	Objective   string   // 回购目的
}

// BuybackProgress 返回进度代码的名称，未知代码原样返回。
func BuybackProgress(code string) string {
	switch code {
	case "001":
		return "董事会预案"
	case "002":
		return "股东大会通过"
	case "003":
		return "股东大会否决"
	case "004":
		return "实施中"
	case "005":
		return "停止实施"
	case "006":
		return "完成实施"
	case "007":
		return "股东提议"
	case "008":
		return "董事会否决"
	}
	return "进度代码 " + code
}

// Executed 判断方案是否已经实际发生回购（实施中、停止实施或完成实施，且有已回购金额）。
func (b *Buyback) Executed() bool {
	return (b.Progress == "004" || b.Progress == "005" || b.Progress == "006") && b.Amount != nil && *b.Amount > 0
}

// GetBuybacks 返回股份回购方案，按首次公告日降序。上游没有数据时返回空列表。
func GetBuybacks(ctx context.Context, exCode string) ([]*Buyback, error) {
	filter, err := secuFilter(exCode)
	if err != nil {
		return nil, err
	}
	rows, err := datacenterRows(ctx, reportBuyback, "DIM_DATE,REPURSTARTDATE,REPURENDDATE,FINISHDATE,UPDATEDATE,REPURPROGRESS,REPURAMOUNT,REPURNUM,REPURPRICECAP1,REPURPRICELOWER1,REPURAMOUNTLIMIT,REPUROBJECTIVE", filter, "DIM_DATE", 500)
	if err != nil {
		return nil, fmt.Errorf("获取回购记录失败: %w", err)
	}
	list := make([]*Buyback, 0, len(rows))
	for _, row := range rows {
		b := &Buyback{NoticeDate: rowDate(row, "DIM_DATE"), StartDate: rowDate(row, "REPURSTARTDATE"), EndDate: rowDate(row, "REPURENDDATE"),
			FinishDate: rowDate(row, "FINISHDATE"), UpdateDate: rowDate(row, "UPDATEDATE"), Amount: RowNumber(row, "REPURAMOUNT"),
			Shares: RowNumber(row, "REPURNUM"), PriceHigh: RowNumber(row, "REPURPRICECAP1"), PriceLow: RowNumber(row, "REPURPRICELOWER1"),
			AmountLimit: RowNumber(row, "REPURAMOUNTLIMIT")}
		b.Progress, _ = row["REPURPROGRESS"].(string)
		b.Objective, _ = row["REPUROBJECTIVE"].(string)
		list = append(list, b)
	}
	return list, nil
}
