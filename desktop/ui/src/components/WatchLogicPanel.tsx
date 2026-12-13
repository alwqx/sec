import { useCallback, useEffect, useMemo, useState, type FormEvent } from 'react'
import { RefreshCw, X } from 'lucide-react'
import { watchlistChecklist } from '../api'
import type { ChecklistView, ChecklistViewItem, WatchlistEntry, WatchlistPatch } from '../types'
import { groupChecklistByCategory, parseNewTags, syncTextDraft, textDraftPatch, type TextDraft } from '../watchlist'

interface Props {
  item: WatchlistEntry
  allTags: string[]
  onUpdate: (patch: WatchlistPatch) => Promise<WatchlistEntry[] | null>
  onOpenResearch: () => void
  onClose: () => void
}

export default function WatchLogicPanel({ item, allTags, onUpdate, onOpenResearch, onClose }: Props) {
  const [thesis, setThesis] = useState(item.thesis ?? '')
  const [note, setNote] = useState(item.note ?? '')
  const [tagInput, setTagInput] = useState('')
  const [savingText, setSavingText] = useState(false)
  const [savingTag, setSavingTag] = useState(false)
  const [savingCheck, setSavingCheck] = useState(false)
  const [error, setError] = useState('')
  const [savedNotice, setSavedNotice] = useState('')

  const [view, setView] = useState<ChecklistView | null>(null)
  const [loadingChecklist, setLoadingChecklist] = useState(true)
  const [loadingQuality, setLoadingQuality] = useState(false)
  const [qualityReload, setQualityReload] = useState(0)
  const [editingNoteId, setEditingNoteId] = useState('')
  const [itemNoteDraft, setItemNoteDraft] = useState('')
  // synced 是最近一次与服务端同步的文本；按字段比较草稿判断是否改动，外部刷新只同步未改动的字段。
  // 父组件按证券代码设置 key，切换证券时整个面板重建，上一只证券的在途回调不会影响新面板。
  const [synced, setSynced] = useState<TextDraft>({ thesis: item.thesis ?? '', note: item.note ?? '' })
  const draft: TextDraft = { thesis, note }
  const dirty = thesis !== synced.thesis || note !== synced.note
  const incoming: TextDraft = { thesis: item.thesis ?? '', note: item.note ?? '' }
  if (incoming.thesis !== synced.thesis || incoming.note !== synced.note) {
    // 渲染期间按新的服务端值调整草稿（React 推荐的派生状态写法），未改动的字段跟随更新。
    const next = syncTextDraft(draft, synced, incoming)
    setThesis(next.thesis)
    setNote(next.note)
    setSynced(incoming)
  }

  // 先快速加载本地检查清单，再后台拉取 sec quality 事实参考指标，不阻塞用户勾选。
  useEffect(() => {
    const controller = new AbortController()
    setLoadingChecklist(true)
    setLoadingQuality(true)
    setView(null)

    void watchlistChecklist(item.ex_code, false, controller.signal)
      .then(localView => {
        if (controller.signal.aborted) return
        setView(current => current ?? localView)
        setLoadingChecklist(false)
      })
      .catch((e: unknown) => {
        if (!controller.signal.aborted) {
          setError(e instanceof Error ? e.message : String(e))
          setLoadingChecklist(false)
        }
      })

    void watchlistChecklist(item.ex_code, true, controller.signal)
      .then(fullView => {
        if (controller.signal.aborted) return
        setView(current => {
          if (!current) return fullView
          // 保留加载期间用户刚做的勾选与单项备注。
          const stateByID = new Map(current.items.map(entry => [entry.id, entry]))
          const mergedItems = fullView.items.map(entry => {
            const latest = stateByID.get(entry.id)
            return latest ? { ...entry, checked: latest.checked, note: latest.note } : entry
          })
          const checkedCount = mergedItems.filter(entry => entry.checked).length
          return { ...fullView, items: mergedItems, checked_count: checkedCount }
        })
        setLoadingChecklist(false)
        setLoadingQuality(false)
      })
      .catch((e: unknown) => {
        if (!controller.signal.aborted) {
          setLoadingQuality(false)
          setError(e instanceof Error ? e.message : String(e))
        }
      })

    return () => controller.abort()
  }, [item.ex_code, qualityReload])

  // 当自选列表通过刷新更新了 checklist 时，同步本地视图中的勾选状态（保留已加载的 reference）。
  useEffect(() => {
    setView(current => {
      if (!current || current.ex_code !== item.ex_code) return current
      const byID = new Map((item.checklist ?? []).map(c => [c.id, c]))
      const nextItems = current.items.map(entry => {
        const saved = byID.get(entry.id)
        return { ...entry, checked: saved?.checked ?? false, note: saved?.note ?? '' }
      })
      return { ...current, items: nextItems, checked_count: nextItems.filter(entry => entry.checked).length }
    })
  }, [item.ex_code, item.checklist])

  const saveThesisAndNote = async (event: FormEvent) => {
    event.preventDefault()
    if (savingText) return
    setSavingText(true)
    setError('')
    setSavedNotice('')
    try {
      const patch = textDraftPatch(draft, synced)
      const res = await onUpdate({ code: item.ex_code, ...patch })
      if (res) {
        // 服务端保存的是去掉首尾空白的文本，草稿同步成一样的值，保存后不再显示为已改动。
        if (patch.thesis !== undefined) setThesis(patch.thesis)
        if (patch.note !== undefined) setNote(patch.note)
        setSavedNotice('已保存')
      }
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setSavingText(false)
    }
  }

  const addTags = async (tagsToAdd: string[]) => {
    if (!tagsToAdd.length || savingTag) return
    setSavingTag(true)
    setError('')
    try {
      await onUpdate({ code: item.ex_code, add_tags: tagsToAdd })
      setTagInput('')
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setSavingTag(false)
    }
  }

  const onSubmitTag = (event: FormEvent) => {
    event.preventDefault()
    const parsed = parseNewTags(item.tags ?? [], tagInput)
    if (parsed.length > 0) void addTags(parsed)
    else setTagInput('')
  }

  const removeTag = async (tag: string) => {
    if (savingTag) return
    setSavingTag(true)
    setError('')
    try {
      await onUpdate({ code: item.ex_code, remove_tags: [tag] })
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setSavingTag(false)
    }
  }

  const toggleCheckItem = useCallback(async (entry: ChecklistViewItem) => {
    if (savingCheck) return
    const nextChecked = !entry.checked
    setSavingCheck(true)
    setError('')
    setView(current => {
      if (!current) return current
      const items = current.items.map(it => it.id === entry.id ? { ...it, checked: nextChecked } : it)
      return { ...current, items, checked_count: items.filter(it => it.checked).length }
    })
    try {
      await onUpdate({ code: item.ex_code, check: { id: entry.id, checked: nextChecked } })
    } catch (e) {
      // 保存失败时撤回乐观勾选，界面回到服务端的状态。
      setView(current => {
        if (!current || current.ex_code !== item.ex_code) return current
        const items = current.items.map(it => it.id === entry.id && it.checked === nextChecked ? { ...it, checked: !nextChecked } : it)
        return { ...current, items, checked_count: items.filter(it => it.checked).length }
      })
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setSavingCheck(false)
    }
  }, [item.ex_code, onUpdate, savingCheck])

  const saveItemNote = async (entry: ChecklistViewItem) => {
    if (savingCheck) return
    const clean = itemNoteDraft.trim()
    setSavingCheck(true)
    setError('')
    try {
      await onUpdate({ code: item.ex_code, check: { id: entry.id, note: clean } })
      setEditingNoteId('')
      setItemNoteDraft('')
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setSavingCheck(false)
    }
  }

  const resetChecklist = async () => {
    if (savingCheck) return
    setSavingCheck(true)
    setError('')
    try {
      await onUpdate({ code: item.ex_code, checklist: [] })
      setEditingNoteId('')
      setItemNoteDraft('')
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setSavingCheck(false)
    }
  }

  const currentTags = item.tags ?? []
  const suggestedTags = useMemo(() => {
    const existing = new Set(currentTags.map(t => t.toLowerCase()))
    return allTags.filter(t => !existing.has(t.toLowerCase())).slice(0, 8)
  }, [allTags, currentTags])

  const groups = useMemo(() => groupChecklistByCategory(view?.items ?? []), [view])

  return <section className="watch-logic-panel card" aria-label={`${item.name} 投资逻辑与检查清单`}>
    <div className="watch-logic-header">
      <div>
        <h3>{item.name} <span>{item.ex_code}</span></h3>
        <p className="data-note">按“生意”而非价格做判断：记录买入理由、能力圈边界与企业检查清单。{item.updated_at ? `最近更新：${item.updated_at}` : ''}</p>
      </div>
      <div className="watch-logic-header-actions">
        <button type="button" onClick={onOpenResearch}>去研究页查看详情 →</button>
        <button type="button" className="icon-button" aria-label="收起投资逻辑面板" title="收起" onClick={onClose}><X size={16} aria-hidden="true" /></button>
      </div>
    </div>

    {error && <div className="error" role="alert">{error}</div>}

    <div className="watch-logic-grid">
      <div className="watch-logic-card">
        <h4>能力圈标签</h4>
        <div className="watch-tag-list">
          {currentTags.length > 0 ? currentTags.map(tag => (
            <span key={tag} className="watch-tag-chip">
              {tag}
              <button type="button" aria-label={`移除标签 ${tag}`} disabled={savingTag} onClick={() => void removeTag(tag)}>×</button>
            </span>
          )) : <span className="data-note">暂无能力圈标签（如：能力圈内、消费、高ROE、待观察）</span>}
        </div>
        <form className="watch-tag-form" onSubmit={onSubmitTag}>
          <input
            type="text"
            value={tagInput}
            maxLength={80}
            placeholder="输入标签，多个用逗号分隔"
            aria-label="新增能力圈标签"
            onChange={e => setTagInput(e.target.value)}
          />
          <button type="submit" disabled={savingTag || !tagInput.trim()}>添加标签</button>
        </form>
        {suggestedTags.length > 0 && <div className="watch-tag-suggestions">
          <span className="data-note">常用标签：</span>
          {suggestedTags.map(tag => <button key={tag} type="button" disabled={savingTag} onClick={() => void addTags([tag])}>+ {tag}</button>)}
        </div>}

        <form className="watch-thesis-form" onSubmit={e => void saveThesisAndNote(e)}>
          <label>
            <span>投资逻辑（买入理由）</span>
            <textarea
              rows={3}
              maxLength={4000}
              value={thesis}
              placeholder="记录这门生意的商业模式、持久竞争优势（护城河）、管理层资本配置及买入/持有前提…"
              onChange={e => { setThesis(e.target.value); setSavedNotice('') }}
            />
          </label>
          <label>
            <span>日常备注</span>
            <textarea
              rows={2}
              maxLength={2000}
              value={note}
              placeholder="跟踪事项、年报待核对问题或观察价位说明…"
              onChange={e => { setNote(e.target.value); setSavedNotice('') }}
            />
          </label>
          <div className="watch-thesis-actions">
            <button type="submit" className="primary-button" disabled={!dirty || savingText}>{savingText ? '保存中…' : '保存逻辑与备注'}</button>
            {(thesis || note) && <button type="button" disabled={savingText} onClick={() => { setThesis(''); setNote(''); setSavedNotice('') }}>清空输入</button>}
            {savedNotice && !dirty && <span className="data-note">{savedNotice}</span>}
          </div>
        </form>
      </div>

      <div className="watch-checklist-card">
        <div className="watch-checklist-header">
          <div>
            <h4>检查清单（企业 / 管理 / 财务 / 市场）</h4>
            <span className="data-note">
              {view ? `已勾选 ${view.checked_count} / ${view.total_count} 项` : '正在加载检查清单…'}
              {view?.quality_supported && view.quality_from_year ? ` · 质量参考财年 ${view.quality_from_year}–${view.quality_to_year}` : ''}
              {loadingQuality ? ' · 正在读取 sec quality 参考指标…' : ''}
            </span>
          </div>
          <div className="watch-checklist-toolbar">
            <button type="button" className="icon-button" aria-label="刷新质量参考指标" title="刷新质量参考指标" disabled={loadingQuality} onClick={() => setQualityReload(n => n + 1)}>
              <RefreshCw size={14} className={loadingQuality ? 'spin' : ''} aria-hidden="true" />
            </button>
            {view && (view.checked_count > 0 || view.items.some(it => it.note)) && (
              <button type="button" disabled={savingCheck} onClick={() => void resetChecklist()}>重置清单</button>
            )}
          </div>
        </div>

        {view?.quality_note && <div className="watch-quality-note" role="note">{view.quality_note}</div>}

        {loadingChecklist && !view ? <div className="data-note" role="status">正在读取检查清单…</div> : (
          <div className="watch-checklist-groups">
            {groups.map(group => (
              <div key={group.key} className="watch-checklist-group">
                <h5>{group.name}</h5>
                <ul className="watch-checklist-list">
                  {group.items.map(entry => {
                    const editing = editingNoteId === entry.id
                    return <li key={entry.id} className={entry.checked ? 'is-checked' : ''}>
                      <div className="watch-check-row">
                        <label className="watch-check-label">
                          <input
                            type="checkbox"
                            checked={entry.checked}
                            disabled={savingCheck}
                            onChange={() => void toggleCheckItem(entry)}
                          />
                          <span>
                            <strong>{entry.index}. {entry.question}</strong>
                            <small className="watch-check-source">{entry.source}</small>
                          </span>
                        </label>
                        <button
                          type="button"
                          className="watch-item-note-btn"
                          onClick={() => {
                            if (editing) {
                              setEditingNoteId('')
                              setItemNoteDraft('')
                            } else {
                              setEditingNoteId(entry.id)
                              setItemNoteDraft(entry.note ?? '')
                            }
                          }}
                        >
                          {editing ? '取消' : entry.note ? '改备注' : '+ 备注'}
                        </button>
                      </div>
                      {entry.reference && entry.reference.summary && (
                        <div className="watch-check-ref">参考：{entry.reference.summary}</div>
                      )}
                      {entry.note && !editing && (
                        <div className="watch-check-note">我的判断：{entry.note}</div>
                      )}
                      {editing && (
                        <div className="watch-check-note-editor">
                          <input
                            type="text"
                            maxLength={1000}
                            value={itemNoteDraft}
                            placeholder="记录你对该项的核查依据或疑问（留空并保存可清除）"
                            onChange={e => setItemNoteDraft(e.target.value)}
                          />
                          <button type="button" disabled={savingCheck} onClick={() => void saveItemNote(entry)}>保存</button>
                        </div>
                      )}
                    </li>
                  })}
                </ul>
              </div>
            ))}
          </div>
        )}

        <p className="data-note">{view?.disclaimer ?? '检查清单由用户自行判断和勾选，不计算总分，不构成投资建议。'} 命令行：sec watch note / tag / check。</p>
      </div>
    </div>
  </section>
}
