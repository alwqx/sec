import type { BasicSecurity, WatchlistEntry, WatchlistPatch, ChecklistView, SecurityQuote, Company, Dividend, WorkspaceState, PageResult, IPOListing, Announcement, FinancialReport, MetalData, SECFilings, USCompanyData, HKCompanyData, FundOverview, USFinancialsData, CommodityQuote, CommodityHistory, HistoryQuote, BondData, CompanyMetrics, SavedDownload, AnnualReportsPage, ProspectusPage , MacroCatalog, MacroComparison, CrossAssetResult, MacroDataset , FxDataset, FxSpread , HistoryOverlay , StrategyResult, SimulateResponse, ValuationResult, LookThroughReport, FinancialCharts, USDividends, HKDividend, HKFinancialsData } from './types'

import { readAskStream, readExplanationStream } from './sse.ts'
import type { TelemetrySettings } from './telemetry.ts'

// APIError 保留请求失败时的 HTTP 状态码，便于界面区分资源不存在（404）和临时故障。
export class APIError extends Error {
  readonly status: number
  constructor(message: string, status: number) {
    super(message)
    this.name = 'APIError'
    this.status = status
  }
}

// errorStatus 取出请求错误里的 HTTP 状态码；网络失败等没有状态码的错误返回 null。
export function errorStatus(error: unknown): number | null {
  return error instanceof APIError ? error.status : null
}

// canRetryError 判断是否显示「重新加载」按钮：404 表示该证券没有对应数据，重试不会成功。
export function canRetryError(status: number | null | undefined): boolean {
  return status !== 404
}

async function request<T>(path: string, signal?: AbortSignal, options?: RequestInit): Promise<T> {
  const resp = await fetch(path, { ...options, signal })
  if (!resp.ok) {
    const body = await resp.json().catch(() => null)
    throw new APIError(body?.error ?? `请求失败 (${resp.status})`, resp.status)
  }
  return resp.json() as Promise<T>
}

export async function search(key: string, signal?: AbortSignal): Promise<BasicSecurity[]> {
  const data = await request<{ results: BasicSecurity[] }>(
    `/api/v1/search?key=${encodeURIComponent(key)}`, signal,
  )
  return data.results
}

export async function quote(code: string, signal?: AbortSignal): Promise<SecurityQuote> {
  return request<SecurityQuote>(`/api/v1/quote?code=${encodeURIComponent(code)}`, signal)
}

export function company(code: string, signal?: AbortSignal): Promise<Company> {
  return request(`/api/v1/company?code=${encodeURIComponent(code)}`, signal)
}

export async function dividends(code: string, signal?: AbortSignal): Promise<Dividend[]> {
  const data = await request<{ results: Dividend[] }>(
    `/api/v1/dividends?code=${encodeURIComponent(code)}`, signal,
  )
  return data.results
}

export function loadWorkspace(signal?: AbortSignal): Promise<WorkspaceState> {
  return request('/api/v1/workspace', signal)
}

export function saveWorkspace(state: WorkspaceState): Promise<WorkspaceState> {
  return request('/api/v1/workspace', undefined, {
    method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ settings: state.settings }),
  })
}

// saveSidebar 只保存左侧菜单是否隐藏，后端读改写，不会用本页的旧设置覆盖其他窗口或标签页的修改。
export function saveSidebar(hidden: boolean): Promise<WorkspaceState> {
  return request('/api/v1/workspace/sidebar', undefined, {
    method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ hidden }),
  })
}

export function ipo(page: number, since: string, until: string, signal?: AbortSignal): Promise<PageResult<IPOListing>> {
  return request(`/api/v1/ipo?${new URLSearchParams({ page: String(page), since, until })}`, signal)
}

export function announcements(page: number, code: string, key: string, type: string, signal?: AbortSignal): Promise<PageResult<Announcement>> {
  const params = new URLSearchParams({ page: String(page), key, type })
  if (code) params.set('code', code)
  return request(`/api/v1/announcements?${params}`, signal)
}

export function financialCharts(code: string, freq: 'annual' | 'quarter', signal?: AbortSignal): Promise<FinancialCharts> {
  return request(`/api/v1/financials/charts?${new URLSearchParams({ code, freq })}`, signal)
}

export function usFinancialCharts(code: string, freq: 'annual' | 'quarter', signal?: AbortSignal): Promise<FinancialCharts> {
  return request(`/api/v1/us/financials/charts?${new URLSearchParams({ code, freq })}`, signal)
}

export function financials(code: string, report: string, period: string, signal?: AbortSignal): Promise<FinancialReport> {
  return request(`/api/v1/financials?${new URLSearchParams({ code, report, period })}`, signal)
}

export function history(code: string, filters: { begin: string; end: string; fq: string; freq?: string; ma?: string; boll?: string }, signal?: AbortSignal): Promise<{ results: HistoryQuote[]; overlays?: HistoryOverlay[]; source_note?: string }> {
  return request(`/api/v1/history?${new URLSearchParams({ code, ...filters })}`, signal)
}

export function quotes(codes: string[], signal?: AbortSignal): Promise<{ results: SecurityQuote[]; missing: string[] }> {
  return request(`/api/v1/quotes?${new URLSearchParams({ codes: codes.join(',') })}`, signal)
}

// 后端缓存上海黄金交易所的数据 10 分钟；refresh 为 true 时重新请求。
export function metal(inst: string, begin: string, end: string, refresh: boolean, signal?: AbortSignal): Promise<MetalData> {
  return request(`/api/v1/metal?${new URLSearchParams({ inst, begin, end, ...(refresh ? { refresh: '1' } : {}) })}`, signal)
}

export function commodities(signal?: AbortSignal): Promise<{ results: CommodityQuote[]; failed: string[] | null }> {
  return request('/api/v1/commodity', signal)
}

export function commodityHistory(id: string, begin: string, end: string, signal?: AbortSignal): Promise<CommodityHistory> {
  return request(`/api/v1/commodity/history?${new URLSearchParams({ id, begin, end })}`, signal)
}

export function bond(begin: string, end: string, signal?: AbortSignal): Promise<BondData> {
  return request(`/api/v1/bond?${new URLSearchParams({ begin, end })}`, signal)
}

export function companyMetrics(code: string, signal?: AbortSignal): Promise<CompanyMetrics> {
  return request(`/api/v1/metrics?${new URLSearchParams({ code })}`, signal)
}

export function exportFinancials(code: string, report: string, period: string, format: 'csv' | 'json', signal?: AbortSignal): Promise<SavedDownload> {
  return request('/api/v1/financials/export', signal, {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ code, report, period, format }),
  })
}

// downloadChartImage 把前端合成的图表 PNG 保存到下载目录；文件名由后端按代码、图表类型和报告期生成。
export function downloadChartImage(code: string, chart: string, period: string, image: Blob, signal?: AbortSignal): Promise<SavedDownload> {
  return request(`/api/v1/financials/charts/download?${new URLSearchParams({ code, chart, period })}`, signal, {
    method: 'POST', headers: { 'Content-Type': 'image/png' }, body: image,
  })
}

export function annualReports(code: string, startYear: number, endYear: number, page: number, type: string, signal?: AbortSignal): Promise<AnnualReportsPage> {
  return request(`/api/v1/annual-reports?${new URLSearchParams({ code, start_year: String(startYear), end_year: String(endYear), page: String(page), type })}`, signal)
}

export function downloadAnnualReport(code: string, year: number, url: string, type: string, signal?: AbortSignal): Promise<SavedDownload> {
  return request('/api/v1/annual-reports/download', signal, {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ code, year: String(year), url, type }),
  })
}

export function prospectuses(code: string, begin: string, end: string, page: number, signal?: AbortSignal): Promise<ProspectusPage> {
  return request(`/api/v1/ipo/prospectuses?${new URLSearchParams({ code, begin, end, page: String(page) })}`, signal)
}

export function downloadProspectus(code: string, url: string, signal?: AbortSignal): Promise<SavedDownload> {
  return request('/api/v1/ipo/prospectuses/download', signal, {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ code, url }),
  })
}

export async function loadWatchlist(signal?: AbortSignal): Promise<WatchlistEntry[]> {
  const data = await request<{ results: WatchlistEntry[] }>('/api/v1/watchlist', signal)
  return data.results
}
export async function changeWatchlist(action: 'add' | 'remove', security: BasicSecurity): Promise<WatchlistEntry[]> {
  const data = await request<{ results: WatchlistEntry[] }>('/api/v1/watchlist', undefined, {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(action === 'add' ? { action, security } : { action, code: security.ex_code }),
  })
  return data.results
}
export async function updateWatchlistItem(patch: WatchlistPatch, signal?: AbortSignal): Promise<WatchlistEntry[]> {
  const data = await request<{ results: WatchlistEntry[] }>('/api/v1/watchlist', signal, {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ action: 'update', ...patch }),
  })
  return data.results
}
// watchlistLookThrough 读取已填持仓股数自选的看透盈余；没有持仓时返回空报告。
export function watchlistLookThrough(period: 'annual' | 'ttm', signal?: AbortSignal): Promise<LookThroughReport> {
  return request(`/api/v1/watchlist/lookthrough?${new URLSearchParams({ period })}`, signal)
}
export function watchlistChecklist(code: string, withQuality: boolean, signal?: AbortSignal): Promise<ChecklistView> {
  const params = new URLSearchParams({ code })
  if (withQuality) params.set('quality', '1')
  return request(`/api/v1/watchlist/checklist?${params}`, signal)
}

export function aiSettings(signal?: AbortSignal): Promise<import('./types').AISettings> {
  return request('/api/v1/ai', signal)
}

// testAIProfile 测试一个配置的连接和工具调用，可能要等几十秒。测试失败也正常返回，原因在结果里。
export function testAIProfile(name: string, signal?: AbortSignal): Promise<import('./types').AIProbeResult> {
  return request(`/api/v1/ai/profiles/${encodeURIComponent(name)}/test`, signal, { method: 'POST' })
}

// changeAI 修改模型配置，返回修改后的全部配置。
export type AIChange =
  | { kind: 'add'; profile: import('./types').AIProfileInput }
  | { kind: 'edit'; name: string; profile: import('./types').AIProfileInput }
  | { kind: 'remove'; name: string }
  | { kind: 'default'; name: string }
  | { kind: 'enabled'; enabled: boolean }
  | { kind: 'setKey'; name: string; key: string }
  | { kind: 'unsetKey'; name: string }

export function changeAI(change: AIChange): Promise<import('./types').AISettings> {
  const json = (method: string, body: unknown): RequestInit => ({ method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
  switch (change.kind) {
    case 'add': return request('/api/v1/ai/profiles', undefined, json('POST', change.profile))
    case 'edit': return request(`/api/v1/ai/profiles/${encodeURIComponent(change.name)}`, undefined, json('PUT', change.profile))
    case 'remove': return request(`/api/v1/ai/profiles/${encodeURIComponent(change.name)}`, undefined, { method: 'DELETE' })
    case 'default': return request('/api/v1/ai/default', undefined, json('PUT', { name: change.name }))
    case 'enabled': return request('/api/v1/ai/enabled', undefined, json('PUT', { enabled: change.enabled }))
    case 'setKey': return request(`/api/v1/ai/profiles/${encodeURIComponent(change.name)}/key`, undefined, json('PUT', { key: change.key }))
    case 'unsetKey': return request(`/api/v1/ai/profiles/${encodeURIComponent(change.name)}/key`, undefined, { method: 'DELETE' })
  }
}

export function versionDetails(signal?: AbortSignal): Promise<import('./types').VersionDetails> {
  return request('/api/v1/version', signal)
}
export function checkUpdates(signal?: AbortSignal): Promise<import('./types').UpdateDetails> {
  return request('/api/v1/updates', signal)
}
// installUpdate 下载、校验并安装最新版本，完成后需重启应用生效；下载较大，耗时取决于网络。
export function installUpdate(signal?: AbortSignal): Promise<import('./types').UpdateInstallResult> {
  return request('/api/v1/updates/install', signal, { method: 'POST' })
}

export function macroCatalog(signal?: AbortSignal): Promise<MacroCatalog> {
  return request('/api/v1/macro/catalog', signal)
}

// macroCompare 返回中美配对对照；差值和可比性护栏都由后端决定，前端只展示。
export function macroCompare(query: Record<string, string>, signal?: AbortSignal): Promise<{ items: MacroComparison[] }> {
  const params = new URLSearchParams(query).toString()
  return request(`/api/v1/macro/compare${params ? `?${params}` : ''}`, signal)
}

// macroCrossAsset 返回跨资产对齐结果；对齐、生效日和排除原因都由后端计算，前端只展示。
export function macroCrossAsset(query: { assets: string[]; macros: string[]; begin?: string; end?: string; refresh?: boolean }, signal?: AbortSignal): Promise<CrossAssetResult> {
  const params = new URLSearchParams()
  query.assets.forEach(item => params.append('asset', item))
  query.macros.forEach(item => params.append('macro', item))
  if (query.begin) params.set('begin', query.begin)
  if (query.end) params.set('end', query.end)
  if (query.refresh) params.set('refresh', 'true')
  return request(`/api/v1/macro/cross-asset?${params}`, signal)
}

export function macroData(query: Record<string, string>, signal?: AbortSignal): Promise<MacroDataset> {
  return request(`/api/v1/macro/data?${new URLSearchParams(query)}`, signal)
}

export function fxOptions(signal?: AbortSignal): Promise<{ cross_pairs: Record<string, string[]> }> {
  return request('/api/v1/fx/options', signal)
}

export function fxData(query: Record<string, string>, signal?: AbortSignal): Promise<FxDataset | FxSpread> {
  return request(`/api/v1/fx/data?${new URLSearchParams(query)}`, signal)
}

export function ipoAnnouncements(page: number, since: string, until: string, signal?: AbortSignal): Promise<PageResult<Announcement>> {
  return request(`/api/v1/ipo/announcements?${new URLSearchParams({ page: String(page), since, until })}`, signal)
}

export function valuation(query: Record<string, string>, signal?: AbortSignal): Promise<ValuationResult> {
  return request(`/api/v1/valuation?${new URLSearchParams(query)}`, signal)
}

export function explainValuation(input: import('./aiValuation').ValuationExplanationInput, signal?: AbortSignal): Promise<import('./types').ValuationExplanation> {
  return request('/api/v1/ai/valuation', signal, {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(input),
  })
}

export function summarizeAnnouncement(url: string, profile: string, signal?: AbortSignal): Promise<import('./types').AnnouncementSummary> {
  return request('/api/v1/ai/announcements/summary', signal, {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ url, profile }),
  })
}

export function summarizeAnnualReport(url: string, profile: string, signal?: AbortSignal): Promise<import('./types').AnnualReportSummary> {
  return request('/api/v1/ai/annual-reports/summary', signal, {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ url, profile }),
  })
}

export function annualReportPlan(code: string, year: number, url: string, signal?: AbortSignal): Promise<import('./types').AnnualPlanReport> {
  const params = new URLSearchParams({ code, year: String(year) })
  if (url) params.set('url', url)
  return request(`/api/v1/annual-reports/plan?${params}`, signal)
}

export function askProspectus(url: string, question: string, profile: string, signal?: AbortSignal): Promise<import('./types').ProspectusAnswer> {
  return request('/api/v1/ai/prospectus/ask', signal, {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ url, question, profile }),
  })
}

export function summarizeFiling(url: string, profile: string, signal?: AbortSignal): Promise<import('./types').FilingSummary> {
  return request('/api/v1/ai/filings/summary', signal, {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ url, profile }),
  })
}

export function filingRisks(url: string, signal?: AbortSignal): Promise<import('./types').RiskChanges> {
  return request(`/api/v1/filings/risks?${new URLSearchParams({ url })}`, signal)
}

export function explainRisks(url: string, profile: string, signal?: AbortSignal): Promise<import('./types').RiskExplanation> {
  return request('/api/v1/ai/filings/risks', signal, {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ url, profile }),
  })
}

export async function streamValuation(input: import('./aiValuation').ValuationExplanationInput, emit: (event: import('./types').ExplanationStreamEvent) => void, signal?: AbortSignal): Promise<import('./types').ValuationExplanation> {
  const response = await fetch('/api/v1/ai/valuation', {
    method: 'POST', signal, headers: { 'Content-Type': 'application/json', Accept: 'text/event-stream' }, body: JSON.stringify(input),
  })
  return readExplanationStream(response, emit, signal)
}

// streamAsk 发送一个问题，逐条收到工具调用，最后得到完整回答。conversation 是对话 id：前几轮的问答保存在 Desktop 服务端，
// 同一个 id 的问题是追问；页面不提交历史回答。
export async function streamAsk(input: { question: string; code: string; profile: string; conversation: string }, emit: (event: import('./types').AskStreamEvent) => void, signal?: AbortSignal): Promise<import('./types').AskAnswer> {
  const response = await fetch('/api/v1/ai/ask', {
    method: 'POST', signal, headers: { 'Content-Type': 'application/json', Accept: 'text/event-stream' }, body: JSON.stringify(input),
  })
  return readAskStream(response, emit, signal)
}

// simulate 模拟某天买入一只沪深 A 股后一直持有，参数和 sec simulate 相同（费率以 % 为单位）。
export function simulate(query: Record<string, string>, signal?: AbortSignal): Promise<SimulateResponse> {
  return request(`/api/v1/simulate?${new URLSearchParams(query)}`, signal)
}

export function strategy(query: Record<string, string>, signal?: AbortSignal): Promise<StrategyResult> {
  return request(`/api/v1/strategy?${new URLSearchParams(query)}`, signal)
}

export function filings(code: string, type: string, page: number, signal?: AbortSignal): Promise<SECFilings> {
  return request(`/api/v1/filings?${new URLSearchParams({ code, type, page: String(page) })}`, signal)
}

export function fundOverview(code: string, signal?: AbortSignal): Promise<FundOverview> {
  return request(`/api/v1/fund/overview?${new URLSearchParams({ code })}`, signal)
}

export function hkCompany(code: string, signal?: AbortSignal): Promise<HKCompanyData> {
  return request(`/api/v1/hk/company?${new URLSearchParams({ code })}`, signal)
}

export function hkDividends(code: string, signal?: AbortSignal): Promise<{ results: HKDividend[] }> {
  return request(`/api/v1/hk/dividends?${new URLSearchParams({ code })}`, signal)
}

export function hkFinancials(code: string, statement: string, period: string, signal?: AbortSignal): Promise<HKFinancialsData> {
  return request(`/api/v1/hk/financials?${new URLSearchParams({ code, statement, period })}`, signal)
}

export function usCompany(code: string, signal?: AbortSignal): Promise<USCompanyData> {
  return request(`/api/v1/us/company?${new URLSearchParams({ code })}`, signal)
}

export function usDividends(code: string, signal?: AbortSignal): Promise<USDividends> {
  return request(`/api/v1/us/dividends?${new URLSearchParams({ code })}`, signal)
}

export function usFinancials(code: string, statement: string, period: string, signal?: AbortSignal): Promise<USFinancialsData> {
  return request(`/api/v1/us/financials?${new URLSearchParams({ code, statement, period })}`, signal)
}

export function quality(code: string, signal?: AbortSignal): Promise<import('./types').QualityResult> {
  return request(`/api/v1/quality?${new URLSearchParams({ code })}`, signal)
}

export function telemetrySettings(signal?: AbortSignal): Promise<TelemetrySettings> {
  return request('/api/v1/telemetry/settings', signal)
}

export function setTelemetryEnabled(enabled: boolean): Promise<TelemetrySettings> {
  return request('/api/v1/telemetry/settings', undefined, {
    method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ enabled }),
  })
}

export function resetTelemetryID(): Promise<TelemetrySettings> {
  return request('/api/v1/telemetry/reset-id', undefined, { method: 'POST' })
}
