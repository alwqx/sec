import assert from 'node:assert/strict'
import test from 'node:test'
import { legacyStandard } from './accountingStandard.ts'

test('legacyStandard 只标注和最近准则不同的期间', () => {
  assert.equal(legacyStandard('US GAAP', 'IFRS'), true)
  assert.equal(legacyStandard('IFRS', 'IFRS'), false)
  assert.equal(legacyStandard(undefined, 'IFRS'), false, '没有拼接时各期没有 standard')
  assert.equal(legacyStandard('US GAAP', undefined), false)
  assert.equal(legacyStandard('', ''), false)
})
