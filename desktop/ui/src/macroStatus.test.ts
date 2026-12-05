import assert from 'node:assert/strict'
import test from 'node:test'
import {
  comparisonSpreadText,
  crossAssetCellText,
  crossAssetMacroText,
  crossAssetSessionText,
  splitSpecs,
  computeQuickRange,
  hasNonComparableBreak,
  isRestrictedCopyright,
  observationNoteText,
  observationStatus,
  preliminaryLabel,
  resolveIndicatorRange,
  seriesAttribution,
  seriesBasisDetail,
  seriesBasisSummary,
  seriesPublisherShort,
  staleNotice,
  summaryChangeText,
  summaryValueText,
} from './macroStatus.ts'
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

test('seriesBasisSummary 与 seriesBasisDetail 完整展示季调、价格基准、期间口径与折年方式', () => {
  const usGDP = {
    value_origin: 'official',
    frequency: 'quarterly',
    period_basis: 'quarter',
    seasonal_adjustment: 'seasonally-adjusted',
    price_basis: 'real-chained',
    reference_year: 2017,
    annualized: true,
  }
  assert.equal(seriesBasisSummary(usGDP), '官方 · 单季 · 季调 · 链式实际（2017年基准） · 折年')
  assert.equal(
    seriesBasisDetail(usGDP),
    '数据性质：官方值 · 期间口径：单季 · 季调口径：季调 · 价格基准：链式实际（2017年基准） · 折年方式：折年',
  )

  const cnGDP = {
    value_origin: 'official',
    frequency: 'quarterly',
    period_basis: 'year-to-date',
    seasonal_adjustment: 'not-seasonally-adjusted',
    price_basis: 'constant-prices',
    annualized: false,
  }
  assert.equal(seriesBasisSummary(cnGDP), '官方 · 年初累计 · 未季调 · 不变价（分段基期） · 未折年')
})

test('staleNotice、hasNonComparableBreak 与 observationNoteText 展示过期与统计断点信息', () => {
  assert.equal(staleNotice({ stale: false, expected_latest_period: '202610' }), '')
  assert.match(staleNotice({ stale: true, expected_latest_period: '202610' }), /2026-10/)
  assert.equal(hasNonComparableBreak({ breaks: [{ period: '202005', kind: 'reclassification', comparable: true, summary: 'M2连续' }] }), false)
  assert.equal(hasNonComparableBreak({ breaks: [{ period: '202601', kind: 'base_period_rotation', comparable: false, summary: '五年基期轮换' }] }), true)
  assert.equal(
    observationNoteText({ break_note: '五年基期轮换首月', note: '初步数' }),
    '【口径提示】五年基期轮换首月；初步数',
  )
})

test('computeQuickRange 与 resolveIndicatorRange 防护短历史指标、中债 364 天跨度与北京时间跨日', () => {
  // 北京时间 2026-12-02 02:00（UTC 2026-12-01 18:00）：中国指标必须锚定 2026-12-02，美国指标锚定 2026-12-01。
  const cstEarlyMorning = Date.UTC(2026, 11, 1, 18, 0, 0)

  // 1. 中债国债收益率“近1年”（365天）自动截断为 364 天且起止同按北京时间计算，跨度严格小于1年。
  const cnTreasury = { region: 'cn' as const, period: 'date' as const, earliest_begin: '20060301', max_days: 364 }
  const q1y = computeQuickRange(cnTreasury, 365, cstEarlyMorning)
  assert.equal(q1y.end, '20261202')
  assert.equal(q1y.begin, '20251203')
  assert.match(q1y.notice, /364 天/)

  // 手动输入整1年跨度在前端直接拦截，不发越界请求。
  const manualOverSpan = resolveIndicatorRange(cnTreasury, '2025-12-02', '2026-12-02', cstEarlyMorning)
  assert.equal(manualOverSpan.ok, false)

  // 2. 短历史指标（LPR、固定资产投资）点击“近5年”自动截断到 earliest_begin。
  const cnInvestment = { region: 'cn' as const, period: 'month' as const, earliest_begin: '202510' }
  const inv5y = computeQuickRange(cnInvestment, 1825, cstEarlyMorning)
  assert.equal(inv5y.begin, '202510')
  assert.match(inv5y.notice, /2025-10/)

  // 3. 切换分项（如美国设备投资从名义 1960Q1 切回实际 2007Q1）自动截断 begin 到 earliest_begin。
  const usEquip = { region: 'us' as const, period: 'quarter' as const, earliest_begin: '2007Q1' }
  const switched = resolveIndicatorRange(usEquip, '1960Q1', '2025Q4', cstEarlyMorning)
  assert.equal(switched.ok, true)
  if (switched.ok) {
    assert.equal(switched.begin, '2007Q1')
    assert.equal(switched.end, '2025Q4')
    assert.match(switched.notice, /2007Q1/)
  }

  // 4. 结束时间早于 earliest_begin 或晚于当前 UTC 所属期直接拦截。
  const endTooEarly = resolveIndicatorRange(usEquip, '1960Q1', '2000Q4', cstEarlyMorning)
  assert.equal(endTooEarly.ok, false)
  const usTreasury = { region: 'us' as const, period: 'date' as const, earliest_begin: '19900102' }
  const futureUS = resolveIndicatorRange(usTreasury, '2026-11-01', '2026-12-02', cstEarlyMorning)
  assert.equal(futureUS.ok, false, 'UTC 仍为 2026-12-01 时美国日度指标结束日 2026-12-02 应被拦截')

  // 5. 已封存历史指标（cn reverse-repo-history）超过 latest_end 自动截断。
  const repoHist = { region: 'cn' as const, period: 'date' as const, earliest_begin: '20150122', latest_end: '20240719' }
  const clampedEnd = resolveIndicatorRange(repoHist, '2024-01-01', '2025-01-01', cstEarlyMorning)
  assert.equal(clampedEnd.ok, true)
  if (clampedEnd.ok) {
    assert.equal(clampedEnd.end, '20240719')
  }
})

test('summaryChangeText 按单位格式化变化量并显示不计算原因', () => {
  assert.equal(summaryChangeText({ base: { period: '202505', value: -0.1 }, change: 0.2, change_unit: 'percentage_points', basis_points: 20 }), '+0.2 百分点（+20bp）')
  assert.equal(summaryChangeText({ base: { period: '202505', value: 100 }, change: -7, change_unit: 'jobs_thousand', percent: -6.5, derived_from_preliminary: true }), '-7（-6.5%）（含初步值）')
  assert.equal(summaryChangeText({ base: { period: '202505', value: 49 }, change: 1.1, change_unit: 'index_points' }), '+1.1 点')
  assert.equal(summaryChangeText({ base: { period: '202505', value: 10 }, change: 0, change_unit: 'basis_points' }), '0bp')
  assert.equal(summaryChangeText({ base: { period: '202505', value: 10 }, change: null, reason: 'cumulative_basis', reason_text: '年初（财年）累计口径，不同所属期的累计值不相减' }), '不计算：年初（财年）累计口径，不同所属期的累计值不相减')
  assert.equal(summaryChangeText(undefined), '—')
})

test('summaryValueText 缺失不显示为 0，初步值加标记', () => {
  assert.equal(summaryValueText(null), '—')
  assert.equal(summaryValueText({ period: '202501', value: null }), '—')
  assert.equal(summaryValueText({ period: '202501', value: 0 }), '0')
  assert.equal(summaryValueText({ period: '202501', value: 1.5, preliminary: true }), '1.5（初）')
})

test('comparisonSpreadText shows backend spread only for comparable pairs', () => {
  const spread = { period: '202511', cn_minus_us: -2, unit: 'percentage_points', basis_points: -200, higher: 'us' as const }
  assert.equal(comparisonSpreadText({ comparable: true, spread }), '-2 百分点（-200bp）（202511，美国较高）')
  assert.equal(comparisonSpreadText({ comparable: true, spread: { ...spread, cn_minus_us: 2.2098, basis_points: 220.9801, higher: 'cn' } }), '+2.21 百分点（+221bp）（202511，中国较高）')
  assert.equal(comparisonSpreadText({ comparable: true, spread: { ...spread, cn_minus_us: 0, basis_points: 0, higher: 'equal', derived_from_preliminary: true } }), '0 百分点（0bp）（202511，基本持平）（含初步值）')
  assert.equal(comparisonSpreadText({ comparable: true, spread: { ...spread, cn_minus_us: -0.0003, basis_points: -0.03, higher: 'equal' } }), '0 百分点（0bp）（202511，基本持平）')
  assert.equal(comparisonSpreadText({ comparable: true, spread: { ...spread, cn_minus_us: -0.005, basis_points: -0.5, higher: 'us' } }), '-0.01 百分点（-0.5bp）（202511，美国较高）')
  // 即使响应里意外带了差值，不可比配对也不展示差值和高低。
  assert.equal(comparisonSpreadText({ comparable: false, spread, spread_reason: 'not_comparable', spread_reason_text: '口径不同' }), '不计算：口径不同')
  assert.equal(comparisonSpreadText({ comparable: true, spread: null, spread_reason: 'period_mismatch' }), '不计算：period_mismatch')
})

test('crossAssetSessionText 说明相对锚市场的生效时点，未参与对齐时给原因', () => {
  assert.equal(crossAssetSessionText({ aligned: true, session: 'after_close', effective_date: '2026-02-24' }), '收盘后，2026-02-24 生效')
  assert.equal(crossAssetSessionText({ aligned: true, session: 'pre_open', effective_date: '2026-03-11' }), '盘前，2026-03-11 生效')
  assert.equal(crossAssetSessionText({ aligned: false, excluded_reason: '公布日未知，不参与对齐：BLS API 无发布日期' }), '未参与对齐：公布日未知，不参与对齐：BLS API 无发布日期')
})

test('crossAssetCellText 注明非当日的实际所属日，缺失不显示为 0', () => {
  assert.equal(crossAssetCellText({ asset_id: 'fx:USD/CNY', value: 7.11234567, date: '2026-03-10', lag_days: 1 }, '2026-03-11'), '7.1123（2026-03-10）')
  assert.equal(crossAssetCellText({ asset_id: 'stock:SH600519', value: 1500, date: '2026-03-11' }, '2026-03-11'), '1500')
  assert.equal(crossAssetCellText({ asset_id: 'stock:SH600519', value: null }, '2026-03-11'), '—')
  assert.equal(crossAssetCellText({ asset_id: 'bond:10y', value: 0, date: '2026-03-11' }, '2026-03-11'), '0')
})

test('crossAssetMacroText 显示所属期和初步值标记', () => {
  assert.equal(crossAssetMacroText({ macro_id: 'us/effr', value: 3.63, period: '20260310' }), '3.63（2026-03-10）')
  assert.equal(crossAssetMacroText({ macro_id: 'cn/money', value: 9, period: '202601', preliminary: true }), '9（2026-01，初）')
  assert.equal(crossAssetMacroText({ macro_id: 'us/cpi', value: null }), '—')
})

test('splitSpecs 按逗号、空格和换行拆分', () => {
  assert.deepEqual(splitSpecs(' stock:600519, fx:USD/CNY\ngold:Au99.99，bond:10y  '), ['stock:600519', 'fx:USD/CNY', 'gold:Au99.99', 'bond:10y'])
  assert.deepEqual(splitSpecs('  '), [])
})
