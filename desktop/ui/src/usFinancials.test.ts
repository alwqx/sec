import assert from 'node:assert/strict'
import test from 'node:test'
import { usEmptyMessage, usPeriodLabel } from './usFinancials.ts'

test('usPeriodLabel 年度只有财年，季度、半年度带期间', () => {
  const period = { fiscal_year: 2025, fiscal_period: 'H1' }
  assert.equal(usPeriodLabel({ quarterly: false }, { fiscal_year: 2025, fiscal_period: 'FY' }), 'FY2025')
  assert.equal(usPeriodLabel({ quarterly: true }, { fiscal_year: 2025, fiscal_period: 'Q3' }), 'FY2025Q3')
  assert.equal(usPeriodLabel({ quarterly: false, half_year: true }, period), 'FY2025H1')
})

test('usEmptyMessage 按报告期和会计准则说明没有数据的原因', () => {
  assert.match(usEmptyMessage({ quarterly: false, half_year: true, standard: 'IFRS' }), /6-K/)
  assert.match(usEmptyMessage({ quarterly: false, half_year: true, standard: 'US GAAP' }), /季度报表/)
  assert.match(usEmptyMessage({ quarterly: true, standard: 'IFRS' }), /半年度报表/)
  assert.match(usEmptyMessage({ quarterly: true, standard: 'US GAAP' }), /10-Q/)
  assert.equal(usEmptyMessage({ quarterly: false, standard: 'US GAAP' }), '没有这张报表的数据')
})
