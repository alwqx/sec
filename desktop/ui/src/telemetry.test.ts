import assert from 'node:assert/strict'
import test from 'node:test'
import { allPages } from './navigation.ts'
import { actionEvent, createTracker, errorEvent, pageViewEvent, telemetryDisabledNote, telemetryPage, telemetryToggleNote, type TelemetryEvent } from './telemetry.ts'

// 与 telemetry/schema.go 的 allowedPages 保持一致。
const backendPages = ['watchlist', 'research', 'simulate', 'ai', 'ipo', 'announcements', 'macro', 'fx', 'metal', 'commodity', 'settings']

test('telemetryPage 把 11 个导航页映射到后端页面白名单', () => {
  const mapped = allPages.map(item => telemetryPage(item.id))
  assert.equal(allPages.length, 11)
  assert.deepEqual([...mapped].sort(), [...backendPages].sort())
})

test('pageViewEvent 只在研究页带栏目，首屏耗时取整且忽略非法值', () => {
  assert.deepEqual(pageViewEvent('research', 'company', 812.6), { event: 'page_view', props: { page: 'research', tab: 'company', render_ms: 813 } })
  assert.deepEqual(pageViewEvent('macro', 'company'), { event: 'page_view', props: { page: 'macro' } })
  assert.deepEqual(pageViewEvent('watch', undefined, -1), { event: 'page_view', props: { page: 'watchlist' } })
  assert.deepEqual(pageViewEvent('ask', undefined, Number.NaN), { event: 'page_view', props: { page: 'ai' } })
})

test('errorEvent 只包含边界名，不含错误信息和堆栈', () => {
  const ev = errorEvent('panel')
  assert.deepEqual(ev, { event: 'ui_error', props: { boundary: 'panel' } })
  assert.equal(JSON.stringify(ev).includes('message'), false)
  assert.equal(JSON.stringify(ev).includes('stack'), false)
  assert.deepEqual(actionEvent('export_csv', 'research'), { event: 'ui_action', props: { action: 'export_csv', page: 'research' } })
})

test('createTracker 读取开关前缓存，开启后发出，首个页面浏览带首屏耗时', () => {
  const sent: TelemetryEvent[] = []
  const t = createTracker(async ev => { sent.push(ev) })
  t.markReady(420)
  t.pageView('watch')
  t.pageView('research', 'overview')
  assert.equal(sent.length, 0, '开关未知时不发送')
  t.setEnabled(true)
  assert.deepEqual(sent, [
    { event: 'page_view', props: { page: 'watchlist', render_ms: 420 } },
    { event: 'page_view', props: { page: 'research', tab: 'overview' } },
  ])
  t.track(errorEvent('app'))
  assert.equal(sent.length, 3)
})

test('createTracker 关闭时丢弃缓存且不再发送', () => {
  const sent: TelemetryEvent[] = []
  const t = createTracker(async ev => { sent.push(ev) })
  t.pageView('fx')
  t.setEnabled(false)
  t.pageView('metal')
  t.track(errorEvent('page'))
  assert.equal(sent.length, 0)
})

test('createTracker 开关未知时最多缓存 20 条', () => {
  const sent: TelemetryEvent[] = []
  const t = createTracker(async ev => { sent.push(ev) })
  for (let i = 0; i < 30; i++) t.pageView('macro')
  t.setEnabled(true)
  assert.equal(sent.length, 20)
})

test('createTracker 发送失败静默，不抛出', async () => {
  const t = createTracker(() => Promise.reject(new Error('offline')))
  t.setEnabled(true)
  assert.doesNotThrow(() => t.pageView('settings'))
  const sync = createTracker(() => { throw new Error('boom') })
  sync.setEnabled(true)
  assert.doesNotThrow(() => sync.track(errorEvent('component')))
  await new Promise(resolve => setTimeout(resolve, 0))
})

test('telemetryDisabledNote 说明环境变量关闭原因', () => {
  assert.equal(telemetryDisabledNote({}), '')
  assert.match(telemetryDisabledNote({ disabled_by_env: 'DO_NOT_TRACK' }), /DO_NOT_TRACK/)
})

test('telemetryToggleNote 区分默认开启、已开启、已手动关闭、状态文件异常与环境变量关闭', () => {
  assert.match(telemetryToggleNote({ config_enabled: true, state_exists: false }), /默认开启/)
  assert.match(telemetryToggleNote({ config_enabled: true, state_exists: true }), /^已开启/)
  assert.match(telemetryToggleNote({ config_enabled: true }), /^已开启/, '旧后端不返回 state_exists')
  assert.match(telemetryToggleNote({ config_enabled: false, state_exists: true }), /已关闭/)
  assert.match(telemetryToggleNote({ config_enabled: false, state_exists: true, state_error: 'x' }), /Fail-Closed/)
  assert.match(telemetryToggleNote({ config_enabled: true, state_exists: false, disabled_by_env: 'CI' }), /CI/)
})
