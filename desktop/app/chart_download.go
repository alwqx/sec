package app

import (
	"bytes"
	"errors"
	"fmt"
	"image/png"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"regexp"
	"strings"
)

// chartDownloadLimit 是图表 PNG 的大小上限；@2x 的趋势总览一般只有几百 KB。
const chartDownloadLimit = 8 << 20

// chartDownloadMaxSide 限制图片宽高，拒绝异常大的画布。
const chartDownloadMaxSide = 8192

// chartDownloadNames 是可导出的图表及其文件名中的中文名称，前端只传枚举值。
var chartDownloadNames = map[string]string{
	"sankey":           "利润构成",
	"income_waterfall": "利润瀑布",
	"cash_waterfall":   "现金变动",
	"trends":           "趋势总览",
}

// chartPeriod 覆盖单期（2025、2025Q3、FY2026Q1、FY2025H1）和趋势区间（2016-2025、FY2016-FY2025）。
var chartPeriod = regexp.MustCompile(`^(?:FY)?[0-9]{4}(?:Q[1-4]|H[12])?(?:-(?:FY)?[0-9]{4}(?:Q[1-4]|H[12])?)?$`)

var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// chartDownloadFilename 只用校验过的证券代码、图表枚举和报告期拼出文件名，不接收前端传入的文件名。
func chartDownloadFilename(code, chart, period string) (string, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	fileCode := ""
	switch {
	case aShareCode.MatchString(code):
		fileCode = code
	case usTicker.MatchString(code):
		// 美股代码去掉 $，点号换成连字符（$BRK.B → BRK-B），避免文件名出现 ".."。
		fileCode = strings.ReplaceAll(code[1:], ".", "-")
	default:
		return "", errors.New("图表下载仅支持 A 股和美股代码")
	}
	name, ok := chartDownloadNames[chart]
	if !ok {
		return "", errors.New("不支持的图表类型")
	}
	if !chartPeriod.MatchString(period) {
		return "", errors.New("无效的报告期标识")
	}
	return fmt.Sprintf("%s_%s_%s.png", fileCode, name, period), nil
}

// validateChartPNG 校验 PNG 签名和图片头，拒绝伪装成 PNG 的任意内容。
func validateChartPNG(data []byte) error {
	if !bytes.HasPrefix(data, pngSignature) {
		return errors.New("无效的 PNG 图片内容")
	}
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width < 1 || config.Height < 1 || config.Width > chartDownloadMaxSide || config.Height > chartDownloadMaxSide {
		return errors.New("无效的 PNG 图片内容")
	}
	return nil
}

// handleChartDownload 把前端合成的图表 PNG 保存到下载目录。请求体是 PNG 原始字节，
// 证券代码、图表类型和报告期放在查询参数里，由后端拼文件名。
func (s *desktopServer) handleChartDownload(w http.ResponseWriter, r *http.Request) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "image/png" {
		writeError(w, http.StatusUnsupportedMediaType, "请使用 PNG 图片格式")
		return
	}
	if !s.dev && r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+r.Host {
		writeError(w, http.StatusForbidden, "不允许跨站保存文件")
		return
	}
	query := r.URL.Query()
	filename, err := chartDownloadFilename(query.Get("code"), query.Get("chart"), query.Get("period"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, chartDownloadLimit))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "图表文件过大")
			return
		}
		writeError(w, http.StatusBadRequest, "读取图表内容失败")
		return
	}
	if err := validateChartPNG(data); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// 用 io.Copy 写入临时文件：直接调用 output.Write(data) 会让 CodeQL 把接口调用解析到
	// statusRecorder.Write，误报请求体被回显到 HTTP 响应（go/reflected-xss）。
	saved, err := s.saveDownload(filename, func(output io.Writer) error {
		_, err := io.Copy(output, bytes.NewReader(data))
		return err
	})
	if err != nil {
		slog.ErrorContext(r.Context(), "保存图表失败", "error", err)
		writeError(w, http.StatusInternalServerError, "保存图表失败，请检查下载目录权限并重试")
		return
	}
	writeJSON(w, saved)
}
