import assert from 'node:assert/strict'
import test from 'node:test'
import { sameSecurity, securityCurrencyLabel, securityFromCode, securityMarketLabel } from './security.ts'

test('securityFromCode 由代码推断交易所', () => {
  for (const [code, exCode, exchange] of [
    ['600036', 'SH600036', 'sse'], ['688047', 'SH688047', 'sse'], ['900901', 'SH900901', 'sse'],
    ['000001', 'SZ000001', 'szse'], ['300750', 'SZ300750', 'szse'], ['200002', 'SZ200002', 'szse'],
    ['430047', 'BJ430047', 'bse'], ['830799', 'BJ830799', 'bse'], ['920045', 'BJ920045', 'bse'],
  ]) {
    const result = securityFromCode(code, '名称')
    assert.equal(result?.ex_code, exCode, code)
    assert.equal(result?.exchange, exchange, code)
  }
})

test('securityFromCode 拒绝不是 6 位数字的代码', () => {
  for (const code of ['', '60003', '6000361', 'SH6000', '00700']) assert.equal(securityFromCode(code, '名称'), null, code)
})

test('sameSecurity 忽略 ex_code 大小写比较', () => {
  assert.equal(sameSecurity({ ex_code: 'HKhsi' }, { ex_code: 'HKHSI' }), true)
  assert.equal(sameSecurity({ ex_code: 'sh000001' }, { ex_code: 'SH000001' }), true)
  assert.equal(sameSecurity({ ex_code: 'HKhsi' }, { ex_code: 'HK00700' }), false)
  assert.equal(sameSecurity(null, { ex_code: 'HKHSI' }), false)
  assert.equal(sameSecurity({ ex_code: 'HKhsi' }, undefined), false)
})

test('securityMarketLabel 返回紧凑市场标签', () => {
  assert.equal(securityMarketLabel({ ex_code: 'SH600036', security_type: 'stock', exchange: 'sse' }), '沪A')
  assert.equal(securityMarketLabel({ ex_code: 'SZ002142', security_type: 'stock', exchange: 'szse' }), '深A')
  assert.equal(securityMarketLabel({ ex_code: 'BJ430047', security_type: 'stock', exchange: 'bse' }), '北A')
  assert.equal(securityMarketLabel({ ex_code: 'HK00700', security_type: 'stock', exchange: 'hk' }), '港股')
  assert.equal(securityMarketLabel({ ex_code: '$AAPL', security_type: 'stock', exchange: 'nasdaq' }), '美股')
  assert.equal(securityMarketLabel({ ex_code: 'OF110022', security_type: 'fund', exchange: 'of' }), '基金')
  assert.equal(securityMarketLabel({ ex_code: 'SH000001', security_type: 'index', exchange: 'sse' }), '指数')
})

test('securityCurrencyLabel 返回对应行情币种', () => {
  assert.equal(securityCurrencyLabel('SH600036'), '人民币 (元)')
  assert.equal(securityCurrencyLabel('HK00700'), '港元 (HKD)')
  assert.equal(securityCurrencyLabel('$AAPL'), '美元 (USD)')
})
