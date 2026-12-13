import { useState } from 'react'
import { Pencil } from 'lucide-react'
import type { WatchlistEntry, WatchlistPatch } from '../types'
import { formatShares, parseSharesInput } from '../watchlist'

// 自选表格里的“持仓股数”单元格：点击编辑，留空保存即清空（回到只观察）。与 sec watch position 共用 ~/.sec/watchlist.json。
export default function WatchShares({ item, onUpdate }: {
  item: WatchlistEntry
  onUpdate: (patch: WatchlistPatch) => Promise<WatchlistEntry[] | null>
}) {
  const [editing, setEditing] = useState(false)
  const [draft, setDraft] = useState('')
  const [error, setError] = useState('')
  const [saving, setSaving] = useState(false)

  if (item.security_type === 'index') return <span className="data-note" title="指数不能持有">—</span>

  const start = () => { setDraft(item.shares === undefined ? '' : String(item.shares)); setError(''); setEditing(true) }
  const save = async () => {
    const parsed = parseSharesInput(draft)
    if (!parsed.ok) { setError(parsed.error); return }
    if ('clear_shares' in parsed.patch && item.shares === undefined) { setEditing(false); return }
    if ('shares' in parsed.patch && parsed.patch.shares === item.shares) { setEditing(false); return }
    setSaving(true)
    setError('')
    try {
      const result = await onUpdate({ code: item.ex_code, ...parsed.patch })
      if (result) setEditing(false)
      else setError('工作台尚未就绪，请稍后重试')
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setSaving(false)
    }
  }

  if (!editing) {
    return <button type="button" className="watch-shares-btn" onClick={start} aria-label={`编辑 ${item.name} 的持仓股数`} title="编辑持仓股数（留空表示只观察）">
      {item.shares !== undefined ? <span className="mono">{formatShares(item.shares)}</span> : <span className="data-note">只观察</span>}
      <Pencil size={12} aria-hidden="true" />
    </button>
  }
  return <form className="watch-shares-form" onSubmit={event => { event.preventDefault(); void save() }}>
    <input
      autoFocus
      inputMode="decimal"
      value={draft}
      disabled={saving}
      placeholder="留空清除"
      aria-label={`${item.name} 的持仓股数`}
      aria-invalid={error ? true : undefined}
      onChange={event => setDraft(event.target.value)}
      onKeyDown={event => { if (event.key === 'Escape') setEditing(false) }}
    />
    <button type="submit" disabled={saving}>{saving ? '保存中' : '保存'}</button>
    <button type="button" disabled={saving} onClick={() => setEditing(false)}>取消</button>
    {error && <div className="error" role="alert">{error}</div>}
  </form>
}
