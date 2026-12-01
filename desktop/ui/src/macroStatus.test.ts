import assert from 'node:assert/strict'
import test from 'node:test'
import { isRestrictedCopyright, observationStatus, preliminaryLabel, seriesAttribution, seriesPublisherShort } from './macroStatus.ts'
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

test('seriesAttribution 与 seriesPublisherShort 展示真实发布机构与分发渠道', () => {
  assert.equal(
    seriesAttribution({ publisher: '海关总署', distributor: '商务部投资促进事务局' }),
    '海关总署 · 分发渠道：商务部投资促进事务局',
  )
  assert.equal(
    seriesPublisherShort({ publisher: '海关总署', distributor: '商务部投资促进事务局' }),
    '海关总署（商务部投资促进事务局）',
  )
  assert.equal(seriesAttribution({ publisher: '国家统计局' }), '国家统计局')
  assert.equal(seriesPublisherShort({ publisher: '国家统计局' }), '国家统计局')
  assert.equal(seriesAttribution({ publisher: '中国人民银行', distributor: '中国人民银行' }), '中国人民银行')
  assert.equal(seriesAttribution({}), '')
  assert.equal(seriesPublisherShort({}), '—')
})

test('isRestrictedCopyright 区分带专有版权/授权限制的序列与常规公开数据引用提示', () => {
  assert.equal(
    isRestrictedCopyright('Copyright, 2016, National Association of Realtors. FRED: Reprinted with permission. Copyrighted: Citation Required.'),
    true,
  )
  assert.equal(
    isRestrictedCopyright('版权归中债金融估值中心有限公司所有；仅供非商业参考，未经书面授权不得用于商业用途、指数编制或衍生品开发。'),
    true,
  )
  assert.equal(
    isRestrictedCopyright('© Federal Reserve Bank of New York. Content from the New York Fed subject to the Terms of Use at newyorkfed.org.'),
    true,
  )
  assert.equal(
    isRestrictedCopyright('中国人民银行授权全国银行间同业拆借中心公布；引用须注明来源，未经书面授权不得擅自用于商业再分发。'),
    true,
  )
  assert.equal(isRestrictedCopyright('Public Domain: Citation Requested'), false)
  assert.equal(
    isRestrictedCopyright('Public Domain: Citation Requested. BLS.gov cannot vouch for the data or analyses derived from these data after the data have been retrieved from BLS.gov.'),
    false,
  )
  assert.equal(isRestrictedCopyright('国家统计局公开统计数据；引用须注明来源为国家统计局（www.stats.gov.cn），不得曲解或修改原意。'), false)
  assert.equal(isRestrictedCopyright(undefined), false)
})
