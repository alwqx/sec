import type { BasicSecurity, SecurityQuote } from '../types'
import { priceDigits, quoteChange } from '../hooks/useQuotes'
import { sameSecurity, securityMarketLabel } from '../security'

interface Props {
  items: BasicSecurity[]
  selected: BasicSecurity | null
  onSelect: (security: BasicSecurity) => void
  emptyText?: string
  quotes?: Map<string, SecurityQuote>
}

export default function SecurityList({ items, selected, onSelect, emptyText = '输入关键字搜索证券', quotes }: Props) {
  if (items.length === 0) return <div className="list empty">{emptyText}</div>
  return <ul className="list">{items.map(security => {
    const quote = quotes?.get(security.ex_code.toUpperCase())
    const change = quote && quoteChange(quote)
    const active = sameSecurity(selected, security)
    const market = securityMarketLabel(security)
    return <li key={security.ex_code}>
      <button type="button" className={active ? 'security-item selected' : 'security-item'}
        aria-pressed={active} onClick={() => onSelect(security)}>
        <span className="security-item-main">
          <span className="name">{security.name}</span>
          <span className="security-item-sub">
            <span className="code mono">{security.ex_code}</span>
            {market && <span className="exchange">· {market}</span>}
          </span>
        </span>
        {quote && change && (
          <span className={`security-item-quote num ${change.direction}`}>
            <span className="security-item-price">{quote.current > 0 ? quote.current.toFixed(priceDigits(quote)) : '—'}</span>
            <span className="security-item-pct">{change.percentText}</span>
          </span>
        )}
      </button>
    </li>
  })}</ul>
}
