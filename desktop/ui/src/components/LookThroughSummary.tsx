import { useEffect, useState } from 'react'
import { watchlistLookThrough } from '../api'
import type { LookThroughBucket, LookThroughReport } from '../types'
import { money } from '../format'
import { currencyName, currencyUnit } from '../watchlist'

const pct = (value: number | null | undefined) => value === null || value === undefined ? '—' : `${value.toFixed(2)}%`
const multiple = (value: number | null | undefined) => value === null || value === undefined ? '—' : `${value.toFixed(2)}×`

// 组合看透盈余摘要（巴菲特 1990、1991 年致股东信）：只在至少有一只持仓时显示。positions 是持仓股数指纹，变化时重新计算。
// 金额、比率都由后端 lookthrough 包计算，这里只负责展示。
export default function LookThroughSummary({ positions }: { positions: string }) {
  const [period, setPeriod] = useState<'annual' | 'ttm'>('annual')
  const [report, setReport] = useState<LookThroughReport | null>(null)
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(false)
  const [reload, setReload] = useState(0)

  useEffect(() => {
    if (!positions) { setReport(null); return }
    const controller = new AbortController()
    setLoading(true)
    setError('')
    watchlistLookThrough(period, controller.signal)
      .then(setReport)
      .catch(e => { if (!controller.signal.aborted) setError(e instanceof Error ? e.message : String(e)) })
      .finally(() => { if (!controller.signal.aborted) setLoading(false) })
    return () => controller.abort()
  }, [positions, period, reload])

  if (!positions) return null
  const uncovered = report?.rows.filter(row => row.look_profit === null) ?? []
  const fiscalSummary = report?.fiscal_years.length
    ? ` · ${report.fiscal_years.map(y => `${y.label} ${y.count} 只`).join('、')}`
    : ''

  return <section className={loading && report ? 'lookthrough-card card is-stale' : 'lookthrough-card card'} aria-label="组合看透盈余" aria-busy={loading}>
    <div className="lookthrough-header">
      <div>
        <h3>组合看透盈余 <span className="lookthrough-subtitle mono">Look-Through Earnings</span></h3>
        <p className="data-note">按持仓股数占总股本比例折算应占公司盈余（公司层面税前口径{fiscalSummary}）</p>
      </div>
      <div className="segmented" role="group" aria-label="净利润口径">
        <button type="button" aria-pressed={period === 'annual'} onClick={() => setPeriod('annual')}>最近年报</button>
        <button type="button" aria-pressed={period === 'ttm'} onClick={() => setPeriod('ttm')}>近四季度</button>
      </div>
    </div>
    {loading && <div className="data-note lookthrough-loading" role="status"><span className="loading-dot" />{report ? '持仓或口径已变化，正在重新计算，下面是上一次的结果…' : '正在计算看透盈余（首次读取财报可能需要十几秒）…'}</div>}
    {error && <div className="error" role="alert">看透盈余计算失败：{error}<button onClick={() => setReload(n => n + 1)}>重试</button></div>}
    {report && report.buckets.length > 0 && <div className="lookthrough-buckets num">
      {report.buckets.map(bucket => <BucketCard key={bucket.currency} bucket={bucket} annual={report.period === 'annual'} />)}
    </div>}
    {report && report.total && <p className="data-note">{report.total.note}</p>}
    {report && <details className="lookthrough-notes">
      <summary>口径说明{report.fiscal_years.length > 0 && `（报告期：${report.fiscal_years.map(y => `${y.label} ${y.count} 只`).join('、')}）`}{uncovered.length > 0 && `，${uncovered.length} 只未覆盖`}</summary>
      {uncovered.length > 0 && <ul>{uncovered.map(row => <li key={row.ex_code}>{row.name || row.ex_code}：{(row.notes ?? []).join('；') || '没有盈余数据'}</li>)}</ul>}
      <ul>{(report.notes ?? []).map(note => <li key={note}>{note}</li>)}</ul>
      <p>逐只明细可用 CLI：sec watch earnings。{report.disclaimer}</p>
    </details>}
  </section>
}

function BucketCard({ bucket, annual }: { bucket: LookThroughBucket; annual: boolean }) {
  const unit = currencyUnit(bucket.currency)
  const label = currencyName(bucket.currency)
  return <div className="lookthrough-bucket">
    <div className="lookthrough-bucket-title">
      <div className="lookthrough-bucket-id">
        <span className="ccy-tag mono">{bucket.currency}</span>
        <strong>{label}持仓 · {bucket.holdings} 只</strong>
      </div>
      <span className="lookthrough-bucket-meta">
        持仓市值 <strong>{money(bucket.market_value, unit)}</strong> · 覆盖率 <strong>{pct(bucket.profit_coverage)}</strong>
        {bucket.no_price > 0 && ` · ${bucket.no_price} 只缺价未计入`}
      </span>
    </div>
    <dl className="lookthrough-metrics">
      <div><dt>应占净利润</dt><dd>{money(bucket.look_profit, unit)}</dd></div>
      <div><dt>所有者收益</dt><dd>{money(bucket.look_owner, unit)}</dd></div>
      {annual
        ? <div><dt>应占分红</dt><dd>{money(bucket.look_dividend, unit)}</dd></div>
        : <div><dt>所有者收益率</dt><dd>{pct(bucket.owner_yield)}</dd></div>}
      <div><dt>组合 PE</dt><dd className="is-accent">{multiple(bucket.pe)}</dd></div>
      <div><dt>盈利收益率</dt><dd className="is-accent">{pct(bucket.earnings_yield)}</dd></div>
    </dl>
    {(annual || bucket.owner_coverage !== null) && <div className="lookthrough-submetrics">
      {annual && <span>应占留存 <strong>{money(bucket.look_retained, unit)}</strong></span>}
      {annual && <span>分红比例 <strong>{pct(bucket.payout_ratio)}</strong></span>}
      {annual
        ? <span>所有者收益率 <strong>{pct(bucket.owner_yield)}</strong>{bucket.owner_coverage !== null && `（覆盖 ${pct(bucket.owner_coverage)}）`}</span>
        : <span>所有者收益覆盖率 <strong>{pct(bucket.owner_coverage)}</strong></span>}
    </div>}
  </div>
}
