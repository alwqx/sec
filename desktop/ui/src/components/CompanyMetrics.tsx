import { useEffect, useState } from 'react'
import { RefreshCw } from 'lucide-react'
import { companyMetrics } from '../api'
import type { BasicSecurity, CompanyMetrics as Metrics } from '../types'
import { money } from '../format'

function ratio(value: number | null) {
  return value === null ? '—' : `${value.toFixed(2)}×`
}

export default function CompanyMetrics({ security, refreshSeconds, compact = false }: { security: BasicSecurity; refreshSeconds?: number; compact?: boolean }) {
  const supported = security.security_type === 'stock' && /^(SH|SZ|BJ)\d{6}$/i.test(security.ex_code)
  const [data, setData] = useState<Metrics | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [retry, setRetry] = useState(0)
  useEffect(() => {
    if (!supported) return
    const controller = new AbortController()
    let timer: ReturnType<typeof setTimeout> | undefined
    setData(null)
    setLoading(true)
    setError('')
    const load = async () => {
      try {
        const value = await companyMetrics(security.ex_code, controller.signal)
        if (!controller.signal.aborted) { setData(value); setError('') }
      } catch (e) {
        if (!controller.signal.aborted) setError(e instanceof Error ? e.message : String(e))
      } finally {
        if (!controller.signal.aborted) {
          setLoading(false)
          if (refreshSeconds) timer = setTimeout(load, refreshSeconds * 1000)
        }
      }
    }
    void load()
    return () => { controller.abort(); clearTimeout(timer) }
  }, [security.ex_code, supported, refreshSeconds, retry])
  if (!supported) return compact ? null : <p className="data-note">公司核心指标暂仅支持沪深北 A 股。</p>
  return <section className={compact ? 'company-metrics company-metrics--compact' : 'company-metrics'} aria-label="公司核心指标">
    {!compact && <div className="section-caption"><h3>公司核心指标</h3><button type="button" onClick={() => setRetry(n => n + 1)} disabled={loading}>刷新指标</button></div>}
    {loading && !data && <p className="data-note" role="status">正在加载公司核心指标…</p>}
    {error && <p className="error" role="alert">{error}{data && '（以下为上次成功获取的快照）'}<button type="button" onClick={() => setRetry(n => n + 1)}>重试</button></p>}
    {data && <>
      <dl className="metrics-strip num">
        <div className="metric-tile"><dt>申万行业</dt><dd>{data.industry || '—'}</dd></div>
        <div className="metric-tile"><dt>市盈率 PE (TTM)</dt><dd>{ratio(data.pe_ttm)}</dd></div>
        <div className="metric-tile"><dt>市净率 PB</dt><dd>{ratio(data.pb)}</dd></div>
        <div className="metric-tile"><dt>总市值</dt><dd>{money(data.market_cap)}</dd></div>
        <div className="metric-tile"><dt>流通市值</dt><dd>{money(data.float_market_cap)}</dd></div>
      </dl>
      <div className="company-metrics-foot">
        <p className="data-note">指标快照：{data.trade_date || '日期未知'} {data.time} · 市值币种：人民币{data.price_is_yclose ? ' · 当前无成交价，按昨收计算' : ''}{refreshSeconds ? ` · 每 ${refreshSeconds} 秒刷新` : ''}</p>
        {compact && <button type="button" className="ghost-button metrics-refresh-btn" onClick={() => setRetry(n => n + 1)} disabled={loading} aria-label="刷新公司核心指标" title="刷新公司核心指标">
          <RefreshCw size={12} className={loading ? 'spin' : undefined} aria-hidden="true" />
          刷新指标
        </button>}
      </div>
    </>}
  </section>
}
