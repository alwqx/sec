import { useCallback, useMemo, useState, type FormEvent } from 'react'
import { macroCatalog, macroCompare, macroCrossAsset, macroData } from '../api'
import { useResource } from '../hooks/useResource'
import {
  comparisonSpreadText,
  crossAssetCellText,
  crossAssetMacroText,
  crossAssetSessionText,
  computeQuickRange,
  formatMacroPeriod,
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
  splitSpecs,
  summaryValueText,
  toInputPeriod,
} from '../macroStatus'
import type { CrossAssetMacro, CrossAssetResult, MacroCatalog, MacroComparison, MacroComparisonValue, MacroDataset, MacroIndicator, MacroObservation, MacroSeries, MacroSeriesSummary } from '../types'
import Bond from './Bond'
import BondChart from './BondChart'
import PageActions from './PageActions'
import Pagination from './Pagination'
import ResourceState from './ResourceState'

const regions = [{ id: 'cn', title: '中国' }, { id: 'us', title: '美国' }] as const

const measureLabels: Record<string, string> = {
  level: '水平', ytd_level: '年初累计', yoy_percent: '同比', mom_percent: '环比', qoq_percent: '环比', ytd_yoy_percent: '累计同比',
  qoq_annualized_percent: '环比年化', yoy_index: '同比指数', mom_index: '环比指数', qoq_index: '环比指数', monthly_flow: '当月增量', ytd_flow: '年初累计增量',
  diffusion_index: '扩散指数', rate: '利率', change: '变化', yield: '收益率', yield_to_maturity: '到期收益率', par_yield: '平价收益率',
  lower_bound: '下限', upper_bound: '上限', lower_change: '下限变化', upper_change: '上限变化', change_lower: '幅度下界', change_upper: '幅度上界',
  daily: '当日', month_to_date: '月累计', fiscal_year_to_date: '财年累计',
  index: '指数', count: '数量', yoy_change: '同比变化', mom_change: '环比变化', qoq_change: '环比变化', monthly_change: '月度变化', weekly_change: '周变化', mom_percentage_points: '较上月变化', qoq_percentage_points: '较上季变化', yoy_percentage_points: '较上年变化',
  previous_month_change: '较上月变化', previous_observation_change: '较前次变化', adjustment_change: '调整幅度', four_week_average: '四周均值', monthly_flow_derived: '当月增量（差额近似）', reported_level: '报告值', reported_yoy_percent: '报告同比', ytd_real_yoy_percent: '累计实际同比', ytd_yoy_index: '累计同比指数',
  receipts: '收入', outlays: '支出', surplus_or_deficit: '盈余/赤字', deficit_positive: '赤字（正数）', fytd_receipts: '财年累计收入', fytd_outlays: '财年累计支出', fytd_surplus_or_deficit: '财年累计盈余/赤字', fytd_deficit_positive: '财年累计赤字（正数）',
  issues_total: '发行合计', redemptions_total: '赎回合计', net_recorded_issuance: '净记账发行', awarded_rate: '中标利率', offering: '发行额', price_per_100: '百元面值价格', total_accepted: '总中标', competitive_accepted: '竞争性中标', noncompetitive_accepted: '非竞争性中标', soma_accepted: 'SOMA', fima_noncompetitive_accepted: 'FIMA非竞争性', direct_bidder_accepted: '直接投标人', indirect_bidder_accepted: '间接投标人', primary_dealer_accepted: '一级交易商',
  ratio_percent: '总市值/GDP', trailing_four_quarter_sum: '近四季合计', trailing_four_quarter_average: '近四季均值',
}
const unitLabels: Record<string, string> = {
  percent: '%', percentage_points: '百分点', basis_points: '基点', index: '指数', CNY_100_million: '亿元', USD_100_million: '亿美元',
  USD_million: '百万美元', USD_billion: '十亿美元', USD: '美元', USD_per_hour: '美元/小时', USD_per_100_par: '美元/百元面值', CNY_per_person: '元/人',
  housing_units: '套', housing_units_thousand: '千套', hours_per_week: '小时/周', claims: '件', persons: '人', jobs_thousand: '千个', square_meters_10000: '万平方米',
  tonnes_10000: '万吨', kWh_100_million: '亿千瓦时',
}
const unitText = (unit: string) => unitLabels[unit] ?? unit
// 部分序列的定义是来源代码（GDPC1、offering_amt），这时只显示口径名称，代码留在序列ID里。
function seriesName(series: MacroSeries) {
  const measure = measureLabels[series.measure] ?? series.measure
  if (!/[\s\u4e00-\u9fff]/.test(series.definition)) return measure
  return series.definition.includes(measure) ? series.definition : `${series.definition} · ${measure}`
}
const valueText = (value: number | null) => value === null ? '—' : value.toLocaleString('zh-CN', { maximumFractionDigits: 6 })
const tickText = (value: number) => value.toLocaleString('zh-CN', { notation: 'compact', maximumFractionDigits: 2 })

function eventText(data: MacroDataset, id?: string) {
  if (!id) return ''
  const event = [...(data.events ?? []), ...(data.policy_events ?? [])].find(item => item.id === id)
  if (!event) return id
  return [event.scope, event.cusip, event.security_type, event.security_term].filter(Boolean).join(' ')
}

// 月份用文本框：WKWebView 不支持 type="month"。命令使用 YYYYMM、YYYYQ1、YYYYMMDD。
const inputType = { month: 'text', date: 'date', quarter: 'text' } as const
const placeholders = { month: '2026-01', date: undefined, quarter: '2026Q1' } as const
const quickRanges = {
  date: [[30, '近1个月'], [90, '近3个月'], [365, '近1年']],
  month: [[365, '近1年'], [1095, '近3年'], [1825, '近5年']],
  quarter: [[730, '近2年'], [1825, '近5年'], [3650, '近10年']],
} as const

// 逐券拍卖、准备金率这类事件之间不是连续序列，同一日期有多条记录时也无法连线。
function isEventSeries(data: MacroDataset, rows: MacroObservation[]) {
  if (data.events?.length || data.policy_events?.length) return true
  return new Set(rows.map(item => item.period)).size < rows.length
}

function SeriesHistory({ data, series }: { data: MacroDataset; series: MacroSeries }) {
  const [page, setPage] = useState(1)
  const rows = useMemo(() => data.observations.filter(item => item.series_id === series.id).sort((a, b) => a.period.localeCompare(b.period)), [data, series.id])
  const unit = unitText(series.unit)
  const hasEvents = rows.some(item => item.event_id)
  const source = [...rows].reverse().find(item => item.source)?.source
  const attribution = seriesAttribution(series)
  const restricted = isRestrictedCopyright(series.copyright)
  const staleText = staleNotice(series)
  const pageSize = 30, shown = [...rows].reverse().slice((page - 1) * pageSize, page * pageSize)
  return <section className="page-panel" aria-label="序列走势与明细">
    <div className="section-caption"><span>{seriesName(series)}（{unit}）</span><span>{series.value_origin === 'official' ? '官方值' : '计算值'} · {series.id}</span></div>
    <p className="data-note">{seriesBasisDetail(series)}</p>
    {staleText && <div className="macro-stale-notice" role="status"><strong>数据时效提示：</strong>{staleText}</div>}
    {attribution && <p className="data-note">发布机构：{attribution}{series.source_url ? ` · 官方说明：${series.source_url}` : ''}</p>}
    {!attribution && series.source_url && <p className="data-note">官方说明：{series.source_url}</p>}
    {series.copyright && (restricted
      ? <div className="macro-copyright-notice" role="note"><strong>版权与引用声明：</strong>{series.copyright}</div>
      : <p className="data-note">版权与引用说明：{series.copyright}</p>)}
    {series.base_period_note && <p className="data-note">基期说明：{series.base_period_note}</p>}
    {series.breaks && series.breaks.length > 0 && <div className="macro-stale-notice" role="note">
      <strong>统计断点与可比性说明：</strong>
      {series.breaks.map((item, index) => (
        <span key={`${item.period ?? item.kind}-${index}`}>
          {index > 0 ? '；' : ''}
          {item.period ? `[${formatMacroPeriod(item.period)}] ` : ''}{item.summary}（{item.comparable ? '总量可跨期比较' : '跨期不可直接拼接'}）
        </span>
      ))}
    </div>}
    {series.formula && <p className="data-note">计算方式：{series.formula}</p>}
    {series.coverage && <p className="data-note">范围：{series.coverage}</p>}
    {isEventSeries(data, rows)
      ? <p className="data-note">这是事件型数据，各事件不是连续序列，因此不绘制走势，请查看下方明细。</p>
      : <BondChart key={series.id} title={seriesName(series)} points={rows.map(item => ({ label: item.period, value: item.value }))} format={value => `${valueText(value)} ${unit}`} tick={tickText} minPadding={0} emptyText="此区间暂无可用数据" valueLabel={`单位${unit}`} axisLabel="所属期" />}
    <div className="table-scroll"><table className="data-table"><thead><tr><th>所属期</th>{hasEvents && <th>事件</th>}<th className="num-col">数值</th><th>状态</th><th>公布时间</th><th>说明</th></tr></thead>
      <tbody>{shown.map((item, index) => <tr key={`${item.period}-${item.event_id ?? index}`}><td className="mono">{item.period}</td>{hasEvents && <td>{eventText(data, item.event_id)}</td>}<td className="num-col">{valueText(item.value)}</td><td>{observationStatus(item)}</td><td className="mono">{item.published_at ?? item.published_date ?? '—'}</td><td>{observationNoteText(item)}</td></tr>)}</tbody></table></div>
    <Pagination page={page} total={rows.length} hasMore={page * pageSize < rows.length} loading={false} onPage={setPage} />
    {source && <p className="data-note">抓取来源：{source}</p>}
  </section>
}

// SummaryCells 显示后端计算的前值、较前值和近期窗口变化；不计算时显示原因，不在前端自行相减。
function SummaryCells({ summary }: { summary?: MacroSeriesSummary }) {
  if (!summary) return <><td className="num-col">—</td><td className="num-col">—</td><td className="num-col">—</td></>
  const previous = summary.previous, recent = summary.recent
  const notes = [...(summary.notes ?? []), previous.note, recent.note].filter((item, index, list): item is string => !!item && list.indexOf(item) === index)
  return <>
    <td className="num-col" title={previous.base?.period}>{summaryValueText(previous.base)}{previous.base ? <span className="data-note">（{previous.base.period}）</span> : null}</td>
    <td className={previous.change === null ? 'num-col data-note' : 'num-col'}>{summaryChangeText(previous)}</td>
    <td className={recent.change === null ? 'num-col data-note' : 'num-col'} title={notes.join('；') || undefined}>
      {summary.window_label}{recent.base && recent.change !== null ? `（较 ${recent.base.period}）` : ''} {summaryChangeText(recent)}
      {notes.length > 0 && <span className="data-note">（{notes.join('；')}）</span>}
    </td>
  </>
}

function DatasetView({ data, selectedID, onSelect, filter, onFilter }: { data: MacroDataset; selectedID: string; onSelect: (id: string) => void; filter: string; onFilter: (value: string) => void }) {
  // 同一最新所属期有多条有值记录时，不任取其一作为最新值。
  const latest = useMemo(() => {
    const result = new Map<string, { item: MacroObservation; count: number }>()
    for (const item of data.observations) {
      if (item.value === null) continue
      const current = result.get(item.series_id)
      if (!current || item.period > current.item.period) result.set(item.series_id, { item, count: 1 })
      else if (item.period === current.item.period) current.count++
    }
    return result
  }, [data])
  const summaries = useMemo(() => new Map((data.summary ?? []).map(item => [item.series_id, item])), [data])
  // 查询窗口内没有观测的序列定义只说明口径，不进入列表。
  const withData = useMemo(() => data.series.filter(series => data.observations.some(item => item.series_id === series.id)), [data])
  const keyword = filter.trim().toLowerCase()
  const visible = keyword ? withData.filter(series => `${seriesName(series)} ${series.id}`.toLowerCase().includes(keyword)) : withData
  const selected = withData.find(series => series.id === selectedID) ?? withData[0]
  const anyStale = withData.some(series => series.stale)
  if (!withData.length) return <section className="page-panel"><div className="empty-state">所选区间没有数据，请调整日期。不代表数值为零。</div></section>
  return <>
    <section className="page-panel" aria-label="序列列表">
      <div className="section-toolbar"><h2>序列</h2><span className="data-note">{data.begin} 至 {data.end} · {withData.length} 条序列 · {data.observations.length} 条观测{anyStale ? ' · 部分序列可能滞后' : ''}</span>
        {withData.length > 8 && <input aria-label="筛选序列" placeholder="筛选序列名称" value={filter} onChange={event => onFilter(event.target.value)} />}</div>
      <div className="table-scroll macro-series"><table className="data-table"><thead><tr><th>序列</th><th className="num-col">最新值</th><th>单位</th><th>所属期</th><th className="num-col">前值</th><th className="num-col">较前值</th><th className="num-col">近期变化</th><th>发布机构</th><th>统计口径</th></tr></thead>
        <tbody>{visible.map(series => { const entry = latest.get(series.id); return <tr key={series.id} aria-selected={series.id === selected?.id}>
          <td>
            <button className="text-link" aria-pressed={series.id === selected?.id} title={series.id} onClick={() => onSelect(series.id)}>{seriesName(series)}</button>
            {series.stale && <span className="macro-warn-badge">数据滞后</span>}
            {hasNonComparableBreak(series) && <span className="macro-warn-badge">口径断点</span>}
            {isRestrictedCopyright(series.copyright) && <span className="macro-copyright-badge">版权声明</span>}
          </td>
          <td className="num-col cell-strong">{!entry ? '—' : entry.count > 1 ? '多个事件' : `${valueText(entry.item.value)}${preliminaryLabel(entry.item) ? `（${preliminaryLabel(entry.item)}）` : ''}`}</td><td>{unitText(series.unit)}</td><td className="mono">{entry?.item.period ?? '—'}</td><SummaryCells summary={summaries.get(series.id)} /><td className="macro-publisher-cell">{seriesPublisherShort(series)}</td><td className="macro-basis-cell">{seriesBasisSummary(series)}</td></tr> })}</tbody></table></div>
      {!visible.length && <div className="empty-state">没有匹配的序列</div>}
    </section>
    {selected && <SeriesHistory key={selected.id} data={data} series={selected} />}
  </>
}

interface Query { begin: string; end: string; options: Record<string, string>; refresh: boolean }

function IndicatorView({ indicator }: { indicator: MacroIndicator }) {
  const initialEnd = indicator.latest_end ?? ''
  const [query, setQuery] = useState<Query>({ begin: indicator.default_begin ?? '', end: initialEnd, options: {}, refresh: false })
  const [draft, setDraft] = useState({ begin: toInputPeriod(indicator.period, indicator.default_begin ?? ''), end: toInputPeriod(indicator.period, initialEnd) })
  const [validation, setValidation] = useState('')
  const [rangeNotice, setRangeNotice] = useState('')
  // 查询期间数据会被清空，选中序列和筛选放在这一层，换指标时才重置。
  const [selectedID, setSelectedID] = useState('')
  const [filter, setFilter] = useState('')
  const load = useCallback(async (signal: AbortSignal) => {
    const params: Record<string, string> = { region: indicator.region, command: indicator.command, ...query.options }
    if (query.begin) params.begin = query.begin
    if (query.end) params.end = query.end
    if (query.refresh) params.refresh = 'true'
    const data = await macroData(params, signal)
    // 只回填仍为空的输入框，不覆盖用户正在输入的日期。
    setDraft(current => ({ begin: current.begin || toInputPeriod(indicator.period, data.begin), end: current.end || toInputPeriod(indicator.period, data.end) }))
    return data
  }, [indicator, query])
  const resource = useResource(load)
  // 提交当前输入的日期和选项；格式不对或越界时由前端拦截或按最早可用期截断，不触发越界 502。
  const apply = (options: Record<string, string>) => {
    const resolved = resolveIndicatorRange(indicator, draft.begin, draft.end)
    if (!resolved.ok) {
      setValidation(resolved.error)
      setRangeNotice('')
      return
    }
    setValidation('')
    setRangeNotice(resolved.notice)
    setDraft({
      begin: resolved.begin ? toInputPeriod(indicator.period, resolved.begin) : '',
      end: resolved.end ? toInputPeriod(indicator.period, resolved.end) : '',
    })
    setQuery({ begin: resolved.begin, end: resolved.end, options, refresh: false })
  }
  const submit = (event: FormEvent) => {
    event.preventDefault()
    apply(query.options)
  }
  const quick = (days: number) => {
    const { begin, end, notice } = computeQuickRange(indicator, days)
    setValidation('')
    setRangeNotice(notice)
    setDraft({ begin: toInputPeriod(indicator.period, begin), end: toInputPeriod(indicator.period, end) })
    setQuery({ ...query, begin, end, refresh: false })
  }
  const rangeHint = [
    indicator.earliest_begin ? `最早可用期：${formatMacroPeriod(indicator.earliest_begin)}` : '',
    indicator.latest_end ? `历史截至：${formatMacroPeriod(indicator.latest_end)}` : '',
    indicator.max_days ? `单次跨度上限：${indicator.max_days} 天` : '',
  ].filter(Boolean).join(' · ')
  const inputProps = { type: inputType[indicator.period], placeholder: placeholders[indicator.period] }
  return <div className="bond-page">
    <section className="page-panel" aria-label={`${indicator.title}查询`}>
      <form className="section-toolbar bond-range-form" onSubmit={submit}>
        <label>开始<input aria-label="开始" {...inputProps} value={draft.begin} onChange={event => setDraft({ ...draft, begin: event.target.value })} /></label>
        <label>结束<input aria-label="结束" {...inputProps} value={draft.end} onChange={event => setDraft({ ...draft, end: event.target.value })} /></label>
        {indicator.options?.map(option => option.values
          ? <label key={option.flag}>{option.label}<select aria-label={option.label} value={query.options[option.flag] ?? option.values[0].value} onChange={event => apply({ ...query.options, [option.flag]: event.target.value })}>{option.values.map(item => <option key={item.value} value={item.value}>{item.label}</option>)}</select></label>
          : <label key={option.flag}><input type="checkbox" checked={query.options[option.flag] === 'true'} onChange={event => apply({ ...query.options, [option.flag]: event.target.checked ? 'true' : '' })} />{option.label}</label>)}
        <button className="primary-button" type="submit">查询</button>
        <PageActions><button type="button" disabled={resource.loading} onClick={() => { setValidation(''); setQuery({ ...query, refresh: true }) }}>刷新</button></PageActions>
      </form>
      <div className="bond-quick-ranges">
        <span className="data-note">快捷区间</span>
        {quickRanges[indicator.period].map(([days, label]) => <button key={days} type="button" onClick={() => quick(days)}>{label}</button>)}
        {rangeHint && <span className="data-note">{rangeHint}</span>}
      </div>
      {rangeNotice && <div className="macro-range-notice" role="status">{rangeNotice}</div>}
      {validation && <div className="error" role="alert">{validation}</div>}
    </section>
    <ResourceState {...resource} retry={resource.reload} />
    {resource.data && <DatasetView data={resource.data} selectedID={selectedID} onSelect={setSelectedID} filter={filter} onFilter={setFilter} />}
  </div>
}

const seasonalShort: Record<string, string> = { 'seasonally-adjusted': '季调', 'not-seasonally-adjusted': '未季调' }

function ComparisonRows({ item }: { item: MacroComparison }) {
  const rows: { side: string; value: MacroComparisonValue }[] = [
    ...item.cn_values.map(value => ({ side: '中国', value })),
    ...item.us_values.map(value => ({ side: '美国', value })),
  ]
  return <>{rows.map(({ side, value }, index) => {
    const summary = value.summary
    return <tr key={`${item.id}-${value.series_id}`}>
      {index === 0 && <td rowSpan={rows.length}>{item.title}{item.comparable ? <span className="macro-warn-badge">可比</span> : <span className="macro-copyright-badge">口径不同</span>}</td>}
      <td>{side}</td>
      <td title={value.series_id}>{value.label}{value.stale && <span className="macro-warn-badge">数据滞后</span>}</td>
      {value.error || !summary
        ? <td colSpan={4} className="data-note">查询失败：{value.error || '没有摘要'}</td>
        : <><td>{summary.latest?.period ?? '—'}</td><td>{summaryValueText(summary.latest)} {value.unit ? unitText(value.unit) : ''}</td>
          <td className={summary.previous.change === null ? 'data-note' : undefined}>{summaryChangeText(summary.previous)}</td>
          <td className={summary.recent.change === null ? 'data-note' : undefined}>{summary.window_label} {summaryChangeText(summary.recent)}</td></>}
      <td>{seasonalShort[value.seasonal_adjustment ?? ''] ?? value.seasonal_adjustment ?? '—'}</td>
      {index === 0 && <td rowSpan={rows.length} className={item.spread ? undefined : 'data-note'}>{comparisonSpreadText(item)}{item.spread?.note ? <span className="data-note">（{item.spread.note}）</span> : null}</td>}
    </tr>
  })}</>
}

// CompareView 并排展示中美配对；可比性、差值和高低都由后端决定，口径不同的配对只并排、不相减。
function CompareView() {
  const [refresh, setRefresh] = useState(false)
  const load = useCallback((signal: AbortSignal) => macroCompare(refresh ? { refresh: 'true' } : {}, signal), [refresh])
  const resource = useResource(load)
  return <div className="bond-page">
    <section className="page-panel" aria-label="中美对照说明">
      <div className="section-toolbar"><span className="data-note">并发查询中美指标，首次加载需十几秒。差值保留 2 位小数，相差不足 0.005 时视为基本持平。中美差值 = 中国 − 美国，只对口径可比的配对按同一所属期计算。</span>
        <PageActions><button type="button" disabled={resource.loading} onClick={() => refresh ? resource.reload() : setRefresh(true)}>刷新</button></PageActions></div>
    </section>
    <ResourceState {...resource} retry={resource.reload} />
    {resource.data && <>
      <section className="page-panel" aria-label="中美对照">
        <div className="table-scroll"><table className="data-table"><thead><tr><th>对照</th><th>地区</th><th>序列</th><th>所属期</th><th>最新值</th><th>较前值</th><th>近期变化</th><th>季调</th><th>中美差值</th></tr></thead>
          <tbody>{resource.data.items.map(item => <ComparisonRows key={item.id} item={item} />)}</tbody></table></div>
      </section>
      <section className="page-panel" aria-label="口径差异说明">
        <div className="section-caption"><span>口径差异说明</span></div>
        {resource.data.items.map(item => <p key={item.id} className="data-note"><strong>{item.title}：</strong>{item.methodology}
          {!item.comparable && <><br /><strong>不可直接比较：</strong>{item.not_comparable_reason}。只并排展示，不计算中美差值、不比较高低。</>}</p>)}
      </section>
    </>}
  </div>
}

// 跨资产页最多展示的行数和每条宏观序列的公布记录数，更早的用 CLI --json 查看。
const crossAssetRowLimit = 120
const crossAssetReleaseLimit = 12

interface CrossAssetQueryState { assets: string[]; macros: string[]; begin: string; end: string; refresh: boolean }

function CrossAssetReleases({ macro }: { macro: CrossAssetMacro }) {
  const recent = macro.releases.slice(-crossAssetReleaseLimit).reverse()
  return <section className="page-panel" aria-label={`${macro.id} 公布时点`}>
    <div className="section-caption"><span title={macro.series_id}>{macro.id} · {macro.series_id}</span><span>{macro.aligned_count} 期按公布时点对齐 · {macro.excluded_count} 期未参与</span></div>
    {macro.publication_basis && <p className="data-note">公布日依据：{macro.publication_basis}</p>}
    {macro.excluded_reasons?.map(reason => <p key={reason} className="data-note">未参与：{reason}</p>)}
    {recent.length > 0 && <div className="table-scroll"><table className="data-table"><thead><tr><th>所属期</th><th className="num-col">数值</th><th>公布日</th><th>可得时刻依据</th><th>相对锚市场</th></tr></thead>
      <tbody>{recent.map((release, index) => <tr key={`${index}-${release.period}`}>
        <td className="mono">{formatMacroPeriod(release.period)}</td><td className="num-col">{release.value}{release.preliminary ? '（初）' : ''}</td><td className="mono">{release.published_date ?? '—'}</td>
        <td>{availableBasisLabels[release.available_at_basis ?? ''] ?? '—'}</td>
        <td className={release.aligned ? undefined : 'data-note'}>{crossAssetSessionText(release)}</td></tr>)}</tbody></table></div>}
  </section>
}

const availableBasisLabels: Record<string, string> = { published_at: '来源给出时刻', release_time: '惯例发布时刻', end_of_day: '只知日期，按当日结束计' }

function CrossAssetTable({ data }: { data: CrossAssetResult }) {
  const rows = data.rows.slice(-crossAssetRowLimit).reverse()
  if (!data.rows.length) return <section className="page-panel"><div className="empty-state">锚资产在所选区间没有交易日数据。</div></section>
  return <section className="page-panel" aria-label="跨资产对齐">
    <div className="section-toolbar"><h2>对齐结果</h2><span className="data-note">{data.begin} 至 {data.end} · 锚：{data.anchor} · {data.rows.length} 行{data.rows.length > crossAssetRowLimit ? `（显示最近 ${crossAssetRowLimit} 行）` : ''}</span></div>
    <div className="table-scroll"><table className="data-table"><thead><tr><th>日期</th>
      {data.assets.map(asset => <th key={asset.id} title={`${asset.source}${asset.note ? `；${asset.note}` : ''}`}>{asset.label}</th>)}
      {data.macros.map(macro => <th key={macro.id} title={macro.definition}>{macro.id}</th>)}</tr></thead>
      <tbody>{rows.map(row => <tr key={row.date}><td>{row.date}</td>
        {row.assets.map(cell => <td key={cell.asset_id}>{crossAssetCellText(cell, row.date)}</td>)}
        {row.macros.map(cell => <td key={cell.macro_id} title={cell.published_date ? `公布日 ${cell.published_date}，${cell.effective_date} 生效` : undefined}>{crossAssetMacroText(cell)}</td>)}</tr>)}</tbody></table></div>
  </section>
}

// CrossAssetView 联合观察宏观与资产；对齐、生效日和排除原因都由后端计算，前端只展示。
function CrossAssetView() {
  const [draft, setDraft] = useState({ assets: 'stock:600519 fx:USD/CNY gold:Au99.99', macros: 'cn/lpr us/effr', begin: '', end: '' })
  const [query, setQuery] = useState<CrossAssetQueryState>({ assets: splitSpecs(draft.assets), macros: splitSpecs(draft.macros), begin: '', end: '', refresh: false })
  const [validation, setValidation] = useState('')
  const load = useCallback((signal: AbortSignal) => macroCrossAsset(query, signal), [query])
  const resource = useResource(load)
  const submit = (event: FormEvent) => {
    event.preventDefault()
    const assets = splitSpecs(draft.assets)
    if (!assets.length) {
      setValidation('至少填写一个资产，第一个是对齐的锚')
      return
    }
    setValidation('')
    setQuery({ assets, macros: splitSpecs(draft.macros), begin: draft.begin.replace(/-/g, ''), end: draft.end.replace(/-/g, ''), refresh: false })
  }
  return <div className="bond-page">
    <section className="page-panel" aria-label="跨资产查询">
      <form className="section-toolbar bond-range-form" onSubmit={submit}>
        <label>资产<input aria-label="资产" size={36} value={draft.assets} onChange={event => setDraft({ ...draft, assets: event.target.value })} /></label>
        <label>宏观<input aria-label="宏观" size={28} value={draft.macros} onChange={event => setDraft({ ...draft, macros: event.target.value })} /></label>
        <label>开始<input aria-label="开始" type="date" value={draft.begin} onChange={event => setDraft({ ...draft, begin: event.target.value })} /></label>
        <label>结束<input aria-label="结束" type="date" value={draft.end} onChange={event => setDraft({ ...draft, end: event.target.value })} /></label>
        <button className="primary-button" type="submit">查询</button>
        <PageActions><button type="button" disabled={resource.loading} onClick={() => setQuery({ ...query, refresh: true })}>刷新</button></PageActions>
      </form>
      <p className="data-note">资产写法：stock:代码（沪深、港股、美股）、fx:USD/CNY 或 fx:USD/HKD（纽约 12:00）、gold:Au99.99、bond:10y（美债），第一个是锚，每行是它的交易日；宏观写法 region/command[:series_id]，如 us/effr、cn/money:cn.m2.pbc-m2.yoy_percent。默认区间为最近一年。</p>
      {validation && <div className="error" role="alert">{validation}</div>}
    </section>
    <ResourceState {...resource} retry={resource.reload} />
    {resource.data && <>
      <CrossAssetTable data={resource.data} />
      {resource.data.macros.map(macro => <CrossAssetReleases key={macro.id} macro={macro} />)}
      <section className="page-panel" aria-label="对齐说明">
        <div className="section-caption"><span>对齐说明</span></div>
        {resource.data.notes.map(note => <p key={note} className="data-note">{note}</p>)}
        {resource.data.markets.map(market => <p key={market.id} className="data-note"><strong>{market.name}：</strong>{market.basis}（{market.zone} {market.observation_time}）</p>)}
        {resource.data.assets.filter(asset => asset.note).map(asset => <p key={asset.id} className="data-note"><strong>{asset.label}：</strong>{asset.note}</p>)}
      </section>
    </>}
  </div>
}

function MacroBrowser({ catalog }: { catalog: MacroCatalog }) {
  const [region, setRegion] = useState<'cn' | 'us'>('cn')
  const [view, setView] = useState<'indicator' | 'compare' | 'cross'>('indicator')
  const browsing = view === 'indicator'
  const [selected, setSelected] = useState<Record<string, string>>({ cn: 'gdp', us: 'gdp' })
  const items = catalog.indicators.filter(item => item.region === region)
  const indicator = items.find(item => item.command === selected[region]) ?? items[0]
  return <div className="macro-page">
    <nav className="page-panel macro-menu" aria-label="宏观指标">
      <div className="segmented" role="group" aria-label="国家">{regions.map(item => <button key={item.id} aria-pressed={browsing && region === item.id} onClick={() => { setRegion(item.id); setView('indicator') }}>{item.title}</button>)}
        <button aria-pressed={view === 'compare'} onClick={() => setView('compare')}>中美对照</button>
        <button aria-pressed={view === 'cross'} onClick={() => setView('cross')}>跨资产</button></div>
      {browsing && catalog.categories.map(category => { const list = items.filter(item => item.category === category.id); return <div key={category.id} className="macro-category">
        <h2>{category.title}</h2>
        {list.map(item => <button key={item.command} aria-current={item === indicator ? 'true' : undefined} onClick={() => setSelected({ ...selected, [region]: item.command })}>{item.title}</button>)}
      </div> })}
    </nav>
    {view === 'compare'
      ? <div className="macro-content">
        <div className="section-caption"><span>中美对照</span><span>sec macro compare</span></div>
        <CompareView />
      </div>
      : view === 'cross' ? <div className="macro-content">
        <div className="section-caption"><span>跨资产联合观察</span><span>sec macro cross-asset</span></div>
        <CrossAssetView />
      </div>
      : <div className="macro-content">
        <div className="section-caption"><span>{regions.find(item => item.id === region)?.title} · {indicator.title}</span><span>sec macro {region} {indicator.command}</span></div>
        {region === 'us' && indicator.command === 'treasury' ? <Bond /> : <IndicatorView key={`${region}/${indicator.command}`} indicator={indicator} />}
      </div>}
  </div>
}

export default function Macro() {
  const resource = useResource(macroCatalog)
  return <>
    <ResourceState {...resource} retry={resource.reload} />
    {resource.data && <MacroBrowser catalog={resource.data} />}
  </>
}
