import { useEffect, useMemo, useState } from 'react'
import { RefreshCw, Search } from 'lucide-react'
import { priceDigits, quoteChange, type QuotesState } from '../hooks/useQuotes'
import type { BasicSecurity, WatchlistEntry, WatchlistPatch } from '../types'
import { tradeAmount } from '../format'
import { securityMarketLabel } from '../security'
import { checklistStatus, collectWatchTags, filterWatchlistByTag, positionsKey, thesisPreview } from '../watchlist'
import LookThroughSummary from './LookThroughSummary'
import PageActions from './PageActions'
import WatchLogicPanel from './WatchLogicPanel'
import WatchShares from './WatchShares'

export interface CompareState { checked: string[]; only: boolean }

const price = (value: number, digits = 2) => value > 0 ? value.toFixed(digits) : '—'

// 自选页的行情表与投资逻辑工作区；勾选后可以只看选中的几只，也可按能力圈标签筛选，点“逻辑与清单”展开买入理由和四类检查清单。
export default function WatchQuotes({ items, state, onSelect, onGoResearch, onUpdate, compare, onCompare, onRefresh, refreshDisabled }: {
  items: WatchlistEntry[]; state: QuotesState; onSelect: (security: BasicSecurity) => void
  onGoResearch: () => void
  onUpdate: (patch: WatchlistPatch) => Promise<WatchlistEntry[] | null>
  compare: CompareState; onCompare: (compare: CompareState) => void
  onRefresh: () => void; refreshDisabled: boolean
}) {
  const [activeTag, setActiveTag] = useState('')
  const [activeCode, setActiveCode] = useState('')

  const allTags = useMemo(() => collectWatchTags(items), [items])
  useEffect(() => {
    if (activeTag && !allTags.some(t => t.tag.toLowerCase() === activeTag.toLowerCase())) {
      setActiveTag('')
    }
  }, [activeTag, allTags])

  useEffect(() => {
    if (activeCode && !items.some(item => item.ex_code === activeCode)) {
      setActiveCode('')
    }
  }, [activeCode, items])

  // 已移出自选的证券不再计入。
  const checked = compare.checked.filter(code => items.some(item => item.ex_code === code))
  const onlyChecked = compare.only && checked.length > 0
  const toggle = (code: string) => onCompare({ ...compare, checked: checked.includes(code) ? checked.filter(item => item !== code) : [...checked, code] })

  const tagFiltered = useMemo(() => filterWatchlistByTag(items, activeTag), [items, activeTag])
  const rows = onlyChecked ? tagFiltered.filter(item => checked.includes(item.ex_code)) : tagFiltered
  const activeItem = items.find(item => item.ex_code === activeCode) ?? null
  const positions = useMemo(() => positionsKey(items), [items])

  return <div className="watch-quotes">
    <PageActions>
      <button type="button" className="secondary-button header-action-btn" disabled={refreshDisabled} onClick={onRefresh}>
        <RefreshCw size={14} aria-hidden="true" />
        刷新自选
      </button>
      <button type="button" className="primary-button header-action-btn" onClick={onGoResearch}>
        <Search size={14} aria-hidden="true" />
        搜索并研究
      </button>
    </PageActions>

    <LookThroughSummary positions={positions} />

    <div className="watch-bar">
      <div className="watch-bar-left">
        <span className="live-chip" role="status">
          <span className={state.error ? 'live-dot is-warn' : 'live-dot'} aria-hidden="true" />
          {state.updatedAt ? <>更新于 <span className="mono">{state.updatedAt.toLocaleTimeString('zh-CN', { hour12: false })}</span></> : '正在读取行情…'}
        </span>
        {allTags.length > 0 && <div className="watch-tag-filters" role="group" aria-label="按能力圈标签筛选">
          <span className="watch-tag-label">能力圈</span>
          <button type="button" className="chip" aria-pressed={!activeTag} onClick={() => setActiveTag('')}>全部 ({items.length})</button>
          {allTags.map(t => (
            <button key={t.tag} type="button" className="chip" aria-pressed={activeTag.toLowerCase() === t.tag.toLowerCase()} onClick={() => setActiveTag(t.tag)}>
              {t.tag} ({t.count})
            </button>
          ))}
        </div>}
      </div>
      <div className="watch-bar-right">
        <label className="watch-only-checked">
          <input type="checkbox" checked={onlyChecked} disabled={!checked.length} onChange={event => onCompare({ ...compare, only: event.target.checked })} />
          只看选中 ({checked.length})
        </label>
        <span className="watch-market-hint">红涨绿跌 · 跨市场不换算币种</span>
      </div>
    </div>

    {state.error && <div className="error" role="alert">行情刷新失败，显示的是上一次结果：{state.error}<button onClick={state.reload}>重试</button></div>}
    <div className="table-scroll"><table className="data-table watch-table"><thead><tr>
      <th className="watch-col-check">对比</th>
      <th>证券</th>
      <th className="num-col">持仓股数</th>
      <th className="num-col">最新</th>
      <th className="num-col">涨跌</th>
      <th className="num-col">涨跌幅</th>
      <th className="num-col">今开</th>
      <th className="num-col">最高</th>
      <th className="num-col">最低</th>
      <th className="num-col">昨收</th>
      <th className="num-col">成交额</th>
      <th className="num-col">行情时间</th>
      <th>能力圈 / 投资逻辑</th>
      <th className="watch-col-action">检查清单</th>
    </tr></thead>
      <tbody>{rows.map(item => {
        const quote = state.quotes.get(item.ex_code.toUpperCase())
        const change = quote && quoteChange(quote)
        const checkInfo = checklistStatus(item)
        const preview = thesisPreview(item)
        const market = securityMarketLabel(item)
        const expanded = activeCode === item.ex_code
        return <tr key={item.ex_code} className={expanded ? 'watch-row-active' : undefined}>
          <td className="watch-col-check"><input type="checkbox" aria-label={`对比 ${item.name}`} checked={checked.includes(item.ex_code)} onChange={() => toggle(item.ex_code)} /></td>
          <td>
            <div className="watch-sec-main">
              <button type="button" className="text-link watch-sec-name" onClick={() => onSelect(item)}>{item.name}</button>
              {market && <span className="mkt-tag">{market}</span>}
            </div>
            <div className="watch-sec-code mono">{item.ex_code}</div>
          </td>
          <td className="num-col"><WatchShares item={item} onUpdate={onUpdate} /></td>
          {quote && change ? <>
            <td className={`num-col watch-price-cell ${change.direction}`}>{price(quote.current, priceDigits(quote))}</td>
            <td className={`num-col ${change.direction}`}>{change.changeText}</td>
            <td className="num-col"><span className={`pill-delta ${change.direction}`}>{change.percentText}</span></td>
            <td className="num-col">{price(quote.open, priceDigits(quote))}</td>
            <td className="num-col">{price(quote.high, priceDigits(quote))}</td>
            <td className="num-col">{price(quote.low, priceDigits(quote))}</td>
            <td className="num-col">{price(quote.yclose, priceDigits(quote))}</td>
            <td className="num-col">{tradeAmount(quote.volume)}</td>
            <td className="num-col watch-time-cell">{quote.trade_date} {quote.nav ? '净值' : quote.time}</td>
          </> : <td colSpan={9} className="data-note">{state.missing.includes(item.ex_code.toUpperCase()) ? '行情不可用' : '—'}</td>}
          <td className="watch-meta-cell">
            {(item.tags && item.tags.length > 0) && <div className="watch-inline-tags">{item.tags.map(tag => <span key={tag} className="watch-tag-badge">{tag}</span>)}</div>}
            {preview ? <div className="watch-thesis-preview" title={item.thesis || item.note}>{preview}</div>
              : (!item.tags || item.tags.length === 0) && <span className="data-note">未记录</span>}
          </td>
          <td className="watch-col-action">
            <button
              type="button"
              className={expanded ? 'watch-check-btn is-open' : 'watch-check-btn'}
              aria-expanded={expanded}
              onClick={() => setActiveCode(expanded ? '' : item.ex_code)}
            >
              {checkInfo.progress && <span className={`watch-check-dot is-${checkInfo.state}`} aria-hidden="true" />}
              <span className={checkInfo.progress ? 'num' : undefined}>{checkInfo.progress ? `${checkInfo.progress} · 清单` : '逻辑与清单'}</span>
            </button>
          </td>
        </tr>
      })}</tbody></table></div>
    <p className="watch-footnote data-note">
      <span>自选与持仓与 CLI 共用 ~/.sec/watchlist.json（对应 sec watch position / earnings）；行情来自新浪，按设置中的刷新间隔更新。</span>
      <span>点击证券名进入「研究」工作台 · 展开「清单」可自动对照 sec quality 年报事实</span>
    </p>

    {activeItem && (
      <WatchLogicPanel
        key={activeItem.ex_code}
        item={activeItem}
        allTags={allTags.map(t => t.tag)}
        onUpdate={onUpdate}
        onOpenResearch={() => onSelect(activeItem)}
        onClose={() => setActiveCode('')}
      />
    )}
  </div>
}
