#!/usr/bin/env bash
# 对真实上游跑一遍各命令，检查接口和数据格式有没有变化。需要联网。
#
#   go build -o sec . && scripts/live-smoke.sh ./sec [结果目录]
#
# 可选环境变量：
#   SEC_EDGAR_EMAIL        写入临时 HOME/.sec/config.json 的 SEC EDGAR 联系邮箱
#   SMOKE_GROUPS           仅运行指定分组（逗号分隔：equity-cn-hk,equity-us,rates-commodity-fx,macro-us,macro-cn）
#   SMOKE_ADVISORY_GROUPS  仅作提示、不阻断退出码的分组（逗号分隔，例如受当前网络/代理限制的分组）
#   SMOKE_CMD_TIMEOUT      单条命令超时秒数，默认 90
#   SMOKE_RETRY_DELAY      失败后重试等待秒数，默认 5
#   SMOKE_TOTAL_TIMEOUT    整轮拨测总时间预算秒数，默认 0（不限制）；超预算后跳过剩余命令并仍生成报告且退出 1
#
# 每条命令失败后再试一次，两次都失败才算失败，避免偶发的网络问题误报；
# --json 命令还要求输出是非空的合法 JSON。结果写到结果目录的 results.tsv、summary.md、
# summary.json 及 failed-logs/（仅失败命令日志），存在阻断性失败或总超时时退出 1，参数/配置错误退出 2。
# 用临时 HOME，不读写本机的缓存和配置。
set -o pipefail

usage() {
	echo "用法: live-smoke.sh <sec 可执行文件> [结果目录]" >&2
}

if (($# < 1)) || [[ -z ${1:-} ]]; then
	usage
	exit 2
fi

if ! command -v python3 >/dev/null 2>&1; then
	echo "缺少依赖：需要安装 python3" >&2
	exit 2
fi

if command -v timeout >/dev/null 2>&1; then
	timeout_bin=timeout
elif command -v gtimeout >/dev/null 2>&1; then
	timeout_bin=gtimeout
else
	echo "缺少依赖：需要安装 timeout（macOS 可通过 brew install coreutils 安装）" >&2
	exit 2
fi

has_jq=false
if command -v jq >/dev/null 2>&1; then
	has_jq=true
fi

bin_dir=$(cd "$(dirname "$1")" 2>/dev/null && pwd) || {
	echo "可执行文件目录不存在：$1" >&2
	exit 2
}
bin=$bin_dir/$(basename "$1")
if [[ ! -x $bin ]]; then
	echo "找不到可执行文件：$bin" >&2
	exit 2
fi

cmd_timeout=${SMOKE_CMD_TIMEOUT:-90}
retry_delay=${SMOKE_RETRY_DELAY:-5}
total_timeout=${SMOKE_TOTAL_TIMEOUT:-0}
if [[ ! $cmd_timeout =~ ^[0-9]+$ ]]; then
	echo "SMOKE_CMD_TIMEOUT 须为正整数：$cmd_timeout" >&2
	exit 2
fi
cmd_timeout=$((10#$cmd_timeout))
if ((cmd_timeout <= 0)); then
	echo "SMOKE_CMD_TIMEOUT 须为正整数：$cmd_timeout" >&2
	exit 2
fi
if [[ ! $retry_delay =~ ^[0-9]+$ ]]; then
	echo "SMOKE_RETRY_DELAY 须为非负整数：$retry_delay" >&2
	exit 2
fi
retry_delay=$((10#$retry_delay))
if [[ ! $total_timeout =~ ^[0-9]+$ ]]; then
	echo "SMOKE_TOTAL_TIMEOUT 须为非负整数：$total_timeout" >&2
	exit 2
fi
total_timeout=$((10#$total_timeout))

ALL_GROUPS=(
	"equity-cn-hk"
	"equity-us"
	"rates-commodity-fx"
	"macro-us"
	"macro-cn"
)

is_in_list() {
	local needle=$1
	shift
	local item
	for item in "$@"; do
		if [[ $item == "$needle" ]]; then
			return 0
		fi
	done
	return 1
}

parse_group_list() {
	set -f
	local env_name=$1
	local raw=$2
	local result=()
	local part trimmed
	local IFS=,
	for part in $raw; do
		trimmed=$(printf '%s' "$part" | sed 's/^[[:space:]]*//;s/[[:space:]]*$//')
		[[ -z $trimmed ]] && continue
		if ! is_in_list "$trimmed" "${ALL_GROUPS[@]}"; then
			echo "${env_name} 包含未知分组：${trimmed}（可选：${ALL_GROUPS[*]}）" >&2
			exit 2
		fi
		if ! is_in_list "$trimmed" "${result[@]}"; then
			result+=("$trimmed")
		fi
	done
	printf '%s\n' "${result[@]}"
}

filtered_groups=()
if [[ -n ${SMOKE_GROUPS:-} ]]; then
	parsed=$(parse_group_list "SMOKE_GROUPS" "$SMOKE_GROUPS") || exit 2
	while IFS= read -r g; do
		[[ -n $g ]] && filtered_groups+=("$g")
	done <<<"$parsed"
	if ((${#filtered_groups[@]} == 0)); then
		echo "SMOKE_GROUPS 未包含任何有效分组（可选：${ALL_GROUPS[*]}）" >&2
		exit 2
	fi
fi

advisory_groups=()
if [[ -n ${SMOKE_ADVISORY_GROUPS:-} ]]; then
	parsed=$(parse_group_list "SMOKE_ADVISORY_GROUPS" "$SMOKE_ADVISORY_GROUPS") || exit 2
	while IFS= read -r g; do
		[[ -n $g ]] && advisory_groups+=("$g")
	done <<<"$parsed"
	if ((${#advisory_groups[@]} == 0)); then
		echo "SMOKE_ADVISORY_GROUPS 未包含任何有效分组（可选：${ALL_GROUPS[*]}）" >&2
		exit 2
	fi
fi

out=${2:-$(mktemp -d)}
if ! mkdir -p "$out" 2>/dev/null || ! out=$(cd "$out" 2>/dev/null && pwd) || [[ -z $out || $out == / ]]; then
	echo "无法创建或进入结果目录：${2:-$out}" >&2
	exit 2
fi
rm -rf "$out/failed-logs"
mkdir -p "$out/logs" "$out/failed-logs"
export HOME=$out/home
export USERPROFILE=$HOME
# 显式禁用使用统计：手动拨测的大量命令不得写入本地队列或污染线上统计。
export DO_NOT_TRACK=1
export SEC_TELEMETRY=0
mkdir -p "$HOME/.sec"

if [[ -n ${SEC_EDGAR_EMAIL:-} ]]; then
	if ! "$bin" config set sec-edgar-email "$SEC_EDGAR_EMAIL" >/dev/null 2>"$out/logs/setup.err"; then
		echo "配置 SEC 联系邮箱失败（请检查 SEC_EDGAR_EMAIL 格式）" >&2
		exit 2
	fi
fi

cmd_groups=()
commands=()

add_cmd() {
	local group=$1
	local cmd=$2
	if ((${#filtered_groups[@]} > 0)) && ! is_in_list "$group" "${filtered_groups[@]}"; then
		return
	fi
	cmd_groups+=("$group")
	commands+=("$cmd")
}

for c in \
	"search 茅台 --json" \
	"quote sh600519 --json" \
	"quote 00700 --json" \
	"quote hk00700 --json" \
	"info sh600519 --json" \
	"info sh600519 -d --json" \
	"info HK00700 -d --json" \
	"kline sh600519 --json" \
	"kline 00700 --json" \
	"quote-history sh600519 --json" \
	"financials sh600519 --json" \
	"financials HK00700 --json" \
	"valuation sh600519 --json" \
	"valuation sh600519 -m yield --json" \
	"quality sh600519 --json" \
	"annual-report sh600519 -y 2024 --mda --json" \
	"annual-report sh600519 --plan -y 2024 --json" \
	"announcements sh600519 --json" \
	"announcements HK00700 --json" \
	"insider sh600519 --json" \
	"ipo list --json" \
	"industry show sh600519 --json" \
	"industry members 银行 --json" \
	"industry list -s csi --json"; do
	add_cmd "equity-cn-hk" "$c"
done

for c in \
	"quote AAPL --json" \
	"quote TCEHY --json" \
	"info AAPL --json" \
	"kline AAPL --json" \
	"financials AAPL --json" \
	"valuation AAPL --json" \
	"quality AAPL --json" \
	"filings AAPL --json"; do
	add_cmd "equity-us" "$c"
done

for c in \
	"bond --json" \
	"bond-history --json" \
	"metal --json" \
	"commodity --json" \
	"fx quote --json"; do
	add_cmd "rates-commodity-fx" "$c"
done

for m in capacity-utilization gdp industrial-production core-cpi core-pce cpi pce continued-claims earnings \
	initial-claims participation payrolls unemployment weekly-hours real-income real-pce equipment-investment \
	house-price housing housing-starts business-inventories corporate-profits new-orders bank-credit debt-service \
	lending-standards money effr target-rate treasury auctions debt debt-cash fiscal real-trade trade market-cap-gdp; do
	add_cmd "macro-us" "macro us $m --json"
done

for m in gdp industrial rail-freight power-generation electricity-consumption keqiang nonmanufacturing-pmi pmi core-cpi cpi ppi unemployment household retail investment \
	property enterprise deposits financing loans money lpr reverse-repo reverse-repo-history rrr treasury fiscal \
	services-trade trade market-cap-gdp; do
	add_cmd "macro-cn" "macro cn $m --json"
done

if ((${#commands[@]} == 0)); then
	echo "没有匹配到任何拨测命令" >&2
	exit 2
fi

validate_json_file() {
	local file=$1
	local err_file=$2
	if [[ $has_jq == true ]]; then
		jq -e 'if type == "array" or type == "object" then length > 0 else true end' "$file" >/dev/null 2>>"$err_file"
		return $?
	fi
	python3 - "$file" 2>>"$err_file" <<'PY'
import json, sys
with open(sys.argv[1], "r", encoding="utf-8") as f:
    data = json.load(f)
if isinstance(data, (list, dict)) and len(data) == 0:
    sys.exit(1)
PY
}

# check 运行一次命令，成功时返回 0；若因总时间预算裁剪导致 timeout（124）则返回 124，其余失败返回 1。
# --json 命令的输出必须是非空的合法 JSON。
check() {
	local limit=$1
	local budget_clamped=$2
	local log=$3
	shift 3
	local rc=0
	"$timeout_bin" "$limit" "$bin" "$@" >"$log.out" 2>"$log.err" || rc=$?
	if ((rc != 0)); then
		if ((rc == 124)); then
			if [[ $budget_clamped == true ]]; then
				echo "总时间预算耗尽（剩余 ${limit}s < 单命令超时 ${cmd_timeout}s）" >>"$log.err"
				return 124
			fi
			echo "命令超时（>${limit}s）" >>"$log.err"
		elif [[ ! -s "$log.err" ]]; then
			echo "命令异常退出（exit code ${rc}）" >>"$log.err"
		fi
		return 1
	fi
	if [[ " $* " == *" --json "* ]]; then
		validate_json_file "$log.out" "$log.err" || {
			echo "输出不是非空的 JSON" >>"$log.err"
			return 1
		}
	fi
}

remaining_budget() {
	if ((total_timeout <= 0)); then
		echo "$cmd_timeout"
		return
	fi
	local elapsed=$((SECONDS - run_start))
	local rem=$((total_timeout - elapsed))
	if ((rem <= 0)); then
		echo 0
	elif ((rem < cmd_timeout)); then
		echo "$rem"
	else
		echo "$cmd_timeout"
	fi
}

run_start=$SECONDS
printf 'command\tstatus\tseconds\tgroup\n' >"$out/results.tsv"
records_file=$out/logs/records.tsv
: >"$records_file"

blocking_failed=0
timed_out=false
blocking_timed_out=false
idx=0
while ((idx < ${#commands[@]})); do
	c=${commands[$idx]}
	g=${cmd_groups[$idx]}
	i=$((idx + 1))
	prefix=$(printf %03d "$i")
	log=$out/logs/$prefix

	advisory=false
	if ((${#advisory_groups[@]} > 0)) && is_in_list "$g" "${advisory_groups[@]}"; then
		advisory=true
	fi

	limit=$(remaining_budget)
	if [[ $timed_out == true ]] || ((total_timeout > 0 && limit <= 0)); then
		timed_out=true
		if [[ $advisory != true ]]; then
			blocking_timed_out=true
		fi
		status=skipped
		elapsed=0
		printf '%s\t%s\t%s\t%s\n' "$c" "$status" "$elapsed" "$g" >>"$out/results.tsv"
		printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$i" "$prefix" "$g" "$c" "$status" "$elapsed" "$advisory" >>"$records_file"
		echo "[skipped][$g] sec $c (total budget ${total_timeout}s reached)"
		idx=$((idx + 1))
		continue
	fi

	read -ra args <<<"$c"
	start=$SECONDS
	clamped=false
	if ((total_timeout > 0 && limit < cmd_timeout)); then
		clamped=true
	fi
	check_rc=0
	check "$limit" "$clamped" "$log" "${args[@]}" || check_rc=$?
	if ((check_rc == 0)); then
		status=ok
	elif ((check_rc == 124)); then
		timed_out=true
		if [[ $advisory != true ]]; then
			blocking_timed_out=true
		fi
		status=budget-timeout
	else
		retry_limit=$(remaining_budget)
		if ((total_timeout > 0 && retry_limit <= retry_delay)); then
			timed_out=true
			if [[ $advisory != true ]]; then
				blocking_timed_out=true
			fi
			echo "总时间预算耗尽，未执行重试" >>"$log.err"
			status=failed
		else
			if ((retry_delay > 0)); then
				sleep "$retry_delay"
			fi
			retry_limit=$(remaining_budget)
			if ((total_timeout > 0 && retry_limit <= 0)); then
				timed_out=true
				if [[ $advisory != true ]]; then
					blocking_timed_out=true
				fi
				echo "总时间预算耗尽，未执行重试" >>"$log.err"
				status=failed
			else
				retry_clamped=false
				if ((total_timeout > 0 && retry_limit < cmd_timeout)); then
					retry_clamped=true
				fi
				retry_rc=0
				check "$retry_limit" "$retry_clamped" "$log" "${args[@]}" || retry_rc=$?
				if ((retry_rc == 0)); then
					status=flaky
				elif ((retry_rc == 124)); then
					timed_out=true
					if [[ $advisory != true ]]; then
						blocking_timed_out=true
					fi
					status=failed
				else
					status=failed
				fi
			fi
		fi
	fi
	elapsed=$((SECONDS - start))

	if [[ $status == failed ]]; then
		if [[ $advisory != true ]]; then
			blocking_failed=$((blocking_failed + 1))
		fi
		printf '[%s] sec %s\n' "$g" "$c" >"$out/failed-logs/${prefix}.cmd"
		cp -f "$log.out" "$out/failed-logs/${prefix}.out" 2>/dev/null || true
		cp -f "$log.err" "$out/failed-logs/${prefix}.err" 2>/dev/null || true
	fi

	printf '%s\t%s\t%s\t%s\n' "$c" "$status" "$elapsed" "$g" >>"$out/results.tsv"
	printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$i" "$prefix" "$g" "$c" "$status" "$elapsed" "$advisory" >>"$records_file"

	if [[ $status == failed && $advisory == true ]]; then
		echo "[advisory-failed][$g] sec $c (${elapsed}s)"
	elif [[ $status == budget-timeout ]]; then
		echo "[budget-timeout][$g] sec $c (${elapsed}s, total budget ${total_timeout}s reached)"
	else
		echo "[$status][$g] sec $c (${elapsed}s)"
	fi
	idx=$((idx + 1))
done

total_duration=$((SECONDS - run_start))
advisory_csv=$(IFS=,; printf '%s' "${advisory_groups[*]}")
filtered_csv=$(IFS=,; printf '%s' "${filtered_groups[*]}")

python3 - "$records_file" "$out/logs" "$out/summary.json" "$out/summary.md" "$total_duration" "$total_timeout" "$timed_out" "$blocking_timed_out" "$advisory_csv" "$filtered_csv" <<'PY' || exit 2
import json
import os
import sys

(
    records_path,
    logs_dir,
    json_path,
    md_path,
    duration_str,
    total_timeout_str,
    timed_out_str,
    blocking_timed_out_str,
    advisory_csv,
    filtered_csv,
) = sys.argv[1:11]
duration = int(duration_str)
total_timeout = int(total_timeout_str)
timed_out = timed_out_str == "true"
blocking_timed_out = blocking_timed_out_str == "true"
advisory_groups = [g for g in advisory_csv.split(",") if g]
filtered_groups = [g for g in filtered_csv.split(",") if g]

GROUP_META = [
    ("equity-cn-hk", "A/HK equities & disclosures (Sina / EastMoney / CNINFO / CSI)"),
    ("equity-us", "US equities & SEC filings (SEC EDGAR / Sina / EastMoney)"),
    ("rates-commodity-fx", "Rates, metals, commodities & FX (US Treasury / SGE / Sina)"),
    ("macro-us", "US macro (FRED / US Treasury / Federal Reserve)"),
    ("macro-cn", "CN macro (NBS / PBC / NEA / ChinaBond / SSE / SZSE)"),
]


def extract_error(prefix):
    err_path = os.path.join(logs_dir, f"{prefix}.err")
    if not os.path.exists(err_path):
        return ""
    last_line = ""
    with open(err_path, "r", encoding="utf-8", errors="replace") as f:
        for raw_line in f:
            if " WARN " in raw_line or " DEBUG " in raw_line:
                continue
            cleaned = raw_line.replace("\r", " ").replace("\n", " ").replace("\t", " ").strip()
            if cleaned:
                last_line = cleaned
    return last_line[:300]


def format_code_cell(text):
    cleaned = text.replace("\r", " ").replace("\n", " ").replace("|", "/").replace("`", "'").strip()
    if not cleaned:
        return "（无错误输出）"
    return f"`{cleaned}`"


records = []
with open(records_path, "r", encoding="utf-8", errors="replace") as f:
    for line in f:
        line = line.rstrip("\n")
        if not line:
            continue
        parts = line.split("\t", 6)
        if len(parts) < 7:
            continue
        idx, prefix, group, cmd, status, sec, adv = parts
        err = extract_error(prefix) if status == "failed" else ""
        records.append({
            "index": int(idx),
            "log_prefix": prefix,
            "group": group,
            "command": cmd,
            "status": status,
            "seconds": int(sec),
            "advisory": adv == "true",
            "error": err,
        })

groups = []
for name, label in GROUP_META:
    gr = [r for r in records if r["group"] == name]
    if not gr:
        continue
    groups.append({
        "name": name,
        "label": label,
        "total": len(gr),
        "ok": sum(1 for r in gr if r["status"] == "ok"),
        "flaky": sum(1 for r in gr if r["status"] == "flaky"),
        "failed": sum(1 for r in gr if r["status"] == "failed"),
        "skipped": sum(1 for r in gr if r["status"] in ("skipped", "budget-timeout")),
        "advisory": name in advisory_groups,
        "seconds": sum(r["seconds"] for r in gr),
    })

failures = [
    {
        "index": r["index"],
        "log_prefix": r["log_prefix"],
        "group": r["group"],
        "command": r["command"],
        "seconds": r["seconds"],
        "advisory": r["advisory"],
        "error": r["error"],
    }
    for r in records if r["status"] == "failed"
]

flaky_commands = [
    {
        "index": r["index"],
        "log_prefix": r["log_prefix"],
        "group": r["group"],
        "command": r["command"],
        "seconds": r["seconds"],
    }
    for r in records if r["status"] == "flaky"
]

skipped_commands = [
    {
        "index": r["index"],
        "log_prefix": r["log_prefix"],
        "group": r["group"],
        "command": r["command"],
        "advisory": r["advisory"],
        "reason": "budget_timeout" if r["status"] == "budget-timeout" else "budget_exhausted",
    }
    for r in records if r["status"] in ("skipped", "budget-timeout")
]

summary = {
    "total": len(records),
    "ok": sum(1 for r in records if r["status"] == "ok"),
    "flaky": len(flaky_commands),
    "failed": len(failures),
    "skipped": len(skipped_commands),
    "blocking_failed": sum(1 for r in failures if not r["advisory"]),
    "advisory_failed": sum(1 for r in failures if r["advisory"]),
    "blocking_skipped": sum(1 for s in skipped_commands if not s["advisory"]),
    "advisory_skipped": sum(1 for s in skipped_commands if s["advisory"]),
    "timed_out": timed_out,
    "blocking_timed_out": blocking_timed_out,
    "total_timeout_seconds": total_timeout,
    "duration_seconds": duration,
    "advisory_groups": advisory_groups,
    "filtered_groups": filtered_groups,
    "groups": groups,
    "failures": failures,
    "flaky_commands": flaky_commands,
    "skipped_commands": skipped_commands,
}

with open(json_path, "w", encoding="utf-8") as f:
    json.dump(summary, f, ensure_ascii=False, indent=2)
    f.write("\n")

lines = ["## Live smoke test", ""]
overview = (
    f"{summary['total']} commands in {summary['duration_seconds']}s: "
    f"{summary['ok']} ok, {summary['flaky']} passed on retry, {summary['failed']} failed"
)
if summary["skipped"] > 0:
    overview += f", {summary['skipped']} skipped (total budget {total_timeout}s exceeded)"
if advisory_groups:
    overview += f" ({summary['blocking_failed']} blocking, {summary['advisory_failed']} advisory)"
overview += "."
lines.append(overview)

if timed_out:
    lines.extend(["", f"> Total time budget ({total_timeout}s) exceeded; {summary['skipped']} command(s) skipped."])

if filtered_groups:
    lines.extend(["", f"> Filtered groups: `{', '.join(filtered_groups)}`"])

lines.extend([
    "",
    "### Group breakdown",
    "",
    "| Group | Scope | Mode | Total | OK | Flaky | Failed | Skipped | Seconds |",
    "| --- | --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |",
])
for g in groups:
    mode = "advisory" if g["advisory"] else "blocking"
    lines.append(
        f"| `{g['name']}` | {g['label']} | {mode} | {g['total']} | {g['ok']} | {g['flaky']} | {g['failed']} | {g['skipped']} | {g['seconds']}s |"
    )

blocking_failures = [f for f in failures if not f["advisory"]]
if blocking_failures:
    lines.extend([
        "",
        "### Failed commands",
        "",
        "| Group | Failed command | Seconds | Error |",
        "| --- | --- | ---: | --- |",
    ])
    for f in blocking_failures:
        lines.append(f"| `{f['group']}` | `sec {f['command']}` | {f['seconds']}s | {format_code_cell(f['error'])} |")

advisory_failures = [f for f in failures if f["advisory"]]
if advisory_failures:
    lines.extend([
        "",
        "### Advisory failures",
        "",
        "| Group | Command | Seconds | Error |",
        "| --- | --- | ---: | --- |",
    ])
    for f in advisory_failures:
        lines.append(f"| `{f['group']}` | `sec {f['command']}` | {f['seconds']}s | {format_code_cell(f['error'])} |")

if skipped_commands:
    lines.extend([
        "",
        f"Skipped due to total timeout ({total_timeout}s): " + " ".join(f"`sec {s['command']}`" for s in skipped_commands[:20]) + (" ..." if len(skipped_commands) > 20 else ""),
    ])

if flaky_commands:
    flaky_list = " ".join(f"`sec {fl['command']}`" for fl in flaky_commands)
    lines.extend(["", f"Passed on retry: {flaky_list}"])

with open(md_path, "w", encoding="utf-8") as f:
    f.write("\n".join(lines) + "\n")
PY

cat "$out/summary.md"
printf '\n结果目录：%s\n' "$out"

[[ $blocking_timed_out != true ]] && ((blocking_failed == 0))
