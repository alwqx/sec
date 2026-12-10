import type { QualityResult, QualityShareYear, QualitySummary, QualityYear } from './types'

// 质量面板的格式化和列定义，组件和测试共用。
export const pct = (value: number | null | undefined) => value === null || value === undefined ? '—' : `${value.toFixed(1)}%`
export const times = (value: number | null | undefined) => value === null || value === undefined ? '—' : value.toFixed(2)

export function qualityUnit(data: Pick<QualityResult, 'currency'>) {
  return data.currency === 'USD' ? '美元' : '元'
}

export interface QualityColumn { key: keyof QualityYear; label: string; format: 'pct' | 'times' | 'money' }

// qualityColumns 是逐年表的列：金融企业不显示毛利率、现金含量、资本支出和有息负债，改为成本收入比。
export function qualityColumns(financial: boolean): QualityColumn[] {
  const head: QualityColumn[] = [
    { key: 'roe', label: 'ROE', format: 'pct' }, { key: 'roa', label: 'ROA', format: 'pct' },
    { key: 'equity_multiplier', label: '权益乘数', format: 'times' }, { key: 'debt_ratio', label: '资产负债率', format: 'pct' },
  ]
  const middle: QualityColumn[] = financial
    ? [{ key: 'cost_income_ratio', label: '成本收入比', format: 'pct' }, { key: 'net_margin', label: '净利率', format: 'pct' }]
    : [
      { key: 'gross_margin', label: '毛利率', format: 'pct' }, { key: 'net_margin', label: '净利率', format: 'pct' },
      { key: 'cash_to_profit', label: '现金/净利', format: 'times' }, { key: 'deduct_ratio', label: '扣非/归母', format: 'times' },
      { key: 'capex_to_profit', label: '资本支出/净利', format: 'times' }, { key: 'debt_to_profit', label: '有息负债/净利', format: 'times' },
    ]
  const tail: QualityColumn[] = [
    { key: 'parent_net_profit', label: '归母净利润', format: 'money' }, { key: 'dividends', label: '现金分红', format: 'money' }, { key: 'market_cap', label: '市值', format: 'money' },
  ]
  return [...head, ...middle, ...tail]
}

// summaryText 合并规则说明和不适用的原因。
export function summaryText(item: QualitySummary) {
  return [item.rule, item.note].filter(Boolean).join('；') || '—'
}

// summaryValue 按指标单位格式化。
export function summaryValue(item: QualitySummary, value: number | null | undefined) {
  return item.unit === '%' ? pct(value) : times(value)
}

// signedPct 是带正负号的百分比，用于股数变化。
export const signedPct = (value: number | null | undefined) => value === null || value === undefined ? '—' : `${value > 0 ? '+' : ''}${value.toFixed(2)}%`

// shareCount 把股数换算成亿股、万股。
export function shareCount(value: number | null | undefined) {
  if (value === null || value === undefined) return '—'
  if (Math.abs(value) >= 1e8) return `${(value / 1e8).toFixed(2)} 亿股`
  if (Math.abs(value) >= 1e4) return `${(value / 1e4).toFixed(2)} 万股`
  return `${value.toFixed(0)} 股`
}

// shareChangeText 是可比股数的变化及方向：增加是稀释，减少是缩股。
export function shareChangeText(year: Pick<QualityShareYear, 'change' | 'direction'>) {
  const label = year.direction === 'diluted' ? ' 稀释' : year.direction === 'shrunk' ? ' 缩股' : ''
  return signedPct(year.change) + (year.change === null ? '' : label)
}

// percentileText 是估值分位，整数百分比。
export const percentileText = (value: number | null | undefined) => value === null || value === undefined ? '—' : `${value.toFixed(0)}%`
