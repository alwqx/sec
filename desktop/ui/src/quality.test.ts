import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  pct, peerMedianText, peerMetricDescription, peerMetricValue, peerRankText,
  percentileText, qualityColumns, qualityUnit, shareChangeText, shareCount,
  signedPct, summaryText, summaryValue, times, visiblePeerItems,
} from './quality.ts'
import type { QualityPeerItem, QualitySummary } from './types.ts'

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

test('peer quality metrics handle short samples, missing values, and self visibility', () => {
  assert.equal(peerMetricValue({ unit: '%' }, 28.44), '28.4%')
  assert.equal(peerMetricValue({ unit: '倍' }, 1.086), '1.09')
  assert.equal(peerMedianText({ unit: '%', short: true, median: null }), '样本不足')
  assert.equal(peerMedianText({ unit: '%', short: false, median: 18.2 }), '18.2%')
  assert.equal(peerRankText({ rank: 2, samples: 18, short: false }), '2 / 18')
  assert.equal(peerRankText({ rank: null, samples: 18, short: false }), '—')
  assert.equal(peerRankText({ rank: 1, samples: 3, short: true }), '—')
  assert.equal(peerMetricDescription({ rule: '', note: '有效样本仅 3 家' }), '有效样本仅 3 家')
  assert.equal(peerMetricDescription({ rule: '中位数 18.2%', note: '排除 1 家' }), '中位数 18.2%；排除 1 家')

  const peers: QualityPeerItem[] = Array.from({ length: 12 }, (_, idx) => ({
    code: `SH6000${String(idx).padStart(2, '0')}`,
    name: `公司${idx}`,
    self: idx === 11,
    year: '2025',
    roe: 20 - idx,
    gross_margin: 40,
    net_margin: 15,
    cash_to_profit: 1.1,
  }))
  const collapsed = visiblePeerItems(peers, false, 10)
  assert.equal(collapsed.length, 11)
  assert.equal(collapsed[collapsed.length - 1].code, 'SH600011')
  assert.equal(visiblePeerItems(peers, true, 10).length, 12)
})
