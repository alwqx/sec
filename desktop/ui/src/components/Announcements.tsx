import { useCallback, useState, type FormEvent } from 'react'
import { announcements } from '../api'
import { isAShareAnnualReport } from '../annualReport'
import { useAIModels } from '../hooks/useAIModels'
import { useResource } from '../hooks/useResource'
import ResourceState from './ResourceState'
import Pagination from './Pagination'
import AnnouncementSummary from './AnnouncementSummary'
import AnnualReportActions from './AnnualReportActions'
import SummaryModelPicker from './SummaryModelPicker'

const categories = { '': '全部公告', annual: '年报', halfyear: '中报', q1: '一季报', q3: '三季报', insider: '增减持公告' }
type Category = keyof typeof categories

// hk 为 true 时是港股：巨潮的港股公告没有类别，不显示类别和增减持筛选，只能搜索标题。
export default function Announcements({ code = '', compact = false, hk = false }: { code?: string; compact?: boolean; hk?: boolean }) {
  const [page, setPage] = useState(1)
  const [category, setCategory] = useState<Category>('')
  const [draft, setDraft] = useState('')
  const [key, setKey] = useState('')
  const [copied, setCopied] = useState('')
  const [copyError, setCopyError] = useState('')
  const load = useCallback((signal: AbortSignal) => announcements(page, code, key, category, signal), [page, code, key, category])
  const resource = useResource(load)
  const models = useAIModels()
  const { profile, unavailable } = models
  const submit = (e: FormEvent) => { e.preventDefault(); setPage(1); setKey(draft.trim()) }
  const copy = async (url: string) => {
    try { await navigator.clipboard.writeText(url); setCopied(url); setCopyError('') }
    catch { setCopyError('复制失败，请使用原文链接打开或复制链接地址。') }
  }
  return <section className={compact ? 'research-section' : 'page-panel'}>
    <form className="section-toolbar announcement-search" onSubmit={submit}>{!hk && <><label className="visually-hidden" htmlFor={compact ? 'stock-ann-type' : 'ann-type'}>公告类别</label><select id={compact ? 'stock-ann-type' : 'ann-type'} value={category} onChange={e => { setCategory(e.target.value as Category); setPage(1); setCopied(''); setCopyError('') }}>{Object.entries(categories).filter(([value]) => code || value !== 'insider').map(([value, title]) => <option key={value} value={value}>{title}</option>)}</select></>}<label className="visually-hidden" htmlFor={compact ? 'stock-ann-key' : 'ann-key'}>公告关键字</label><input id={compact ? 'stock-ann-key' : 'ann-key'} value={draft} onChange={e => setDraft(e.target.value)} placeholder="搜索公告标题" maxLength={100} /><button type="submit" className="primary-button" disabled={resource.loading}>查询</button><button type="button" onClick={resource.reload} disabled={resource.loading}>刷新</button></form>
    <p className="data-note">巨潮资讯 · {code ? '当前证券公告' : '最新披露公告'} · {hk ? '港股公告没有类别，可搜索标题' : categories[category]} · 原文可打开或复制链接。</p>
    <SummaryModelPicker models={models} sends="公告 PDF 提取的文本（A 股年报只发送“管理层讨论与分析”章节）" extra="摘要附物理 PDF 页码，A 股年报另可对照上年经营计划与本年实际（不调用模型），扫描件暂不支持。" />
    {category === 'insider' && <p className="data-note">按标题包含“增持”或“减持”匹配，不是结构化的高管交易记录，也可能是公司增持其他公司或股东的承诺。{resource.data?.truncated && '结果过多，只显示部分结果，部分年份可能缺失。'}</p>}
    {copyError && <p className="error" role="alert">{copyError}</p>}
    <ResourceState {...resource} retry={resource.reload} />
    {resource.data && (resource.data.results.length === 0 ? <div className="empty-state">暂无符合条件的公告</div> : <ul className="announcement-list">{resource.data.results.map((item, i) => <li key={`${code}-${page}-${category}-${key}-${item.id}-${i}`}><div className="announcement-meta"><time>{item.date || '日期未知'}</time><span>{item.name} {item.code}</span></div><h3>{item.title}</h3><div className="announcement-actions"><a href={item.url} target="_blank" rel="noopener noreferrer" onClick={e => {
      if (!window.secOpenDisclosure) return
      e.preventDefault()
      void window.secOpenDisclosure(item.url).catch(() => setCopyError('打开原文失败，请复制链接到浏览器。'))
    }}>查看原文 ↗</a><button onClick={() => void copy(item.url)}>{copied === item.url ? '已复制链接' : '复制链接'}</button></div>{isAShareAnnualReport(item) ? <AnnualReportActions code={item.code || code} year={item.annual_year!} url={item.url} profile={profile} unavailable={unavailable} /> : <AnnouncementSummary url={item.url} profile={profile} unavailable={item.summarizable ? unavailable : '该公告没有 PDF 原文，无法摘要'} />}</li>)}</ul>)}
    {resource.data && <Pagination page={page} total={resource.data.total} hasMore={resource.data.has_more} loading={resource.loading} onPage={setPage} />}
  </section>
}
