package edgar

import (
	"context"
	"encoding/xml"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Schedule13 表单类型。2024-12-18 起大股东（持股超过 5%）实益持股披露改用 XML 结构化的 SCHEDULE 13D / 13G，
// 此前的 SC 13D / SC 13G 是 HTML 或纯文本，不支持解析（返回 ErrUnsupportedFormat）。
const (
	FormSchedule13D = "SCHEDULE 13D"
	FormSchedule13G = "SCHEDULE 13G"
)

// schedule13Forms 是 Schedule13 读取申报目录时接受的基础类型：旧版 SC 13D / SC 13G 也接受，
// 这样旧版申报因为目录里没有原始 XML 返回 ErrUnsupportedFormat，而不是"类型不对"。
var schedule13Forms = []string{FormSchedule13D, FormSchedule13G, "SC 13D", "SC 13G"}

// Schedule13Filing 是一份 SCHEDULE 13D（主动投资）或 SCHEDULE 13G（被动投资）大股东持股申报。
type Schedule13Filing struct {
	Form                 string                `json:"form"` // SCHEDULE 13D 或 SCHEDULE 13G，不含 /A
	IsAmendment          bool                  `json:"is_amendment"`
	AmendmentNo          int                   `json:"amendment_no,omitempty"`
	PreviousAccession    string                `json:"previous_accession,omitempty"` // 修订版对应的上一份申报
	SecurityTitle        string                `json:"security_title"`
	CUSIP                []string              `json:"cusip"`
	DateOfEvent          string                `json:"date_of_event"` // 触发申报义务的事件日期，YYYY-MM-DD
	Issuer               Schedule13Issuer      `json:"issuer"`
	Rules                []string              `json:"rules,omitempty"` // 13G 申报依据，如 Rule 13d-1(c)
	ReportingPersons     []Schedule13Person    `json:"reporting_persons"`
	Items                []Schedule13Item      `json:"items"`                            // 13D 的 Item 1~7，13G 的 Item 1~10
	FundsSource          string                `json:"funds_source,omitempty"`           // 13D Item 3：资金来源
	PurposeOfTransaction string                `json:"purpose_of_transaction,omitempty"` // 13D Item 4：交易目的
	Certification        string                `json:"certification,omitempty"`          // 13G Item 10：被动投资声明
	Signatures           []Schedule13Signature `json:"signatures,omitempty"`
}

// Schedule13Issuer 是被持股的发行人。
type Schedule13Issuer struct {
	CIK     int    `json:"cik"`
	Name    string `json:"name"`
	Address string `json:"address,omitempty"`
}

// Schedule13Person 是一个申报人（联合申报时每个主体一条），股数和比例来自封面表格。
type Schedule13Person struct {
	Name                      string   `json:"name"`
	CIK                       int      `json:"cik,omitempty"`
	CitizenshipOrOrganization string   `json:"citizenship_or_organization"`
	TypeOfReportingPerson     []string `json:"type_of_reporting_person"`  // IN、IA、PN、HC、OO 等，可多选
	MemberOfGroup             string   `json:"member_of_group,omitempty"` // a：是一致行动组成员；b：否
	FundType                  []string `json:"fund_type,omitempty"`       // 13D 资金来源代码，如 WC、PF、OO
	LegalProceedings          bool     `json:"legal_proceedings,omitempty"`
	SoleVotingPower           float64  `json:"sole_voting_power"`
	SharedVotingPower         float64  `json:"shared_voting_power"`
	SoleDispositivePower      float64  `json:"sole_dispositive_power"`
	SharedDispositivePower    float64  `json:"shared_dispositive_power"`
	AggregateAmountOwned      float64  `json:"aggregate_amount_owned"`
	AggregateExcludesShares   bool     `json:"aggregate_excludes_shares,omitempty"` // 13G 第 10 行 / 13D 第 12 行：合计数不含某些股份
	PercentOfClass            float64  `json:"percent_of_class"`
	Comments                  string   `json:"comments,omitempty"`
}

// Schedule13Item 是正文的一个条款。Fields 按原文顺序列出条款里的文字字段（XML 元素名与内容），Text 是它们拼接后的正文。
type Schedule13Item struct {
	Number        int               `json:"number"`
	NotApplicable bool              `json:"not_applicable,omitempty"`
	Fields        []Schedule13Field `json:"fields,omitempty"`
	Text          string            `json:"text,omitempty"`
}

// Schedule13Field 是条款里的一个文字字段，Name 是 XML 元素名，如 fundsSource、transactionPurpose。
type Schedule13Field struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

// Schedule13Signature 是签名。
type Schedule13Signature struct {
	ReportingPerson string `json:"reporting_person"`
	Signature       string `json:"signature"`
	Title           string `json:"title"`
	Date            string `json:"date"`
}

// Item 返回编号为 n 的条款，没有时返回 nil。
func (f *Schedule13Filing) Item(n int) *Schedule13Item {
	for i := range f.Items {
		if f.Items[i].Number == n {
			return &f.Items[i]
		}
	}
	return nil
}

// Schedule13 下载并解析 SCHEDULE 13D / 13G 申报。raw 可以是原始 primary_doc.xml、XSL 渲染路径
// （如 .../xslSCHEDULE_13D_X01/primary_doc.xml）或申报目录下的其他文件；2024-12-18 前的旧版 SC 13D / SC 13G
// （HTML 或纯文本）返回 ErrUnsupportedFormat。
func (c *Client) Schedule13(ctx context.Context, raw string) (*Schedule13Filing, error) {
	body, _, err := c.filingXML(ctx, raw, schedule13Forms...)
	if err != nil {
		return nil, err
	}
	return ParseSchedule13(body)
}

// ParseSchedule13 解析 SCHEDULE 13D / 13G 的 edgarSubmission XML。内容不是 XML、根元素不对时返回
// ErrUnsupportedFormat，是其他类型的 edgarSubmission（如 Form 144）时返回 ErrUnsupportedForm，
// XML 语法错误或数值无效返回 ErrDocument。
func ParseSchedule13(data []byte) (*Schedule13Filing, error) {
	var raw rawSchedule13
	if err := decodeXML(data, "edgarSubmission", "SCHEDULE 13D / 13G", &raw); err != nil {
		return nil, err
	}
	return raw.filing()
}

type rawSchedule13 struct {
	XMLName xml.Name
	Header  struct {
		SubmissionType    string `xml:"submissionType"`
		PreviousAccession string `xml:"previousAccessionNumber"`
	} `xml:"headerData"`
	Form struct {
		Cover struct {
			AmendmentNo   string `xml:"amendmentNo"`
			SecurityTitle string `xml:"securitiesClassTitle"`
			DateOfEvent   string `xml:"dateOfEvent"`                          // 13D
			EventDate     string `xml:"eventDateRequiresFilingThisStatement"` // 13G
			Issuer        struct {
				CIK      string            `xml:"issuerCIK"`
				Cik      string            `xml:"issuerCik"`
				CUSIP    []string          `xml:"issuerCUSIP"`
				Cusip    []string          `xml:"issuerCusip"`
				Cusips   []string          `xml:"issuerCusips>issuerCusipNumber"`
				Name     string            `xml:"issuerName"`
				Address  rawSchedule13Addr `xml:"address"`                               // 13D
				Address2 rawSchedule13Addr `xml:"issuerPrincipalExecutiveOfficeAddress"` // 13G
			} `xml:"issuerInfo"`
			Rules []string `xml:"designateRulesPursuantThisScheduleFiled>designateRulePursuantThisScheduleFiled"`
		} `xml:"coverPageHeader"`
		Persons13D []rawSchedule13Person `xml:"reportingPersons>reportingPersonInfo"`
		Persons13G []rawSchedule13Person `xml:"coverPageHeaderReportingPersonDetails"`
		Items13D   rawSchedule13Items    `xml:"items1To7"`
		Items13G   rawSchedule13Items    `xml:"items"`
		Sig13D     []struct {
			Person  string                   `xml:"signatureReportingPerson"`
			Details []rawSchedule13SigDetail `xml:"signatureDetails"`
		} `xml:"signatureInfo>signaturePerson"`
		Sig13G []struct {
			Person  string                   `xml:"reportingPersonName"`
			Details []rawSchedule13SigDetail `xml:"signatureDetails"`
		} `xml:"signatureInformation"`
	} `xml:"formData"`
}

type rawSchedule13SigDetail struct {
	Signature string `xml:"signature"`
	Title     string `xml:"title"`
	Date      string `xml:"date"`
}

type rawSchedule13Addr struct {
	Street1 string `xml:"street1"`
	Street2 string `xml:"street2"`
	City    string `xml:"city"`
	State   string `xml:"stateOrCountry"`
	Zip     string `xml:"zipCode"`
}

func (a rawSchedule13Addr) String() string {
	parts := []string{}
	for _, p := range []string{a.Street1, a.Street2, a.City, strings.TrimSpace(a.State + " " + a.Zip)} {
		if p = strings.TrimSpace(p); p != "" && (len(parts) == 0 || parts[len(parts)-1] != p) {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, ", ")
}

// rawSchedule13Person 同时兼容 13D 的 reportingPersonInfo 与 13G 的 coverPageHeaderReportingPersonDetails。
type rawSchedule13Person struct {
	CIK         string   `xml:"reportingPersonCIK"`
	NoCIK       xmlBool  `xml:"reportingPersonNoCIK"`
	Name        string   `xml:"reportingPersonName"`
	Member13D   string   `xml:"memberOfGroup"`
	Member13G   string   `xml:"memberGroup"`
	FundType    []string `xml:"fundType"`
	Legal       xmlBool  `xml:"legalProceedings"`
	Citizenship string   `xml:"citizenshipOrOrganization"`
	// 13D 的股数直接放在 reportingPersonInfo 下，13G 包在 reportingPersonBeneficiallyOwnedNumberOfShares 里。
	rawSchedule13Powers
	Shares13G    rawSchedule13Powers `xml:"reportingPersonBeneficiallyOwnedNumberOfShares"`
	Aggregate13D string              `xml:"aggregateAmountOwned"`
	Aggregate13G string              `xml:"reportingPersonBeneficiallyOwnedAggregateNumberOfShares"`
	Exclude13D   xmlBool             `xml:"isAggregateExcludeShares"`
	Exclude13G   xmlBool             `xml:"aggregateAmountExcludesCertainSharesFlag"`
	Percent13D   string              `xml:"percentOfClass"`
	Percent13G   string              `xml:"classPercent"`
	Types        []string            `xml:"typeOfReportingPerson"`
	Comments13G  string              `xml:"comments"`
	Comments13D  string              `xml:"commentContent"`
}

type rawSchedule13Powers struct {
	SoleVoting        string `xml:"soleVotingPower"`
	SharedVoting      string `xml:"sharedVotingPower"`
	SoleDispositive   string `xml:"soleDispositivePower"`
	SharedDispositive string `xml:"sharedDispositivePower"`
}

// rawSchedule13Items 读取 items1To7 / items 下的 item1、item2……，逐条按原文顺序收集文字字段。
type rawSchedule13Items struct {
	Items []Schedule13Item
}

var schedule13ItemName = regexp.MustCompile(`^(?i:item)(\d{1,2})$`)

func (r *rawSchedule13Items) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	for {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.EndElement:
			return nil
		case xml.StartElement:
			m := schedule13ItemName.FindStringSubmatch(t.Name.Local)
			if m == nil {
				if err := d.Skip(); err != nil {
					return err
				}
				continue
			}
			n, _ := strconv.Atoi(m[1])
			item := Schedule13Item{Number: n}
			if err := collectFields(d, &item); err != nil {
				return err
			}
			texts := make([]string, 0, len(item.Fields))
			for _, f := range item.Fields {
				texts = append(texts, f.Text)
			}
			item.Text = strings.Join(texts, "\n\n")
			r.Items = append(r.Items, item)
		}
	}
}

// collectFields 读取条款元素直到结束，把每个叶子元素作为一个字段（按原文顺序）。嵌套分组（如 13G Item 4 的
// numberOfSharesPersonHas）展开成各个子字段；地址（street1、city 等）拼成一个字段，名字用地址元素名。
// notApplicableFlag 不作为字段，记在 NotApplicable；其他 Y/N 标志字段原样保留，便于调用方按名字判断。
func collectFields(d *xml.Decoder, item *Schedule13Item) error {
	for {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.EndElement:
			return nil
		case xml.StartElement:
			node, err := readNode(d, t.Name.Local)
			if err != nil {
				return err
			}
			if err := node.fields(item); err != nil {
				return err
			}
		}
	}
}

// xmlNode 是条款里的一个元素：叶子元素只有文字，分组元素只看子元素。
type xmlNode struct {
	name     string
	text     string
	children []xmlNode
}

// readNode 读取元素直到结束（开始标签已读）。
func readNode(d *xml.Decoder, name string) (xmlNode, error) {
	node := xmlNode{name: name}
	var text strings.Builder
	for {
		tok, err := d.Token()
		if err != nil {
			return node, err
		}
		switch t := tok.(type) {
		case xml.CharData:
			text.Write(t)
		case xml.StartElement:
			child, err := readNode(d, t.Name.Local)
			if err != nil {
				return node, err
			}
			node.children = append(node.children, child)
		case xml.EndElement:
			node.text = normalizeText(text.String())
			return node, nil
		}
	}
}

// addressParts 是 EDGAR 通用地址（com:）的子元素。
var addressParts = map[string]bool{"street1": true, "street2": true, "city": true, "stateOrCountry": true, "zipCode": true, "stateOrCountryDescription": true}

func (n xmlNode) isAddress() bool {
	for _, c := range n.children {
		if !addressParts[c.name] || len(c.children) > 0 {
			return false
		}
	}
	return len(n.children) > 0
}

func (n xmlNode) fields(item *Schedule13Item) error {
	switch {
	case strings.EqualFold(n.name, "notApplicableFlag"):
		v, err := parseFlag(n.text)
		if err != nil {
			return fmt.Errorf("%w：item%d <%s>：%w", ErrDocument, item.Number, n.name, err)
		}
		item.NotApplicable = v
	case n.isAddress():
		parts := []string{}
		for _, c := range n.children {
			if c.text != "" {
				parts = append(parts, c.text)
			}
		}
		if len(parts) > 0 {
			item.Fields = append(item.Fields, Schedule13Field{Name: n.name, Text: strings.Join(parts, ", ")})
		}
	case len(n.children) > 0:
		for _, c := range n.children {
			if err := c.fields(item); err != nil {
				return err
			}
		}
	case n.text != "":
		item.Fields = append(item.Fields, Schedule13Field{Name: n.name, Text: n.text})
	}
	return nil
}

// normalizeText 去掉首尾空白，统一换行，保留段落。
func normalizeText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.TrimSpace(s)
}

func (r *rawSchedule13) filing() (*Schedule13Filing, error) {
	form := strings.ToUpper(strings.Join(strings.Fields(r.Header.SubmissionType), " "))
	base, amended := strings.CutSuffix(form, "/A")
	switch {
	case base == FormSchedule13D || base == FormSchedule13G:
	case base == "" && len(r.Form.Persons13D) > 0:
		base = FormSchedule13D
	case base == "" && len(r.Form.Persons13G) > 0:
		base = FormSchedule13G
	case base == "":
		return nil, unsupportedFormat("edgarSubmission 里没有申报类型和申报人，不是 SCHEDULE 13D / 13G")
	default:
		return nil, unsupportedForm{got: form, want: "SCHEDULE 13D 或 SCHEDULE 13G"}
	}
	cover := r.Form.Cover
	f := &Schedule13Filing{
		Form:              base,
		IsAmendment:       amended,
		PreviousAccession: strings.TrimSpace(r.Header.PreviousAccession),
		SecurityTitle:     strings.TrimSpace(cover.SecurityTitle),
		CUSIP:             []string{},
		DateOfEvent:       isoDate(firstNonEmpty(cover.DateOfEvent, cover.EventDate)),
		ReportingPersons:  []Schedule13Person{},
		Items:             []Schedule13Item{},
	}
	if s := strings.TrimSpace(cover.AmendmentNo); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("%w：amendmentNo 不是非负整数：%q", ErrDocument, s)
		}
		f.AmendmentNo = n
		f.IsAmendment = f.IsAmendment || n > 0
	}
	issuer := cover.Issuer
	cik, err := parseSchedule13CIK(firstNonEmpty(issuer.CIK, issuer.Cik), "issuerCIK")
	if err != nil {
		return nil, err
	}
	f.Issuer = Schedule13Issuer{CIK: cik, Name: strings.TrimSpace(issuer.Name), Address: issuer.Address.String()}
	if f.Issuer.Address == "" {
		f.Issuer.Address = issuer.Address2.String()
	}
	seen := map[string]bool{}
	for _, list := range [][]string{issuer.CUSIP, issuer.Cusip, issuer.Cusips} {
		for _, v := range list {
			for _, c := range cusipSplit.Split(v, -1) {
				if c = strings.ToUpper(strings.TrimSpace(c)); c != "" && !seen[c] {
					seen[c] = true
					f.CUSIP = append(f.CUSIP, c)
				}
			}
		}
	}
	for _, rule := range cover.Rules {
		if rule = strings.TrimSpace(rule); rule != "" {
			f.Rules = append(f.Rules, rule)
		}
	}
	persons := r.Form.Persons13D
	if base == FormSchedule13G || len(persons) == 0 {
		persons = append(persons, r.Form.Persons13G...)
	}
	for i, p := range persons {
		person, err := p.person()
		if err != nil {
			return nil, fmt.Errorf("第 %d 个申报人：%w", i+1, err)
		}
		f.ReportingPersons = append(f.ReportingPersons, person)
	}
	items := r.Form.Items13D.Items
	if len(items) == 0 {
		items = r.Form.Items13G.Items
	}
	if items != nil {
		f.Items = items
	}
	f.FundsSource = itemField(f, 3, "fundsSource")
	f.PurposeOfTransaction = itemField(f, 4, "transactionPurpose")
	f.Certification = itemField(f, 10, "certifications")
	for _, s := range r.Form.Sig13D {
		for _, d := range s.Details {
			f.Signatures = append(f.Signatures, d.signature(s.Person))
		}
	}
	for _, s := range r.Form.Sig13G {
		for _, d := range s.Details {
			f.Signatures = append(f.Signatures, d.signature(s.Person))
		}
	}
	return f, nil
}

var cusipSplit = regexp.MustCompile(`[,;\s]+`)

func (d rawSchedule13SigDetail) signature(person string) Schedule13Signature {
	return Schedule13Signature{
		ReportingPerson: strings.TrimSpace(person),
		Signature:       strings.TrimSpace(d.Signature),
		Title:           strings.TrimSpace(d.Title),
		Date:            isoDate(d.Date),
	}
}

// itemField 返回条款 n 中名为 name 的字段文字（不区分大小写），没有时返回空。
func itemField(f *Schedule13Filing, n int, name string) string {
	item := f.Item(n)
	if item == nil {
		return ""
	}
	for _, field := range item.Fields {
		if strings.EqualFold(field.Name, name) {
			return field.Text
		}
	}
	return ""
}

func (p rawSchedule13Person) person() (Schedule13Person, error) {
	out := Schedule13Person{
		Name:                      strings.TrimSpace(p.Name),
		CitizenshipOrOrganization: strings.TrimSpace(p.Citizenship),
		TypeOfReportingPerson:     trimList(p.Types),
		MemberOfGroup:             strings.ToLower(strings.TrimSpace(firstNonEmpty(p.Member13D, p.Member13G))),
		FundType:                  trimList(p.FundType),
		LegalProceedings:          bool(p.Legal),
		AggregateExcludesShares:   bool(p.Exclude13D || p.Exclude13G),
		Comments:                  normalizeText(firstNonEmpty(p.Comments13D, p.Comments13G)),
	}
	if !p.NoCIK {
		cik, err := parseSchedule13CIK(p.CIK, "reportingPersonCIK")
		if err != nil {
			return out, err
		}
		out.CIK = cik
	}
	powers := p.rawSchedule13Powers
	if powers == (rawSchedule13Powers{}) {
		powers = p.Shares13G
	}
	fields := []struct {
		dst        *float64
		text, name string
	}{
		{&out.SoleVotingPower, powers.SoleVoting, "soleVotingPower"},
		{&out.SharedVotingPower, powers.SharedVoting, "sharedVotingPower"},
		{&out.SoleDispositivePower, powers.SoleDispositive, "soleDispositivePower"},
		{&out.SharedDispositivePower, powers.SharedDispositive, "sharedDispositivePower"},
		{&out.AggregateAmountOwned, firstNonEmpty(p.Aggregate13D, p.Aggregate13G), "aggregateAmountOwned"},
		{&out.PercentOfClass, strings.TrimSuffix(strings.TrimSpace(firstNonEmpty(p.Percent13D, p.Percent13G)), "%"), "percentOfClass"},
	}
	for _, field := range fields {
		v, err := parseNumber(field.text, field.name)
		if err != nil {
			return out, err
		}
		if v != nil {
			*field.dst = *v
		}
	}
	return out, nil
}

// parseSchedule13CIK 解析可能带前导零的 CIK，空文本返回 0。
func parseSchedule13CIK(text, field string) (int, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(text)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%w：%s 不是有效的 CIK：%q", ErrDocument, field, text)
	}
	return n, nil
}

func trimList(list []string) []string {
	out := []string{}
	for _, v := range list {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
