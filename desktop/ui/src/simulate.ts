// 模拟投资页面的纯函数：表单转请求参数、对照线按日期对齐、流水和税制的中文说明。口径见 docs/simulate.md。

import type { HoldEvent, HoldPoint, HoldResult } from './types'

export type TaxMode = 'none' | 'cn' | 'fixed'

export interface SimulateDraft {
  code: string
  date: string
  end: string
  shares: string
  cash: string
  price: string
  at: 'close' | 'open'
  reinvest: boolean
  tax: TaxMode
  taxRate: string // 固定税率，单位 %
  commission: string
  min_commission: string
  stamp_tax: string
  slippage: string
}

// 费率字段以 % 为单位，留空用默认值；默认值和 sec simulate 相同。
export const feeFields = [
  ['commission', '佣金 %', '0.025'],
  ['min_commission', '最低佣金', '5'],
  ['stamp_tax', '印花税 %', '0.05'],
  ['slippage', '滑点 %', '0'],
] as const

export const emptyDraft: SimulateDraft = {
  code: '', date: '', end: '', shares: '', cash: '', price: '', at: 'close', reinvest: false, tax: 'none', taxRate: '10',
  commission: '', min_commission: '', stamp_tax: '', slippage: '',
}

// isCNFundCode 判断是否为沪深场内基金（ETF / LOF / 封基 / REITs）代码，口径与后端 holding.Classify 一致。
export function isCNFundCode(exCode: string | undefined): boolean {
  const code = (exCode ?? '').toUpperCase()
  return /^(?:SH(?:50[0-9]{4}|51[0-8][0-9]{3}|(?:52|56|58)[0-9]{4})|SZ(?:15|16|18)[0-9]{4})$/.test(code)
}

// 只预填当前支持模拟的市场（沪深 A 股个股、沪深 ETF/LOF、美股个股），指数/港股/北交所/场外基金留空。
export function simulateCode(exCode: string | undefined): string {
  const code = (exCode ?? '').toUpperCase()
  if (/^(?:SH(?:60[0-9]{4}|68[89][0-9]{3})|SZ(?:00|30)[0-9]{4})$/.test(code)) return code
  if (isCNFundCode(code)) return code
  if (/^\$[A-Z][A-Z0-9.\-]*$/.test(code)) return code
  return ''
}

// buildSimulateQuery 把表单转为请求参数。能在本地判断的错误先返回，不用等请求；其余校验以后端为准。
export function buildSimulateQuery(draft: SimulateDraft): { query: Record<string, string> } | { error: string } {
  const code = draft.code.trim().toUpperCase()
  if (!/^(?:(SH|SZ)?[0-9]{6}|\$[A-Z][A-Z0-9.\-]*)$/.test(code)) return { error: '请填写沪深代码或美股代码，如 SH600036、SH510300 或 $AAPL' }
  if (!draft.date) return { error: '请填写买入日' }
  if (draft.end && draft.end < draft.date) return { error: '结束日不能早于买入日' }
  const shares = draft.shares.trim(), cash = draft.cash.trim()
  if (!shares && !cash) return { error: '股数和投入现金至少填一个' }
  const query: Record<string, string> = { code, date: draft.date }
  if (draft.end) query.end = draft.end
  if (shares) query.shares = shares
  if (cash) query.cash = cash
  if (draft.price.trim()) query.price = draft.price.trim()
  if (draft.at === 'open') query.at = 'open'
  if (draft.reinvest) query.reinvest = 'true'
  if (draft.tax === 'cn') query.tax = 'cn'
  if (draft.tax === 'fixed') {
    const rate = Number(draft.taxRate)
    if (!draft.taxRate.trim() || !Number.isFinite(rate) || rate < 0 || rate >= 100) return { error: '固定税率须在 0 至 100% 之间' }
    // 后端按小数解析，去掉浮点误差。
    query.tax = String(Number((rate / 100).toFixed(6)))
  }
  for (const [name] of feeFields) {
    const value = draft[name].trim()
    if (value) query[name] = value
  }
  return { query }
}

// referenceSeries 按日期把等比复权对照对齐到曲线；对照缺失的日子为 null，图上断开，不插值。
export function referenceSeries(curve: HoldPoint[], reference: HoldResult['reference_curve']): (number | null)[] {
  const byDate = new Map((reference ?? []).map(p => [p.date, p.equity]))
  return curve.map(p => byDate.get(p.date) ?? null)
}

export const eventTypes: Record<HoldEvent['type'], string> = {
  buy: '买入', dividend: '现金分红', bonus: '送转', split: '拆合股', reinvest: '分红再投入',
}

const sources: Record<string, string> = { eastmoney: '东方财富', sina: '新浪', 'eastmoney+sina': '东方财富+新浪', factor: '复权因子' }

// eventNote 是流水的说明，后面接数据来源，和 sec simulate 的表格一致。
export function eventNote(event: Pick<HoldEvent, 'note' | 'source'>): string {
  const source = sources[event.source]
  return source ? `${event.note}（${source}）`.trim() : event.note
}

// taxText 说明采用的税制。
export function taxText(result: Pick<HoldResult, 'summary'>): string {
  const { tax, end } = result.summary
  if (tax === 'cn') return `按 A 股差别化红利税扣税（假设 ${end} 卖出）`
  if (tax && tax !== 'none') return `现金分红按固定税率 ${Number((Number(tax) * 100).toFixed(4))}% 扣税`
  return '分红税前，没有扣红利税'
}
