import { useCallback, useMemo, useState, type FormEvent } from 'react'
import { history } from '../api'
import { useResource } from '../hooks/useResource'
import ResourceState from './ResourceState'
import CandlestickChart from './CandlestickChart'
import { frequencies, marketToday, monthsAgo, rangeLabel, type Frequency } from '../marketDate'

const adjustments = { bfq: '不复权', ratio: '等比前复权', qfq: '前复权', hfq: '后复权' }
const maPeriods = [5, 10, 20, 60]
type Adjustment = keyof typeof adjustments

function recentRange(months: number) {
  return { begin: monthsAgo(months), end: marketToday(), fq: 'bfq' as Adjustment }
}

function LoadedHistory({ code }: { code: string }) {
  const [freq, setFreq] = useState<Frequency>('day')
  const [filters, setFilters] = useState(() => recentRange(3))
  const [draft, setDraft] = useState(filters)
  const [validation, setValidation] = useState('')
  // 指标随行情一次取回，切换时不重新请求，图表也不会滚回最新交易日。
  const load = useCallback((signal: AbortSignal) => history(code, { ...filters, freq, ma: maPeriods.join(','), boll: '20,2' }, signal), [code, filters, freq])
  const [shown, setShown] = useState<string[]>([])
  const resource = useResource(load)
  const apply = (next: typeof filters) => {
    setValidation('')
    setFilters(next)
    if (next.begin === filters.begin && next.end === filters.end && next.fq === filters.fq) resource.reload()
  }
  const submit = (event: FormEvent) => {
    event.preventDefault()
    if (!draft.begin || !draft.end) { setValidation('请选择开始和结束日期'); return }
    if (draft.begin > draft.end) { setValidation('开始日期不能晚于结束日期'); return }
    const limit = new Date(`${draft.begin}T00:00:00Z`)
    limit.setUTCFullYear(limit.getUTCFullYear() + frequencies[freq].maxYears)
    if (draft.begin < '1990-01-01' || draft.end > marketToday() || draft.end > limit.toISOString().slice(0, 10)) {
      setValidation(`日期范围须在 1990 年至今日之间，${frequencies[freq].title}单次最多 ${frequencies[freq].maxYears} 年`); return
    }
    apply(draft)
  }
  const changeFreq = (next: Frequency) => {
    if (next === freq) return
    const range = { ...recentRange(frequencies[next].months), fq: filters.fq }
    setValidation('')
    setFreq(next)
    setDraft(range)
    setFilters(range)
  }
  const quickRange = (months: number) => {
    const next = { ...recentRange(months), fq: filters.fq }
    setDraft(next)
    apply(next)
  }
  // 保持历史数据引用稳定，避免实时行情刷新时触发 K 线自动滚回最新交易日。
  const results = resource.data?.results
  const keep = useMemo(() => (results ?? []).map(item => [item.open, item.close, item.high, item.low].every(Number.isFinite)), [results])
  const values = useMemo(() => (results ?? []).filter((_, index) => keep[index]), [results, keep])
  const overlays = useMemo(() => (resource.data?.overlays ?? [])
    .filter(overlay => shown.includes(overlay.kind === 'boll' ? 'BOLL' : overlay.label))
    .map(overlay => ({ ...overlay, values: overlay.values.filter((_, index) => keep[index]) })), [resource.data, shown, keep])
  const toggle = (name: string) => setShown(current => current.includes(name) ? current.filter(item => item !== name) : [...current, name])
  const today = marketToday()
  const activeMonths = filters.end === today
    ? frequencies[freq].ranges.find(months => filters.begin === monthsAgo(months)) ?? null
    : null
  const changeFq = (fq: Adjustment) => {
    const next = { ...filters, fq }
    setDraft(current => ({ ...current, fq }))
    apply(next)
  }
  const indicatorClass = (name: string) => name === 'BOLL' ? 'boll' : name.toLowerCase()
  return <section className="history-section card" aria-label="历史行情与 K 线">
    <div className="history-toolbar">
      <div className="history-toolbar-controls">
        <div className="segmented" role="group" aria-label="K 线周期">
          {(Object.keys(frequencies) as Frequency[]).map(item => (
            <button key={item} type="button" aria-pressed={freq === item} onClick={() => changeFreq(item)}>{frequencies[item].title}</button>
          ))}
        </div>
        <div className="segmented" role="group" aria-label="历史行情快捷区间">
          {frequencies[freq].ranges.map(months => (
            <button key={months} type="button" aria-pressed={activeMonths === months} onClick={() => quickRange(months)}>{rangeLabel(months)}</button>
          ))}
        </div>
        <select className="history-fq-select" aria-label="历史行情复权方式" value={filters.fq} onChange={e => changeFq(e.target.value as Adjustment)}>
          {Object.entries(adjustments).map(([value, title]) => <option key={value} value={value}>{title}</option>)}
        </select>
      </div>
      <div className="history-indicators" role="group" aria-label="技术指标">
        {[...maPeriods.map(period => `MA${period}`), 'BOLL'].map(name => {
          const active = shown.includes(name)
          return (
            <button
              key={name}
              type="button"
              className={`indicator-toggle overlay-${indicatorClass(name)}${active ? ' is-active' : ''}`}
              aria-pressed={active}
              onClick={() => toggle(name)}
            >
              <span className="indicator-swatch" aria-hidden="true" />
              <span>{name === 'BOLL' ? 'BOLL(20,2)' : name}</span>
            </button>
          )
        })}
      </div>
    </div>

    <details className="history-date-details">
      <summary className="history-date-summary">
        <span className="mono">{filters.begin} ~ {filters.end}</span>
        <span>· {adjustments[filters.fq]} · {frequencies[freq].short} K 线 · 自定义日期区间</span>
      </summary>
      <form className="history-filters" onSubmit={submit} aria-label="历史行情查询">
        <label>开始日期<input aria-label="历史行情开始日期" type="date" min="1990-01-01" max={today} value={draft.begin} onChange={e => setDraft({ ...draft, begin: e.target.value })} required /></label>
        <label>结束日期<input aria-label="历史行情结束日期" type="date" min="1990-01-01" max={today} value={draft.end} onChange={e => setDraft({ ...draft, end: e.target.value })} required /></label>
        <button type="submit" className="primary-button">查询</button>
      </form>
      <p className="data-note">休市日无记录。等比前复权按每次除权除息的比例缩放更早的价格，涨跌幅不受分红拆股影响，港股 ETF、指数等没有复权因子时不可用；前复权按金额减去分红，和东方财富网站一致。复权仅影响历史行情，实时行情仍为实际报价。</p>
    </details>

    {validation && <p className="error" role="alert">{validation}</p>}
    <ResourceState {...resource} retry={resource.reload} />
    {resource.data?.source_note && <p className="data-note">{resource.data.source_note}</p>}
    {resource.data && (values.length ? <CandlestickChart key={`${code}-${freq}-${filters.begin}-${filters.end}-${filters.fq}`} freqLabel={frequencies[freq].short} data={values} overlays={overlays} name={code} showVolume unit={code.startsWith('HK') ? '港元' : code.startsWith('$') ? '美元' : '元'} /> : <p className="data-note">所选区间暂无历史行情</p>)}
  </section>
}

export default function PriceHistory({ code }: { code: string }) {
  return /^(SH|SZ)\d{6}$|^HK\d{5}$|^\$[A-Z][A-Z0-9.-]{0,9}$/i.test(code) ? <LoadedHistory key={code} code={code} /> : <p className="data-note">走势图暂支持沪深证券、港股和美股。</p>
}
