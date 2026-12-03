package pbc

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// 季度《中国货币政策执行报告》的「人民币存款结构」表公布季末住户人民币存款余额与官方同比。
// 报告只有PDF，内置快照由已核验的表格原文生成，运行时不解析PDF、不访问网络。
//
//go:embed data/household-deposit-yoy.json
var embeddedHouseholdDepositYoY []byte

// HouseholdDepositYoYRelease 是一期季报表格中住户存款行的官方值及其出处。
type HouseholdDepositYoYRelease struct {
	Quarter             string    `json:"quarter"`
	Period              string    `json:"period"`
	YoYPercent          float64   `json:"yoy_percent"`
	RawYoY              string    `json:"raw_yoy"`
	Balance             float64   `json:"balance"`
	RawBalance          string    `json:"raw_balance"`
	TableTitle          string    `json:"table_title"`
	RawRow              string    `json:"raw_row"`
	ReportTitle         string    `json:"report_title"`
	ReportPublishedDate string    `json:"report_published_date"`
	Source              string    `json:"source"`
	Document            string    `json:"document"`
	FetchedAt           time.Time `json:"fetched_at"`
}

type householdDepositYoYHistory struct {
	VerifiedThrough string                       `json:"verified_through"`
	VerifiedAt      time.Time                    `json:"verified_at"`
	Releases        []HouseholdDepositYoYRelease `json:"releases"`
}

var (
	mprDepositTitle  = regexp.MustCompile(`^表\s*\d+\s*(\d{4})\s*年\s*(第一季度|上半年|前三季度)?\s*人民币存款结构(?:情况)?$`)
	mprDepositHeader = regexp.MustCompile(`^(?:(\d{1,2})\s*月末|(\d{4})\s*年末)余额\s+同比增速(（%）)?\s+当年新增额(?:\s+同比多增额)?$`)
	mprDepositRow    = regexp.MustCompile(`^住户存款\s+(\d+)\s+(-?\d+(?:\.\d+)?)(%?)\s+-?\d+(?:\s+-?\d+)?$`)
	mprSpaces        = regexp.MustCompile(`\s+`)
	mprQuarterPhrase = map[string]string{"第一季度": "Q1", "上半年": "Q2", "前三季度": "Q3", "": "Q4"}
)

// parseMPRHouseholdDeposit 只读取表格的住户存款行；全部人民币存款及其他部门行不参与取值。
func parseMPRHouseholdDeposit(text string) (HouseholdDepositYoYRelease, error) {
	var result HouseholdDepositYoYRelease
	lines := []string{}
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) < 4 {
		return result, fmt.Errorf("季报存款结构表不完整")
	}
	title := mprDepositTitle.FindStringSubmatch(lines[0])
	if title == nil {
		return result, fmt.Errorf("不是季报人民币存款结构表: %s", lines[0])
	}
	result.TableTitle = mprSpaces.ReplaceAllString(lines[0], " ")
	result.Quarter = title[1] + mprQuarterPhrase[title[2]]
	quarter, _ := strconv.Atoi(result.Quarter[5:])
	result.Period = fmt.Sprintf("%s%02d", title[1], quarter*3)
	if strings.ReplaceAll(lines[1], " ", "") != "单位：亿元" {
		return result, fmt.Errorf("季报存款结构表单位不是亿元")
	}
	header := mprDepositHeader.FindStringSubmatch(lines[2])
	if header == nil {
		return result, fmt.Errorf("季报存款结构表列名不符: %s", lines[2])
	}
	if month, _ := strconv.Atoi(header[1]); (header[2] == "" && month != quarter*3) || (header[2] != "" && (header[2] != title[1] || quarter != 4)) {
		return result, fmt.Errorf("季报存款结构表期末与标题季度不符")
	}
	percentInHeader := header[3] != ""
	found := false
	for _, line := range lines[3:] {
		if !strings.HasPrefix(line, "住户") {
			continue
		}
		row := mprDepositRow.FindStringSubmatch(line)
		if row == nil {
			return result, fmt.Errorf("季报住户存款行格式不符: %s", line)
		}
		if found {
			return result, fmt.Errorf("季报住户存款行重复")
		}
		// 列名带（%）时数值不带百分号，否则每个同比都应带百分号，避免把新增额错当同比。
		if percentInHeader == (row[3] == "%") {
			return result, fmt.Errorf("季报住户存款同比单位不符: %s", line)
		}
		found = true
		result.RawRow, result.RawBalance, result.RawYoY = mprSpaces.ReplaceAllString(line, " "), row[1], row[2]+row[3]
		result.Balance, _ = strconv.ParseFloat(row[1], 64)
		result.YoYPercent, _ = strconv.ParseFloat(row[2], 64)
	}
	if !found {
		return result, fmt.Errorf("季报存款结构表缺少住户存款行")
	}
	if result.Balance <= 0 || math.Abs(result.YoYPercent) >= 100 {
		return result, fmt.Errorf("季报住户存款值超出合理范围")
	}
	return result, nil
}

func loadHouseholdDepositYoY() (householdDepositYoYHistory, error) {
	var history householdDepositYoYHistory
	if err := json.Unmarshal(embeddedHouseholdDepositYoY, &history); err != nil {
		return history, fmt.Errorf("读取内置住户存款季报同比失败: %w", err)
	}
	if len(history.Releases) == 0 || history.Releases[len(history.Releases)-1].Quarter != history.VerifiedThrough || history.VerifiedAt.IsZero() {
		return history, fmt.Errorf("内置住户存款季报同比检查点无效")
	}
	for i, release := range history.Releases {
		if i > 0 && release.Period <= history.Releases[i-1].Period {
			return history, fmt.Errorf("内置住户存款季报同比所属期重复或乱序")
		}
		if release.Source == "" || release.Document == "" || release.ReportPublishedDate == "" || release.FetchedAt.IsZero() {
			return history, fmt.Errorf("内置住户存款季报同比缺少出处: %s", release.Quarter)
		}
	}
	return history, nil
}

// fill 只在季末月份填入季报官方同比，返回需要写入观测note的说明；非季末月份不插值、不写说明。
func (h householdDepositYoYHistory) fill(item *DepositObservation) []string {
	for _, release := range h.Releases {
		if release.Period == item.Period {
			item.ReportedHouseholdYoY, item.ReportedHouseholdYoYRelease = &release.YoYPercent, &release
			if note := HouseholdYoYBalanceNote(item.Balance, &release); note != "" {
				return []string{note}
			}
			return nil
		}
	}
	if month, err := time.Parse("200601", item.Period); err == nil && month.Month()%3 == 0 {
		return []string{"季报官方同比未收录，内置快照核验至" + h.VerifiedThrough}
	}
	return nil
}

// HouseholdYoYBalanceNote 在季报住户余额（亿元取整）与当前余额表相差超过取整误差时给出提示，可能是之后的修订；官方同比照原文保留。
func HouseholdYoYBalanceNote(balance *float64, release *HouseholdDepositYoYRelease) string {
	if balance == nil || release == nil || math.Abs(*balance-release.Balance) <= 1 {
		return ""
	}
	return fmt.Sprintf("季报住户存款余额%s亿元与当前余额表%s亿元不同，可能是之后的修订", release.RawBalance, strconv.FormatFloat(*balance, 'f', -1, 64))
}
