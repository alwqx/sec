package edgar

import (
	"context"
	"strings"
)

// Form144Filing 是一份 Form 144（含 144/A）拟减持申报的 XML。
type Form144Filing struct {
	URL            string `json:"url,omitempty"` // 实际读取的原始 XML 地址，ParseForm144 时为空
	SubmissionType string `json:"submission_type"`

	Issuer Form144Issuer `json:"issuer"`
	// Seller 是拟出售证券的账户所有人；Form 144 XML 只有姓名与身份关系，没有该人的地址。
	Seller Form144Seller `json:"seller"`

	SecuritiesInformation []Form144Security `json:"securities_information"`
	SecuritiesToBeSold    []Form144Acquired `json:"securities_to_be_sold"`
	// NothingToReportInPast3Months 为 true 表示申报人勾选了过去 3 个月没有卖出。
	NothingToReportInPast3Months bool              `json:"nothing_to_report_in_past_3_months"`
	SecuritiesSoldInPast3Months  []Form144PastSale `json:"securities_sold_in_past_3_months"`
	Remarks                      string            `json:"remarks,omitempty"`
	NoticeDate                   string            `json:"notice_date,omitempty"`
	PlanAdoptionDates            []string          `json:"plan_adoption_dates,omitempty"` // Rule 10b5-1 计划采纳日
	Signature                    string            `json:"signature,omitempty"`
}

// Form144Issuer 是 Form 144 的发行人。
type Form144Issuer struct {
	CIK           int            `json:"cik"`
	Name          string         `json:"name"`
	SECFileNumber string         `json:"sec_file_number,omitempty"`
	Address       Form144Address `json:"address"`
	Phone         string         `json:"phone,omitempty"`
}

// Form144Seller 是拟出售证券的人。
type Form144Seller struct {
	Name                 string   `json:"name"`
	RelationshipToIssuer []string `json:"relationship_to_issuer"`
}

// Form144Address 是 Form 144 XML 里的地址；StateOrCountry 是 EDGAR 州或国家代码。
type Form144Address struct {
	Street1        string `json:"street1,omitempty"`
	Street2        string `json:"street2,omitempty"`
	City           string `json:"city,omitempty"`
	StateOrCountry string `json:"state_or_country,omitempty"`
	ZipCode        string `json:"zip_code,omitempty"`
}

// Form144Security 是一类拟出售证券。
type Form144Security struct {
	SecurityClassTitle   string         `json:"security_class_title"`
	BrokerName           string         `json:"broker_name,omitempty"`
	BrokerAddress        Form144Address `json:"broker_address"`
	UnitsToBeSold        *float64       `json:"units_to_be_sold,omitempty"`
	AggregateMarketValue *float64       `json:"aggregate_market_value,omitempty"`
	UnitsOutstanding     *float64       `json:"units_outstanding,omitempty"`
	ApproxSaleDate       string         `json:"approx_sale_date,omitempty"` // YYYY-MM-DD
	ExchangeName         string         `json:"exchange_name,omitempty"`
}

// Form144Acquired 是拟出售证券的取得记录。
type Form144Acquired struct {
	SecurityClassTitle  string   `json:"security_class_title"`
	AcquiredDate        string   `json:"acquired_date,omitempty"`
	NatureOfAcquisition string   `json:"nature_of_acquisition,omitempty"`
	AcquiredFrom        string   `json:"acquired_from,omitempty"`
	IsGift              bool     `json:"is_gift"`
	AmountAcquired      *float64 `json:"amount_acquired,omitempty"`
	PaymentDate         string   `json:"payment_date,omitempty"`
	NatureOfPayment     string   `json:"nature_of_payment,omitempty"`
}

// Form144PastSale 是过去 3 个月的一笔卖出。
type Form144PastSale struct {
	SellerName         string         `json:"seller_name"`
	SellerAddress      Form144Address `json:"seller_address"`
	SecurityClassTitle string         `json:"security_class_title"`
	SaleDate           string         `json:"sale_date,omitempty"`
	AmountSold         *float64       `json:"amount_sold,omitempty"`
	GrossProceeds      *float64       `json:"gross_proceeds,omitempty"`
}

// Form144 读取一份 Form 144（含 144/A）的原始 XML 并解析。raw 可以是原始 XML、XSL 渲染路径
// （如 .../xsl144X01/primary_doc.xml）或申报目录下的其他文件；2023 年前的纸质申报返回 ErrUnsupportedFormat。
func (c *Client) Form144(ctx context.Context, raw string) (*Form144Filing, error) {
	data, link, err := c.filingXML(ctx, raw, "144")
	if err != nil {
		return nil, err
	}
	filing, err := ParseForm144(data)
	if err != nil {
		return nil, err
	}
	filing.URL = link
	return filing, nil
}

// ParseForm144 解析 Form 144 的 edgarSubmission XML。根元素不对或内容不是 XML 时返回 ErrUnsupportedFormat，
// XML 语法错误返回 ErrDocument。日期统一规范化为 YYYY-MM-DD。
func ParseForm144(data []byte) (*Form144Filing, error) {
	var doc rawForm144
	if err := decodeXML(data, "edgarSubmission", "Form 144", &doc); err != nil {
		return nil, err
	}
	submission := strings.ToUpper(strings.TrimSpace(doc.SubmissionType))
	if BaseForm(submission) != "144" {
		return nil, unsupportedForm{got: submission, want: "Form 144"}
	}
	fd := doc.FormData
	f := &Form144Filing{
		SubmissionType: submission,
		Issuer: Form144Issuer{
			CIK:           parseCIK(fd.Issuer.CIK),
			Name:          strings.TrimSpace(fd.Issuer.Name),
			SECFileNumber: strings.TrimSpace(fd.Issuer.SECFileNumber),
			Address:       fd.Issuer.Address.address(),
			Phone:         strings.TrimSpace(fd.Issuer.Phone),
		},
		Seller:                       Form144Seller{Name: strings.TrimSpace(fd.Issuer.SellerName), RelationshipToIssuer: []string{}},
		SecuritiesInformation:        []Form144Security{},
		SecuritiesToBeSold:           []Form144Acquired{},
		NothingToReportInPast3Months: bool(fd.NothingToReport),
		SecuritiesSoldInPast3Months:  []Form144PastSale{},
		Remarks:                      strings.TrimSpace(fd.Remarks),
		NoticeDate:                   isoDate(fd.Signature.NoticeDate),
		Signature:                    strings.TrimSpace(fd.Signature.Signature),
	}
	for _, r := range fd.Issuer.Relationships {
		if r = strings.TrimSpace(r); r != "" {
			f.Seller.RelationshipToIssuer = append(f.Seller.RelationshipToIssuer, r)
		}
	}
	for _, d := range fd.Signature.PlanAdoptionDates {
		if d = isoDate(d); d != "" {
			f.PlanAdoptionDates = append(f.PlanAdoptionDates, d)
		}
	}
	var err error
	for _, s := range fd.SecuritiesInformation {
		sec := Form144Security{
			SecurityClassTitle: strings.TrimSpace(s.ClassTitle),
			BrokerName:         strings.TrimSpace(s.Broker.Name),
			BrokerAddress:      s.Broker.Address.address(),
			ApproxSaleDate:     isoDate(s.ApproxSaleDate),
			ExchangeName:       strings.TrimSpace(s.ExchangeName),
		}
		if sec.UnitsToBeSold, err = parseNumber(s.UnitsSold, "noOfUnitsSold"); err != nil {
			return nil, err
		}
		if sec.AggregateMarketValue, err = parseNumber(s.AggregateMarketValue, "aggregateMarketValue"); err != nil {
			return nil, err
		}
		if sec.UnitsOutstanding, err = parseNumber(s.UnitsOutstanding, "noOfUnitsOutstanding"); err != nil {
			return nil, err
		}
		f.SecuritiesInformation = append(f.SecuritiesInformation, sec)
	}
	for _, a := range fd.SecuritiesToBeSold {
		acq := Form144Acquired{
			SecurityClassTitle:  strings.TrimSpace(a.ClassTitle),
			AcquiredDate:        isoDate(a.AcquiredDate),
			NatureOfAcquisition: strings.TrimSpace(a.Nature),
			AcquiredFrom:        strings.TrimSpace(a.From),
			IsGift:              bool(a.IsGift),
			PaymentDate:         isoDate(a.PaymentDate),
			NatureOfPayment:     strings.TrimSpace(a.NatureOfPayment),
		}
		if acq.AmountAcquired, err = parseNumber(a.Amount, "amountOfSecuritiesAcquired"); err != nil {
			return nil, err
		}
		f.SecuritiesToBeSold = append(f.SecuritiesToBeSold, acq)
	}
	for _, s := range fd.SoldInPast3Months {
		sale := Form144PastSale{
			SellerName:         strings.TrimSpace(s.Seller.Name),
			SellerAddress:      s.Seller.Address.address(),
			SecurityClassTitle: strings.TrimSpace(s.ClassTitle),
			SaleDate:           isoDate(s.SaleDate),
		}
		if sale.AmountSold, err = parseNumber(s.Amount, "amountOfSecuritiesSold"); err != nil {
			return nil, err
		}
		if sale.GrossProceeds, err = parseNumber(s.GrossProceeds, "grossProceeds"); err != nil {
			return nil, err
		}
		f.SecuritiesSoldInPast3Months = append(f.SecuritiesSoldInPast3Months, sale)
	}
	return f, nil
}

type rawForm144Address struct {
	Street1        string `xml:"street1"`
	Street2        string `xml:"street2"`
	City           string `xml:"city"`
	StateOrCountry string `xml:"stateOrCountry"`
	ZipCode        string `xml:"zipCode"`
}

func (a rawForm144Address) address() Form144Address {
	return Form144Address{
		Street1:        strings.TrimSpace(a.Street1),
		Street2:        strings.TrimSpace(a.Street2),
		City:           strings.TrimSpace(a.City),
		StateOrCountry: strings.TrimSpace(a.StateOrCountry),
		ZipCode:        strings.TrimSpace(a.ZipCode),
	}
}

type rawForm144 struct {
	SubmissionType string `xml:"headerData>submissionType"`
	FormData       struct {
		Issuer struct {
			CIK           string            `xml:"issuerCik"`
			Name          string            `xml:"issuerName"`
			SECFileNumber string            `xml:"secFileNumber"`
			Address       rawForm144Address `xml:"issuerAddress"`
			Phone         string            `xml:"issuerContactPhone"`
			SellerName    string            `xml:"nameOfPersonForWhoseAccountTheSecuritiesAreToBeSold"`
			Relationships []string          `xml:"relationshipsToIssuer>relationshipToIssuer"`
		} `xml:"issuerInfo"`
		SecuritiesInformation []struct {
			ClassTitle string `xml:"securitiesClassTitle"`
			Broker     struct {
				Name    string            `xml:"name"`
				Address rawForm144Address `xml:"address"`
			} `xml:"brokerOrMarketmakerDetails"`
			UnitsSold            string `xml:"noOfUnitsSold"`
			AggregateMarketValue string `xml:"aggregateMarketValue"`
			UnitsOutstanding     string `xml:"noOfUnitsOutstanding"`
			ApproxSaleDate       string `xml:"approxSaleDate"`
			ExchangeName         string `xml:"securitiesExchangeName"`
		} `xml:"securitiesInformation"`
		SecuritiesToBeSold []struct {
			ClassTitle      string  `xml:"securitiesClassTitle"`
			AcquiredDate    string  `xml:"acquiredDate"`
			Nature          string  `xml:"natureOfAcquisitionTransaction"`
			From            string  `xml:"nameOfPersonfromWhomAcquired"`
			IsGift          xmlBool `xml:"isGiftTransaction"`
			Amount          string  `xml:"amountOfSecuritiesAcquired"`
			PaymentDate     string  `xml:"paymentDate"`
			NatureOfPayment string  `xml:"natureOfPayment"`
		} `xml:"securitiesToBeSold"`
		NothingToReport   xmlBool `xml:"nothingToReportFlagOnSecuritiesSoldInPast3Months"`
		SoldInPast3Months []struct {
			Seller struct {
				Name    string            `xml:"name"`
				Address rawForm144Address `xml:"address"`
			} `xml:"sellerDetails"`
			ClassTitle    string `xml:"securitiesClassTitle"`
			SaleDate      string `xml:"saleDate"`
			Amount        string `xml:"amountOfSecuritiesSold"`
			GrossProceeds string `xml:"grossProceeds"`
		} `xml:"securitiesSoldInPast3Months"`
		Remarks   string `xml:"remarks"`
		Signature struct {
			NoticeDate        string   `xml:"noticeDate"`
			PlanAdoptionDates []string `xml:"planAdoptionDates>planAdoptionDate"`
			Signature         string   `xml:"signature"`
		} `xml:"noticeSignature"`
	} `xml:"formData"`
}
