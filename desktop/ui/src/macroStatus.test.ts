import assert from 'node:assert/strict'
import test from 'node:test'
import { observationStatus, preliminaryLabel } from './macroStatus.ts'
import type { MacroObservation } from './types.ts'

const baseObs: MacroObservation = {
  series_id: 'us.payrolls.monthly_change',
  period: '202609',
  value: 29,
  status: 'available',
}

test('preliminaryLabel 区分官方初步估计与计算值含初步估计', () => {
  assert.equal(preliminaryLabel({ ...baseObs, series_id: 'us.payrolls.level', value: 159044, preliminary: true }), '初步估计')
  assert.equal(preliminaryLabel({ ...baseObs, derived_from_preliminary: true }), '含初步估计')
  assert.equal(preliminaryLabel({ ...baseObs, preliminary: false, derived_from_preliminary: false }), '')
  assert.equal(preliminaryLabel({ ...baseObs }), '')
  assert.equal(preliminaryLabel({ ...baseObs, value: null, status: 'missing', derived_from_preliminary: true }), '')
})

test('observationStatus 可用值展示初步估计标记，缺失值展示缺失原因', () => {
  assert.equal(observationStatus({ ...baseObs, series_id: 'us.payrolls.level', value: 159044, preliminary: true }), '初步估计')
  assert.equal(observationStatus({ ...baseObs, derived_from_preliminary: true }), '含初步估计')
  assert.equal(observationStatus({ ...baseObs, derived_from_preliminary: false }), '')
  assert.equal(observationStatus({ ...baseObs, value: null, status: 'missing', missing_reason: 'baseline_missing' }), '计算基期缺失')
  assert.equal(observationStatus({ ...baseObs, value: null, status: 'missing' }), '缺失')
})
