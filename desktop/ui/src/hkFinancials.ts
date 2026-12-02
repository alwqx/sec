import type { HKFinancialLine, HKFinancialReport } from './types'

// hkAmount 显示港股财报的金额：金额按亿保留两位，每股金额最多 4 位小数；缺失显示破折号。
export function hkAmount(raw: number | null | undefined, line: HKFinancialLine): string {
  if (raw === null || raw === undefined) return '—'
  if (line.per_share) return String(Number(raw.toFixed(4)))
  return (raw / 1e8).toLocaleString('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 2 })
}

// hkTTMColumn 判断要不要单独列出 TTM 列：最新一期是年报或退回年报时，TTM 就是那一期年报，已经在表里时不重复列出。
export function hkTTMColumn(report: HKFinancialReport): boolean {
  const ttm = report.ttm
  return !!ttm && !report.periods.some(period => period.report_date === ttm.end && period.fiscal_period === 'FY')
}

const orgNames: Record<string, string> = { general: '一般企业', bank: '银行', insurance: '保险', financial: '其他金融' }

// hkOrgName 是公司类型的中文名，不认识的类型原样显示。
export function hkOrgName(orgType: string): string {
  return orgNames[orgType] ?? orgType
}
