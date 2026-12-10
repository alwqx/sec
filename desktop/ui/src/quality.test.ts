import assert from 'node:assert/strict'
import { test } from 'node:test'
import { pct, percentileText, qualityColumns, qualityUnit, shareChangeText, shareCount, signedPct, summaryText, summaryValue, times } from './quality.ts'
import type { QualitySummary } from './types.ts'

test('quality formatting keeps null as a dash', () => {
  assert.equal(pct(null), '—')
  assert.equal(pct(31.94), '31.9%')
  assert.equal(times(undefined), '—')
  assert.equal(times(0.9412), '0.94')
  assert.equal(qualityUnit({ currency: 'USD' }), '美元')
  assert.equal(qualityUnit({ currency: 'CNY' }), '元')
})

test('financial companies drop margin and cash columns', () => {
  const general = qualityColumns(false).map(column => column.key)
  const financial = qualityColumns(true).map(column => column.key)
  assert.ok(general.includes('gross_margin'))
  assert.ok(general.includes('cash_to_profit'))
  assert.ok(!financial.includes('gross_margin'))
  assert.ok(!financial.includes('debt_to_profit'))
  assert.ok(financial.includes('cost_income_ratio'))
})

test('summary text joins rule and note', () => {
  const base: QualitySummary = { key: 'roe', name: 'ROE', unit: '%', samples: 0, mean: null, min: null, max: null, std_dev: null, latest: null, cumulative: null, rule: '' }
  assert.equal(summaryText(base), '—')
  assert.equal(summaryText({ ...base, rule: 'a', note: 'b' }), 'a；b')
  assert.equal(summaryValue(base, 12.345), '12.3%')
  assert.equal(summaryValue({ ...base, unit: '倍' }, 1.234), '1.23')
})

test('share change shows sign and direction', () => {
  assert.equal(signedPct(1.234), '+1.23%')
  assert.equal(signedPct(-0.5), '-0.50%')
  assert.equal(signedPct(null), '—')
  assert.equal(shareChangeText({ change: 2.5, direction: 'diluted' }), '+2.50% 稀释')
  assert.equal(shareChangeText({ change: -1, direction: 'shrunk' }), '-1.00% 缩股')
  assert.equal(shareChangeText({ change: null }), '—')
  assert.equal(shareCount(1.5e9), '15.00 亿股')
  assert.equal(shareCount(25000), '2.50 万股')
  assert.equal(shareCount(null), '—')
  assert.equal(percentileText(37.5), '38%')
})
