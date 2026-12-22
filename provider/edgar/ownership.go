package edgar

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"slices"
	"strings"
)

// OwnershipForms 是 Ownership 能读取的 Section 16 基本类型（都含修订版 /A）。
var OwnershipForms = []string{"3", "4", "5"}

// OwnershipFiling 是一份 Form 3 / 4 / 5（含 /A）的 ownershipDocument XML。
type OwnershipFiling struct {
	URL                      string `json:"url,omitempty"` // 实际读取的原始 XML 地址，ParseOwnership 时为空
	SchemaVersion            string `json:"schema_version"`
	DocumentType             string `json:"document_type"` // 3、3/A、4、4/A、5、5/A
	PeriodOfReport           string `json:"period_of_report"`
	DateOfOriginalSubmission string `json:"date_of_original_submission,omitempty"` // 修订版才有
	NotSubjectToSection16    bool   `json:"not_subject_to_section16"`
	NoSecuritiesOwned        bool   `json:"no_securities_owned"`
	// Aff10b5One 表示交易依据 Rule 10b5-1 计划进行；2023 年前的旧版 schema 没有这个节点时为 nil。
	Aff10b5One *bool  `json:"aff10b5_one,omitempty"`
	Remarks    string `json:"remarks,omitempty"`

	Issuer          OwnershipIssuer  `json:"issuer"`
	ReportingOwners []ReportingOwner `json:"reporting_owners"`

	NonDerivativeTransactions []OwnershipEntry  `json:"non_derivative_transactions"`
	NonDerivativeHoldings     []OwnershipEntry  `json:"non_derivative_holdings"`
	DerivativeTransactions    []DerivativeEntry `json:"derivative_transactions"`
	DerivativeHoldings        []DerivativeEntry `json:"derivative_holdings"`
	// Footnotes 是脚注编号（如 F1）到脚注正文。
	Footnotes map[string]string `json:"footnotes"`
}

// OwnershipIssuer 是 Section 16 申报的发行人。
type OwnershipIssuer struct {
	CIK           int    `json:"cik"`
	Name          string `json:"name"`
	TradingSymbol string `json:"trading_symbol"`
}

// ReportingOwner 是一位申报人；联合申报时一份申报有多位。
type ReportingOwner struct {
	CIK     int    `json:"cik"`
	Name    string `json:"name"`
	Street1 string `json:"street1,omitempty"`
	Street2 string `json:"street2,omitempty"`
	City    string `json:"city,omitempty"`
	State   string `json:"state,omitempty"`
	ZipCode string `json:"zip_code,omitempty"`

	IsDirector        bool   `json:"is_director"`
	IsOfficer         bool   `json:"is_officer"`
	IsTenPercentOwner bool   `json:"is_ten_percent_owner"`
	IsOther           bool   `json:"is_other"`
	OfficerTitle      string `json:"officer_title,omitempty"`
	OtherText         string `json:"other_text,omitempty"`
}

// OwnershipEntry 是非衍生品表的一行交易或持仓；持仓行没有交易日期、代码和数量。
// 数值字段为 nil 表示申报里没有数值（常见于 RSU 授予、赠与时只挂脚注），与 0 不同。
type OwnershipEntry struct {
	SecurityTitle       string `json:"security_title"`
	TransactionDate     string `json:"transaction_date,omitempty"`
	DeemedExecutionDate string `json:"deemed_execution_date,omitempty"`
	TransactionFormType string `json:"transaction_form_type,omitempty"`
	// TransactionCode 是交易代码：P 买入、S 卖出、A 授予、M 行权、F 扣税、G 赠与等。
	TransactionCode    string   `json:"transaction_code,omitempty"`
	EquitySwapInvolved bool     `json:"equity_swap_involved"`
	Shares             *float64 `json:"shares,omitempty"`
	PricePerShare      *float64 `json:"price_per_share,omitempty"`
	// AcquiredDisposedCode 是 A（取得）或 D（处置）。
	AcquiredDisposedCode            string   `json:"acquired_disposed_code,omitempty"`
	SharesOwnedFollowingTransaction *float64 `json:"shares_owned_following_transaction,omitempty"`
	// DirectOrIndirectOwnership 是 D（直接持有）或 I（间接持有）。
	DirectOrIndirectOwnership string `json:"direct_or_indirect_ownership,omitempty"`
	NatureOfOwnership         string `json:"nature_of_ownership,omitempty"`
	// FootnoteIDs 是这一行引用的全部脚注编号，按出现顺序去重。
	FootnoteIDs []string `json:"footnote_ids,omitempty"`
}

// DerivativeEntry 是衍生品表的一行交易或持仓（期权、RSU 等）。
type DerivativeEntry struct {
	OwnershipEntry
	ConversionOrExercisePrice *float64 `json:"conversion_or_exercise_price,omitempty"`
	ExerciseDate              string   `json:"exercise_date,omitempty"`
	ExpirationDate            string   `json:"expiration_date,omitempty"`
	UnderlyingSecurityTitle   string   `json:"underlying_security_title,omitempty"`
	UnderlyingShares          *float64 `json:"underlying_shares,omitempty"`
}

// Ownership 读取一份 Form 3 / 4 / 5（含 /A）的原始 XML 并解析。raw 可以是原始 XML、XSL 渲染路径
// （如 .../xslF345X06/form4.xml）或申报目录下的其他文件；旧版非 XML 申报返回 ErrUnsupportedFormat。
func (c *Client) Ownership(ctx context.Context, raw string) (*OwnershipFiling, error) {
	data, link, err := c.filingXML(ctx, raw, OwnershipForms...)
	if err != nil {
		return nil, err
	}
	filing, err := ParseOwnership(data)
	if err != nil {
		return nil, err
	}
	filing.URL = link
	return filing, nil
}

// ParseOwnership 解析 Section 16 ownershipDocument XML。根元素不是 ownershipDocument 或内容不是 XML 时返回
// ErrUnsupportedFormat，XML 语法错误返回 ErrDocument。
func ParseOwnership(data []byte) (*OwnershipFiling, error) {
	var doc rawOwnership
	if err := decodeXML(data, "ownershipDocument", "Form 3/4/5", &doc); err != nil {
		return nil, err
	}
	docType := strings.ToUpper(strings.TrimSpace(doc.DocumentType))
	if !slices.Contains(OwnershipForms, BaseForm(docType)) {
		return nil, unsupportedForm{got: docType, want: "Form 3、4 或 5"}
	}
	f := &OwnershipFiling{
		SchemaVersion:            strings.TrimSpace(doc.SchemaVersion),
		DocumentType:             docType,
		PeriodOfReport:           isoDate(doc.PeriodOfReport),
		DateOfOriginalSubmission: isoDate(doc.DateOfOriginalSubmission),
		NotSubjectToSection16:    bool(doc.NotSubjectToSection16),
		NoSecuritiesOwned:        bool(doc.NoSecuritiesOwned),
		Aff10b5One:               doc.Aff10b5One.v,
		Remarks:                  strings.TrimSpace(doc.Remarks),
		Issuer: OwnershipIssuer{
			CIK:           parseCIK(doc.Issuer.CIK),
			Name:          strings.TrimSpace(doc.Issuer.Name),
			TradingSymbol: strings.TrimSpace(doc.Issuer.TradingSymbol),
		},
		ReportingOwners:           []ReportingOwner{},
		NonDerivativeTransactions: []OwnershipEntry{},
		NonDerivativeHoldings:     []OwnershipEntry{},
		DerivativeTransactions:    []DerivativeEntry{},
		DerivativeHoldings:        []DerivativeEntry{},
		Footnotes:                 map[string]string{},
	}
	for _, o := range doc.ReportingOwners {
		r := o.Relationship
		f.ReportingOwners = append(f.ReportingOwners, ReportingOwner{
			CIK:               parseCIK(o.ID.CIK),
			Name:              strings.TrimSpace(o.ID.Name),
			Street1:           strings.TrimSpace(o.Address.Street1),
			Street2:           strings.TrimSpace(o.Address.Street2),
			City:              strings.TrimSpace(o.Address.City),
			State:             strings.TrimSpace(o.Address.State),
			ZipCode:           strings.TrimSpace(o.Address.ZipCode),
			IsDirector:        bool(r.IsDirector),
			IsOfficer:         bool(r.IsOfficer),
			IsTenPercentOwner: bool(r.IsTenPercentOwner),
			IsOther:           bool(r.IsOther),
			OfficerTitle:      strings.TrimSpace(r.OfficerTitle),
			OtherText:         strings.TrimSpace(r.OtherText),
		})
	}
	for _, rows := range []struct {
		raw []rawEntry
		dst *[]OwnershipEntry
	}{
		{doc.NonDerivative.Transactions, &f.NonDerivativeTransactions},
		{doc.NonDerivative.Holdings, &f.NonDerivativeHoldings},
	} {
		for _, row := range rows.raw {
			e, err := row.entry()
			if err != nil {
				return nil, err
			}
			*rows.dst = append(*rows.dst, e)
		}
	}
	for _, rows := range []struct {
		raw []rawEntry
		dst *[]DerivativeEntry
	}{
		{doc.Derivative.Transactions, &f.DerivativeTransactions},
		{doc.Derivative.Holdings, &f.DerivativeHoldings},
	} {
		for _, row := range rows.raw {
			e, err := row.derivative()
			if err != nil {
				return nil, err
			}
			*rows.dst = append(*rows.dst, e)
		}
	}
	for _, fn := range doc.Footnotes {
		if id := strings.TrimSpace(fn.ID); id != "" {
			f.Footnotes[id] = strings.TrimSpace(fn.Text)
		}
	}
	return f, nil
}

// parseCIK 解析带前导零的 CIK，无效时为 0。
func parseCIK(text string) int {
	n := 0
	for _, r := range strings.TrimSpace(text) {
		if r < '0' || r > '9' {
			return 0
		}
		n = n*10 + int(r-'0')
	}
	return n
}

type rawOwnership struct {
	SchemaVersion            string  `xml:"schemaVersion"`
	DocumentType             string  `xml:"documentType"`
	PeriodOfReport           string  `xml:"periodOfReport"`
	DateOfOriginalSubmission string  `xml:"dateOfOriginalSubmission"`
	NotSubjectToSection16    xmlBool `xml:"notSubjectToSection16"`
	NoSecuritiesOwned        xmlBool `xml:"noSecuritiesOwned"`
	Aff10b5One               optBool `xml:"aff10b5One"`
	Remarks                  string  `xml:"remarks"`
	Issuer                   struct {
		CIK           string `xml:"issuerCik"`
		Name          string `xml:"issuerName"`
		TradingSymbol string `xml:"issuerTradingSymbol"`
	} `xml:"issuer"`
	ReportingOwners []struct {
		ID struct {
			CIK  string `xml:"rptOwnerCik"`
			Name string `xml:"rptOwnerName"`
		} `xml:"reportingOwnerId"`
		Address struct {
			Street1 string `xml:"rptOwnerStreet1"`
			Street2 string `xml:"rptOwnerStreet2"`
			City    string `xml:"rptOwnerCity"`
			State   string `xml:"rptOwnerState"`
			ZipCode string `xml:"rptOwnerZipCode"`
		} `xml:"reportingOwnerAddress"`
		Relationship struct {
			IsDirector        xmlBool `xml:"isDirector"`
			IsOfficer         xmlBool `xml:"isOfficer"`
			IsTenPercentOwner xmlBool `xml:"isTenPercentOwner"`
			IsOther           xmlBool `xml:"isOther"`
			OfficerTitle      string  `xml:"officerTitle"`
			OtherText         string  `xml:"otherText"`
		} `xml:"reportingOwnerRelationship"`
	} `xml:"reportingOwner"`
	NonDerivative struct {
		Transactions []rawEntry `xml:"nonDerivativeTransaction"`
		Holdings     []rawEntry `xml:"nonDerivativeHolding"`
	} `xml:"nonDerivativeTable"`
	Derivative struct {
		Transactions []rawEntry `xml:"derivativeTransaction"`
		Holdings     []rawEntry `xml:"derivativeHolding"`
	} `xml:"derivativeTable"`
	Footnotes []struct {
		ID   string `xml:"id,attr"`
		Text string `xml:",chardata"`
	} `xml:"footnotes>footnote"`
}

// valueNode 是 Section 16 XML 的数值 / 日期包装节点：<value> 可能缺失或为空，只有 <footnoteId>。
type valueNode struct {
	Value string `xml:"value"`
}

// rawEntry 是交易或持仓的一行；Inner 保留原始内容，用来收集任意层级的 footnoteId。
type rawEntry struct {
	SecurityTitle             valueNode `xml:"securityTitle"`
	ConversionOrExercisePrice valueNode `xml:"conversionOrExercisePrice"`
	TransactionDate           valueNode `xml:"transactionDate"`
	DeemedExecutionDate       valueNode `xml:"deemedExecutionDate"`
	Coding                    struct {
		FormType           string  `xml:"transactionFormType"`
		Code               string  `xml:"transactionCode"`
		EquitySwapInvolved xmlBool `xml:"equitySwapInvolved"`
	} `xml:"transactionCoding"`
	Amounts struct {
		Shares          valueNode `xml:"transactionShares"`
		PricePerShare   valueNode `xml:"transactionPricePerShare"`
		AcquiredDispose valueNode `xml:"transactionAcquiredDisposedCode"`
	} `xml:"transactionAmounts"`
	ExerciseDate   valueNode `xml:"exerciseDate"`
	ExpirationDate valueNode `xml:"expirationDate"`
	Underlying     struct {
		Title  valueNode `xml:"underlyingSecurityTitle"`
		Shares valueNode `xml:"underlyingSecurityShares"`
	} `xml:"underlyingSecurity"`
	SharesOwnedFollowing valueNode `xml:"postTransactionAmounts>sharesOwnedFollowingTransaction"`
	DirectOrIndirect     valueNode `xml:"ownershipNature>directOrIndirectOwnership"`
	NatureOfOwnership    valueNode `xml:"ownershipNature>natureOfOwnership"`
	Inner                []byte    `xml:",innerxml"`
}

func (r rawEntry) entry() (OwnershipEntry, error) {
	e := OwnershipEntry{
		SecurityTitle:             strings.TrimSpace(r.SecurityTitle.Value),
		TransactionDate:           isoDate(r.TransactionDate.Value),
		DeemedExecutionDate:       isoDate(r.DeemedExecutionDate.Value),
		TransactionFormType:       strings.TrimSpace(r.Coding.FormType),
		TransactionCode:           strings.ToUpper(strings.TrimSpace(r.Coding.Code)),
		EquitySwapInvolved:        bool(r.Coding.EquitySwapInvolved),
		AcquiredDisposedCode:      strings.ToUpper(strings.TrimSpace(r.Amounts.AcquiredDispose.Value)),
		DirectOrIndirectOwnership: strings.ToUpper(strings.TrimSpace(r.DirectOrIndirect.Value)),
		NatureOfOwnership:         strings.TrimSpace(r.NatureOfOwnership.Value),
	}
	var err error
	if e.Shares, err = parseNumber(r.Amounts.Shares.Value, "transactionShares"); err != nil {
		return e, err
	}
	if e.PricePerShare, err = parseNumber(r.Amounts.PricePerShare.Value, "transactionPricePerShare"); err != nil {
		return e, err
	}
	if e.SharesOwnedFollowingTransaction, err = parseNumber(r.SharesOwnedFollowing.Value, "sharesOwnedFollowingTransaction"); err != nil {
		return e, err
	}
	if e.FootnoteIDs, err = footnoteIDs(r.Inner); err != nil {
		return e, err
	}
	return e, nil
}

func (r rawEntry) derivative() (DerivativeEntry, error) {
	base, err := r.entry()
	if err != nil {
		return DerivativeEntry{}, err
	}
	d := DerivativeEntry{
		OwnershipEntry:          base,
		ExerciseDate:            isoDate(r.ExerciseDate.Value),
		ExpirationDate:          isoDate(r.ExpirationDate.Value),
		UnderlyingSecurityTitle: strings.TrimSpace(r.Underlying.Title.Value),
	}
	if d.ConversionOrExercisePrice, err = parseNumber(r.ConversionOrExercisePrice.Value, "conversionOrExercisePrice"); err != nil {
		return d, err
	}
	if d.UnderlyingShares, err = parseNumber(r.Underlying.Shares.Value, "underlyingSecurityShares"); err != nil {
		return d, err
	}
	return d, nil
}

// footnoteIDs 收集一行里任意层级 <footnoteId id="..."/> 的编号，按出现顺序去重。
func footnoteIDs(inner []byte) ([]string, error) {
	var ids []string
	dec := xml.NewDecoder(bytes.NewReader(inner))
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return ids, nil
		}
		if err != nil {
			return nil, fmt.Errorf("%w：Form 3/4/5 XML 格式无效：%w", ErrDocument, err)
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "footnoteId" {
			continue
		}
		for _, a := range start.Attr {
			if id := strings.TrimSpace(a.Value); a.Name.Local == "id" && id != "" && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
}
