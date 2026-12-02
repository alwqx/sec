package bls

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/alwqx/sec/utils"
)

// payrollReleasesURL 是费城联储实时数据集（RTDSM）整理的非农月度新增首次、第二次、第三次公布值。
// 原始数值来自BLS历次《就业形势》公布；费城联储按BLS发布时间表从各月版本中抽取。
const payrollReleasesURL = "https://www.philadelphiafed.org/-/media/frbp/assets/surveys-and-data/real-time-data/data-files/xlsx/employ_level_first_second_third.xlsx"

// PayrollReleasesPage 是档案的说明页，含方法、政府停摆期缺失规则与引用要求。
const PayrollReleasesPage = "https://www.philadelphiafed.org/surveys-and-data/real-time-data-research/employ"

const payrollReleasesMaxBytes = 4 << 20

// PayrollReleases 是某月非农新增在各次公布中的官方值，单位千个岗位、季调。
// 值为nil表示档案未收录：可能尚未公布，或费城联储按“同质性原则”将停摆期受影响的公布标为缺失。
type PayrollReleases struct {
	First            *float64 `json:"first_release_change_thousands"`
	Second           *float64 `json:"second_release_change_thousands"`
	Third            *float64 `json:"third_release_change_thousands"`
	MostRecent       *float64 `json:"archive_most_recent_change_thousands"`
	RawFirst         string   `json:"raw_first"`
	RawSecond        string   `json:"raw_second"`
	RawThird         string   `json:"raw_third"`
	RawMostRecent    string   `json:"raw_most_recent"`
	SourcePeriodText string   `json:"source_period"`
}

type payrollReleasesCache struct {
	Source    string    `json:"source"`
	FetchedAt time.Time `json:"fetched_at"`
	Workbook  []byte    `json:"workbook"`
}

type payrollReleaseArchive struct {
	Values      map[string]PayrollReleases
	UpdatedText string
	Updated     *time.Time
}

// fetchPayrollReleases 与BLS API缓存独立；显式请求档案时来源故障直接报错，不以本机观测替代。
func (c *Client) fetchPayrollReleases(ctx context.Context) (*payrollReleaseArchive, time.Time, error) {
	if err := ctx.Err(); err != nil {
		return nil, time.Time{}, err
	}
	endpoint := c.releasesEndpoint
	if endpoint == "" {
		endpoint = payrollReleasesURL
	}
	cachePath := filepath.Join(c.CacheDir, "payroll-releases.json")
	if c.CacheDir != "" && !c.Refresh {
		if raw, err := os.ReadFile(cachePath); err == nil {
			var saved payrollReleasesCache
			if json.Unmarshal(raw, &saved) == nil && saved.Source == endpoint && time.Since(saved.FetchedAt) >= 0 && time.Since(saved.FetchedAt) < 6*time.Hour {
				if archive, err := parsePayrollReleases(saved.Workbook); err == nil {
					return archive, saved.FetchedAt, nil
				}
			}
		}
	}
	resp, err := utils.MakeRequest(ctx, http.MethodGet, endpoint, nil, nil, 60*time.Second)
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("下载费城联储非农公布值档案失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, time.Time{}, fmt.Errorf("费城联储非农公布值档案返回HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, payrollReleasesMaxBytes+1))
	if err != nil {
		return nil, time.Time{}, err
	}
	if len(raw) > payrollReleasesMaxBytes {
		return nil, time.Time{}, fmt.Errorf("费城联储非农公布值档案超过大小限制")
	}
	archive, err := parsePayrollReleases(raw)
	if err != nil {
		return nil, time.Time{}, err
	}
	if err := ctx.Err(); err != nil {
		return nil, time.Time{}, err
	}
	fetched := time.Now().UTC()
	if c.CacheDir != "" {
		if err := writePayrollReleasesCache(c.CacheDir, cachePath, payrollReleasesCache{endpoint, fetched, raw}); err != nil {
			return nil, time.Time{}, err
		}
	}
	return archive, fetched, nil
}

func writePayrollReleasesCache(dir, target string, value payrollReleasesCache) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".payroll-releases-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), target)
}

type releaseXMLText struct{ Text string }

// Excel共享字符串可能是富文本，顺序拼接全部t节点。
func (s *releaseXMLText) UnmarshalXML(decoder *xml.Decoder, start xml.StartElement) error {
	var text strings.Builder
	depth := 1
	for depth > 0 {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		switch node := token.(type) {
		case xml.StartElement:
			if node.Name.Local == "t" {
				var part string
				if err := decoder.DecodeElement(&part, &node); err != nil {
					return err
				}
				text.WriteString(part)
			} else {
				depth++
			}
		case xml.EndElement:
			depth--
		}
	}
	s.Text = text.String()
	return nil
}

type releaseXMLCell struct {
	Ref    string         `xml:"r,attr"`
	Type   string         `xml:"t,attr"`
	Value  string         `xml:"v"`
	Inline releaseXMLText `xml:"is"`
}

var (
	releasePeriod  = regexp.MustCompile(`^([0-9]{4}):(0[1-9]|1[0-2])$`)
	releaseUpdated = regexp.MustCompile(`^Last updated on:\s*([A-Z][a-z]+ [0-9]{1,2}, [0-9]{4})\s*$`)
)

// readReleaseSheets 按工作表名读取所有单元格文本，列字母到值；不依赖工作表顺序。
func readReleaseSheets(raw []byte) (map[string][]map[string]string, error) {
	book, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, fmt.Errorf("读取费城联储非农公布值档案失败: %w", err)
	}
	read := func(name string, target any) error {
		var entry *zip.File
		for _, file := range book.File {
			if file.Name == name {
				if entry != nil {
					return fmt.Errorf("非农公布值档案XML重复: %s", name)
				}
				entry = file
			}
		}
		if entry == nil {
			return fmt.Errorf("非农公布值档案缺少XML: %s", name)
		}
		if entry.UncompressedSize64 > 8<<20 {
			return fmt.Errorf("非农公布值档案XML超过大小限制: %s", name)
		}
		reader, err := entry.Open()
		if err != nil {
			return err
		}
		defer reader.Close()
		return xml.NewDecoder(io.LimitReader(reader, (8<<20)+1)).Decode(target)
	}
	var workbook struct {
		Sheets []struct {
			Name string `xml:"name,attr"`
			ID   string `xml:"id,attr"`
		} `xml:"sheets>sheet"`
	}
	if err := read("xl/workbook.xml", &workbook); err != nil {
		return nil, err
	}
	var relationships struct {
		Items []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
		} `xml:"Relationship"`
	}
	if err := read("xl/_rels/workbook.xml.rels", &relationships); err != nil {
		return nil, err
	}
	var shared struct {
		Items []releaseXMLText `xml:"si"`
	}
	if err := read("xl/sharedStrings.xml", &shared); err != nil {
		return nil, err
	}
	sheets := map[string][]map[string]string{}
	for _, item := range workbook.Sheets {
		if item.Name != "NOTES" && item.Name != "DATA" {
			continue
		}
		var sheetPath string
		for _, rel := range relationships.Items {
			if rel.ID == item.ID {
				sheetPath = path.Join("xl", rel.Target)
				if strings.HasPrefix(rel.Target, "/") {
					sheetPath = strings.TrimPrefix(rel.Target, "/")
				}
			}
		}
		if !strings.HasPrefix(sheetPath, "xl/worksheets/") || !strings.HasSuffix(sheetPath, ".xml") {
			return nil, fmt.Errorf("非农公布值档案工作表路径无效: %s", item.Name)
		}
		var sheet struct {
			Rows []struct {
				Cells []releaseXMLCell `xml:"c"`
			} `xml:"sheetData>row"`
		}
		if err := read(sheetPath, &sheet); err != nil {
			return nil, err
		}
		rows := make([]map[string]string, 0, len(sheet.Rows))
		for _, row := range sheet.Rows {
			cells := map[string]string{}
			for _, cell := range row.Cells {
				column := strings.TrimRight(cell.Ref, "0123456789")
				if column == "" || column == cell.Ref {
					return nil, fmt.Errorf("非农公布值档案单元格位置无效: %s", cell.Ref)
				}
				if _, ok := cells[column]; ok {
					return nil, fmt.Errorf("非农公布值档案单元格列重复: %s", cell.Ref)
				}
				value := cell.Value
				switch cell.Type {
				case "s":
					if value == "" {
						break
					}
					index, err := strconv.Atoi(value)
					if err != nil || index < 0 || index >= len(shared.Items) {
						return nil, fmt.Errorf("非农公布值档案共享字符串索引无效")
					}
					value = shared.Items[index].Text
				case "inlineStr":
					value = cell.Inline.Text
				case "", "n", "str", "e":
				default:
					return nil, fmt.Errorf("非农公布值档案单元格类型无效: %s", cell.Type)
				}
				cells[column] = strings.TrimSpace(value)
			}
			rows = append(rows, cells)
		}
		sheets[item.Name] = rows
	}
	if sheets["DATA"] == nil || sheets["NOTES"] == nil {
		return nil, fmt.Errorf("非农公布值档案缺少NOTES或DATA工作表")
	}
	return sheets, nil
}

// parsePayrollReleases 先确认变量、单位、季调和列含义，再逐行读取；任何口径不符直接报错。
func parsePayrollReleases(raw []byte) (*payrollReleaseArchive, error) {
	sheets, err := readReleaseSheets(raw)
	if err != nil {
		return nil, err
	}
	archive := &payrollReleaseArchive{Values: map[string]PayrollReleases{}}
	variable, unit := false, false
	for _, row := range sheets["NOTES"] {
		text := row["A"]
		switch {
		case text == "Variable ID: EMPLOY":
			variable = true
		case text == "Unit of Measurement: M/M Change (Thousands of Employees, Seasonally Adjusted)":
			unit = true
		}
		if match := releaseUpdated.FindStringSubmatch(text); match != nil {
			archive.UpdatedText = match[1]
			if date, err := time.Parse("January 2, 2006", match[1]); err == nil {
				archive.Updated = &date
			}
		}
	}
	if !variable || !unit {
		return nil, fmt.Errorf("非农公布值档案变量或单位无法确认")
	}
	header := false
	title := false
	for _, row := range sheets["DATA"] {
		if row["A"] == "M/M Change (Thousands of Employees, Seasonally Adjusted)" {
			title = true
			continue
		}
		if row["A"] == "Date" {
			if row["B"] != "First" || row["C"] != "Second" || row["D"] != "Third" || row["E"] != "Most_Recent" {
				return nil, fmt.Errorf("非农公布值档案列含义无法确认")
			}
			header = title
			continue
		}
		match := releasePeriod.FindStringSubmatch(row["A"])
		if match == nil {
			continue
		}
		if !header {
			return nil, fmt.Errorf("非农公布值档案缺少表头")
		}
		period := match[1] + match[2]
		if _, ok := archive.Values[period]; ok {
			return nil, fmt.Errorf("非农公布值档案月份重复: %s", row["A"])
		}
		item := PayrollReleases{RawFirst: row["B"], RawSecond: row["C"], RawThird: row["D"], RawMostRecent: row["E"], SourcePeriodText: row["A"]}
		for _, field := range []struct {
			raw    string
			target **float64
		}{{item.RawFirst, &item.First}, {item.RawSecond, &item.Second}, {item.RawThird, &item.Third}, {item.RawMostRecent, &item.MostRecent}} {
			if field.raw == "" || field.raw == "#N/A" {
				continue
			}
			number, err := strconv.ParseFloat(field.raw, 64)
			if err != nil || math.IsNaN(number) || math.IsInf(number, 0) {
				return nil, fmt.Errorf("非农公布值档案数值无效: %s %q", row["A"], field.raw)
			}
			*field.target = &number
		}
		archive.Values[period] = item
	}
	if !header || len(archive.Values) == 0 {
		return nil, fmt.Errorf("非农公布值档案未返回有效记录")
	}
	return archive, nil
}
