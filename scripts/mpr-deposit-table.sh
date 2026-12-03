#!/usr/bin/env bash
# 从《中国货币政策执行报告》PDF 截取“人民币存款结构（情况）”表，输出可直接存为
# provider/pbc/testdata/mpr-deposits-<YYYY>q<N>.txt 的版式文本（需要 poppler 的 pdftotext）。
# 用法：scripts/mpr-deposit-table.sh report.pdf > provider/pbc/testdata/mpr-deposits-2026q4.txt
set -euo pipefail
if [ $# -ne 1 ]; then
  echo "用法: $0 <货币政策执行报告.pdf>" >&2
  exit 2
fi
pdftotext -layout -enc UTF-8 "$1" - | awk '
  # 跳过目录行（带引导点），从正文表题开始，到“数据来源”行结束。
  !found && /^[[:space:]]*表[[:space:]]*[0-9]+[[:space:]]+[0-9][0-9][0-9][0-9][[:space:]]*年.*人民币存款结构/ && !/\.\.\.|…/ { found = 1 }
  found && NF { sub(/[[:space:]]+$/, ""); print }
  found && /数据来源/ { done = 1; exit }
  END { if (!done) { print "未找到人民币存款结构表" > "/dev/stderr"; exit 1 } }
'
