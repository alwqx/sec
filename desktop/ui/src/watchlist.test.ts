import assert from 'node:assert/strict'
import test from 'node:test'
import type { ChecklistViewItem, WatchlistEntry } from './types'
import { checklistProgressText, checklistStatus, collectWatchTags, currencyName, currencyUnit, filterWatchlistByTag, formatShares, groupChecklistByCategory, parseNewTags, parseSharesInput, positionsKey, syncTextDraft, textDraftPatch, thesisPreview } from './watchlist.ts'

const sampleWatchlist: WatchlistEntry[] = [
  {
    code: '600519', ex_code: 'SH600519', name: '贵州茅台', exchange: 'sse', security_type: 'stock',
    tags: ['能力圈内', '消费'], thesis: '高端白酒品牌与渠道壁垒深厚，长期现金流充沛且资本开支极低',
    checklist_checked: 5, checklist_total: 12,
  },
  {
    code: 'AAPL', ex_code: '$AAPL', name: '苹果', exchange: 'nasdaq', security_type: 'stock',
    tags: ['US-Tech', '能力圈内'], note: '跟踪服务收入占比与回购估值分位',
  },
  {
    code: '00700', ex_code: 'HK00700', name: '腾讯控股', exchange: 'hkex', security_type: 'stock',
    tags: ['us-tech'],
  },
]

test('collectWatchTags 按大小写不敏感合并并按证券数降序排列', () => {
  const tags = collectWatchTags(sampleWatchlist)
  assert.deepEqual(tags, [
    { tag: '能力圈内', count: 2 },
    { tag: 'US-Tech', count: 2 },
    { tag: '消费', count: 1 },
  ])
})

test('filterWatchlistByTag 支持空筛选与大小写不敏感匹配', () => {
  assert.equal(filterWatchlistByTag(sampleWatchlist, '').length, 3)
  assert.deepEqual(filterWatchlistByTag(sampleWatchlist, 'us-tech').map(i => i.ex_code), ['$AAPL', 'HK00700'])
  assert.deepEqual(filterWatchlistByTag(sampleWatchlist, '消费').map(i => i.ex_code), ['SH600519'])
})

test('parseNewTags 支持中英文逗号拆分并过滤已有标签', () => {
  assert.deepEqual(parseNewTags(['能力圈内', 'US-Tech'], ' 消费，us-tech, 高ROE , , 消费 '), ['消费', '高ROE'])
})

test('groupChecklistByCategory 保留四类检查清单的顺序', () => {
  const items: ChecklistViewItem[] = [
    { index: 1, id: 'business_circle', category: 'business', category_name: '企业', question: 'Q1', source: 'S1', checked: true, reference: null },
    { index: 4, id: 'mgmt_allocation', category: 'management', category_name: '管理', question: 'Q4', source: 'S4', checked: false, reference: null },
    { index: 7, id: 'fin_roe', category: 'financial', category_name: '财务', question: 'Q7', source: 'S7', checked: true, reference: null },
    { index: 11, id: 'mkt_intrinsic_value', category: 'market', category_name: '市场', question: 'Q11', source: 'S11', checked: false, reference: null },
  ]
  const groups = groupChecklistByCategory(items)
  assert.deepEqual(groups.map(g => g.name), ['企业', '管理', '财务', '市场'])
  assert.equal(groups[0].items[0].checked, true)
})

test('checklistProgressText 与 thesisPreview 只展示已有记录', () => {
  assert.equal(checklistProgressText(sampleWatchlist[0]), '5/12')
  assert.equal(checklistProgressText(sampleWatchlist[2]), '')
  assert.equal(thesisPreview(sampleWatchlist[0], 10), '高端白酒品牌与渠道壁…')
  assert.equal(thesisPreview(sampleWatchlist[1], 40), '跟踪服务收入占比与回购估值分位')
  assert.equal(thesisPreview(sampleWatchlist[2]), '')
})

test('syncTextDraft 只让未改动的字段跟随服务端更新', () => {
  const synced = { thesis: '旧逻辑', note: '旧备注' }
  // 未改动：CLI 修改的投资逻辑同步到输入框。
  assert.deepEqual(syncTextDraft(synced, synced, { thesis: 'CLI 逻辑', note: '旧备注' }), { thesis: 'CLI 逻辑', note: '旧备注' })
  // 只改了备注：备注保留用户输入，投资逻辑仍跟随服务端。
  assert.deepEqual(syncTextDraft({ thesis: '旧逻辑', note: '我的备注' }, synced, { thesis: 'CLI 逻辑', note: '旧备注' }), { thesis: 'CLI 逻辑', note: '我的备注' })
})

test('textDraftPatch 只提交改动过的字段并去掉首尾空白', () => {
  const synced = { thesis: 'CLI 逻辑', note: '旧备注' }
  assert.deepEqual(textDraftPatch({ thesis: 'CLI 逻辑', note: ' 新备注 ' }, synced), { note: '新备注' })
  assert.deepEqual(textDraftPatch(synced, synced), {})
  assert.deepEqual(textDraftPatch({ thesis: '', note: '' }, synced), { thesis: '', note: '' })
})

test('parseSharesInput 解析持仓股数：留空清空、千分位、小数，拒绝非正数和超上限', () => {
  assert.deepEqual(parseSharesInput(''), { ok: true, patch: { clear_shares: true } })
  assert.deepEqual(parseSharesInput('  '), { ok: true, patch: { clear_shares: true } })
  assert.deepEqual(parseSharesInput('1,000'), { ok: true, patch: { shares: 1000 } })
  assert.deepEqual(parseSharesInput('50.5'), { ok: true, patch: { shares: 50.5 } })
  for (const bad of ['0', '-1', 'abc', '1e3', '1.2.3']) assert.equal(parseSharesInput(bad).ok, false, bad)
  assert.equal(parseSharesInput('2000000000000').ok, false)
})

test('positionsKey 只看填了股数的自选，股数变化时改变', () => {
  assert.equal(positionsKey(sampleWatchlist), '')
  const held = [{ ...sampleWatchlist[1], shares: 10 }, { ...sampleWatchlist[0], shares: 100 }, sampleWatchlist[2]]
  assert.equal(positionsKey(held), '$AAPL:10,SH600519:100')
  assert.notEqual(positionsKey([{ ...held[0], shares: 11 }, held[1]]), positionsKey(held))
  assert.equal(formatShares(1234.5), '1,234.5')
  assert.equal(formatShares(undefined), '')
  assert.equal(currencyUnit('HKD'), '港元')
  assert.equal(currencyName('CNY'), '人民币')
  assert.equal(currencyName('USD'), '美元')
  assert.equal(currencyName('HKD'), '港元')
  assert.deepEqual(checklistStatus(sampleWatchlist[0]), { progress: '5/12', state: 'partial' })
  assert.deepEqual(checklistStatus(sampleWatchlist[1]), { progress: '', state: 'empty' })
  assert.deepEqual(checklistStatus({ ...sampleWatchlist[0], checklist_checked: 12, checklist_total: 12 }), { progress: '12/12', state: 'complete' })
})
