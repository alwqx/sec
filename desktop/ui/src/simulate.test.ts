import assert from 'node:assert/strict'
import test from 'node:test'
import { buildSimulateQuery, emptyDraft, eventNote, isCNFundCode, referenceSeries, simulateCode, taxText } from './simulate.ts'
import type { HoldPoint } from './types.ts'

const base = { ...emptyDraft, code: 'sh600036', date: '2015-06-01', shares: '1000' }

test('buildSimulateQuery 只带填写的参数，默认值交给后端', () => {
  assert.deepEqual(buildSimulateQuery(base), { query: { code: 'SH600036', date: '2015-06-01', shares: '1000' } })
  assert.deepEqual(buildSimulateQuery({
    ...base, code: ' 600036 ', end: '2025-12-31', cash: '20000', price: '18.5', at: 'open', reinvest: true, tax: 'cn',
    commission: '0.03', min_commission: '1', stamp_tax: '0.1', slippage: '0.2',
  }), {
    query: {
      code: '600036', date: '2015-06-01', end: '2025-12-31', shares: '1000', cash: '20000', price: '18.5', at: 'open', reinvest: 'true', tax: 'cn',
      commission: '0.03', min_commission: '1', stamp_tax: '0.1', slippage: '0.2',
    },
  })
})

test('buildSimulateQuery 固定税率按 % 填写，转成小数', () => {
  assert.deepEqual(buildSimulateQuery({ ...base, tax: 'fixed', taxRate: '10' }), { query: { code: 'SH600036', date: '2015-06-01', shares: '1000', tax: '0.1' } })
  assert.deepEqual(buildSimulateQuery({ ...base, tax: 'fixed', taxRate: '0' }), { query: { code: 'SH600036', date: '2015-06-01', shares: '1000', tax: '0' } })
  for (const taxRate of ['', 'abc', '100', '-1']) {
    assert.ok('error' in buildSimulateQuery({ ...base, tax: 'fixed', taxRate }), taxRate)
  }
})

test('buildSimulateQuery 本地能判断的错误不发请求', () => {
  const error = (draft: typeof base) => {
    const result = buildSimulateQuery(draft)
    return 'error' in result ? result.error : ''
  }
  assert.match(error({ ...base, code: 'HK00700' }), /沪深代码或美股代码/)
  assert.match(error({ ...base, code: '$.DJI' }), /沪深代码或美股代码/)
  assert.deepEqual(buildSimulateQuery({ ...base, code: '$aapl', shares: '10' }), { query: { code: '$AAPL', date: '2015-06-01', shares: '10' } })
  assert.deepEqual(buildSimulateQuery({ ...base, code: 'sh510300', shares: '1000' }), { query: { code: 'SH510300', date: '2015-06-01', shares: '1000' } })
  assert.match(error({ ...base, date: '' }), /买入日/)
  assert.match(error({ ...base, end: '2015-05-01' }), /结束日/)
  assert.match(error({ ...base, shares: ' ', cash: '' }), /至少填一个/)
})

test('isCNFundCode 准确识别沪深 ETF / LOF 号段并排除 519 场外申购与股票', () => {
  for (const code of ['SH510300', 'sh510500', 'SH510050', 'SH518880', 'SH501018', 'SH520500', 'SH562060', 'SH588000', 'SZ159915', 'SZ161725', 'SZ180101']) {
    assert.equal(isCNFundCode(code), true, code)
  }
  for (const code of ['SH519001', 'SH600036', 'SZ000001', 'SH000001', 'SZ399001', 'OF510300', '$AAPL', 'HK00700', 'SH5103000', '', undefined]) {
    assert.equal(isCNFundCode(code), false, String(code))
  }
})

test('simulateCode 只预填支持的市场（沪深 A 股、沪深 ETF/LOF、美股个股）', () => {
  assert.equal(simulateCode('sh600036'), 'SH600036')
  assert.equal(simulateCode('SZ000001'), 'SZ000001')
  assert.equal(simulateCode('sh510300'), 'SH510300')
  assert.equal(simulateCode('SZ159915'), 'SZ159915')
  assert.equal(simulateCode('$aapl'), '$AAPL')
  assert.equal(simulateCode('$BRK.B'), '$BRK.B')
  assert.equal(simulateCode('SH000001'), '')
  assert.equal(simulateCode('$.DJI'), '')
  assert.equal(simulateCode('HK00700'), '')
  assert.equal(simulateCode('OF510300'), '')
  assert.equal(simulateCode(undefined), '')
})

test('referenceSeries 按日期对齐对照线，缺失处为 null', () => {
  const curve = ['2026-06-30', '2026-07-01', '2026-07-02'].map(date => ({ date }) as HoldPoint)
  assert.deepEqual(referenceSeries(curve, [{ date: '2026-06-30', equity: 100 }, { date: '2026-07-02', equity: 110 }]), [100, null, 110])
  assert.deepEqual(referenceSeries(curve, undefined), [null, null, null])
})

test('eventNote 和 taxText 与命令行表格的写法一致', () => {
  assert.equal(eventNote({ note: '10 派 10 元', source: 'eastmoney' }), '10 派 10 元（东方财富）')
  assert.equal(eventNote({ note: '', source: '' }), '')
  const summary = (tax: string) => ({ summary: { tax, end: '2025-12-31' } }) as Parameters<typeof taxText>[0]
  assert.equal(taxText(summary('none')), '分红税前，没有扣红利税')
  assert.equal(taxText(summary('cn')), '按 A 股差别化红利税扣税（假设 2025-12-31 卖出）')
  assert.equal(taxText(summary('0.1')), '现金分红按固定税率 10% 扣税')
})
