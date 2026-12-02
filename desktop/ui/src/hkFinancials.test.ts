import assert from 'node:assert/strict'
import test from 'node:test'
import { hkAmount, hkOrgName, hkTTMColumn } from './hkFinancials.ts'
import type { HKFinancialPeriod, HKFinancialReport } from './types.ts'

test('hkAmount 金额按亿显示，每股金额保留原值', () => {
  const amount = { key: 'a', label: '股东应占溢利' }
  assert.equal(hkAmount(22917000000, amount), '229.17')
  assert.equal(hkAmount(-123456789, amount), '-1.23')
  assert.equal(hkAmount(null, amount), '—')
  assert.equal(hkAmount(undefined, amount), '—')
  assert.equal(hkAmount(0, amount), '0.00')
  const eps = { key: 'b', label: '每股基本盈利', per_share: true }
  assert.equal(hkAmount(20.938, eps), '20.938')
  assert.equal(hkAmount(0.999999999, eps), '1')
})

test('hkOrgName 是公司类型的中文名', () => {
  assert.equal(hkOrgName('bank'), '银行')
  assert.equal(hkOrgName('financial'), '其他金融')
  assert.equal(hkOrgName('x'), 'x')
})

const period = (report_date: string, fiscal_period: string): HKFinancialPeriod => ({
  report_date, report: '', fiscal_year: 2025, fiscal_period, label: '', currency: 'HKD', currency_name: '港元', standard: '', values: {},
})

test('hkTTMColumn TTM 就是表里的年报时不重复列出', () => {
  const report = (end: string, periods: HKFinancialPeriod[]): HKFinancialReport => ({ statement: 'income', lines: [], periods, ttm: { end, basis: '', fallback: false, values: {} } })
  assert.equal(hkTTMColumn(report('2025-12-31', [period('2025-12-31', 'FY')])), false)
  // 最新一期是三季报时 TTM 和三季报累计数不同，要列出。
  assert.equal(hkTTMColumn(report('2026-09-30', [period('2026-09-30', 'Q9'), period('2025-12-31', 'FY')])), true)
  assert.equal(hkTTMColumn(report('2026-09-30', [period('2025-12-31', 'FY')])), true)
  assert.equal(hkTTMColumn({ statement: 'balance', lines: [], periods: [] }), false)
})
