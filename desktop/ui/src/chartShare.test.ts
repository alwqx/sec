import assert from 'node:assert/strict'
import test from 'node:test'
import { chartPeriodParam, shareDraft, truncateToXWeight, xIntentURL, xMaxWeight, xWeightedLength } from './chartShare.ts'

test('xWeightedLength 按 X 规则计数：拉丁字符计 1，中文、全角符号和 Emoji 计 2', () => {
  assert.equal(xWeightedLength('Apple $AAPL'), 11)
  assert.equal(xWeightedLength('贵州茅台'), 8)
  assert.equal(xWeightedLength('利润，'), 6)
  assert.equal(xWeightedLength('📈'), 2)
  assert.equal(xWeightedLength('A股 #财报'), 1 + 2 + 1 + 1 + 4)
})

test('truncateToXWeight 截到上限以内并补省略号，未超限时原样返回', () => {
  assert.equal(truncateToXWeight('短文案'), '短文案')
  const long = '财'.repeat(200)
  const cut = truncateToXWeight(long)
  assert.ok(xWeightedLength(cut) <= xMaxWeight)
  assert.ok(cut.endsWith('…'))
  assert.equal(truncateToXWeight('abcdef', 4), 'ab…')
  assert.ok(xWeightedLength(truncateToXWeight('abc财报📈'.repeat(40), 100)) <= 100)
})

test('xIntentURL 只带 text 参数并完整编码', () => {
  const url = new URL(xIntentURL('贵州茅台 #A股 & more'))
  assert.equal(url.origin + url.pathname, 'https://x.com/intent/post')
  assert.deepEqual([...url.searchParams.keys()], ['text'])
  assert.equal(url.searchParams.get('text'), '贵州茅台 #A股 & more')
})

test('chartPeriodParam 去掉 † 和空白，区间用连字符', () => {
  assert.equal(chartPeriodParam('2025'), '2025')
  assert.equal(chartPeriodParam('FY2018†'), 'FY2018')
  assert.equal(chartPeriodParam('†2018Q4'), '2018Q4')
  assert.equal(chartPeriodParam('2016', '2025'), '2016-2025')
  assert.equal(chartPeriodParam('FY2016†', 'FY2025'), 'FY2016-FY2025')
  assert.equal(chartPeriodParam('2025', '2025'), '2025')
})

test('shareDraft 按图表类型拼默认文案，并预留补充观点的字数', () => {
  const sankey = shareDraft({ chart: 'sankey', code: 'SH600519', name: '贵州茅台', period: '2025 年报', unit: '元', revenue: 1741.44e8, profit: 862.28e8, netMargin: 51.3 })
  assert.equal(sankey, '贵州茅台 (SH600519) 2025 年报利润构成：营业收入 1,741.44 亿元，归母净利润 862.28 亿元（净利率 51.3%） #A股 #财报')
  const us = shareDraft({ chart: 'trends', code: '$AAPL', name: 'Apple Inc.', range: 'FY2016 – FY2025', unit: '美元' })
  assert.match(us, /^Apple Inc\. \(\$AAPL\) FY2016 – FY2025 财务趋势/)
  assert.ok(us.endsWith('#美股 #财报'))
  assert.equal(shareDraft({ chart: 'cash_waterfall', code: 'SZ000001', period: '2025Q3', unit: '元', operatingCash: null }), 'SZ000001 2025Q3现金变动 #A股 #财报')
  const long = shareDraft({ chart: 'sankey', code: 'SH600519', name: '很长的名字'.repeat(30), period: '2025 年报', unit: '元' })
  assert.ok(xWeightedLength(long) <= xMaxWeight - 40)
})
