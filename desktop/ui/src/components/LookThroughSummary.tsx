import { useEffect, useState } from 'react'
import { watchlistLookThrough } from '../api'
import type { LookThroughBucket, LookThroughReport } from '../types'
import { money } from '../format'
import { currencyUnit } from '../watchlist'

const pct = (value: number | null | undefined) => value === null || value === undefined ? '—' : `${value.toFixed(2)}%`
const ratio = (value: number | null | undefined) => value === null || value === undefined ? '—' : value.toFixed(2)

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

  return <section className={loading && report ? 'lookthrough-card is-stale' : 'lookthrough-card'} aria-label="组合看透盈余" aria-busy={loading}>
    <div className="lookthrough-header">
      <div>
        <h3>组合看透盈余</h3>
        <p className="data-note">把持仓当作按比例拥有的一家企业：所有权比例 = 持仓股数 ÷ 当前总股本，乘以公司盈余。公司层面税前口径。</p>
      </div>
      <div className="scope-bar" role="group" aria-label="净利润口径">
        <button type="button" aria-pressed={period === 'annual'} onClick={() => setPeriod('annual')}>最近年报</button>
        <button type="button" aria-pressed={period === 'ttm'} onClick={() => setPeriod('ttm')}>近四季度</button>
      </div>
    </div>
    {loading && <div className="data-note" role="status"><span className="loading-dot" />{report ? '持仓或口径已变化，正在重新计算，下面是上一次的结果…' : '正在计算看透盈余（首次读取财报可能需要十几秒）…'}</div>}
    {error && <div className="error" role="alert">看透盈余计算失败：{error}<button onClick={() => setReload(n => n + 1)}>重试</button></div>}
    {report && report.buckets.length > 0 && <div className="lookthrough-buckets">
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
  return <div className="lookthrough-bucket">
    <div className="lookthrough-bucket-title"><strong>{bucket.currency}</strong><span className="data-note">{bucket.holdings} 只持仓 · 市值 {money(bucket.market_value, unit)}{bucket.no_price > 0 && ` · ${bucket.no_price} 只缺价未计入`}</span></div>
    <dl className="lookthrough-metrics">
      <div><dt>应占净利润</dt><dd>{money(bucket.look_profit, unit)}</dd></div>
      <div><dt>所有者收益</dt><dd>{money(bucket.look_owner, unit)}</dd></div>
      {annual && <div><dt>应占分红（税前）</dt><dd>{money(bucket.look_dividend, unit)}</dd></div>}
      {annual && <div><dt>应占留存</dt><dd>{money(bucket.look_retained, unit)}</dd></div>}
      <div><dt>净利润覆盖率</dt><dd>{pct(bucket.profit_coverage)}</dd></div>
      <div><dt>组合 PE</dt><dd>{ratio(bucket.pe)}</dd></div>
      <div><dt>盈利收益率</dt><dd>{pct(bucket.earnings_yield)}</dd></div>
      <div><dt>所有者收益率</dt><dd>{pct(bucket.owner_yield)}{bucket.owner_coverage !== null && <span className="data-note">（覆盖 {pct(bucket.owner_coverage)}）</span>}</dd></div>
      {annual && <div><dt>分红比例</dt><dd>{pct(bucket.payout_ratio)}</dd></div>}
    </dl>
  </div>
}
