// 工作台使用统计（设计见 docs/telemetry.md）：默认开启（Opt-out），统计生效时向同源 POST /api/v1/telemetry
// 发送页面浏览、首屏耗时和错误边界名称。只发送固定枚举，绝不发送证券代码、搜索词、错误信息或堆栈；
// 所有失败静默忽略，不影响界面。后端会再按白名单校验并补齐版本、系统与安装标识。

import type { Page } from './navigation'

export interface TelemetrySettings {
  enabled: boolean
  config_enabled: boolean
  // false 表示尚未生成 ~/.sec/telemetry/state.json，按默认开启处理（旧后端不返回该字段）。
  state_exists?: boolean
  disabled_by_env?: string
  disabled_reason?: string
  install_id: string
  queue_count: number
  state_error?: string
}

// 研究页个股栏目，与 App.tsx 的 Tab 保持一致。
export type ResearchTab = 'overview' | 'company' | 'financials' | 'dividends' | 'announcements' | 'technical' | 'valuation' | 'quality'

export type UIAction = 'export_csv' | 'export_json' | 'download_report' | 'run_backtest' | 'run_simulate' | 'ai_ask' | 'theme_change' | 'toggle_sidebar' | 'check_update' | 'install_update' | 'telemetry_toggle' | 'watch_add' | 'watch_remove' | 'download_chart' | 'share_chart'

// 错误边界名：app 为整个应用，page 为导航页，panel 为研究页栏目，component 为页面内的局部组件。
export type ErrorBoundaryName = 'app' | 'page' | 'panel' | 'component'

export interface TelemetryEvent {
  event: 'page_view' | 'ui_action' | 'ui_error'
  props: Record<string, string | number | boolean>
}

// 前端导航页 id 与埋点页面枚举的对应关系。
const pageNames: Record<Page, string> = {
  watch: 'watchlist',
  research: 'research',
  simulate: 'simulate',
  ask: 'ai',
  ipo: 'ipo',
  announcements: 'announcements',
  macro: 'macro',
  fx: 'fx',
  metal: 'metal',
  commodity: 'commodity',
  settings: 'settings',
}

export function telemetryPage(page: Page): string {
  return pageNames[page]
}

// pageViewEvent 生成页面浏览事件；renderMs 只在首次浏览时携带（首次可交互耗时）。
export function pageViewEvent(page: Page, tab?: ResearchTab, renderMs?: number): TelemetryEvent {
  const props: TelemetryEvent['props'] = { page: telemetryPage(page) }
  if (page === 'research' && tab) props.tab = tab
  if (renderMs !== undefined && Number.isFinite(renderMs) && renderMs >= 0) props.render_ms = Math.round(renderMs)
  return { event: 'page_view', props }
}

export function actionEvent(action: UIAction, page?: Page): TelemetryEvent {
  const props: TelemetryEvent['props'] = { action }
  if (page) props.page = telemetryPage(page)
  return { event: 'ui_action', props }
}

// errorEvent 只包含错误边界名，不含 message 与 stack。
export function errorEvent(boundary: ErrorBoundaryName): TelemetryEvent {
  return { event: 'ui_error', props: { boundary } }
}

type Send = (event: TelemetryEvent) => Promise<unknown>

// 开关状态读取前最多缓存的事件数。
const MAX_BUFFER = 20

// createTracker 管理开关状态：状态未知时缓存少量事件，开启后发出，关闭则丢弃。
export function createTracker(send: Send) {
  let enabled: boolean | null = null
  let buffer: TelemetryEvent[] = []
  let renderMs: number | undefined
  let firstView = true

  const emit = (event: TelemetryEvent) => {
    try {
      void send(event).catch(() => {})
    } catch {
      // 静默失败
    }
  }

  const track = (event: TelemetryEvent) => {
    if (enabled === false) return
    if (enabled === null) {
      if (buffer.length < MAX_BUFFER) buffer.push(event)
      return
    }
    emit(event)
  }

  return {
    setEnabled(value: boolean) {
      enabled = value
      const pending = buffer
      buffer = []
      if (value) pending.forEach(emit)
    },
    enabled: () => enabled,
    // markReady 记录首次可交互耗时，随下一次（首个）页面浏览事件发送。
    markReady(ms: number) {
      if (renderMs === undefined) renderMs = ms
    },
    track,
    pageView(page: Page, tab?: ResearchTab) {
      const ms = firstView ? renderMs : undefined
      firstView = false
      track(pageViewEvent(page, tab, ms))
    },
  }
}

function postEvent(event: TelemetryEvent): Promise<unknown> {
  return fetch('/api/v1/telemetry', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(event),
    keepalive: true,
    credentials: 'same-origin',
  })
}

export const tracker = createTracker(postEvent)

// initTelemetry 读取开关状态；读取失败视为关闭。
export function initTelemetry(load: () => Promise<TelemetrySettings>) {
  load().then(s => tracker.setEnabled(s.enabled), () => tracker.setEnabled(false))
}

// 设置页「会收集 / 绝不收集」说明，与 docs/telemetry.md 保持一致。
export const telemetryCollected: readonly string[] = [
  '用到了哪些页面、研究栏目和命令（只记名称）',
  '页面首屏耗时、接口耗时与状态码大类（如 2xx、5xx）',
  '错误类别与出错的界面区域名称',
  '应用版本、操作系统、CPU 架构，以及可重置的随机安装标识',
]

export const telemetryNeverCollected: readonly string[] = [
  '证券与基金代码、搜索词、自选、持仓、笔记与标签',
  'AI 提问与回答、API Key、模型地址与配置名',
  'SEC 联系邮箱、本地路径、用户名、主机名与设备指纹',
  '错误信息原文与堆栈、IP 地址（接收端不保留）',
]

// telemetryToggleNote 是开关行的状态说明：环境变量覆盖优先，其次区分状态文件异常、默认开启、已开启与已手动关闭。
export function telemetryToggleNote(s: Pick<TelemetrySettings, 'config_enabled' | 'state_exists' | 'disabled_by_env' | 'state_error'>): string {
  const env = telemetryDisabledNote(s)
  if (env) return env
  if (s.state_error) return '状态文件异常，已按 Fail-Closed 规则关闭；可点击开启重新写入。'
  if (s.config_enabled && s.state_exists === false) return '默认开启，可随时关闭。'
  if (s.config_enabled) return '已开启，可随时关闭。'
  return '已关闭，可随时重新开启。'
}

// telemetryDisabledNote 说明环境变量强制关闭的原因；没有环境变量覆盖时返回空字符串。
export function telemetryDisabledNote(s: Pick<TelemetrySettings, 'disabled_by_env'>): string {
  if (!s.disabled_by_env) return ''
  return `已被环境变量 ${s.disabled_by_env} 关闭，开关不可用；移除该变量并重新启动应用后可在这里开启。`
}
