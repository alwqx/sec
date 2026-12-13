import type { ChecklistViewItem, WatchlistEntry } from './types'

export interface WatchTagSummary {
  tag: string
  count: number
}

export interface ChecklistCategoryGroup {
  key: string
  name: string
  items: ChecklistViewItem[]
}

const DEFAULT_CHECKLIST_TOTAL = 12

// collectWatchTags 汇总自选证券的能力圈标签（英文大小写不敏感合并，保留首次出现的写法）。
export function collectWatchTags(items: WatchlistEntry[]): WatchTagSummary[] {
  const buckets = new Map<string, WatchTagSummary>()
  for (const item of items) {
    for (const raw of item.tags ?? []) {
      const tag = raw.trim()
      if (!tag) continue
      const fold = tag.toLowerCase()
      const existing = buckets.get(fold)
      if (existing) existing.count += 1
      else buckets.set(fold, { tag, count: 1 })
    }
  }
  return [...buckets.values()].sort((a, b) => b.count !== a.count ? b.count - a.count : a.tag.localeCompare(b.tag, 'zh-CN'))
}

// filterWatchlistByTag 按标签筛选自选证券；tag 为空时返回全部。
export function filterWatchlistByTag(items: WatchlistEntry[], tag: string): WatchlistEntry[] {
  const target = tag.trim().toLowerCase()
  if (!target) return items
  return items.filter(item => (item.tags ?? []).some(t => t.trim().toLowerCase() === target))
}

// parseNewTags 将用户输入的单个或逗号分隔标签拆分为去重后的新增标签列表。
export function parseNewTags(existing: string[], raw: string): string[] {
  const seen = new Set(existing.map(t => t.trim().toLowerCase()))
  const added: string[] = []
  for (const part of raw.split(/[,，]/)) {
    const clean = part.trim()
    if (!clean) continue
    const fold = clean.toLowerCase()
    if (seen.has(fold)) continue
    seen.add(fold)
    added.push(clean)
  }
  return added
}

// groupChecklistByCategory 按内置模板分类顺序（企业 / 管理 / 财务 / 市场）分组。
export function groupChecklistByCategory(items: ChecklistViewItem[]): ChecklistCategoryGroup[] {
  const groups: ChecklistCategoryGroup[] = []
  const byKey = new Map<string, ChecklistCategoryGroup>()
  for (const item of items) {
    let group = byKey.get(item.category)
    if (!group) {
      group = { key: item.category, name: item.category_name, items: [] }
      byKey.set(item.category, group)
      groups.push(group)
    }
    group.items.push(item)
  }
  return groups
}

// checklistProgressText 返回自选行上的检查清单勾选进度摘要，如 "4/12"。
export function checklistProgressText(item: WatchlistEntry): string {
  const checked = item.checklist_checked ?? (item.checklist?.filter(c => c.checked).length ?? 0)
  const total = item.checklist_total || DEFAULT_CHECKLIST_TOTAL
  if (checked > 0 || (item.checklist && item.checklist.length > 0)) {
    return `${checked}/${total}`
  }
  return ''
}

// checklistStatus 返回自选行检查清单的状态点类别与进度文本。
export function checklistStatus(item: WatchlistEntry): { progress: string; state: 'empty' | 'partial' | 'complete' } {
  const progress = checklistProgressText(item)
  if (!progress) return { progress: '', state: 'empty' }
  const checked = item.checklist_checked ?? (item.checklist?.filter(c => c.checked).length ?? 0)
  const total = item.checklist_total || DEFAULT_CHECKLIST_TOTAL
  return { progress, state: checked >= total ? 'complete' : 'partial' }
}

// thesisPreview 提取投资逻辑或备注的单行摘要，供自选表格预览。
export function thesisPreview(item: WatchlistEntry, maxChars = 34): string {
  const raw = (item.thesis || item.note || '').replace(/\s+/g, ' ').trim()
  if (!raw) return ''
  const chars = [...raw]
  if (chars.length <= maxChars) return raw
  return chars.slice(0, maxChars).join('') + '…'
}

export interface TextDraft { thesis: string; note: string }
const TEXT_FIELDS = ['thesis', 'note'] as const

// syncTextDraft 在服务端文本更新时同步草稿：按字段判断，草稿与上次同步的值相同（未改动）才采用新值，改动过的字段保留用户输入。
export function syncTextDraft(draft: TextDraft, synced: TextDraft, incoming: TextDraft): TextDraft {
  const next = { ...draft }
  for (const field of TEXT_FIELDS) if (draft[field] === synced[field]) next[field] = incoming[field]
  return next
}

// textDraftPatch 只返回相对上次同步值改动过的字段，避免用旧值覆盖 CLI 等其他端对未改字段的修改。
export function textDraftPatch(draft: TextDraft, synced: TextDraft): Partial<TextDraft> {
  const patch: Partial<TextDraft> = {}
  for (const field of TEXT_FIELDS) if (draft[field] !== synced[field]) patch[field] = draft[field].trim()
  return patch
}

// MAX_SHARES 与后端 watchlist.MaxShares 一致，防止把金额误填成股数。
export const MAX_SHARES = 1e12

export type SharesInput = { ok: true; patch: { shares: number } | { clear_shares: true } } | { ok: false; error: string }

// parseSharesInput 解析持仓股数输入：留空表示清空（回到只观察），允许千分位逗号和小数（美股零股）。
export function parseSharesInput(raw: string): SharesInput {
  const clean = raw.replace(/[,，\s]/g, '')
  if (!clean) return { ok: true, patch: { clear_shares: true } }
  if (!/^\d+(\.\d+)?$/.test(clean)) return { ok: false, error: '持仓股数须为正数' }
  const shares = Number(clean)
  if (!Number.isFinite(shares) || shares <= 0) return { ok: false, error: '持仓股数须为正数' }
  if (shares > MAX_SHARES) return { ok: false, error: '持仓股数不能超过 1 万亿股' }
  return { ok: true, patch: { shares } }
}

// formatShares 显示持仓股数，保留至多 4 位小数，加千分位。
export function formatShares(shares: number | undefined): string {
  if (shares === undefined || shares === null) return ''
  return shares.toLocaleString('zh-CN', { maximumFractionDigits: 4 })
}

// positionsKey 是持仓股数的指纹：任何一只的股数变化（含 CLI 修改后刷新）都会改变它，用于重新计算看透盈余；没有持仓时为空串。
export function positionsKey(items: WatchlistEntry[]): string {
  return items.filter(item => item.shares !== undefined && item.shares !== null)
    .map(item => `${item.ex_code}:${item.shares}`).sort().join(',')
}

// currencyUnit 是看透盈余金额的币种单位。
export function currencyUnit(currency: string): string {
  return ({ CNY: '元', USD: '美元', HKD: '港元' } as Record<string, string>)[currency] ?? currency
}

// currencyName 返回看透盈余币种桶的中文名称。
export function currencyName(currency: string): string {
  return ({ CNY: '人民币', USD: '美元', HKD: '港元' } as Record<string, string>)[currency] ?? currency
}
