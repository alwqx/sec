import type { USReport } from './types'

// USPeriod 是美股财报的报告期：年度、季度，或半年度（只用于在 6-K 里提交中报的 IFRS 公司，比如汇丰）。
export type USPeriod = 'annual' | 'quarter' | 'halfyear'

export const usPeriods: [USPeriod, string][] = [['annual', '年度'], ['quarter', '季度'], ['halfyear', '半年度']]

// usPeriodLabel 是报表列标题：年度 FY2025，季度 FY2025Q1，半年度 FY2025H1。
export function usPeriodLabel(report: Pick<USReport, 'quarterly' | 'half_year'>, period: { fiscal_year: number; fiscal_period: string }): string {
  return `FY${period.fiscal_year}${report.quarterly || report.half_year ? period.fiscal_period : ''}`
}

// usEmptyMessage 说明报表为什么没有报告期，和 CLI 的说明一致。
export function usEmptyMessage(report: Pick<USReport, 'quarterly' | 'half_year' | 'standard'>): string {
  if (report.half_year) {
    return report.standard === 'IFRS'
      ? '没有半年度数据；这家公司没有在 6-K 里提交完整的半年度 XBRL 财报（利润表、资产负债表、现金流量表的关键行），只有 20-F 年报，请查看年度报表。'
      : '没有半年度数据；半年度报表只用于按 IFRS 申报、在 6-K 里提交中报的外国公司，按 US GAAP 申报的公司请查看季度报表。'
  }
  if (!report.quarterly) return '没有这张报表的数据'
  return report.standard === 'IFRS'
    ? '没有季度数据；按 IFRS 申报的外国公司在 SEC 只提交 20-F 年报，部分公司在 6-K 里提交半年报，可查看半年度报表。'
    : '没有季度数据；部分外国公司只披露年报，不提交 10-Q 季报。'
}
