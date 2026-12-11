import type { AnnualPlanTarget, AnnualReportSummary, AnnualTargetComparison, Announcement } from './types.ts'

export function isAShareAnnualReport(item: Announcement): boolean {
  return Boolean(item.summarizable && item.annual_year && item.annual_year > 0)
}

export function annualSummaryMeta(result: Pick<AnnualReportSummary, 'report_year' | 'section_title' | 'start_page' | 'end_page' | 'page_count' | 'as_of'>): string {
  const year = result.report_year ? `${result.report_year} 年报 · ` : ''
  const range = result.start_page === result.end_page
    ? `PDF 第 ${result.start_page} 页`
    : `PDF 第 ${result.start_page}–${result.end_page} 页`
  return `${year}${result.section_title}（${range}，共 ${result.page_count} 页）· 披露日期 ${result.as_of}`
}

export function formatYuanCN(value: number | null | undefined): string {
  if (value === null || value === undefined || !Number.isFinite(value)) return '—'
  const abs = Math.abs(value)
  if (abs >= 1e12) return `${(value / 1e12).toFixed(2)} 万亿元`
  if (abs >= 1e8) return `${(value / 1e8).toFixed(2)} 亿元`
  if (abs >= 1e4) return `${(value / 1e4).toFixed(2)} 万元`
  return `${value.toFixed(2)} 元`
}

export function formatGrowthCN(value: number | null | undefined): string {
  if (value === null || value === undefined || !Number.isFinite(value)) return '—'
  return `${value >= 0 ? '+' : ''}${value.toFixed(2)}%`
}

export function pageRangeLink(sourceURL: string | undefined, startPage: number | null, endPage: number | null): { text: string; url?: string } {
  if (!startPage || startPage <= 0) return { text: '' }
  const text = !endPage || endPage === startPage ? `PDF 第 ${startPage} 页` : `PDF 第 ${startPage}–${endPage} 页`
  return { text, url: sourceURL ? `${sourceURL}#page=${startPage}` : undefined }
}

export function targetRuleText(item: Pick<AnnualTargetComparison, 'rule' | 'note'>): string {
  if (item.rule && item.note) return `${item.rule}；${item.note}`
  return item.rule || item.note || '—'
}

export function formatNextPlanTarget(target: AnnualPlanTarget): string {
  if (target.kind === 'growth' && target.target_growth !== null) {
    return `${target.metric_label} 计划同比增长 ${target.target_growth.toFixed(2)}%`
  }
  if (target.kind === 'growth_range' && target.target_growth_min != null && target.target_growth_max != null) {
    return `${target.metric_label} 计划同比增长 ${target.target_growth_min.toFixed(2)}%–${target.target_growth_max.toFixed(2)}%`
  }
  if (target.kind === 'amount' && target.target_amount !== null) {
    return `${target.metric_label} 计划目标 ${formatYuanCN(target.target_amount)}`
  }
  if (target.kind === 'amount_range' && target.target_amount_min != null && target.target_amount_max != null) {
    return `${target.metric_label} 计划目标 ${formatYuanCN(target.target_amount_min)}–${formatYuanCN(target.target_amount_max)}`
  }
  return target.raw_text
}
