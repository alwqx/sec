package cmd

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/alwqx/sec/classify"
	"github.com/alwqx/sec/cmd/industry"
	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/utils"
	"github.com/spf13/cobra"
)

// cbondInfoRow 是可转债/可交换债的 sec info --json 输出。
type cbondInfoRow struct {
	ExCode         string               `json:"ex_code"`
	Code           string               `json:"code"`
	Name           string               `json:"name"`
	FullName       string               `json:"full_name,omitempty"`
	BondType       string               `json:"bond_type,omitempty"`
	Exchangeable   bool                 `json:"exchangeable"`
	Private        bool                 `json:"private,omitempty"`
	Issuer         string               `json:"issuer,omitempty"`
	Status         string               `json:"status"`
	ListingDate    string               `json:"listing_date,omitempty"`
	DelistDate     string               `json:"delist_date,omitempty"`
	ExpireDate     string               `json:"expire_date,omitempty"`
	Expired        bool                 `json:"expired,omitempty"`
	Rating         string               `json:"rating,omitempty"`
	IssueScale     *float64             `json:"issue_scale,omitempty"`
	Balance        *float64             `json:"balance,omitempty"`
	TransferPrice  *float64             `json:"transfer_price,omitempty"`
	StockCode      string               `json:"stock_code,omitempty"`
	StockExCode    string               `json:"stock_ex_code,omitempty"`
	StockName      string               `json:"stock_name,omitempty"`
	SWIndustry     *classify.Assignment `json:"sw_industry"`
	SWIndustryNote string               `json:"sw_industry_note,omitempty"`
}

func cbondInfoHandler(cmd *cobra.Command, bond eastmoney.ConvertibleBond, asJSON, dividend bool) error {
	if dividend {
		fmt.Fprintln(cmd.ErrOrStderr(), "可转债/可交换债没有分红送配表，不支持 -d")
	}
	today := utils.ShanghaiToday().Format(time.DateOnly)
	swIndustry, err := industry.CBondSWAssignment(cmd.Context(), bond)
	swNote := ""
	if err != nil {
		slog.DebugContext(cmd.Context(), "查询可转债正股申万行业失败", "code", bond.ExCode, "stock", bond.StockExCode, "error", err)
		switch {
		case errors.Is(err, classify.ErrNoUnderlying), errors.Is(err, classify.ErrNonAShareUnderlying),
			errors.Is(err, classify.ErrNotFound), errors.Is(err, classify.ErrBeforeSince):
			swNote = err.Error()
		default:
			swNote = "申万行业查询失败：" + err.Error()
		}
	}
	row := cbondInfoRow{
		ExCode:         bond.ExCode,
		Code:           bond.Code,
		Name:           bond.Name,
		FullName:       bond.FullName,
		BondType:       bond.BondType,
		Exchangeable:   bond.Exchangeable,
		Private:        bond.Private,
		Issuer:         bond.Issuer,
		Status:         bond.StatusOn(today),
		ListingDate:    bond.ListingDate,
		DelistDate:     bond.DelistDate,
		ExpireDate:     bond.ExpireDate,
		Expired:        bond.Expired,
		Rating:         bond.Rating,
		IssueScale:     bond.IssueScale,
		Balance:        bond.Balance,
		TransferPrice:  bond.TransferPrice,
		StockCode:      bond.StockCode,
		StockExCode:    classify.UnderlyingExCode(bond),
		StockName:      bond.StockName,
		SWIndustry:     swIndustry,
		SWIndustryNote: swNote,
	}
	if asJSON {
		return utils.PrintJSON(cmd.OutOrStdout(), row)
	}
	printCBondInfo(cmd.OutOrStdout(), row)
	return nil
}

func printCBondInfo(out io.Writer, info cbondInfoRow) {
	stockLabel := "正股"
	priceLabel := "转股价格"
	if info.Exchangeable {
		stockLabel = "标的股票"
		priceLabel = "换股价格"
	}
	stockCode := strings.TrimSpace(info.StockExCode)
	if stockCode == "" {
		stockCode = strings.TrimSpace(info.StockCode)
	}
	stockValue := strings.TrimSpace(stockCode + " " + strings.TrimSpace(info.StockName))

	rows := [][2]string{
		{"债券代码", info.ExCode},
		{"债券简称", info.Name},
		{"债券全称", info.FullName},
		{"债券类型", info.BondType},
		{"发行人", info.Issuer},
		{"状态", info.Status},
		{"上市日期", info.ListingDate},
	}
	if info.DelistDate != "" {
		rows = append(rows, [2]string{"退市日期", info.DelistDate})
	}
	rows = append(rows,
		[2]string{"到期日期", info.ExpireDate},
		[2]string{"债项评级", info.Rating},
		[2]string{"发行规模", ratioText(info.IssueScale, "%.2f亿元")},
		[2]string{"债券余额", ratioText(info.Balance, "%.2f亿元")},
		[2]string{priceLabel, ratioText(info.TransferPrice, "%.2f元")},
		[2]string{stockLabel, stockValue},
	)
	for _, row := range rows {
		value := row[1]
		if value == "" {
			value = "-"
		}
		fmt.Fprintf(out, "%s\t%s\n", row[0], value)
	}
	if info.SWIndustry != nil && info.SWIndustry.UnknownCode {
		fmt.Fprintf(out, "申万行业\t%s（行业代码表里没有这个代码）\n", info.SWIndustry.Code)
	} else if info.SWIndustry != nil {
		fmt.Fprintf(out, "申万一级\t%s\n申万二级\t%s\n申万三级\t%s\n",
			info.SWIndustry.Level(1), info.SWIndustry.Level(2), info.SWIndustry.Level(3))
	} else if info.SWIndustryNote != "" {
		fmt.Fprintf(out, "申万行业\t-（%s）\n", info.SWIndustryNote)
	}
}
