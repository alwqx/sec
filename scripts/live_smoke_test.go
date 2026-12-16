package scripts_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type liveSmokeSummary struct {
	Total               int                `json:"total"`
	OK                  int                `json:"ok"`
	Flaky               int                `json:"flaky"`
	Failed              int                `json:"failed"`
	Skipped             int                `json:"skipped"`
	BlockingFailed      int                `json:"blocking_failed"`
	AdvisoryFailed      int                `json:"advisory_failed"`
	BlockingSkipped     int                `json:"blocking_skipped"`
	AdvisorySkipped     int                `json:"advisory_skipped"`
	TimedOut            bool               `json:"timed_out"`
	BlockingTimedOut    bool               `json:"blocking_timed_out"`
	TotalTimeoutSeconds int                `json:"total_timeout_seconds"`
	AdvisoryGroups      []string           `json:"advisory_groups"`
	FilteredGroups      []string           `json:"filtered_groups"`
	Failures            []liveSmokeFailure `json:"failures"`
	SkippedCommands     []liveSmokeSkipped `json:"skipped_commands"`
}

type liveSmokeFailure struct {
	Group    string `json:"group"`
	Command  string `json:"command"`
	Advisory bool   `json:"advisory"`
	Error    string `json:"error"`
}

type liveSmokeSkipped struct {
	Group    string `json:"group"`
	Command  string `json:"command"`
	Advisory bool   `json:"advisory"`
	Reason   string `json:"reason"`
}

func loadLiveSmokeSummary(t *testing.T, path string) liveSmokeSummary {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var s liveSmokeSummary
	require.NoError(t, json.Unmarshal(raw, &s))
	return s
}

// cleanSmokeEnv 过滤掉调用者 shell 中可能 export 的拨测环境变量，避免污染单测子进程。
func cleanSmokeEnv(extra ...string) []string {
	base := os.Environ()
	filtered := make([]string, 0, len(base)+len(extra))
	for _, kv := range base {
		key, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(key, "SMOKE_") || key == "SEC_EDGAR_EMAIL" || key == "MOCK_HANG_CMD" {
			continue
		}
		filtered = append(filtered, kv)
	}
	return append(filtered, extra...)
}

func TestLiveSmokeScriptEndToEndWithMockBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("live-smoke.sh 面向 POSIX bash 环境")
	}
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("缺少 bash")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("缺少 python3")
	}
	if _, err := exec.LookPath("timeout"); err != nil {
		if _, err2 := exec.LookPath("gtimeout"); err2 != nil {
			t.Skip("缺少 timeout / gtimeout")
		}
	}

	// 故意在测试进程环境注入坏值，验证子进程环境过滤不会受外部 shell export 影响。
	t.Setenv("SMOKE_TOTAL_TIMEOUT", "1")
	t.Setenv("SMOKE_CMD_TIMEOUT", "abc")
	t.Setenv("SMOKE_GROUPS", "invalid-from-shell")
	t.Setenv("SEC_EDGAR_EMAIL", "bad-from-shell")

	scriptPath, err := filepath.Abs("live-smoke.sh")
	require.NoError(t, err)

	tmp := t.TempDir()
	mockBin := filepath.Join(tmp, "mock-sec")
	// mock-sec 模拟：
	// - config set sec-edgar-email <val>：校验包含 @ 且含点号，写入 $HOME/.sec/config.json
	// - filings AAPL --json：输出超过 300 字节的长中文错误 + 非法 UTF-8 字节 + 特殊 Markdown 字符
	// - quote AAPL --json：首次失败，第二次成功（flaky）
	// - macro cn cpi --json：永久失败（用于验证 advisory 分组）
	// - 环境变量 MOCK_HANG_CMD 匹配当前命令时休眠 10s（用于确定性验证总时间预算裁剪，避免整秒边界抖动）
	// - 其余命令返回合法非空 JSON
	mockScript := `#!/usr/bin/env bash
set -euo pipefail
if [[ "${1:-}" == "config" && "${2:-}" == "set" && "${3:-}" == "sec-edgar-email" ]]; then
	email="${4:-}"
	if [[ "$email" != *@*.* ]]; then
		echo "invalid email" >&2
		exit 1
	fi
	mkdir -p "$HOME/.sec"
	printf '{"sec_edgar_email":"%s"}\n' "$email" >"$HOME/.sec/config.json"
	exit 0
fi
args="$*"
if [[ -n "${MOCK_HANG_CMD:-}" && "$args" == "$MOCK_HANG_CMD" ]]; then
	sleep 10
fi
if [[ "$args" == "filings AAPL --json" ]]; then
	# 构造超过 300 字节的多字节中文错误、非 UTF-8 字节（0xff）与特殊 Markdown 字符。
	python3 -c 'import sys; sys.stderr.buffer.write(("请求美国证监会接口失败：上游返回异常响应，请检查联系邮箱与频控限制。@octocat \x60code\x60 <!-- hidden " * 8).encode("utf-8") + b"\xff\xfe\n")'
	exit 1
fi
if [[ "$args" == "quote AAPL --json" ]]; then
	marker="$HOME/.flaky-aapl"
	if [[ ! -f "$marker" ]]; then
		touch "$marker"
		echo "transient timeout" >&2
		exit 1
	fi
fi
if [[ "$args" == "macro cn cpi --json" ]]; then
	echo "mock cn error" >&2
	exit 1
fi
echo '{"ok":true}'
`
	require.NoError(t, os.WriteFile(mockBin, []byte(mockScript), 0o755))

	// 1. 无效邮箱应退出 2。
	outBadEmail := filepath.Join(tmp, "out-bad-email")
	cmdBad := exec.Command("bash", scriptPath, mockBin, outBadEmail)
	cmdBad.Env = cleanSmokeEnv("SEC_EDGAR_EMAIL=not-an-email", "SMOKE_GROUPS=equity-us", "SMOKE_RETRY_DELAY=0")
	err = cmdBad.Run()
	var exitErr *exec.ExitError
	require.ErrorAs(t, err, &exitErr)
	require.Equal(t, 2, exitErr.ExitCode())

	// 2. 无效分组与纯逗号/空白分组均应退出 2。
	for _, badEnv := range []string{
		"SMOKE_GROUPS=no-such-group",
		"SMOKE_GROUPS= , ",
		"SMOKE_ADVISORY_GROUPS= , ",
	} {
		cmdBadGroup := exec.Command("bash", scriptPath, mockBin, filepath.Join(tmp, "out-bad-group"))
		cmdBadGroup.Env = cleanSmokeEnv(badEnv, "SMOKE_RETRY_DELAY=0")
		err = cmdBadGroup.Run()
		require.ErrorAs(t, err, &exitErr, "参数 %s 应退出 2", badEnv)
		require.Equal(t, 2, exitErr.ExitCode(), "参数 %s 应退出 2", badEnv)
	}

	// 2b. 结果目录无效（传入已存在的普通文件）应退出 2，绝不回落为空路径或根目录。
	notADir := filepath.Join(tmp, "existing-file")
	require.NoError(t, os.WriteFile(notADir, []byte("x"), 0o600))
	cmdBadOut := exec.Command("bash", scriptPath, mockBin, notADir)
	cmdBadOut.Env = cleanSmokeEnv("SMOKE_GROUPS=rates-commodity-fx", "SMOKE_RETRY_DELAY=0")
	err = cmdBadOut.Run()
	require.ErrorAs(t, err, &exitErr, "结果目录为普通文件时应退出 2")
	require.Equal(t, 2, exitErr.ExitCode())

	// 3. 混合结果（含长中文错误、非 UTF-8 字节、带前导零的超时配置、复用目录旧 failed-logs 清理、打印结果目录）：
	// equity-us（1 blocking fail + 1 flaky）+ macro-cn（1 advisory fail）。
	outMixed := filepath.Join(tmp, "out-mixed")
	require.NoError(t, os.MkdirAll(filepath.Join(outMixed, "failed-logs"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(outMixed, "failed-logs", "stale.err"), []byte("old"), 0o600))

	var stdout, stderr bytes.Buffer
	cmdMixed := exec.Command("bash", scriptPath, mockBin, outMixed)
	cmdMixed.Stdout = &stdout
	cmdMixed.Stderr = &stderr
	cmdMixed.Env = cleanSmokeEnv(
		"SEC_EDGAR_EMAIL=local@example.org",
		"SMOKE_GROUPS=equity-us,macro-cn",
		"SMOKE_ADVISORY_GROUPS=macro-cn",
		"SMOKE_RETRY_DELAY=00",
		"SMOKE_CMD_TIMEOUT=08",
		"SMOKE_TOTAL_TIMEOUT=0900",
	)
	err = cmdMixed.Run()
	require.ErrorAs(t, err, &exitErr, "存在 blocking failure 时应退出 1；stderr=%s", stderr.String())
	require.Equal(t, 1, exitErr.ExitCode())
	require.Contains(t, stdout.String(), "结果目录："+outMixed, "结束时应打印结果目录路径")

	// 确认复用结果目录时旧的 failed-logs 已被清空。
	_, err = os.Stat(filepath.Join(outMixed, "failed-logs", "stale.err"))
	require.True(t, os.IsNotExist(err), "复用输出目录时应清理上次残留的 failed-logs")

	// 验证临时 HOME 配置已写入，且存在 results.tsv / summary.md / summary.json / failed-logs。
	cfgBytes, err := os.ReadFile(filepath.Join(outMixed, "home", ".sec", "config.json"))
	require.NoError(t, err)
	require.Contains(t, string(cfgBytes), "local@example.org")

	tsvBytes, err := os.ReadFile(filepath.Join(outMixed, "results.tsv"))
	require.NoError(t, err)
	require.Contains(t, string(tsvBytes), "command\tstatus\tseconds\tgroup\n")
	require.Contains(t, string(tsvBytes), "quote AAPL --json\tflaky\t")
	require.Contains(t, string(tsvBytes), "filings AAPL --json\tfailed\t")

	summary := loadLiveSmokeSummary(t, filepath.Join(outMixed, "summary.json"))
	require.Equal(t, 38, summary.Total) // 8 equity-us + 30 macro-cn
	require.Equal(t, 1, summary.Flaky)
	require.Equal(t, 2, summary.Failed)
	require.Equal(t, 1, summary.BlockingFailed)
	require.Equal(t, 1, summary.AdvisoryFailed)
	require.Equal(t, 900, summary.TotalTimeoutSeconds, "前导零 0900 应按十进制归一化为 900")
	require.Equal(t, []string{"macro-cn"}, summary.AdvisoryGroups)
	require.Equal(t, []string{"equity-us", "macro-cn"}, summary.FilteredGroups)
	require.False(t, summary.TimedOut)
	require.Equal(t, 300, len([]rune(summary.Failures[0].Error)), "长中文错误应按字符精确截断到 300 字符")

	mdBytes, err := os.ReadFile(filepath.Join(outMixed, "summary.md"))
	require.NoError(t, err)
	require.Contains(t, string(mdBytes), "`请求美国证监会接口失败")
	require.Contains(t, string(mdBytes), "'code'")

	failedLogEntries, err := os.ReadDir(filepath.Join(outMixed, "failed-logs"))
	require.NoError(t, err)
	require.Len(t, failedLogEntries, 6, "2 条失败命令各应保存 .cmd/.out/.err")

	// 4. 仅存在 advisory 失败（macro-cn 设为 advisory）时脚本应退出 0。
	outAdvisoryOnly := filepath.Join(tmp, "out-advisory-only")
	cmdAdv := exec.Command("bash", scriptPath, mockBin, outAdvisoryOnly)
	cmdAdv.Env = cleanSmokeEnv(
		"SMOKE_GROUPS=macro-cn",
		"SMOKE_ADVISORY_GROUPS=macro-cn",
		"SMOKE_RETRY_DELAY=0",
	)
	outAdvBytes, err := cmdAdv.CombinedOutput()
	require.NoError(t, err, "仅 advisory 分组失败时应退出 0：%s", string(outAdvBytes))
	advSummary := loadLiveSmokeSummary(t, filepath.Join(outAdvisoryOnly, "summary.json"))
	require.Equal(t, 0, advSummary.BlockingFailed)
	require.Equal(t, 1, advSummary.AdvisoryFailed)

	// 5. 阻断分组总时间预算耗尽（确定性验证预算裁剪）：
	// 第 1 条（bond --json）毫秒级通过，第 2 条（bond-history --json）睡 10s；
	// 总预算 2s < 单命令超时 10s，因此第 2 条必然因预算裁剪触发 124 并记为 budget-timeout，剩余 3 条记为 skipped。
	outBudget := filepath.Join(tmp, "out-budget")
	cmdBudget := exec.Command("bash", scriptPath, mockBin, outBudget)
	cmdBudget.Env = cleanSmokeEnv(
		"SMOKE_GROUPS=rates-commodity-fx",
		"SMOKE_TOTAL_TIMEOUT=2",
		"SMOKE_CMD_TIMEOUT=10",
		"SMOKE_RETRY_DELAY=0",
		"MOCK_HANG_CMD=bond-history --json",
	)
	err = cmdBudget.Run()
	require.ErrorAs(t, err, &exitErr, "阻断分组超出总时间预算时应退出 1")
	require.Equal(t, 1, exitErr.ExitCode())
	budgetSummary := loadLiveSmokeSummary(t, filepath.Join(outBudget, "summary.json"))
	require.True(t, budgetSummary.TimedOut)
	require.True(t, budgetSummary.BlockingTimedOut)
	require.Equal(t, 2, budgetSummary.TotalTimeoutSeconds)
	require.Equal(t, 1, budgetSummary.OK)
	require.Equal(t, 0, budgetSummary.Failed, "被总预算裁剪的命令不应误记为普通上游失败")
	require.Equal(t, 0, budgetSummary.BlockingFailed)
	require.Equal(t, 4, budgetSummary.BlockingSkipped, "第 2 条预算裁剪 + 剩余 3 条跳过共 4 条 blocking_skipped")
	require.Equal(t, 5, budgetSummary.Total)
	hasBudgetTimeout := false
	for _, sk := range budgetSummary.SkippedCommands {
		if sk.Command == "bond-history --json" && sk.Reason == "budget_timeout" {
			hasBudgetTimeout = true
			break
		}
	}
	require.True(t, hasBudgetTimeout, "被总预算裁剪超时的命令应标注 reason=budget_timeout")
	budgetTSV, err := os.ReadFile(filepath.Join(outBudget, "results.tsv"))
	require.NoError(t, err)
	require.Contains(t, string(budgetTSV), "bond-history --json\tbudget-timeout\t")

	// 6. 仅 advisory 分组耗尽总时间预算时，不视为阻断超时：脚本退出 0。
	outAdvBudget := filepath.Join(tmp, "out-adv-budget")
	cmdAdvBudget := exec.Command("bash", scriptPath, mockBin, outAdvBudget)
	cmdAdvBudget.Env = cleanSmokeEnv(
		"SMOKE_GROUPS=rates-commodity-fx",
		"SMOKE_ADVISORY_GROUPS=rates-commodity-fx",
		"SMOKE_TOTAL_TIMEOUT=2",
		"SMOKE_CMD_TIMEOUT=10",
		"SMOKE_RETRY_DELAY=0",
		"MOCK_HANG_CMD=bond-history --json",
	)
	advBudgetOut, err := cmdAdvBudget.CombinedOutput()
	require.NoError(t, err, "仅 advisory 分组耗尽总预算时应退出 0：%s", string(advBudgetOut))
	advBudgetSummary := loadLiveSmokeSummary(t, filepath.Join(outAdvBudget, "summary.json"))
	require.True(t, advBudgetSummary.TimedOut)
	require.False(t, advBudgetSummary.BlockingTimedOut)
	require.Equal(t, 0, advBudgetSummary.BlockingSkipped)
	require.Equal(t, 4, advBudgetSummary.AdvisorySkipped)
}
