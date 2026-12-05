import type { CrossAssetCell, CrossAssetMacroCell, CrossAssetRelease, MacroComparison, MacroIndicator, MacroObservation, MacroSeries, MacroSummaryChange, MacroSummaryPoint } from './types'

const missingLabels: Record<string, string> = {
  source_value_missing: '官方未公布', current_value_missing: '当期值缺失', source_series_unavailable: '当期目录没有此序列', report_not_found: '未检索到报告',
  not_published: '未公布', not_surveyed: '未调查', january_exempt: '1月免报', publication_paused: '暂停发布', definition_suspended: '列报暂停',
  baseline_missing: '计算基期缺失', previous_observation_missing: '前值缺失', window_incomplete: '累计窗口不完整', methodology_break: '口径切换，不计算',
  nonpositive_baseline: '基期非正，不计算', zero_baseline: '基期为零，不计算', calculation_unavailable: '无法计算', official_not_computable: '官方不可计算',
  level_ratio_not_break_adjusted: '未调整断点，不计算', level_ratio_not_comparable_scope: '范围不可比，不计算', not_applicable: '不适用',
}

const seasonalLabels: Record<string, string> = {
  'seasonally-adjusted': '季调',
  'not-seasonally-adjusted': '未季调',
  not_applicable: '不适用',
}

const periodBasisLabels: Record<string, string> = {
  month: '单月',
  'month-end': '月末存量',
  'monthly-average': '月均',
  pro_rata_average_of_weekly_levels: '周均折算月均',
  'year-to-date': '年初累计',
  'month-to-date': '当月累计',
  'fiscal-year-to-date': '财年累计',
  quarter: '单季',
  calendar_quarter: '自然季度',
  survey_quarter: '调查季度',
  'week-ending-saturday': '周度（截至周六）',
  'valuation-date': '估值日',
  'record-date': '记录日',
  'overnight-transaction-date': '隔夜交易日',
  'effective-date': '生效日',
  'publication-date': '公布日',
  'issue-date': '发行日',
  'auction-date': '拍卖日',
}

const periodFormats = {
  month: { pattern: /^\d{4}(0[1-9]|1[0-2])$/, message: '月份格式为 2026-01' },
  quarter: { pattern: /^\d{4}Q[1-4]$/, message: '季度格式为 2026Q1' },
  date: { pattern: /^\d{8}$/, message: '日期格式为 2026-01-31' },
} as const

// preliminaryLabel 返回可用观测的初步估计标记：官方水平用“初步估计”，由初值计算得出的衍生值用“含初步估计”。
export function preliminaryLabel(item: MacroObservation): string {
  if (item.value === null) return ''
  if (item.preliminary) return '初步估计'
  if (item.derived_from_preliminary) return '含初步估计'
  return ''
}

export function observationStatus(item: MacroObservation): string {
  if (item.value !== null) return preliminaryLabel(item)
  return (item.missing_reason && missingLabels[item.missing_reason]) || item.missing_reason || '缺失'
}

export function observationNoteText(item: Pick<MacroObservation, 'note' | 'break_note'>): string {
  const parts: string[] = []
  if (item.break_note?.trim()) parts.push(`【口径提示】${item.break_note.trim()}`)
  if (item.note?.trim() && item.note.trim() !== item.break_note?.trim()) parts.push(item.note.trim())
  return parts.join('；')
}

// seriesAttribution 组合序列的真实发布/编制机构与分发渠道，供剥离 original 后的详情面板展示。
export function seriesAttribution(series: Pick<MacroSeries, 'publisher' | 'distributor'>): string {
  const publisher = series.publisher?.trim() ?? ''
  const distributor = series.distributor?.trim() ?? ''
  if (!publisher) return distributor ? `分发渠道：${distributor}` : ''
  if (distributor && distributor !== publisher) return `${publisher} · 分发渠道：${distributor}`
  return publisher
}

// seriesPublisherShort 生成序列列表中的紧凑来源机构说明。
export function seriesPublisherShort(series: Pick<MacroSeries, 'publisher' | 'distributor'>): string {
  const publisher = series.publisher?.trim() ?? ''
  const distributor = series.distributor?.trim() ?? ''
  if (!publisher) return distributor || '—'
  if (distributor && distributor !== publisher) return `${publisher}（${distributor}）`
  return publisher
}

// isRestrictedCopyright 识别带专有版权或明确限制商业再分发/衍生用途的序列声明（如 NAR 成屋销售、中债曲线、NY Fed、LPR 等），
// 与常规政府公开统计的引用提示（如 Public Domain: Citation Requested）区分，便于显著提示。
export function isRestrictedCopyright(copyright?: string): boolean {
  if (!copyright) return false
  return /Copyrighted:\s*Citation Required|^Copyright\b|©|版权归|未经(?:书面)?授权/i.test(copyright.trim())
}

export function seasonalAdjustmentLabel(value?: string): string {
  if (!value) return '—'
  return seasonalLabels[value] ?? value
}

export function priceBasisLabel(value?: string, referenceYear?: number, indexBase?: string): string {
  if (!value) return '—'
  switch (value) {
    case 'nominal':
    case 'current_dollars':
    case 'current-dollars':
    case 'current-prices':
      return '现价/名义'
    case 'real-chained':
      return referenceYear ? `链式实际（${referenceYear}年基准）` : '链式实际'
    case 'real':
      return '实际（扣除价格因素）'
    case 'constant-prices':
      return '不变价（分段基期）'
    case 'price-index':
      return indexBase ? `价格指数（${indexBase}）` : '价格指数'
    case 'volume-index':
      return indexBase ? `物量指数（${indexBase}）` : '物量指数'
    case 'par-value':
      return '面值'
    case 'not_applicable':
      return '不适用'
    default:
      return value
  }
}

export function periodBasisLabel(value?: string): string {
  if (!value) return '—'
  return periodBasisLabels[value] ?? value
}

export function annualizedLabel(annualized?: boolean): string {
  if (annualized === undefined) return '—'
  return annualized ? '折年' : '未折年'
}

// seriesBasisSummary 生成序列列表“口径”列的紧凑标签，同时展示官方/计算、期间口径、季调、价格基准与折年口径。
export function seriesBasisSummary(
  series: Pick<MacroSeries, 'value_origin' | 'period_basis' | 'seasonal_adjustment' | 'price_basis' | 'annualized' | 'reference_year' | 'index_base' | 'frequency'>,
): string {
  const parts = [series.value_origin === 'official' ? '官方' : '计算']
  if (series.period_basis) parts.push(periodBasisLabel(series.period_basis))
  if (series.seasonal_adjustment && series.seasonal_adjustment !== 'not_applicable') {
    parts.push(seasonalAdjustmentLabel(series.seasonal_adjustment))
  }
  if (series.price_basis && series.price_basis !== 'not_applicable') {
    parts.push(priceBasisLabel(series.price_basis, series.reference_year, series.index_base))
  }
  if (series.annualized) {
    parts.push('折年')
  } else if (series.annualized === false && series.frequency !== 'daily' && series.frequency !== 'event') {
    parts.push('未折年')
  }
  return parts.join(' · ')
}

// seriesBasisDetail 生成详情面板完整口径说明。
export function seriesBasisDetail(
  series: Pick<MacroSeries, 'value_origin' | 'period_basis' | 'seasonal_adjustment' | 'price_basis' | 'annualized' | 'reference_year' | 'index_base'>,
): string {
  return [
    `数据性质：${series.value_origin === 'official' ? '官方值' : '计算值'}`,
    `期间口径：${periodBasisLabel(series.period_basis)}`,
    `季调口径：${seasonalAdjustmentLabel(series.seasonal_adjustment)}`,
    `价格基准：${priceBasisLabel(series.price_basis, series.reference_year, series.index_base)}`,
    `折年方式：${annualizedLabel(series.annualized)}`,
  ].join(' · ')
}

export function formatMacroPeriod(value?: string): string {
  if (!value) return ''
  if (/^\d{6}$/.test(value)) return `${value.slice(0, 4)}-${value.slice(4)}`
  if (/^\d{8}$/.test(value)) return `${value.slice(0, 4)}-${value.slice(4, 6)}-${value.slice(6)}`
  return value
}

export function staleNotice(series: Pick<MacroSeries, 'stale' | 'expected_latest_period'>): string {
  if (!series.stale) return ''
  if (series.expected_latest_period) {
    return `数据可能滞后：最新可用观测早于常规发布滞后窗口预期（预期至少已更新至 ${formatMacroPeriod(series.expected_latest_period)}），可能上游尚未发布、发布延迟或本地缓存待刷新。`
  }
  return '数据可能滞后：最新可用观测早于常规发布滞后窗口预期，可能上游尚未发布、发布延迟或本地缓存待刷新。'
}

export function hasNonComparableBreak(series: Pick<MacroSeries, 'breaks'>): boolean {
  return Boolean(series.breaks?.some(item => !item.comparable))
}

export function toInputPeriod(period: MacroIndicator['period'], value: string): string {
  if (period === 'month' && value.length === 6) return `${value.slice(0, 4)}-${value.slice(4)}`
  if (period === 'date' && value.length === 8) return `${value.slice(0, 4)}-${value.slice(4, 6)}-${value.slice(6)}`
  return value
}

export function toQueryPeriod(value: string): string {
  return value.trim().replace(/-/g, '').toUpperCase()
}

function parseYMDToUTC(ymd: string): number {
  return Date.UTC(+ymd.slice(0, 4), +ymd.slice(4, 6) - 1, +ymd.slice(6, 8))
}

function validCalendarYMD(ymd: string): boolean {
  if (!/^\d{8}$/.test(ymd)) return false
  const date = new Date(parseYMDToUTC(ymd))
  return date.toISOString().slice(0, 10).replace(/-/g, '') === ymd
}

// regionTodayUTC 按指标地区返回当日零点 UTC 毫秒（中国指标使用北京时间 UTC+8，美国指标使用 UTC），
// 确保北京时间 00:00–08:00 期间桌面端推算的起止日期与后端校验时钟一致。
function regionTodayUTC(region: MacroIndicator['region'], nowMs: number): number {
  const shifted = region === 'cn' ? new Date(nowMs + 8 * 3600_000) : new Date(nowMs)
  return Date.UTC(shifted.getUTCFullYear(), shifted.getUTCMonth(), shifted.getUTCDate())
}

export function currentIndicatorPeriod(indicator: Pick<MacroIndicator, 'region' | 'period'>, nowMs = Date.now()): string {
  const today = new Date(regionTodayUTC(indicator.region, nowMs))
  const iso = today.toISOString().slice(0, 10)
  if (indicator.period === 'date') return iso.replace(/-/g, '')
  if (indicator.period === 'month') return iso.slice(0, 7).replace('-', '')
  return `${iso.slice(0, 4)}Q${Math.floor(today.getUTCMonth() / 3) + 1}`
}

function periodBeforeUTC(period: MacroIndicator['period'], days: number, anchorMs: number): string {
  const date = new Date(anchorMs - days * 86_400_000)
  const iso = date.toISOString().slice(0, 10)
  if (period === 'date') return iso.replace(/-/g, '')
  if (period === 'month') return iso.slice(0, 7).replace('-', '')
  return `${iso.slice(0, 4)}Q${Math.floor(date.getUTCMonth() / 3) + 1}`
}

export interface QuickRangeResult {
  begin: string
  end: string
  notice: string
}

// computeQuickRange 计算快捷区间，自动按 latest_end、max_days（如中债 <1 年限制）和 earliest_begin 截断，彻底消除越界 502。
export function computeQuickRange(
  indicator: Pick<MacroIndicator, 'region' | 'period' | 'earliest_begin' | 'latest_end' | 'max_days'>,
  days: number,
  nowMs = Date.now(),
): QuickRangeResult {
  const notices: string[] = []
  let effectiveDays = days
  if (indicator.max_days && effectiveDays > indicator.max_days) {
    effectiveDays = indicator.max_days
    notices.push(`该指标单次查询跨度上限为 ${indicator.max_days} 天，已自动调整区间`)
  }
  const anchorMs = indicator.latest_end
    ? parseYMDToUTC(indicator.latest_end)
    : regionTodayUTC(indicator.region, nowMs)
  let begin = periodBeforeUTC(indicator.period, effectiveDays, anchorMs)
  const end = indicator.latest_end ?? (indicator.max_days ? currentIndicatorPeriod(indicator, nowMs) : '')
  if (indicator.earliest_begin && begin < indicator.earliest_begin) {
    begin = indicator.earliest_begin
    notices.push(`已按该指标最早可用期 ${formatMacroPeriod(indicator.earliest_begin)} 自动截断起点`)
  }
  return { begin, end, notice: notices.join('；') }
}

export type RangeResolution =
  | { ok: true; begin: string; end: string; notice: string }
  | { ok: false; error: string }

// resolveIndicatorRange 在提交表单或切换分项时校验并截断所属期，避免越界请求落到后端变成 502。
export function resolveIndicatorRange(
  indicator: Pick<MacroIndicator, 'region' | 'period' | 'earliest_begin' | 'latest_end' | 'max_days'>,
  rawBegin: string,
  rawEnd: string,
  nowMs = Date.now(),
): RangeResolution {
  let begin = toQueryPeriod(rawBegin)
  let end = toQueryPeriod(rawEnd)
  const format = periodFormats[indicator.period]
  if ((begin && !format.pattern.test(begin)) || (end && !format.pattern.test(end))) {
    return { ok: false, error: format.message }
  }
  if (indicator.period === 'date' && ((begin && !validCalendarYMD(begin)) || (end && !validCalendarYMD(end)))) {
    return { ok: false, error: format.message }
  }
  if (begin && end && begin > end) {
    return { ok: false, error: '开始不能晚于结束' }
  }
  if (end && indicator.earliest_begin && end < indicator.earliest_begin) {
    return { ok: false, error: `该指标最早可用期为 ${formatMacroPeriod(indicator.earliest_begin)}，结束时间不能更早` }
  }
  const notices: string[] = []
  if (indicator.latest_end) {
    if (begin && begin > indicator.latest_end) {
      return { ok: false, error: `该历史指标截至 ${formatMacroPeriod(indicator.latest_end)}，开始时间不能更晚` }
    }
    if (end && end > indicator.latest_end) {
      end = indicator.latest_end
      notices.push(`该历史指标已于 ${formatMacroPeriod(indicator.latest_end)} 封存，已自动截断结束时间`)
    }
  } else if (end) {
    const maxCurrent = currentIndicatorPeriod(indicator, nowMs)
    if (end > maxCurrent) {
      return { ok: false, error: `结束时间不能晚于当前所属期 ${formatMacroPeriod(maxCurrent)}` }
    }
  }
  if (begin && indicator.earliest_begin && begin < indicator.earliest_begin) {
    begin = indicator.earliest_begin
    notices.push(`已按该指标最早可用期 ${formatMacroPeriod(indicator.earliest_begin)} 自动截断起点`)
  }
  if (indicator.max_days && indicator.period === 'date' && begin) {
    const effectiveEnd = end || indicator.latest_end || currentIndicatorPeriod(indicator, nowMs)
    const spanDays = Math.round((parseYMDToUTC(effectiveEnd) - parseYMDToUTC(begin)) / 86_400_000)
    if (spanDays > indicator.max_days) {
      return { ok: false, error: `单次查询跨度不能超过 ${indicator.max_days} 天（当前跨度 ${spanDays} 天），请缩小起止日期` }
    }
    if (!end) {
      end = effectiveEnd
    }
  }
  return { ok: true, begin, end, notice: notices.join('；') }
}

const signed = (value: number) => `${value > 0 ? '+' : ''}${value.toLocaleString('zh-CN', { maximumFractionDigits: 4 })}`

// summaryValueText 显示摘要引用的一期数值，缺失时不显示为 0。
export function summaryValueText(point?: MacroSummaryPoint | null): string {
  if (!point || point.value === null) return '—'
  const text = point.value.toLocaleString('zh-CN', { maximumFractionDigits: 6 })
  return point.preliminary || point.derived_from_preliminary ? `${text}（初）` : text
}

// summaryChangeText 显示后端计算的变化量：利率与百分比类为百分点和基点，水平值附涨跌幅，指数为点数；不计算时显示原因。
export function summaryChangeText(change?: MacroSummaryChange | null): string {
  if (!change) return '—'
  if (change.change === null) return `不计算：${change.reason_text || change.reason || '原因未知'}`
  let text = signed(change.change)
  switch (change.change_unit) {
    case 'percentage_points':
      text += ' 百分点'
      if (change.basis_points !== undefined) text += `（${signed(change.basis_points)}bp）`
      break
    case 'basis_points':
      text += 'bp'
      break
    case 'index_points':
      text += ' 点'
      break
    default:
      if (change.percent !== undefined) text += `（${signed(change.percent)}%）`
  }
  if (change.derived_from_preliminary) text += '（含初步值）'
  return text
}

const higherLabels: Record<string, string> = { cn: '中国较高', us: '美国较高', equal: '基本持平' }

// comparisonSpreadText 显示后端计算的中美差值（中国减美国）；不可比或不计算时只显示原因，前端不自行相减或排序。
export function comparisonSpreadText(item: Pick<MacroComparison, 'comparable' | 'spread' | 'spread_reason' | 'spread_reason_text'>): string {
  if (!item.comparable || !item.spread) return `不计算：${item.spread_reason_text || item.spread_reason || '原因未知'}`
  const s = item.spread
  // 差值 2 位小数、bp 1 位，避免两侧精度不同时出现虚假精度。
  // 按绝对值四舍五入（与 Go math.Round 一致，-0.005 → -0.01），|| 0 归一化 -0。
  const fixed = (value: number, digits: number) => signed(Math.sign(value) * Math.round(Math.abs(value) * 10 ** digits) / 10 ** digits || 0)
  let text = fixed(s.cn_minus_us, 2)
  if (s.unit === 'percentage_points') {
    text += ' 百分点'
    if (s.basis_points !== undefined) text += `（${fixed(s.basis_points, 1)}bp）`
  } else {
    text += ` ${s.unit}`
  }
  text += `（${s.period}，${higherLabels[s.higher] ?? s.higher}）`
  if (s.derived_from_preliminary) text += '（含初步值）'
  return text
}

const sessionLabels: Record<string, string> = { pre_open: '盘前', intraday: '盘中', after_close: '收盘后', non_trading_day: '非交易日' }

// crossAssetSessionText 说明一期宏观公布相对锚市场的时点；未参与对齐时显示原因。
export function crossAssetSessionText(release: Pick<CrossAssetRelease, 'aligned' | 'session' | 'effective_date' | 'excluded_reason'>): string {
  if (!release.aligned) return `未参与对齐：${release.excluded_reason || '公布日未知'}`
  return `${sessionLabels[release.session ?? ''] ?? release.session ?? '—'}，${release.effective_date ?? '—'} 生效`
}

// crossAssetCellText 显示资产单元格；值不属于当行日期时注明实际所属日，缺失显示「—」而不是 0。
export function crossAssetCellText(cell: CrossAssetCell, rowDate: string): string {
  if (cell.value === null || cell.value === undefined) return '—'
  const text = String(Math.round(cell.value * 1e4) / 1e4)
  return cell.date && cell.date !== rowDate ? `${text}（${cell.date}）` : text
}

// crossAssetMacroText 显示宏观单元格：数值和所属期，初步值加标记。
export function crossAssetMacroText(cell: CrossAssetMacroCell): string {
  if (cell.value === null || cell.value === undefined) return '—'
  return `${Math.round(cell.value * 1e4) / 1e4}（${cell.period ? formatMacroPeriod(cell.period) : '—'}${cell.preliminary ? '，初' : ''}）`
}

// splitSpecs 把输入框里以逗号、空格或换行分隔的资产／宏观写法拆成数组，去掉空项。
export function splitSpecs(text: string): string[] {
  return text.split(/[\s,，]+/).map(item => item.trim()).filter(Boolean)
}
