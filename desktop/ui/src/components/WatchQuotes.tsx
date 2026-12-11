import { useEffect, useMemo, useState } from 'react'
import { ClipboardCheck, RefreshCw } from 'lucide-react'
import { priceDigits, quoteChange, type QuotesState } from '../hooks/useQuotes'
import type { BasicSecurity, WatchlistEntry, WatchlistPatch } from '../types'
import { tradeAmount } from '../format'
import { checklistProgressText, collectWatchTags, filterWatchlistByTag, positionsKey, thesisPreview } from '../watchlist'
import LookThroughSummary from './LookThroughSummary'
import WatchLogicPanel from './WatchLogicPanel'
import WatchShares from './WatchShares'

export interface CompareState { checked: string[]; only: boolean }

const price = (value: number, digits = 2) => value > 0 ? value.toFixed(digits) : '—'

// 自选页的行情表与投资逻辑工作区；勾选后可以只看选中的几只，也可按能力圈标签筛选，点“逻辑与清单”展开买入理由和四类检查清单。
export default function WatchQuotes({ items, state, onSelect, onUpdate, compare, onCompare, onRefresh, refreshDisabled }: {
  items: WatchlistEntry[]; state: QuotesState; onSelect: (security: BasicSecurity) => void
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
    <div className="section-toolbar"><label><input type="checkbox" checked={onlyChecked} disabled={!checked.length} onChange={event => onCompare({ ...compare, only: event.target.checked })} />只看选中（{checked.length}）</label>
      <span className="watch-quotes-status"><span className="data-note">{state.updatedAt ? `更新于 ${state.updatedAt.toLocaleTimeString('zh-CN', { hour12: false })}` : '正在读取行情…'}</span>
      <button className="watchlist-refresh icon-button" aria-label="刷新自选" title="刷新自选" disabled={refreshDisabled} onClick={onRefresh}><RefreshCw size={15} aria-hidden="true" /></button></span></div>

    <LookThroughSummary positions={positions} />

    {allTags.length > 0 && <div className="scope-bar watch-tag-filters" role="group" aria-label="按能力圈标签筛选">
      <span>能力圈标签</span>
      <button type="button" aria-pressed={!activeTag} onClick={() => setActiveTag('')}>全部（{items.length}）</button>
      {allTags.map(t => (
        <button key={t.tag} type="button" aria-pressed={activeTag.toLowerCase() === t.tag.toLowerCase()} onClick={() => setActiveTag(t.tag)}>
          {t.tag}（{t.count}）
        </button>
      ))}
    </div>}

    {state.error && <div className="error" role="alert">行情刷新失败，显示的是上一次结果：{state.error}<button onClick={state.reload}>重试</button></div>}
    <div className="table-scroll"><table className="data-table"><thead><tr><th>对比</th><th>证券</th><th>持仓股数</th><th>最新</th><th>涨跌</th><th>涨跌幅</th><th>今开</th><th>最高</th><th>最低</th><th>昨收</th><th>成交额</th><th>行情时间</th><th>能力圈 / 投资逻辑</th><th>检查清单</th></tr></thead>
      <tbody>{rows.map(item => {
        const quote = state.quotes.get(item.ex_code.toUpperCase())
        const change = quote && quoteChange(quote)
        const progress = checklistProgressText(item)
        const preview = thesisPreview(item)
        const expanded = activeCode === item.ex_code
        return <tr key={item.ex_code} className={expanded ? 'watch-row-active' : undefined}>
          <td><input type="checkbox" aria-label={`对比 ${item.name}`} checked={checked.includes(item.ex_code)} onChange={() => toggle(item.ex_code)} /></td>
          <td><button className="text-link" onClick={() => onSelect(item)}>{item.name}</button><div className="data-note">{item.ex_code}</div></td>
          <td><WatchShares item={item} onUpdate={onUpdate} /></td>
          {quote && change ? <>
            <td className={change.direction}>{price(quote.current, priceDigits(quote))}</td><td className={change.direction}>{change.changeText}</td><td className={change.direction}>{change.percentText}</td>
            <td>{price(quote.open, priceDigits(quote))}</td><td>{price(quote.high, priceDigits(quote))}</td><td>{price(quote.low, priceDigits(quote))}</td><td>{price(quote.yclose, priceDigits(quote))}</td><td>{tradeAmount(quote.volume)}</td><td>{quote.trade_date} {quote.nav ? '净值' : quote.time}</td>
          </> : <td colSpan={9} className="data-note">{state.missing.includes(item.ex_code.toUpperCase()) ? '行情不可用' : '—'}</td>}
          <td className="watch-meta-cell">
            {(item.tags && item.tags.length > 0) && <div className="watch-inline-tags">{item.tags.map(tag => <span key={tag} className="watch-tag-badge">{tag}</span>)}</div>}
            {preview ? <div className="watch-thesis-preview" title={item.thesis || item.note}>{preview}</div>
              : (!item.tags || item.tags.length === 0) && <span className="data-note">未记录</span>}
          </td>
          <td>
            <button
              type="button"
              className={expanded ? 'watch-check-btn is-open' : 'watch-check-btn'}
              aria-expanded={expanded}
              onClick={() => setActiveCode(expanded ? '' : item.ex_code)}
            >
              <ClipboardCheck size={14} aria-hidden="true" />
              {progress ? `${progress} · 清单` : '逻辑与清单'}
            </button>
          </td>
        </tr>
      })}</tbody></table></div>
    <p className="data-note">红涨绿跌。行情来自新浪，按设置中的刷新间隔更新；港股、美股的币种和延迟与 A 股不同，不换算。点击“逻辑与清单”可记录买入理由、能力圈标签与四类检查清单；“持仓股数”是当前持仓快照，留空表示只观察，填写后顶部显示组合看透盈余（与 CLI 共享 ~/.sec/watchlist.json，对应 sec watch position / earnings）。</p>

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
