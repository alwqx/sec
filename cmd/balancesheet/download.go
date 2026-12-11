package balancesheet

import (
	"fmt"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/alwqx/sec/provider/cninfo"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/utils"
	"github.com/spf13/cobra"
)

func NewBalanceSheetDownloadCLI() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "annual-report <证券代码或巨潮PDF链接>",
		Aliases: []string{"bsd", "balance-sheet-download"},
		Short:   "Download A-share annual report PDFs, extract MD&A sections, summarize with AI, or compare operating plans",
		Example: `  sec annual-report 600519 -y 2025 -o ~/Downloads
  sec annual-report 600519 --mda
  sec annual-report 600519 -y 2024 --mda --json
  sec annual-report 600519 --summary
  sec annual-report --summary https://static.cninfo.com.cn/finalpage/2025-04-03/1222993920.PDF
  sec annual-report 600519 --plan --years 3`,
		SilenceUsage:  true,
		SilenceErrors: true,
		CompletionOptions: cobra.CompletionOptions{
			DisableDefaultCmd: true,
		},
		Args: cobra.ExactArgs(1),
		RunE: BalanceSheetDownloadHandler,
	}
	cmd.Flags().BoolP("debug", "D", false, "Enable debug mode")
	cmd.Flags().StringP("year", "y", "", "Year: disclosure year for PDF download, or report fiscal year for --mda/--summary/--plan (e.g. 2024)")
	cmd.Flags().String("start-year", "", "Start year for range download, e.g. 2024")
	cmd.Flags().String("end-year", "", "End year for range download, e.g. 2026")
	cmd.Flags().StringP("output-dir", "o", ".", "Directory to save downloaded PDFs")
	cmd.Flags().Bool("mda", false, "提取年报“管理层讨论与分析 / 未来发展展望”章节（不调用模型）")
	cmd.Flags().Bool("summary", false, "用 AI 摘要年报“管理层讨论与分析”章节（附物理 PDF 页码与数字核对）")
	cmd.Flags().String("ai", "", "--summary 使用的模型配置名，留空使用默认配置")
	cmd.Flags().Bool("plan", false, "对照上一年年报中的“下一年经营计划”与本年财报实际结果")
	cmd.Flags().Int("years", 3, "--plan 对照的最近报告年度数（1–10）")
	cmd.Flags().Bool("json", false, "Output JSON")

	return cmd
}

func BalanceSheetDownloadHandler(cmd *cobra.Command, args []string) error {
	if handled, err := handleAnnualAnalysisModes(cmd, args); handled {
		return err
	}
	asJSON, _ := cmd.Flags().GetBool("json")

	key := args[0]
	secs, err := sina.Resolve(cmd.Context(), key)
	if err != nil {
		return fmt.Errorf("搜索证券失败: %w", err)
	}
	if len(secs) == 0 {
		if asJSON {
			return fmt.Errorf("未找到证券: %s", key)
		}
		slog.Info("search no sec", "code", key)
		return nil
	}
	sec := secs[0]
	if _, err := validateAnnualTarget(sec); err != nil {
		return err
	}

	// Look up orgId from CNINFO
	orgID, cnName, err := cninfo.LookupOrgID(cmd.Context(), sec.Code)
	if err != nil {
		return fmt.Errorf("查找CNINFO证券代码失败: %w (仅支持A股，代码: %s)", err, sec.Code)
	}

	stockParam := fmt.Sprintf("%s,%s", sec.Code, orgID)

	// Determine year range
	var startDate, endDate string
	yearStr, _ := cmd.Flags().GetString("year")
	startYearStr, _ := cmd.Flags().GetString("start-year")
	endYearStr, _ := cmd.Flags().GetString("end-year")
	startDate, endDate, err = genStartEndDate(yearStr, startYearStr, endYearStr)
	if err != nil {
		slog.ErrorContext(cmd.Context(), "genStartEndDate", "error", err)
		return err
	}

	slog.DebugContext(cmd.Context(), "downloadHandler", "startDate", startDate, "endDate", endDate)

	// Query CNINFO for annual reports
	req := &cninfo.QueryRequest{
		StockCode: stockParam,
		Category:  cninfo.CategoryAnnual,
		StartDate: startDate,
		EndDate:   endDate,
		PageNum:   1,
		PageSize:  30,
	}
	resp, err := cninfo.QueryAnnouncements(cmd.Context(), req)
	if err != nil {
		return fmt.Errorf("查询年报公告失败: %w", err)
	}

	if resp == nil || len(resp.Data) == 0 {
		if asJSON {
			return utils.PrintJSON(cmd.OutOrStdout(), map[string]any{"ex_code": sec.ExCode, "code": sec.Code, "name": cnName, "results": []any{}})
		}
		fmt.Fprintf(cmd.OutOrStdout(), "未找到 %s(%s) 的年报公告\n", sec.Code, cnName)
		return nil
	}

	// Filter valid PDFs (exclude corrections, summaries, English versions)
	var validPDFs []*cninfo.Announcement
	for _, a := range resp.Data {
		if a.ExistFlag != 0 || a.InvalidationFlag != 0 {
			continue
		}
		title := a.Title
		skip := false
		for _, kw := range []string{"摘要", "英文", "已取消", "更正", "修订"} {
			if strings.Contains(title, kw) {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		validPDFs = append(validPDFs, a)
	}

	if len(validPDFs) == 0 {
		if asJSON {
			return utils.PrintJSON(cmd.OutOrStdout(), map[string]any{"ex_code": sec.ExCode, "code": sec.Code, "name": cnName, "results": []any{}})
		}
		fmt.Fprintf(cmd.OutOrStdout(), "未找到 %s(%s) 的可用年报PDF\n", sec.Code, cnName)
		return nil
	}

	outputDir, _ := cmd.Flags().GetString("output-dir")
	if asJSON {
		downloaded := make([]map[string]any, 0, len(validPDFs))
		for _, a := range validPDFs {
			year := extractYear(a.Title)
			fileName := fmt.Sprintf("%s_%s_%s_年报.pdf", sec.Code, cnName, year)
			destPath := filepath.Join(outputDir, fileName)
			if err := cninfo.DownloadPDF(cmd.Context(), a.AdjunctURL, destPath); err != nil {
				return fmt.Errorf("下载 %s 失败: %w", a.Title, err)
			}
			downloaded = append(downloaded, map[string]any{
				"title":     cninfo.CleanTitle(a.Title),
				"date":      a.DateText(),
				"year":      year,
				"size_kb":   a.AdjunctSize,
				"url":       cninfo.AnnouncementURL(a),
				"file_path": destPath,
			})
		}
		return utils.PrintJSON(cmd.OutOrStdout(), map[string]any{
			"ex_code":    sec.ExCode,
			"code":       sec.Code,
			"name":       cnName,
			"output_dir": outputDir,
			"results":    downloaded,
		})
	}

	// Show found announcements
	fmt.Fprintf(cmd.OutOrStdout(), "\n证券代码: %s  证券名称: %s\n", sec.ExCode, cnName)
	fmt.Fprintf(cmd.OutOrStdout(), "找到 %d 份年报公告:\n\n", len(validPDFs))

	summaryHeaders := []string{"公告标题", "公告日期", "文件大小"}
	summaryData := make([][]string, 0, len(validPDFs))
	for _, a := range validPDFs {
		t := a.DateText()
		size := utils.HumanByte(a.SizeBytes())
		summaryData = append(summaryData, []string{a.Title, t, size})
	}
	renderTable(cmd, summaryHeaders, summaryData)

	// Download each PDF
	fmt.Fprintf(cmd.OutOrStdout(), "\n下载年报PDF到 %s ...\n\n", outputDir)

	for _, a := range validPDFs {
		year := extractYear(a.Title)
		fileName := fmt.Sprintf("%s_%s_%s_年报.pdf", sec.Code, cnName, year)
		destPath := filepath.Join(outputDir, fileName)

		fmt.Fprintf(cmd.OutOrStdout(), "  下载: %s", a.Title)
		if err := cninfo.DownloadPDF(cmd.Context(), a.AdjunctURL, destPath); err != nil {
			fmt.Fprintf(cmd.OutOrStdout(), " ... 失败: %v\n", err)
			continue
		}
		fmt.Fprintf(cmd.OutOrStdout(), " ... 完成 (%s)\n", utils.HumanByte(a.SizeBytes()))
	}

	fmt.Fprintln(cmd.OutOrStdout())
	return nil
}

// extractYear tries to extract a year string from an announcement title.
func extractYear(title string) string {
	for i := 0; i < len(title)-3; i++ {
		if title[i] >= '0' && title[i] <= '9' &&
			title[i+1] >= '0' && title[i+1] <= '9' &&
			title[i+2] >= '0' && title[i+2] <= '9' &&
			title[i+3] >= '0' && title[i+3] <= '9' {
			return title[i : i+4]
		}
	}
	return "unknown"
}

// genStartEndDate 生成查询报表的时间范围
func genStartEndDate(yearStr, startYearStr, endYearStr string) (startDate string, endDate string, err error) {
	var year, startYear, endYear int
	// 优先判断 year
	if yearStr != "" {
		year, err = strconv.Atoi(yearStr)
		if err != nil {
			return
		}
		startDate = fmt.Sprintf("%d-01-01", year)
		endDate = fmt.Sprintf("%d-12-31", year)

		return
	}

	if startYearStr != "" {
		startYear, err = strconv.Atoi(startYearStr)
		if err != nil {
			slog.Error("genStartEndDate", "start-year", startYearStr, "error", err)
			return
		}
		if endYearStr != "" {
			endYear, err = strconv.Atoi(endYearStr)
			if err != nil {
				slog.Error("genStartEndDate", "end-year", endYearStr, "error", err)
				return
			}
		} else {
			endYear = time.Now().Year()
		}

		// check year range
		if startYear > endYear {
			err = fmt.Errorf("invalid year range, start=%s, end=%s", startYearStr, endYearStr)
		} else {
			startDate = fmt.Sprintf("%d-01-01", startYear)
			endDate = fmt.Sprintf("%d-12-31", endYear)
		}

		return
	}

	curYear := time.Now().Year()
	if endYearStr != "" {
		endYear, err = strconv.Atoi(endYearStr)
		if err != nil {
			slog.Error("genStartEndDate", "end-year", endYearStr, "error", err)
		} else {
			startDate = fmt.Sprintf("%d-01-01", endYear)
			endDate = fmt.Sprintf("%d-12-31", endYear)
		}
	} else {
		// Default: current year
		startDate = fmt.Sprintf("%d-01-01", curYear)
		endDate = fmt.Sprintf("%d-12-31", curYear)
	}

	return
}
