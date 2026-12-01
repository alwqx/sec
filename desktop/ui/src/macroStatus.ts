import type { MacroObservation, MacroSeries } from './types'

const missingLabels: Record<string, string> = {
  source_value_missing: '官方未公布', current_value_missing: '当期值缺失', source_series_unavailable: '当期目录没有此序列', report_not_found: '未检索到报告',
  not_published: '未公布', not_surveyed: '未调查', january_exempt: '1月免报', publication_paused: '暂停发布', definition_suspended: '列报暂停',
  baseline_missing: '计算基期缺失', previous_observation_missing: '前值缺失', window_incomplete: '累计窗口不完整', methodology_break: '口径切换，不计算',
  nonpositive_baseline: '基期非正，不计算', zero_baseline: '基期为零，不计算', calculation_unavailable: '无法计算', official_not_computable: '官方不可计算',
  level_ratio_not_break_adjusted: '未调整断点，不计算', level_ratio_not_comparable_scope: '范围不可比，不计算', not_applicable: '不适用',
}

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
