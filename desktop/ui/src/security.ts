import type { BasicSecurity } from './types'

// 由 6 位代码推断交易所：60、68 和 900（B 股）是上交所，4、8、92 是北交所，其余是深交所。
export function securityFromCode(code: string, name: string): BasicSecurity | null {
  if (!/^\d{6}$/.test(code)) return null
  const exchange = /^(6|900)/.test(code) ? 'SH' : /^(4|8|92)/.test(code) ? 'BJ' : 'SZ'
  return { name, code, ex_code: exchange + code, security_type: 'stock', exchange: { SH: 'sse', SZ: 'szse', BJ: 'bse' }[exchange] }
}

export function sameSecurity(
  a: Pick<BasicSecurity, 'ex_code'> | null | undefined,
  b: Pick<BasicSecurity, 'ex_code'> | null | undefined,
): boolean {
  return Boolean(a && b && a.ex_code.toUpperCase() === b.ex_code.toUpperCase())
}

// securityMarketLabel 返回面向界面展示的紧凑市场标签，供自选表、证券列表与个股头部统一使用。
export function securityMarketLabel(
  security: Pick<BasicSecurity, 'ex_code' | 'security_type' | 'exchange'>,
): string {
  const code = security.ex_code.toUpperCase()
  if (security.security_type === 'fund' || /^OF\d{6}$/.test(code)) return '基金'
  if (security.security_type === 'index') return '指数'
  if (/^SH\d{6}$/.test(code) || security.exchange === 'sse') return '沪A'
  if (/^SZ\d{6}$/.test(code) || security.exchange === 'szse') return '深A'
  if (/^BJ\d{6}$/.test(code) || security.exchange === 'bse') return '北A'
  if (/^HK/.test(code) || security.exchange === 'hk') return '港股'
  if (code.startsWith('$') || security.exchange === 'ny' || security.exchange === 'nasdaq') return '美股'
  return security.exchange ? security.exchange.toUpperCase() : ''
}

// securityCurrencyLabel 返回证券对应的行情报价币种说明：HK 前缀按港元、$ 前缀按美元，其余（沪深北 A 股、国内指数与 OF 基金）按人民币展示。
export function securityCurrencyLabel(exCode: string): string {
  const code = exCode.toUpperCase()
  if (code.startsWith('HK')) return '港元 (HKD)'
  if (code.startsWith('$')) return '美元 (USD)'
  return '人民币 (元)'
}
