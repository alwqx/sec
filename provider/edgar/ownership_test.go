package edgar

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func ptr(v float64) *float64 { return &v }

func TestParseOwnershipForm4(t *testing.T) {
	f, err := ParseOwnership(testdata(t, "form4.xml"))
	require.NoError(t, err)
	require.Equal(t, "X0609", f.SchemaVersion)
	require.Equal(t, "4", f.DocumentType)
	require.Equal(t, "2026-11-03", f.PeriodOfReport)
	require.Empty(t, f.DateOfOriginalSubmission)
	require.False(t, f.NotSubjectToSection16)
	require.NotNil(t, f.Aff10b5One)
	require.True(t, *f.Aff10b5One)
	require.Equal(t, "Exhibit 24 - Power of Attorney", f.Remarks)
	require.Equal(t, OwnershipIssuer{CIK: 320193, Name: "Apple Inc.", TradingSymbol: "AAPL"}, f.Issuer)

	// 多申报人联合申报，布尔值混用 0/1 与 true/false。
	require.Len(t, f.ReportingOwners, 2)
	require.Equal(t, ReportingOwner{
		CIK: 1214156, Name: "Doe Jane", Street1: "ONE APPLE PARK WAY", City: "CUPERTINO", State: "CA", ZipCode: "95014",
		IsOfficer: true, OfficerTitle: "Chief Executive Officer",
	}, f.ReportingOwners[0])
	require.Equal(t, ReportingOwner{
		CIK: 2000001, Name: "Doe Family Trust", City: "CUPERTINO", State: "CA",
		IsTenPercentOwner: true, IsOther: true, OtherText: "Trust for family members",
	}, f.ReportingOwners[1])

	// 非衍生品：卖出带价格与脚注；赠与只有脚注没有价格（nil，不是 0）。
	require.Len(t, f.NonDerivativeTransactions, 2)
	require.Equal(t, OwnershipEntry{
		SecurityTitle: "Common Stock", TransactionDate: "2026-11-03", TransactionFormType: "4", TransactionCode: "S",
		Shares: ptr(1000), PricePerShare: ptr(185.5), AcquiredDisposedCode: "D", SharesOwnedFollowingTransaction: ptr(50000),
		DirectOrIndirectOwnership: "D", FootnoteIDs: []string{"F1", "F2"},
	}, f.NonDerivativeTransactions[0])
	gift := f.NonDerivativeTransactions[1]
	require.Equal(t, "G", gift.TransactionCode)
	require.Nil(t, gift.PricePerShare)
	require.Equal(t, []string{"F3"}, gift.FootnoteIDs)

	require.Len(t, f.NonDerivativeHoldings, 1)
	require.Equal(t, OwnershipEntry{
		SecurityTitle: "Common Stock", SharesOwnedFollowingTransaction: ptr(12000),
		DirectOrIndirectOwnership: "I", NatureOfOwnership: "By Trust", FootnoteIDs: []string{"F4"},
	}, f.NonDerivativeHoldings[0])

	// 衍生品：期权行权日只有脚注；RSU 行权价 <value> 为空、价格只有脚注。
	require.Len(t, f.DerivativeTransactions, 2)
	option := f.DerivativeTransactions[0]
	require.Equal(t, "Stock Option (right to buy)", option.SecurityTitle)
	require.Equal(t, ptr(72.64), option.ConversionOrExercisePrice)
	require.Equal(t, ptr(0), option.PricePerShare, "价格 0 与缺失不同")
	require.Empty(t, option.ExerciseDate)
	require.Equal(t, "2036-11-02", option.ExpirationDate)
	require.Equal(t, "Common Stock", option.UnderlyingSecurityTitle)
	require.Equal(t, ptr(10587), option.UnderlyingShares)
	require.Equal(t, []string{"F5"}, option.FootnoteIDs)
	rsu := f.DerivativeTransactions[1]
	require.Equal(t, "M", rsu.TransactionCode)
	require.Nil(t, rsu.ConversionOrExercisePrice)
	require.Nil(t, rsu.PricePerShare)
	require.Empty(t, rsu.ExerciseDate)
	require.Empty(t, rsu.ExpirationDate)
	require.Equal(t, ptr(0), rsu.SharesOwnedFollowingTransaction)
	require.Equal(t, []string{"F6", "F7"}, rsu.FootnoteIDs)
	require.Empty(t, f.DerivativeHoldings)

	require.Len(t, f.Footnotes, 7)
	require.Equal(t, "Bona fide gift; no consideration received.", f.Footnotes["F3"])
}

func TestParseOwnershipForm4A(t *testing.T) {
	f, err := ParseOwnership(testdata(t, "form4a.xml"))
	require.NoError(t, err)
	require.Equal(t, "4/A", f.DocumentType)
	require.Equal(t, "2026-10-17", f.DateOfOriginalSubmission)
	require.True(t, *f.Aff10b5One)
	require.True(t, f.ReportingOwners[0].IsDirector)
	require.Equal(t, ptr(42.1), f.NonDerivativeTransactions[0].PricePerShare)
	require.Equal(t, "P", f.NonDerivativeTransactions[0].TransactionCode)
	// ISO-8859-1 编码的申报按声明的编码解码。
	require.Contains(t, f.Remarks, "Société Générale")
	require.Empty(t, f.NonDerivativeTransactions[0].FootnoteIDs)
}

func TestParseOwnershipForm3(t *testing.T) {
	f, err := ParseOwnership(testdata(t, "form3.xml"))
	require.NoError(t, err)
	require.Equal(t, "3", f.DocumentType)
	require.Nil(t, f.Aff10b5One, "旧版 schema 没有 aff10b5One")
	require.False(t, f.NoSecuritiesOwned)
	require.Empty(t, f.NonDerivativeTransactions)
	require.Empty(t, f.DerivativeTransactions)
	require.Equal(t, []OwnershipEntry{{SecurityTitle: "Common Stock", SharesOwnedFollowingTransaction: ptr(25000), DirectOrIndirectOwnership: "D"}}, f.NonDerivativeHoldings)
	require.Len(t, f.DerivativeHoldings, 1)
	rsu := f.DerivativeHoldings[0]
	require.Nil(t, rsu.ConversionOrExercisePrice)
	require.Nil(t, rsu.SharesOwnedFollowingTransaction)
	require.Empty(t, rsu.ExerciseDate)
	require.Equal(t, ptr(8000), rsu.UnderlyingShares)
	require.Equal(t, []string{"F1", "F2"}, rsu.FootnoteIDs)
	require.Equal(t, "EVP, Chief Financial Officer", f.ReportingOwners[0].OfficerTitle)
}

func TestParseOwnershipForm5(t *testing.T) {
	f, err := ParseOwnership(testdata(t, "form5.xml"))
	require.NoError(t, err)
	require.Equal(t, "5", f.DocumentType)
	require.True(t, f.NotSubjectToSection16)
	require.NotNil(t, f.Aff10b5One)
	require.False(t, *f.Aff10b5One)
	require.Equal(t, "2025-12-20", f.NonDerivativeTransactions[0].TransactionDate)
	require.Equal(t, "5", f.NonDerivativeTransactions[0].TransactionFormType)
}

func TestParseOwnershipAff10b5OneValues(t *testing.T) {
	base := string(testdata(t, "form5.xml"))
	for text, want := range map[string]bool{"1": true, "0": false, "true": true, "false": false, " TRUE ": true, "False": false} {
		f, err := ParseOwnership([]byte(strings.Replace(base, "<aff10b5One> FALSE </aff10b5One>", "<aff10b5One>"+text+"</aff10b5One>", 1)))
		require.NoError(t, err, text)
		require.Equal(t, want, *f.Aff10b5One, text)
	}
}

func TestParseOwnershipErrors(t *testing.T) {
	form4 := string(testdata(t, "form4.xml"))

	_, err := ParseOwnership(testdata(t, "legacy_form4.htm"))
	require.ErrorIs(t, err, ErrUnsupportedFormat)
	_, err = ParseOwnership([]byte("<SEC-DOCUMENT>0000320193-01-500001.txt\n<TYPE>4"))
	require.ErrorIs(t, err, ErrUnsupportedFormat)
	_, err = ParseOwnership(testdata(t, "form144.xml"))
	require.ErrorIs(t, err, ErrUnsupportedFormat)

	// 非法 XML：是 ErrDocument，不是 ErrUnsupportedFormat。
	for name, body := range map[string]string{
		"truncated": form4[:len(form4)/2],
		"mismatch":  strings.Replace(form4, "</issuerName>", "</issuerNam>", 1),
		"noRoot":    `<?xml version="1.0"?>`,
	} {
		_, err := ParseOwnership([]byte(body))
		require.ErrorIs(t, err, ErrDocument, name)
		require.NotErrorIs(t, err, ErrUnsupportedFormat, name)
	}

	_, err = ParseOwnership([]byte(strings.Replace(form4, "<documentType>4</documentType>", "<documentType>8-K</documentType>", 1)))
	require.ErrorIs(t, err, ErrUnsupportedForm)

	_, err = ParseOwnership([]byte(strings.Replace(form4, "<value>185.5</value>", "<value>N/A</value>", 1)))
	require.ErrorIs(t, err, ErrDocument)
	require.Contains(t, err.Error(), "transactionPricePerShare")

	_, err = ParseOwnership([]byte(strings.Replace(form4, "<aff10b5One>true</aff10b5One>", "<aff10b5One>maybe</aff10b5One>", 1)))
	require.ErrorIs(t, err, ErrDocument)
}
