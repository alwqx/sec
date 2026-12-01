import type { MacroObservation } from './types'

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
