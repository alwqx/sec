import type { SecurityQuote } from '../types'
import { priceDigits } from '../hooks/useQuotes'
import { tradeAmount, tradeShares } from '../format'
import { securityCurrencyLabel } from '../security'

interface Props {
  quote: SecurityQuote | null
  interval?: number
}

function changePct(q: SecurityQuote): number {
  if (!q.yclose) return 0
  return ((q.current - q.yclose) / q.yclose) * 100
}

export default function QuoteCard({ quote: q, interval }: Props) {
  if (!q) {
    return <div className="quote card empty-state">选择一只证券查看行情</div>
  }

  // 没有昨收（新基金没有上一日净值）时不算涨跌。
  const known = q.yclose > 0 && q.current > 0
  const change = known ? q.current - q.yclose : 0
  const pct = changePct(q)
  // A 股习惯：红涨绿跌
  const dir = change > 0 ? 'up' : change < 0 ? 'down' : 'flat'
  const digits = priceDigits(q)
  const fixed = (value: number) => value > 0 ? value.toFixed(digits) : '—'
  const amplitude = q.yclose > 0 && q.high > 0 && q.low > 0
    ? `${(((q.high - q.low) / q.yclose) * 100).toFixed(2)}%`
    : '—'
  const currency = securityCurrencyLabel(q.ex_code)
  const timeLabel = q.nav ? q.trade_date : `${q.time}${q.timezone === 'America/New_York' ? ' 美东' : ''}`

  return (
    <section className="quote quote-band card num" aria-label="实时行情">
      <div className="quote-hero">
        <div className="quote-hero-meta">
          <span>{q.nav ? '单位净值' : '实时行情'} · {currency}</span>
          {interval && !q.nav && <span>每 {interval} 秒</span>}
        </div>
        <div className={`quote-price ${dir}`}>{q.current > 0 ? q.current.toFixed(digits) : '—'}</div>
        <div className="quote-delta-row">
          {known ? <>
            <span className={`quote-change-val ${dir}`}>{change > 0 ? '+' : ''}{change.toFixed(digits)}</span>
            <span className={`pill-delta ${dir}`}>{pct > 0 ? '+' : ''}{pct.toFixed(2)}%</span>
          </> : <span className="flat">—</span>}
          {timeLabel && <span className="quote-hero-time mono">{timeLabel}</span>}
        </div>
      </div>

      {/* 场外基金只有每天的单位净值，没有开高低和成交。 */}
      {q.nav ? <dl className="ohlc-grid ohlc-grid--nav">
        <div><dt>单位净值</dt><dd>{q.current > 0 ? q.current.toFixed(digits) : '—'}</dd></div>
        <div><dt>上一日净值</dt><dd>{fixed(q.yclose)}</dd></div>
        <div><dt>净值日期</dt><dd className="mono">{q.trade_date || '—'}</dd></div>
      </dl> : <dl className="ohlc-grid">
        <div><dt>今开</dt><dd>{fixed(q.open)}</dd></div>
        <div><dt>昨收</dt><dd>{fixed(q.yclose)}</dd></div>
        <div><dt>最高</dt><dd>{fixed(q.high)}</dd></div>
        <div><dt>最低</dt><dd>{fixed(q.low)}</dd></div>
        <div><dt>成交额</dt><dd>{tradeAmount(q.volume)}</dd></div>
        <div><dt>成交量</dt><dd>{tradeShares(q.turnover)}</dd></div>
        <div><dt>振幅</dt><dd>{amplitude}</dd></div>
        <div><dt>交易日期</dt><dd className="mono">{q.trade_date || '—'}</dd></div>
      </dl>}
    </section>
  )
}
