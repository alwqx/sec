export interface BasicSecurity {
  name: string
  security_type: string
  code: string
  ex_code: string
  exchange: string
}

export interface ChecklistState {
  id: string
  checked: boolean
  note?: string
}

export interface WatchlistEntry extends BasicSecurity {
  added_at?: string
  updated_at?: string
  note?: string
  thesis?: string
  tags?: string[]
  checklist?: ChecklistState[]
  checklist_checked?: number
  checklist_total?: number
  shares?: number
}

export interface ChecklistMetric {
  key: string
  label: string
  value: number | null
  unit?: string
  note?: string
}

export interface ChecklistReference {
  short?: boolean
  summary: string
  metrics: ChecklistMetric[]
  note?: string
}

export interface ChecklistViewItem {
  index: number
  id: string
  category: string
  category_name: string
  question: string
  source: string
  checked: boolean
  note?: string
  reference: ChecklistReference | null
}

export interface ChecklistView {
  ex_code: string
  name: string
  checked_count: number
  total_count: number
  quality_supported: boolean | null
  quality_short?: boolean
  quality_from_year?: string
  quality_to_year?: string
  quality_note?: string
  items: ChecklistViewItem[]
  disclaimer: string
}

export interface WatchlistPatch {
  code: string
  note?: string
  thesis?: string
  tags?: string[]
  add_tags?: string[]
  remove_tags?: string[]
  checklist?: ChecklistState[]
  check?: { id: string; checked?: boolean; note?: string }
  shares?: number
  clear_shares?: boolean
}

// LookThroughRow 等是 GET /api/v1/watchlist/lookthrough 的结果（lookthrough.Report），与 sec watch earnings --json 相同。金额是各行币种原币，比率单位 %。
export interface LookThroughRow {
  ex_code: string
  name: string
  security_type: string
  currency: string
  shares: number
  price: number | null
  trade_date?: string
  market_value: number | null
  total_shares: number | null
  ownership: number | null
  period: string
  fiscal_year?: string
  report_end?: string
  net_profit: number | null
  look_profit: number | null
  dividend_per_share: number | null
  dividend_pending?: boolean
  look_dividend: number | null
  look_retained: number | null
  owner_year?: string
  owner_earnings: number | null
  look_owner: number | null
  owner_average: number | null
  owner_average_for: string
  look_owner_average: number | null
  source?: string
  notes: string[] | null
}

export interface LookThroughBucket {
  currency: string
  holdings: number
  market_value: number
  no_price: number
  profit_covered_market_value: number
  profit_coverage: number | null
  look_profit: number | null
  pe: number | null
  earnings_yield: number | null
  dividend_covered_market_value: number
  look_dividend: number | null
  look_retained: number | null
  payout_ratio: number | null
  owner_covered_market_value: number
  owner_coverage: number | null
  look_owner: number | null
  owner_yield: number | null
  owner_average_covered_market_value: number
  look_owner_average: number | null
  owner_average_yield: number | null
}

export interface LookThroughReport {
  period: 'annual' | 'ttm'
  tag?: string
  rows: LookThroughRow[]
  buckets: LookThroughBucket[]
  total: { currency: string; rates: { from: string; to: string; rate: number; formula: string }[]; fx: { source: string; date: string } | null; bucket: LookThroughBucket; note: string } | null
  fiscal_years: { label: string; count: number }[]
  notes: string[] | null
  disclaimer: string
}

export interface SecurityQuote {
  trade_date: string
  code: string
  ex_code: string
  name: string
  current: number
  open: number
  yclose: number
  high: number
  low: number
  volume: number | null // 成交金额（元）；基金净值没有成交，为 null
  turnover: number | null // 成交数量（股）；基金净值没有成交，为 null
  time: string
  timezone: string // trade_date 和 time 所在的交易所时区，美股是 America/New_York
  nav?: boolean // 价格是基金单位净值：trade_date 是净值日期，yclose 是上一日净值，没有时间、开高低和成交
}

export interface Company {
  name: string
  en_name: string
  history_name: string
  listing_date: string
  listing_price: number
  website: string
  register_address: string
  business_address: string
  main_business: string
}

export interface Dividend {
  public_date: string
  record_date: string
  dividend_date: string
  shares: number
  add_shares: number
  bonus: number
}

export interface WorkspaceSettings {
  download_directory: string
  refresh_seconds: number
  theme: 'dark' | 'light' | 'system'
  sidebar_hidden?: boolean // 左侧菜单是否隐藏，旧的工作区文件没有这一项（按展开处理）
  sec_edgar_email?: string // 保存在和 CLI 共用的 ~/.sec/config.json
}

export interface WorkspaceState {
  watchlist: WatchlistEntry[]
  settings: WorkspaceSettings
}

export interface PageResult<T> {
  results: T[]
  total: number
  has_more: boolean
  truncated?: boolean
}

export interface IPOListing {
  code: string
  name: string
  listing_date: string
}

export interface Announcement {
  id: string
  title: string
  date: string
  code: string
  name: string
  url: string
  // 链接是巨潮 PDF 原文时才能摘要。
  summarizable?: boolean
  // 沪深北 A 股年度报告全文 PDF 标注报告年度（如 2025），用于管理层讨论摘要与经营计划兑现对照。
  annual_year?: number
}

export interface FinancialReport {
  columns: { key: string; label: string }[]
  results: { date: string; fields: Record<string, unknown> }[]
}

export interface MetalQuote {
  date: string
  open: number
  close: number
  high: number
  low: number
  yclose: number | null
  change: number | null
  change_rate: number | null // 百分比
}

export interface MetalInstrument { id: string; name: string; unit: string; alias: string }

export interface MetalData {
  inst: string
  name: string
  description: string
  unit: string
  instruments: MetalInstrument[]
  begin: string
  end: string
  latest: MetalQuote | null
  results: MetalQuote[]
}

export interface HistoryQuote {
  date: string
  open: number
  close: number
  high: number
  low: number
  volume?: number // 股/份；沪深成交量已由 provider 从手转换
  turnover?: number | null // 成交额，币种与价格一致；备用数据源没有时为 null
}

export interface HistoryOverlay { label: string; kind: 'ma' | 'boll'; values: (number | null)[] }

export interface BondDay {
  date: string
  yields: Record<string, number | null>
  previous_10y: number | null
  change_bp: number | null
}

export interface BondData {
  begin: string
  end: string
  latest: BondDay | null
  results: BondDay[]
  tenors: { key: string; label: string; months: number }[]
}

export interface CompanyMetrics {
  price_is_yclose: boolean
  code: string
  industry: string
  pe_ttm: number | null
  pb: number | null
  market_cap: number | null
  float_market_cap: number | null
  currency: 'CNY'
  trade_date: string
  time: string
}

export interface SavedDownload {
  filename: string
  path: string
  size: number
}

export interface AnnualReport {
  type: string
  id: string
  title: string
  date: string
  year: number
  url: string
}

export interface AnnualReportsPage {
  results: AnnualReport[]
  page: number
  has_more: boolean
}

export interface ProspectusDocument {
  id: string
  title: string
  date: string
  url: string
  askable: boolean // 招股说明书或招股意向书全文，可以 AI 问答
}

export interface ProspectusPage {
  code: string
  name: string
  results: ProspectusDocument[]
  page: number
  has_more: boolean
}

// AISettings 是和 CLI 共用的模型配置（GET /api/v1/ai），Key 只有来源和末 4 位。
export interface AIProfileView {
  name: string
  default: boolean
  provider: string
  provider_name: string
  api: string
  base_url: string
  model: string
  api_key_env?: string
  key: string
  key_stored: boolean // 有没有加密保存的 Key
  local: boolean
  thinking?: string // off 表示关闭思考，没有时用厂商默认
}
export interface AIProvider {
  id: string
  name: string
  api: string // 默认协议，自定义厂商为空
  base_url: string // 官方地址，自定义厂商为空
  key_env?: string // 没有设置 Key 时读取的环境变量
}
export interface AISettings {
  enabled: boolean
  default: string
  profiles: AIProfileView[]
  providers: AIProvider[]
  thinking_off_providers: string[] // 能关闭思考的厂商 id
  invalid?: string // ai 段无效的原因
  notice?: string // 修改后的提示，只在修改接口的返回里有
}
// AIProbeResult 是连接测试的结果（POST /api/v1/ai/profiles/{name}/test），和 sec config ai test --json 一致。
export interface AIProbeResult {
  name: string
  provider: string
  api: string
  base_url: string
  model: string
  key: string
  local: boolean
  ok: boolean
  error?: string
  hint?: string
  sent: boolean // 是否真的发出了请求
  latency_ms: number
  warning?: string
  reply_model?: string
  reply?: string
  usage: { input_tokens: number; output_tokens: number }
  tools?: 'supported' | 'not_called' | 'error' | 'unknown'
  tools_detail?: string
}
// ValuationExplanation 与 llm.Explanation 一致，核对位置按 Unicode 字符计。
export interface ValuationExplanation {
  ex_code: string
  name: string
  as_of: string
  text: string
  disclaimer: string
  check: {
    numbers: number
    unsourced: { text: string; start: number; end: number }[]
    advice_terms: { text: string; start: number; end: number }[]
  }
  truncated: boolean
  truncation_hint?: string // 被截断的原因和建议，如关闭思考，接在「解读不完整」后面
  model: string
  profile: string
  prompt_version: string
  cached: boolean
  created_at: string
}

// PDFSection 是带 PDF 页码引用的一段，公告摘要和招股书问答共用。
export interface PDFSection {
  text: string
  pages: number[]
}

// ProspectusAnswer 是一次招股书问答（llm.ProspectusAnswer）：pages 是按问题挑出来发给模型的页，每段引用其中的页码。
export interface ProspectusAnswer {
  document_id: string
  source_url: string
  as_of: string
  question: string
  page_count: number
  pages: number[]
  sections: PDFSection[]
  text: string
  notes: string[]
  check: ValuationExplanation['check']
  disclaimer: string
  model: string
  profile: string
  prompt_version: string
  cached: boolean
  created_at: string
}

export interface AnnouncementSummary {
  document_id: string
  source_url: string
  as_of: string
  page_count: number
  sections: PDFSection[]
  text: string
  notes: string[]
  check: ValuationExplanation['check']
  disclaimer: string
  model: string
  profile: string
  prompt_version: string
  cached: boolean
  created_at: string
}

export interface AnnualReportSummary extends AnnouncementSummary {
  report_year?: number
  section_title: string
  start_page: number
  end_page: number
}

export interface AnnualPlanTarget {
  metric: string
  metric_label: string
  target_year?: number
  kind: string
  comparator: string
  raw_text: string
  target_amount: number | null
  target_amount_min?: number | null
  target_amount_max?: number | null
  target_growth: number | null
  target_growth_min?: number | null
  target_growth_max?: number | null
}

export interface AnnualTargetComparison {
  metric: string
  metric_label: string
  actual_metric_label?: string
  kind: string
  comparator: string
  raw_target: string
  target_amount: number | null
  target_amount_min?: number | null
  target_amount_max?: number | null
  target_growth: number | null
  target_growth_min?: number | null
  target_growth_max?: number | null
  prev_actual: number | null
  implied_target_amount?: number | null
  actual_amount: number | null
  actual_growth: number | null
  achievement_rate: number | null
  amount_diff: number | null
  growth_diff: number | null
  rule: string
  note?: string
}

export interface AnnualYearPlanComparison {
  target_year: number
  source_year: number
  source_document_id?: string
  source_title?: string
  source_date?: string
  source_url?: string
  plan_heading?: string
  plan_start_page: number | null
  plan_end_page: number | null
  plan_excerpt?: string
  actual_report_date?: string
  prev_revenue: number | null
  actual_revenue: number | null
  actual_revenue_growth: number | null
  prev_parent_net_profit: number | null
  actual_parent_net_profit: number | null
  actual_profit_growth: number | null
  items: AnnualTargetComparison[]
  notes: string[]
}

export interface AnnualNextYearPlan {
  report_year: number
  target_year: number
  source_url?: string
  heading?: string
  start_page: number | null
  end_page: number | null
  excerpt?: string
  targets: AnnualPlanTarget[]
  notes: string[]
}

export interface AnnualPlanReport {
  code: string
  name: string
  currency: string
  requested_years: number
  short: boolean
  comparisons: AnnualYearPlanComparison[]
  next_plan?: AnnualNextYearPlan
  notes: string[]
  disclaimer: string
}

// FilingSummary 是 8-K 事项摘要或 10-K 风险因素和 MD&A 摘要（llm.FilingSummary）：每段引用 Item 或 Exhibit 的标签，
// sources 给出各节原文地址；report_date 在 8-K 是最早事项的发生日，在 10-K 是财年截止日。
export interface FilingSummary {
  document_id: string
  form: string
  source_url: string
  index_url: string
  as_of: string
  report_date: string
  sources: { label: string; url: string }[]
  sections: { text: string; refs: string[] }[]
  text: string
  notes: string[]
  check: ValuationExplanation['check']
  disclaimer: string
  model: string
  profile: string
  prompt_version: string
  cached: boolean
  created_at: string
}

// RiskChanges 是一份 10-K 和上一年 10-K 的风险因素对比（edgar.RiskChanges），确定性规则，不调用模型；不含正文。
export interface RiskFactor { category?: string; title: string }
export interface RiskFiling { accession: string; form: string; filing_date: string; report_date: string; url: string; count: number }
export interface RiskChanges {
  current: RiskFiling
  previous: RiskFiling
  added: RiskFactor[]
  removed: RiskFactor[]
  revised: { old: RiskFactor; new: RiskFactor; title_similarity: number; text_similarity: number }[]
  kept: RiskFactor[]
  notes: string[]
}

// RiskExplanation 是风险因素变化的 AI 解读（llm.RiskExplanation）：每段引用变化标签，如「新增 1」「改写 3」，对应 changes 里的序号。
export interface RiskExplanation {
  changes: RiskChanges
  sections: { text: string; refs: string[] }[]
  text: string
  notes: string[]
  check: ValuationExplanation['check']
  disclaimer: string
  model: string
  profile: string
  prompt_version: string
  cached: boolean
  created_at: string
}

export type ValuationExplanationMeta = Pick<ValuationExplanation, 'ex_code' | 'name' | 'as_of' | 'model' | 'profile' | 'disclaimer' | 'cached'>
// AskStep 是问答里的一次工具调用，和 llm.ToolStep 一致；as_of 为空表示结果里各项数据的日期不同或没有日期（如搜索）。
export interface AskStep {
  round: number
  tool: string
  input: unknown
  as_of?: string
  source?: string
  error?: string
  elapsed_ms: number
}

// AskAnswer 是一次问答的结果，和 llm.Answer 一致。
export interface AskAnswer {
  question: string
  code?: string
  text: string
  steps: AskStep[]
  check: ValuationExplanation['check']
  data_dates: string[]
  notes: string[]
  disclaimer: string
  truncated: boolean
  truncation_hint?: string
  rounds: number
  model: string
  profile: string
  prompt_version: string
  created_at: string
  // history 是追问时带上的前几轮问答的个数，单独提问时没有。
  history?: number
}

export type AskStreamEvent =
  | { type: 'status'; text: string }
  | { type: 'step'; step: AskStep }
  | { type: 'done'; result: AskAnswer }

export type ExplanationStreamEvent =
  | { type: 'status'; text: string }
  | { type: 'delta'; text: string }
  | { type: 'meta'; meta: ValuationExplanationMeta }
  | { type: 'done'; result: ValuationExplanation }

// AIProfileInput 是新增和编辑提交的配置；协议和地址为空表示用厂商的默认值。不含 Key。
export interface AIProfileInput {
  name?: string
  provider: string
  api: string
  base_url: string
  model: string
  api_key_env: string
  thinking: string // off 关闭思考，空为厂商默认
}
export interface VersionDetails {
  // desktop：Desktop 窗口；web：sec web 在浏览器中提供。旧版后端没有此字段，按 desktop 处理。
  mode?: 'desktop' | 'web'
  version: string
  build_time: string
  git_commit: string
  os: string
  arch: string
  release_url: string
}
export interface UpdateDetails {
  latest_version: string
  status: 'available' | 'current' | 'ahead' | 'unknown'
  release_url: string
  asset: { name: string; browser_download_url: string; size: number } | null
  // auto_update：Desktop 能在应用内下载、校验并安装该版本；pending_restart：已安装、等待重启的版本。旧版后端没有这两个字段。
  auto_update?: boolean
  pending_restart?: string
}

export interface UpdateInstallResult {
  version: string
  restart_required: boolean
}

export interface MacroOption { flag: string; label: string; values?: { value: string; label: string }[] }
export interface MacroIndicator {
  region: 'cn' | 'us'
  command: string
  title: string
  category: string
  period: 'month' | 'quarter' | 'date'
  default_begin?: string
  latest_end?: string
  earliest_begin?: string
  max_days?: number
  options?: MacroOption[]
}
export interface MacroCatalog { categories: { id: string; title: string }[]; indicators: MacroIndicator[] }
export interface MacroSeriesBreak {
  period?: string
  kind: string
  comparable: boolean
  summary: string
}
export interface MacroSeries {
  id: string; indicator?: string; measure: string; unit: string; frequency: string; value_origin: string; definition: string; formula: string | null; coverage?: string
  period_basis?: string; seasonal_adjustment?: string; price_basis?: string; annualized?: boolean; index_base?: string; reference_year?: number
  stale?: boolean; expected_latest_period?: string; base_period_note?: string; breaks?: MacroSeriesBreak[]
  publisher?: string; distributor?: string; source_url?: string; copyright?: string
}
export interface MacroBase {
  period: string; value: number | null; raw_value?: string | null; preliminary?: boolean
}
export interface MacroObservation {
  series_id: string; period: string; value: number | null; status: string; event_id?: string; missing_reason?: string | null
  preliminary?: boolean; derived_from_preliminary?: boolean; base?: MacroBase | null
  published_date?: string | null; published_at?: string | null; break_note?: string; note?: string; source?: string | null; raw_value?: string | null
}
export interface MacroSummaryPoint {
  period: string; event_id?: string; value: number | null; preliminary?: boolean; derived_from_preliminary?: boolean
}
export interface MacroSummaryChange {
  base: MacroSummaryPoint | null; change: number | null; change_unit?: string; percent?: number; basis_points?: number
  derived_from_preliminary?: boolean; reason?: string; reason_text?: string; note?: string
}
export interface MacroSeriesSummary {
  series_id: string; frequency: string; change_kind: 'level' | 'rate' | 'index_points'; window: string; window_label: string
  latest: MacroSummaryPoint | null; previous: MacroSummaryChange; recent: MacroSummaryChange; notes?: string[]
}
export interface MacroComparisonLeg { region: 'cn' | 'us'; command: string; series_id: string; label: string }
export interface MacroComparisonValue extends MacroComparisonLeg {
  unit?: string; frequency?: string; seasonal_adjustment?: string; period_basis?: string; definition?: string; stale?: boolean
  summary?: MacroSeriesSummary; error?: string
}
export interface MacroComparisonSpread {
  period: string; cn_minus_us: number; unit: string; basis_points?: number; higher: 'cn' | 'us' | 'equal'; derived_from_preliminary?: boolean; note?: string
}
export interface MacroComparison {
  id: string; title: string; category: string; comparable: boolean; methodology: string; not_comparable_reason?: string
  cn: MacroComparisonLeg[]; us: MacroComparisonLeg[]; cn_values: MacroComparisonValue[]; us_values: MacroComparisonValue[]
  spread: MacroComparisonSpread | null; spread_reason?: string; spread_reason_text?: string
}
export interface CrossAssetMarket { id: string; name: string; zone: string; open_time: string; observation_time: string; basis: string; fallback_years?: number[] }
export interface CrossAssetAsset { id: string; label: string; kind: string; unit: string; source: string; market: string; note?: string }
export interface CrossAssetRelease {
  period: string; value: number; published_date: string | null; published_date_status: string; available_at?: string; available_at_basis?: string
  session?: 'pre_open' | 'intraday' | 'after_close' | 'non_trading_day'; effective_date?: string; aligned: boolean; excluded_reason?: string
  preliminary?: boolean; revision_indicator?: string; data_version?: string
}
export interface CrossAssetMacro {
  id: string; region: string; command: string; series_id: string; definition: string; unit: string; frequency: string; publication_basis?: string
  point_in_time: boolean; revision_note: string; aligned_count: number; excluded_count: number; excluded_reasons?: string[]; releases: CrossAssetRelease[]
}
export interface CrossAssetCell { asset_id: string; value: number | null; date?: string; lag_days?: number }
export interface CrossAssetMacroCell { macro_id: string; value: number | null; period?: string; published_date?: string; effective_date?: string; preliminary?: boolean }
export interface CrossAssetRow { date: string; observed_at: string; assets: CrossAssetCell[]; macros: CrossAssetMacroCell[] }
export interface CrossAssetResult {
  begin: string; end: string; anchor: string; markets: CrossAssetMarket[]; assets: CrossAssetAsset[]; macros: CrossAssetMacro[]; rows: CrossAssetRow[]; notes: string[]
}
export interface MacroDataset {
  begin: string; end: string; stale?: boolean; series: MacroSeries[]; observations: MacroObservation[]
  events?: Record<string, unknown>[]; policy_events?: Record<string, unknown>[]
  summary?: MacroSeriesSummary[]
}

export interface FxObservation {
  date: string; pair: string; market: string; value: number | null; bid?: number | null; ask?: number | null; open?: number | null; high?: number | null; low?: number | null; close?: number | null
  observed_at?: string; source?: string; note?: string; is_derived?: boolean; formula?: string; inputs?: FxObservation[]; alignment?: FxAlignment
}
export interface FxAlignment { status: string; skew_seconds?: number; time_start?: string; time_end?: string; note?: string }
export interface FxDataset { provider: string; price_type: string; frequency: string; timezone: string; observation_time?: string; begin?: string; end?: string; observations: FxObservation[] | null; notes?: string[] }
export interface FxSpread {
  provider: string; as_of: string; is_derived: boolean; formula: string; inputs: FxObservation[] | null; alignment: FxAlignment; notes?: string[]
  difference_rmb_per_usd: number | null; pips: number | null; relative_percent: number | null; relative_bps: number | null; implied_cnh_cny: number | null
}

export interface StrategySeries { label: string; panel: 'price' | 'indicator'; style: 'line' | 'bar'; values: (number | null)[] }
export interface StrategySignal { date: string; type: 'buy' | 'sell'; price: number; reason: string }
export interface BacktestPerformance { total_return: number; annualized: number | null; max_drawdown: number; drawdown_start: string; drawdown_end: string; final_equity: number }
export interface BacktestResult {
  config: { cash: number; commission: number; min_commission: number; stamp_tax: number; slippage: number }
  begin: string; end: string; strategy: BacktestPerformance; benchmark: BacktestPerformance
  round_trips: number; win_rate: number | null; total_fees: number; exposure: number; open_position: boolean
  trades: { signal_date: string; date: string; side: 'buy' | 'sell'; price: number; shares: number; amount: number; fee: number; reason: string; profit: number | null }[]
  events: { date: string; side: 'buy' | 'sell'; reason: string }[]
  curve: { date: string; equity: number; benchmark: number; holding: boolean }[]
}
export interface StrategyResult { source_note?: string; params: Record<string, number>; levels: number[] | null; dates: string[]; closes: number[]; series: StrategySeries[]; signals: StrategySignal[]; required: number; insufficient: boolean; backtest: BacktestResult | null; backtest_note: string }

export interface ValuationHistory { since: string; samples: number; min: number; median: number; max: number; percentile: number | null; short: boolean }
export interface ValuationScenario { label: string; multiple: number; price: number; change: number }
export interface ValuationMultiple { current: number | null; raw: number | null; note?: string; history: ValuationHistory | null; series: (number | null)[]; scenarios: ValuationScenario[] }
export interface ValuationAnnual { year: string; eps: number | null; bps: number | null; roe: number | null; revenue: number | null; profit: number | null }
export interface ValuationCashFlowYear {
  year: string; net_profit: number | null; da: number | null; capex: number | null; ocf: number | null
  maintenance_capex: number | null; owner_earnings: number | null; fcf: number | null; note?: string
}
export interface ValuationDCF {
  applicable: boolean; note: string; warning: string; growth_source: string
  params: { growth: number | null; terminal_growth: number; wacc: number; margin_of_safety: number; base: string; wacc_mode: string }
  base_label: string; base_period: string; base_years: ValuationCashFlowYear[] | null; base_latest: number | null; base_average: number | null
  wacc_source: string; treasury: { rate: number; date: string; source: string } | null; terminal_growth_source?: string
  base_cash: number | null; growth_pv: number | null; terminal_pv: number | null; terminal_share: number | null; value: number | null; per_share: number | null; fair_price: number | null; upside: number | null
  implied_growth: number | null; implied_growth_note: string
}
export interface ValuationPeerMetric {
  current: number | null; samples: number; excluded: number; short: boolean; median: number | null; rank: number | null; percentile: number | null; premium: number | null
}
export interface ValuationPeer { code: string; name: string; self: boolean; market_cap: number | null; pe: number | null; pb: number | null; ps: number | null }
export interface ValuationPeers { board: string; date: string; pe: ValuationPeerMetric; pb: ValuationPeerMetric; ps: ValuationPeerMetric; items: ValuationPeer[] }
export interface ValuationDividends {
  yield: number | null; per_share: number; fiscal_year: string; average_5y: number | null; consecutive_years: number; history: ValuationHistory | null
  years: { year: string; per_share: number; eps: number | null; payout: number | null }[]
  pending: { report: string; progress: string; plan: string; per_share: number | null; ex_date: string }[]
  mismatches: { ex_date: string; sina: number; east_money: number | null }[]; mismatch_checked: boolean
}
export interface ValuationYields {
  supported: boolean; note?: string; warning?: string; trade_date: string; market_cap: number
  earnings_yield: number | null; earnings_yield_note?: string; pe: number | null
  cash_year: string; owner_earnings: number | null; owner_yield: number | null; owner_yield_note?: string; fcf: number | null; fcf_yield: number | null; fcf_yield_note?: string
  treasury: { rate: number; date: string; source: string } | null; treasury_note?: string
  earnings_spread: number | null; owner_spread: number | null; fcf_spread: number | null
}
export interface ValuationResult {
  code: string; currency: 'CNY' | 'HKD' | 'USD'; name: string; industry: string; trade_date: string; price: number; market_cap: number; shares: number
  pe: ValuationMultiple; pb: ValuationMultiple; ps: ValuationMultiple; dates: string[]
  eps: number | null; bvps: number | null; profit_ttm: number | null; revenue_ttm: number | null; roe: number | null; roe_year: string
  growth: { rate: number | null; from_year: string; to_year: string; note: string }
  peg: number | null; graham: number | null; graham_margin: number | null
  annuals: ValuationAnnual[]; peers: ValuationPeers | null; peers_note: string; dividends: ValuationDividends | null; dividends_note: string; shares_note: string; dcf: ValuationDCF; yields: ValuationYields | null; signals: { name: string; level: 'low' | 'neutral' | 'high'; rule: string }[]; assessment: string; disclaimer: string
}

export interface FinancialItem { label: string; value: number }
export interface FinancialBridge { start: FinancialItem | null; steps: { items: FinancialItem[]; total: FinancialItem }[] }
export interface FinancialMetrics {
  revenue: number | null; net_profit: number | null; parent_net_profit: number | null; deduct_net_profit: number | null
  gross_margin: number | null; net_margin: number | null; sale_ratio: number | null; manage_ratio: number | null; research_ratio: number | null; finance_ratio: number | null
  cost_income_ratio: number | null; debt_ratio: number | null; operating_cash: number | null; investing_cash: number | null; financing_cash: number | null; cash_to_profit: number | null
  sga_ratio?: number | null
}
// label 是美股的财年标注（比如 FY2026Q1），A 股没有、按日期标注。
// standard 只有拼接了转用 IFRS 之前 US GAAP 年报的美股才有，是这一期的会计准则。
export interface FinancialPeriod { date: string; label?: string; income: FinancialBridge | null; cash: FinancialBridge | null; assets: FinancialItem[] | null; metrics: FinancialMetrics; standard?: string }
// source 为 sec 时是美股（SEC XBRL），currency_name 是金额的币种；A 股两者都没有。transition 是美股会计准则切换的说明，没有切换时没有。
export interface FinancialCharts { code: string; company_type: 'general' | 'bank' | 'securities' | 'insurance'; quarterly: boolean; source?: 'sec'; currency_name?: string; transition?: string; periods: FinancialPeriod[] }

export interface CommodityInfo { id: string; name: string; exchange: string; unit: string; domestic: boolean }
// 涨跌相对昨日结算价，change_rate 为百分比
export interface CommodityQuote extends CommodityInfo { date: string; time: string; price: number; open: number; high: number; low: number; prev_settle: number | null; change: number | null; change_rate: number | null }
// 国内涨跌相对前一日结算价，国际相对前一日收盘价；settle 只有国内品种有
// basis 为 settle 或 close：国内品种前一天没有结算价时用收盘价
export interface CommodityBar { date: string; open: number; high: number; low: number; close: number; volume: number; settle: number | null; yclose: number | null; basis: '' | 'settle' | 'close'; change: number | null; change_rate: number | null }
export interface CommodityHistory { commodity: CommodityInfo; begin: string; end: string; results: CommodityBar[] }

export interface SECFiling { form: string; filing_date: string; report_date: string; accession: string; items: string; description: string; size: number; url: string; index_url: string }
export interface SECProfile {
  cik: number; name: string; tickers: string[] | null; exchanges: string[] | null; industry: string; sic: string; fiscal_year_end: string
  category: string; state_of_incorporation: string; business_address: string; phone: string; website: string; former_names: { name: string; from: string; to: string }[] | null
}
export interface SECFilings { company: SECProfile; ticker: string; total: number; has_more: boolean; truncated: boolean; results: SECFiling[] }

export interface USQuote { name: string; price: number; change_rate: number; time: string; high_52w: number | null; low_52w: number | null; market_cap: number | null; eps: number | null; pe: number | null; shares: number | null }
// FundOverview 是基金概况（fund.Info）：天天基金 App 接口的净值和收益率，网页档案的全称、托管人和业绩比较基准等。
// 货币基金的 nav、acc_nav、day_change 为 null，改用 yield_10k（每万份收益，元）和 yield_7d（七日年化，%）；收益率单位都是 %。
export interface FundReturns { '1w': number | null; '1m': number | null; '3m': number | null; '6m': number | null; '1y': number | null; '2y': number | null; '3y': number | null; ytd: number | null; since_launch: number | null }
export interface FundOverview {
  ex_code: string; code: string; name: string; full_name: string; type: string; money_market: boolean; listed: boolean; risk_level: string
  company: string; custodian: string; managers: string; launch_date: string; launch_size: string; net_assets: number | null; net_assets_note: string
  management_fee: string; custody_fee: string; benchmark: string; tracking: string; objective: string
  nav: number | null; acc_nav: number | null; day_change: number | null; yield_10k: number | null; yield_7d: number | null; nav_date: string
  returns: FundReturns | null; notes: string[]
}
// HKCompanyData 是港股公司概况：东方财富公司资料和估值，新浪价格和市值（交易币种 currency，人民币柜台是 CNY）；
// equity 为 false 时是基金、信托、权证等，没有公司资料；取不到的值是 null 或空字符串，原因在 notes。
export interface HKCompanyData {
  ex_code: string; short_name: string; name: string; industry: string; listing_date: string; issue_price: number | null
  website: string; business_address: string; register_address: string; main_business: string; description: string
  price: number | null; price_is_yclose: boolean; pe_ttm: number | null; pb: number | null
  market_cap: number | null; float_market_cap: number | null; currency: string; equity: boolean; notes: string[]
}
// HKDividend 是一次港股分配（东方财富港股 F10 分红派息）。amount 是派息币种 currency 的每股金额，hkd_amount 折合港币，
// hkd_estimated 表示港币是东方财富按汇率折算的；实物分派、送股等非现金分配没有金额，只有方案原文 plan。
export interface HKDividend {
  notice_date: string; fiscal_year: string; type: string; plan: string; currency?: string
  amount: number | null; hkd_amount: number | null; hkd_estimated: boolean; scrip: boolean
  ex_date?: string; pay_date?: string; book_close?: string
}
export interface USCompanyData { info: { ex_code: string; ticker: string; company: SECProfile | null; quote: USQuote | null }; notes: string[] }
// transition 是会计准则切换：年度报表在 IFRS 期间之后接上转用 IFRS 之前的 US GAAP 年报时才有，这时各期 standard 标注该期的准则。
export interface USReport {
  statement: string; quarterly: boolean; half_year?: boolean; standard: 'US GAAP' | 'IFRS'; currency: string; currency_name: string
  lines: { key: string; label: string; unit: string }[]
  periods: { end: string; start?: string; fiscal_year: number; fiscal_period: string; standard?: 'US GAAP' | 'IFRS'; values: Record<string, number | null>; derived?: string[] }[]
  transition?: { from: 'US GAAP' | 'IFRS'; to: 'US GAAP' | 'IFRS'; fiscal_year: number; end: string }
}
export interface USFinancialsData { ticker: string; name: string; cik: number; report: USReport }

// USDividends 是美股按财年的分红表（usstock.Dividends），years 从新到旧；每股股息已按 splits 统一到当前股本，splits_unchecked 表示没有读到日线、没有调整。
export interface USDividendYear { fiscal_year: number; end: string; per_share: number | null; growth: number | null; paid: number | null; net_income: number | null; payout: number | null; buyback: number | null }
export interface USDividends {
  ticker: string; name: string; cik: number; currency: string; currency_name: string
  splits: { date: string; factor: number }[]; splits_unchecked: boolean; years: USDividendYear[]
}

// HKFinancialLine 是港股财报的一行：key 是东方财富的标准项目代码，per_share 表示每股金额（其他行是金额）。
export interface HKFinancialLine { key: string; label: string; per_share?: boolean }
// HKFinancialPeriod 是港股的一个报告期，数值是财年内累计（资产负债表是期末值）；label 如 FY2027 中报，财年按财年结束的年份标注。
// 现金流量表的 rate 是由利润表反推的期末汇率，cny 表示没能换回原币、金额是人民币。
export interface HKFinancialPeriod {
  report_date: string; start_date?: string; report: string; fiscal_year: number; fiscal_period: string; label: string
  currency: string; currency_name: string; standard: string; rate?: number; cny?: boolean; values: Record<string, number | null>
}
export interface HKFinancialReport {
  statement: 'income' | 'balance' | 'cashflow'; lines: HKFinancialLine[]; periods: HKFinancialPeriod[]
  ttm?: { end: string; basis: string; fallback: boolean; values: Record<string, number | null> }
}
export interface HKFinancialsData {
  name: string; org_type: string; fiscal_year_end: string; currency: string; currency_name: string; standard: string
  report: HKFinancialReport
}

// QualityYear、QualitySummary、QualityRetention、QualityResult 与 quality 包的 JSON 一致：金额单位是元（美股为美元），比率单位是 %，缺失为 null。
export interface QualityYear {
  year: string; end: string; revenue: number | null; net_profit: number | null; parent_net_profit: number | null; deduct_net_profit: number | null
  roe: number | null; roe_source: string; roa: number | null; total_assets: number | null; total_equity: number | null; parent_equity: number | null
  debt_ratio: number | null; equity_multiplier: number | null; gross_margin: number | null; net_margin: number | null; cost_income_ratio: number | null
  operating_cash: number | null; cash_to_profit: number | null; deduct_ratio: number | null; capex: number | null; capex_to_profit: number | null
  interest_debt: number | null; debt_to_profit: number | null; dividends: number | null; retained: number | null; market_cap: number | null; market_cap_date: string
  shares: number | null; shares_date: string; share_factor: number | null; buyback: number | null; buyback_price: number | null
}
// QualityShareYear、QualityShareEvent、QualityBuybackProgram、QualityShares 是股本变化与回购（quality.ShareChange）。
export interface QualityShareYear {
  year: string; date: string; shares: number | null; factor: number | null; adjusted: number | null; change: number | null; direction?: 'diluted' | 'shrunk' | 'flat'
  buyback: number | null; buyback_price: number | null; pe: number | null; pb: number | null; pe_percentile: number | null; pb_percentile: number | null
}
export interface QualityShareEvent { date: string; kind: 'split' | 'reverse_split' | 'bonus'; ratio: number; detail: string }
export interface QualityBuybackProgram {
  notice_date: string; start_date: string; end_date: string; date: string; fiscal_year: string; status: string
  amount: number | null; shares: number | null; avg_price: number | null; purpose: string
}
export interface QualityShares {
  from_year: string; to_year: string; years: QualityShareYear[]; cagr: number | null; change: number | null; diluted: string[]; shrunk: string[]
  events: QualityShareEvent[]; buyback_total: number | null; buyback_years: string[]; programs: QualityBuybackProgram[]
  rule: string; buyback_rule: string; note?: string; notes: string[]
}
export interface QualitySummary {
  key: string; name: string; unit: string; samples: number; mean: number | null; min: number | null; min_year?: string; max: number | null
  std_dev: number | null; latest: number | null; latest_year?: string; cumulative: number | null; above?: number; threshold?: number; rule: string; note?: string
}
export interface QualityRetention {
  applicable: boolean; from_year: string; to_year: string; years: number; start_date: string; end_date: string
  start_market_cap: number | null; end_market_cap: number | null; market_cap_change: number | null; retained: number | null; per_dollar: number | null
  base_year: string; base_profit: number | null; latest_profit: number | null; incremental_retained: number | null; incremental_roe: number | null; rule: string; note?: string
}
export interface QualityPeerMetric {
  key: string; name: string; unit: string; value: number | null; samples: number; excluded: number; short: boolean
  median: number | null; rank: number | null; percentile: number | null; rule: string; note?: string
}
export interface QualityPeerItem {
  code: string; name: string; self: boolean; year?: string; financial?: boolean
  roe: number | null; gross_margin: number | null; net_margin: number | null; cash_to_profit: number | null; note?: string
}
export interface QualityPeers {
  scheme: string; scheme_label: string; industry_code: string; industry: string; date: string; data_date?: string
  year: string; total: number; available: number; missing_data: number
  metrics: QualityPeerMetric[]; items: QualityPeerItem[]; notes: string[]
}
export interface QualityResult {
  code: string; name: string; industry: string; market: 'cn' | 'us'; currency: string; company_type: string; financial: boolean; source: string
  from_year: string; to_year: string; expected: number; short: boolean; missing: string[]
  years: QualityYear[]; summaries: QualitySummary[]; retention: QualityRetention; shares: QualityShares
  peers?: QualityPeers | null; peers_note?: string; notes: string[]; disclaimer: string
}

// 模拟投资（GET /api/v1/simulate），和 sec simulate --json 的输出一致，见 backtest/hold.go。
export interface HoldOrder { date: string; shares: number; cash: number; price: number; at_open: boolean }
export interface HoldFees { cash: number; commission: number; min_commission: number; stamp_tax: number; slippage: number }
export interface HoldOptions { fees: HoldFees; reinvest: boolean; tax: string; lot: number }
export interface HoldSummary extends BacktestPerformance {
  begin: string; end: string; buy_price: number; invested: number; initial_shares: number; final_shares: number; final_close: number; final_cash: number
  dividends: number; reinvested: number; fees: number; price_gain: number; yield_on_cost: number; sell_fee: number; liquidation_value: number; tax: string
  dividends_after_tax?: number; tax_paid?: number; tax_note?: string
}
export interface HoldYear { year: string; begin_equity: number; end_equity: number; return: number; dividends: number; bonus_shares: number; end_shares: number; end_close: number; tax?: number }
export interface HoldEvent { date: string; type: 'buy' | 'dividend' | 'bonus' | 'split' | 'reinvest'; shares: number; shares_after: number; price: number; amount: number; fee: number; tax?: number; cash_after: number; note: string; source: string }
export interface HoldPoint { date: string; equity: number; shares: number; cash: number; close: number; dividends_cum: number }
export interface HoldResult {
  order: HoldOrder; options: HoldOptions; summary: HoldSummary; years: HoldYear[]; ledger: HoldEvent[]; curve: HoldPoint[]
  reference: BacktestPerformance | null; reference_curve?: { date: string; equity: number }[]; warnings: string[]
}
export interface SimulateResponse { ex_code: string; name: string; currency: string; result: HoldResult }
