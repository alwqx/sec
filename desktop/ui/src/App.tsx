import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent } from 'react'
import { ArrowLeftRight, ChartCandlestick, FilePlusCorner, Newspaper, Coins, Factory, Landmark, MessageSquareText, PiggyBank, Settings as SettingsIcon, RefreshCw, Star, PanelLeftClose, PanelLeftOpen, type LucideIcon } from 'lucide-react'
import { loadWorkspace, saveWorkspace, saveSidebar, search, loadWatchlist, changeWatchlist, updateWatchlistItem } from './api'
import { tracker } from './telemetry'
import { bottomNavItem, computeSidebarTooltipPosition, findPage, navGroups, sidebarToggleText, watchNavBadge, type Page, type SidebarTooltipPosition } from './navigation'
import { sameSecurity, securityMarketLabel } from './security'
import type { BasicSecurity, WatchlistPatch, WorkspaceSettings, WorkspaceState } from './types'
import SearchBar from './components/SearchBar'
import SecurityList from './components/SecurityList'
import SecurityDetails from './components/SecurityDetails'
import ErrorBoundary from './components/ErrorBoundary'
import Overview from './components/Overview'
import Financials from './components/Financials'
import IPOCalendar from './components/IPOCalendar'
import Announcements from './components/Announcements'
import Settings from './components/Settings'
import Metal from './components/Metal'
import Commodity from './components/Commodity'
import Filings from './components/Filings'
import FundOverview from './components/FundOverview'
import HKCompany from './components/HKCompany'
import HKDividends from './components/HKDividends'
import HKFinancials from './components/HKFinancials'
import USCompany from './components/USCompany'
import USFinancials from './components/USFinancials'
import USDividends from './components/USDividends'
import WatchQuotes, { type CompareState } from './components/WatchQuotes'
import { useQuotes } from './hooks/useQuotes'
import Strategy from './components/Strategy'
import Simulate from './components/Simulate'
import Valuation from './components/Valuation'
import Quality from './components/Quality'
import Macro from './components/Macro'
import Fx from './components/Fx'
import AIChat from './components/AIChat'
import secLogo from '../../assets/sec-logo.svg'

type Tab = 'overview' | 'company' | 'financials' | 'dividends' | 'announcements' | 'technical' | 'valuation' | 'quality'
type SidebarTooltipTarget = 'sidebar-toggle' | Page

function isFocusVisible(element: HTMLElement): boolean {
  try { return element.matches(':focus-visible') } catch { return true }
}
const pageIcons: Record<Page, LucideIcon> = {
  watch: Star,
  research: ChartCandlestick,
  simulate: PiggyBank,
  ask: MessageSquareText,
  ipo: FilePlusCorner,
  announcements: Newspaper,
  macro: Landmark,
  fx: ArrowLeftRight,
  metal: Coins,
  commodity: Factory,
  settings: SettingsIcon,
}
const tabs: { id: Tab; title: string }[] = [
  { id: 'company', title: '概览' }, { id: 'overview', title: '行情' }, { id: 'financials', title: '财报' },
  { id: 'dividends', title: '分红' }, { id: 'announcements', title: '公告' }, { id: 'technical', title: '技术分析' }, { id: 'valuation', title: '估值' }, { id: 'quality', title: '质量' },
]
const initialWorkspace: WorkspaceState = { watchlist: [], settings: { refresh_seconds: 5, theme: 'dark', download_directory: '' } }

export default function App() {
  const [page, setPage] = useState<Page>('watch')
  // 对话面板第一次打开后一直保留（切到别的页面只是隐藏），对话和正在进行的回答不会丢；没打开过时不读取模型配置。
  const [askOpened, setAskOpened] = useState(false)
  useEffect(() => { if (page === 'ask') setAskOpened(true) }, [page])
  const [tab, setTab] = useState<Tab>('company')
  const [announcementScope, setAnnouncementScope] = useState<'latest' | 'selected'>('latest')
  const [listMode, setListMode] = useState<'watchlist' | 'search'>('watchlist')
  const [results, setResults] = useState<BasicSecurity[]>([])
  const [selected, setSelected] = useState<BasicSecurity | null>(null)
  const [searching, setSearching] = useState(false)
  const [searchedKey, setSearchedKey] = useState('')
  const [searchError, setSearchError] = useState('')
  const [workspace, setWorkspace] = useState(initialWorkspace)
  const [ready, setReady] = useState(false)
  // 左侧菜单是否收起为图标栏，保存在工作区设置（sidebar_hidden）里：Desktop 每次启动的端口不同，localStorage 记不住。
  // 读取工作区之后用保存的值，之后以界面上的状态为准，点击时立即切换、在后台保存。
  const [sidebarHidden, setSidebarHidden] = useState(false)
  const sidebarRef = useRef<HTMLElement | null>(null)
  const sidebarToggleRef = useRef<HTMLButtonElement | null>(null)
  const [sidebarTooltip, setSidebarTooltip] = useState<{ id: SidebarTooltipTarget; position: SidebarTooltipPosition } | null>(null)
  const [storeError, setStoreError] = useState('')
  const [saving, setSaving] = useState(false)
  const [storeRetry, setStoreRetry] = useState(0)
  const searchController = useRef<AbortController | null>(null)
  const pageContentRef = useRef<HTMLDivElement | null>(null)
  const savingRef = useRef(false)
  const watchRevision = useRef(0)
  // 投资逻辑的写入可以并发：pendingWrites 是在途写入数，期间不采用后台刷新；writeSequence 只让最后发出的写入结果生效，
  // 有写入重叠时，全部完成后再读一次列表，以服务端最终状态为准。
  const pendingWrites = useRef(0)
  const writeSequence = useRef(0)
  const writesOverlapped = useRef(false)
  const [watchRefresh, setWatchRefresh] = useState(0)
  // 对比选择放在这一层，切换证券和栏目都保留。
  const [compare, setCompare] = useState<CompareState>({ checked: [], only: false })
  const [askContextPulse, setAskContextPulse] = useState(0)

  useEffect(() => {
    const controller = new AbortController()
    setStoreError('')
    void loadWorkspace(controller.signal).then(state => {
      if (controller.signal.aborted) return
      setWorkspace(state)
      setSelected(current => current ?? state.watchlist[0] ?? null)
      setSidebarHidden(state.settings.sidebar_hidden ?? false)
      tracker.markReady(performance.now())
      setReady(true)
    }).catch((e: unknown) => {
      if (!controller.signal.aborted) setStoreError(e instanceof Error ? e.message : String(e))
    })
    return () => controller.abort()
  }, [storeRetry])

  useEffect(() => {
    const media = window.matchMedia('(prefers-color-scheme: dark)')
    const apply = () => { document.documentElement.dataset.theme = workspace.settings.theme === 'system' ? (media.matches ? 'dark' : 'light') : workspace.settings.theme }
    apply()
    media.addEventListener('change', apply)
    return () => media.removeEventListener('change', apply)
  }, [workspace.settings.theme])

  useEffect(() => () => searchController.current?.abort(), [])
  // 使用统计（开关在 main.tsx 读取）：首个页面浏览带上首次可交互耗时。研究页只有选中证券时才记录栏目。
  const researchTab = page === 'research' && selected ? tab : undefined
  useEffect(() => { if (ready) tracker.pageView(page, researchTab) }, [ready, page, researchTab])
  // 对话面板自己回到最新的问答，不回到顶部。
  useEffect(() => { if (page !== 'ask') pageContentRef.current?.scrollTo(0, 0) }, [page])
  // 侧栏展开/收起后：若键盘焦点仍停留在切换按钮上，按新布局重算提示位置与文案；否则收起旧提示。
  useLayoutEffect(() => {
    const toggleEl = sidebarToggleRef.current
    if (toggleEl && document.activeElement === toggleEl && isFocusVisible(toggleEl)) {
      const anchorRect = toggleEl.getBoundingClientRect()
      const railRight = sidebarRef.current?.getBoundingClientRect().right ?? anchorRect.right
      setSidebarTooltip({
        id: 'sidebar-toggle',
        position: computeSidebarTooltipPosition({
          kind: 'toggle',
          collapsed: sidebarHidden,
          anchor: anchorRect,
          railRight,
          viewportWidth: window.innerWidth,
          viewportHeight: window.innerHeight,
        }),
      })
      return
    }
    setSidebarTooltip(null)
  }, [sidebarHidden])
  useEffect(() => {
    if (!sidebarTooltip) return
    const dismiss = () => setSidebarTooltip(null)
    const onKeyDown = (e: globalThis.KeyboardEvent) => { if (e.key === 'Escape') dismiss() }
    window.addEventListener('resize', dismiss)
    window.addEventListener('keydown', onKeyDown)
    return () => {
      window.removeEventListener('resize', dismiss)
      window.removeEventListener('keydown', onKeyDown)
    }
  }, [sidebarTooltip])

  useEffect(() => {
    if (!ready || (page !== 'watch' && page !== 'research')) return
    const controller = new AbortController()
    let requestSequence = 0
    const refresh = () => {
      if (savingRef.current || pendingWrites.current > 0) return
      const revision = watchRevision.current
      const sequence = ++requestSequence
      void loadWatchlist(controller.signal).then(watchlist => {
        if (!controller.signal.aborted && !savingRef.current && pendingWrites.current === 0 && revision === watchRevision.current && sequence === requestSequence) setWorkspace(current => ({ ...current, watchlist }))
      }).catch((e: unknown) => {
        if (!controller.signal.aborted) setStoreError(e instanceof Error ? e.message : String(e))
      })
    }
    refresh()
    window.addEventListener('focus', refresh)
    return () => { controller.abort(); window.removeEventListener('focus', refresh) }
  }, [ready, page, listMode, watchRefresh])

  const persist = async (state: WorkspaceState) => {
    if (!ready || savingRef.current) return false
    savingRef.current = true
    watchRevision.current++
    setSaving(true)
    setStoreError('')
    try { setWorkspace(await saveWorkspace(state)); return true }
    catch (e) { setStoreError(e instanceof Error ? e.message : String(e)); return false }
    finally { savingRef.current = false; setSaving(false) }
  }

  const onSearch = useCallback(async (key: string) => {
    searchController.current?.abort()
    const controller = new AbortController()
    searchController.current = controller
    setSearching(true)
    setSearchError('')
    setSearchedKey(key)
    setPage('research')
    setListMode('search')
    setResults([])
    try {
      const items = await search(key, controller.signal)
      if (!controller.signal.aborted) setResults(items)
    } catch (e) {
      if (!controller.signal.aborted) setSearchError(e instanceof Error ? e.message : String(e))
    } finally {
      if (!controller.signal.aborted) setSearching(false)
    }
  }, [])

  const onSelect = (security: BasicSecurity) => { setSelected(security) }
  // 在自选页点一只证券，到研究页打开它。
  // 左侧切回自选列表，刚点的证券在列表里高亮。
  const openResearch = (security: BasicSecurity) => { setSelected(security); setListMode('watchlist'); setPage('research') }
  const openIPO = (security: BasicSecurity) => {
    setSelected(security)
    setTab('company')
    setPage('research')
  }
  const askCurrentSecurity = () => {
    setAskContextPulse(n => n + 1)
    setPage('ask')
  }
  const watched = selected !== null && workspace.watchlist.some(item => sameSecurity(item, selected))
  const toggleWatch = async () => {
    if (!selected || !ready || savingRef.current) return
    savingRef.current = true
    watchRevision.current++
    setSaving(true)
    setStoreError('')
    try {
      const watchlist = await changeWatchlist(watched ? 'remove' : 'add', selected)
      setWorkspace(current => ({ ...current, watchlist }))
    } catch (e) { setStoreError(e instanceof Error ? e.message : String(e)) }
    finally { savingRef.current = false; setSaving(false) }
  }
  const updateWatch = useCallback(async (patch: WatchlistPatch) => {
    if (!ready) return null
    watchRevision.current++
    setStoreError('')
    if (pendingWrites.current > 0) writesOverlapped.current = true
    pendingWrites.current++
    const sequence = ++writeSequence.current
    try {
      const watchlist = await updateWatchlistItem(patch)
      if (sequence === writeSequence.current) setWorkspace(current => ({ ...current, watchlist }))
      return watchlist
    } finally {
      pendingWrites.current--
      watchRevision.current++
      if (pendingWrites.current === 0 && writesOverlapped.current) {
        writesOverlapped.current = false
        setWatchRefresh(n => n + 1)
      }
    }
  }, [ready])
  // 设置页的草稿是打开时的副本，保存时保留当前的菜单状态，不用旧值覆盖。
  const saveSettings = (settings: WorkspaceSettings) => persist({ ...workspace, settings: { ...settings, sidebar_hidden: sidebarHidden } })
  const sidebarSequence = useRef(0)
  const showSidebarTooltip = (id: SidebarTooltipTarget, anchor: HTMLElement) => {
    if (id !== 'sidebar-toggle' && !sidebarHidden) return
    const anchorRect = anchor.getBoundingClientRect()
    const railRight = sidebarRef.current?.getBoundingClientRect().right ?? anchorRect.right
    const position = computeSidebarTooltipPosition({
      kind: id === 'sidebar-toggle' ? 'toggle' : 'nav',
      collapsed: sidebarHidden,
      anchor: anchorRect,
      railRight,
      viewportWidth: window.innerWidth,
      viewportHeight: window.innerHeight,
    })
    setSidebarTooltip({ id, position })
  }
  const hideSidebarTooltip = (id: SidebarTooltipTarget) => {
    setSidebarTooltip(current => (current?.id === id ? null : current))
  }
  const selectPage = (nextPage: Page) => {
    setSidebarTooltip(null)
    setPage(nextPage)
  }
  const toggleSidebar = () => {
    const hidden = !sidebarHidden
    setSidebarHidden(hidden)
    if (!ready) return
    // 只提交菜单状态：提交整份设置会用本页的旧副本覆盖其他标签页刚改的下载目录、外观等。
    // 返回最新设置，顺便同步其他标签页的修改；连续切换时只采用最后一次的结果。
    const sequence = ++sidebarSequence.current
    setStoreError('')
    saveSidebar(hidden)
      .then(state => { if (sequence === sidebarSequence.current) setWorkspace(current => ({ ...current, settings: state.settings })) })
      .catch(e => { if (sequence === sidebarSequence.current) setStoreError(e instanceof Error ? e.message : String(e)) })
  }
  const currentPage = findPage(page)
  const CurrentPageIcon = pageIcons[currentPage.id]
  const watchCount = watchNavBadge(ready, workspace.watchlist.length)
  const toggleCopy = sidebarToggleText(sidebarHidden)
  const sidebarTooltipContent = sidebarTooltip
    ? sidebarTooltip.id === 'sidebar-toggle'
      ? { label: toggleCopy.tip, badge: null }
      : { label: findPage(sidebarTooltip.id).title, badge: sidebarTooltip.id === 'watch' ? watchCount : null }
    : null
  const items = listMode === 'watchlist' ? workspace.watchlist : results
  const watchCodes = useMemo(() => workspace.watchlist.map(item => item.ex_code), [workspace.watchlist])
  // 只在能看到行情时轮询：自选页，或研究页左侧显示自选列表时。
  const watchQuotes = useQuotes(watchCodes, workspace.settings.refresh_seconds, ready && (page === 'watch' || (page === 'research' && listMode === 'watchlist')))
  const aShare = selected?.security_type === 'stock' && /^(SH|SZ|BJ)\d{6}$/i.test(selected.ex_code)
  const usStock = selected?.security_type === 'stock' && selected.ex_code.startsWith('$')
  const fund = selected?.security_type === 'fund' && /^OF\d{6}$/i.test(selected.ex_code)
  const hkStock = selected?.security_type === 'stock' && /^HK\d{5}$/i.test(selected.ex_code)

  const tabKey = (e: KeyboardEvent<HTMLButtonElement>, index: number) => {
    const direction = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0
    if (!direction && e.key !== 'Home' && e.key !== 'End') return
    e.preventDefault()
    const next = e.key === 'Home' ? 0 : e.key === 'End' ? tabs.length - 1 : (index + direction + tabs.length) % tabs.length
    setTab(tabs[next].id)
    document.getElementById(`tab-${tabs[next].id}`)?.focus()
  }

  return <div className="app">
    <div className="app-shell">
      <aside ref={sidebarRef} className={sidebarHidden ? 'sidebar sidebar--collapsed' : 'sidebar'} id="app-sidebar">
        <div className="brand">
          <div className="brand-identity">
            <img className="brand-mark" src={secLogo} alt="" width={28} height={28} />
            <strong className="brand-word">SEC</strong>
          </div>
          {/* 悬停或键盘聚焦时显示自绘提示；不用 title，系统 WebView 不一定显示原生提示，而且要等一会儿。 */}
          <button
            ref={sidebarToggleRef}
            type="button"
            className="sidebar-toggle ghost-button icon-button"
            aria-controls="app-sidebar"
            aria-expanded={!sidebarHidden}
            aria-label={toggleCopy.label}
            aria-describedby={sidebarTooltip?.id === 'sidebar-toggle' ? 'sidebar-tooltip' : undefined}
            onMouseEnter={e => showSidebarTooltip('sidebar-toggle', e.currentTarget)}
            onMouseLeave={() => hideSidebarTooltip('sidebar-toggle')}
            onFocus={e => { if (isFocusVisible(e.currentTarget)) showSidebarTooltip('sidebar-toggle', e.currentTarget) }}
            onBlur={() => hideSidebarTooltip('sidebar-toggle')}
            onClick={toggleSidebar}
          >
            {sidebarHidden ? <PanelLeftOpen size={17} strokeWidth={1.75} aria-hidden="true" /> : <PanelLeftClose size={17} strokeWidth={1.75} aria-hidden="true" />}
          </button>
        </div>
        <nav className="side-nav" aria-label="主导航" onScroll={() => setSidebarTooltip(null)}>
          <div className="nav-groups" onScroll={() => setSidebarTooltip(null)}>
            {navGroups.map(group => (
              <div key={group.id} className="nav-group" role="group" aria-labelledby={`nav-group-${group.id}`}>
                <span className="nav-group-label" id={`nav-group-${group.id}`}>{group.title}</span>
                <div className="nav-list">
                  {group.items.map(item => {
                    const Icon = pageIcons[item.id]
                    const badge = item.id === 'watch' ? watchCount : null
                    return (
                      <button
                        key={item.id}
                        type="button"
                        className="nav-item"
                        aria-current={page === item.id ? 'page' : undefined}
                        onMouseEnter={e => showSidebarTooltip(item.id, e.currentTarget)}
                        onMouseLeave={() => hideSidebarTooltip(item.id)}
                        onFocus={e => { if (isFocusVisible(e.currentTarget)) showSidebarTooltip(item.id, e.currentTarget) }}
                        onBlur={() => hideSidebarTooltip(item.id)}
                        onClick={() => selectPage(item.id)}
                      >
                        <Icon className="nav-icon" size={18} strokeWidth={1.75} aria-hidden="true" focusable="false" />
                        <span className="nav-label">{item.title}</span>
                        {badge !== null && <span className="nav-count mono" aria-label={`共 ${badge} 只自选`}>{badge}</span>}
                      </button>
                    )
                  })}
                </div>
              </div>
            ))}
          </div>
          <div className="sidebar-bottom">
            <button
              type="button"
              className="nav-item settings-nav"
              aria-current={page === bottomNavItem.id ? 'page' : undefined}
              onMouseEnter={e => showSidebarTooltip(bottomNavItem.id, e.currentTarget)}
              onMouseLeave={() => hideSidebarTooltip(bottomNavItem.id)}
              onFocus={e => { if (isFocusVisible(e.currentTarget)) showSidebarTooltip(bottomNavItem.id, e.currentTarget) }}
              onBlur={() => hideSidebarTooltip(bottomNavItem.id)}
              onClick={() => selectPage(bottomNavItem.id)}
            >
              <SettingsIcon className="nav-icon" size={18} strokeWidth={1.75} aria-hidden="true" focusable="false" />
              <span className="nav-label">{bottomNavItem.title}</span>
            </button>
          </div>
        </nav>
      </aside>
      <main className="main-body" id="main-content">
        <header className="app-header"><div className="page-heading">
          <CurrentPageIcon className="page-heading-icon" size={18} strokeWidth={1.75} aria-hidden="true" />
          <h1>{currentPage.title}</h1>
          {page === 'research' && selected && (
            <span className="header-breadcrumb" aria-label={`当前研究证券 ${selected.name} ${selected.ex_code}`}>
              <span className="header-breadcrumb-sep" aria-hidden="true">/</span>
              <span className="header-breadcrumb-name">{selected.name}</span>
              <span className="header-breadcrumb-code mono">{selected.ex_code}</span>
            </span>
          )}
        </div><div className="page-actions" id="page-actions">
          {selected && page !== 'research' && page !== 'watch' && (
            <button type="button" className="context-security ghost-button" onClick={() => setPage('research')}>
              <span>{selected.name}</span>
              <span className="context-security-code mono">{selected.ex_code}</span>
              <span aria-hidden="true">→</span>
            </button>
          )}
        </div>
        </header>
        <div ref={pageContentRef} className={page === 'research' ? 'page-content page-content--workspace' : 'page-content'}>
        {storeError && <div className="error" role="alert">{storeError}{!ready && <button onClick={() => setStoreRetry(n => n + 1)}>重新加载</button>}</div>}
        {!ready && !storeError && <div className="data-note" role="status">正在读取本地自选与设置…</div>}
        {page === 'watch' && ready && <div className="watch-page">
          {workspace.watchlist.length ? <WatchQuotes items={workspace.watchlist} state={watchQuotes} onSelect={openResearch} onGoResearch={() => setPage('research')} onUpdate={updateWatch} compare={compare} onCompare={setCompare} onRefresh={() => { setWatchRefresh(n => n + 1); watchQuotes.reload() }} refreshDisabled={!ready || saving} />
            : <div className="page-panel empty-state"><span>暂无自选证券。在研究页搜索并选中证券后，点击“加入自选”。</span><button className="primary-button" onClick={() => setPage('research')}>去研究页搜索</button></div>}
        </div>}
        {page === 'research' && <div className="workspace-grid">
          <section className="security-browser" aria-label="证券列表">
            <div className="browser-search"><SearchBar onSearch={onSearch} loading={searching} initialKey={searchedKey} /></div>
            <div className="browser-toolbar"><div className="browser-tabs segmented"><button aria-pressed={listMode === 'watchlist'} onClick={() => setListMode('watchlist')}>我的自选 <span>{workspace.watchlist.length}</span></button><button aria-pressed={listMode === 'search'} onClick={() => setListMode('search')}>搜索结果</button></div>
            {listMode === 'watchlist' && <button className="watchlist-refresh icon-button" aria-label="刷新自选" title="刷新自选" disabled={!ready || saving} onClick={() => setWatchRefresh(n => n + 1)}><RefreshCw size={15} aria-hidden="true" /></button>}
            </div>
            <div className="results-caption">{listMode === 'watchlist' ? '关注的证券，随时继续研究' : searchedKey ? `“${searchedKey}” · ${results.length} 个结果` : '在上方输入名称或代码'}</div>
            {listMode === 'search' && searchError && <div className="error" role="alert">{searchError}</div>}
            {listMode === 'watchlist' && watchQuotes.error && <div className="error" role="alert">行情刷新失败，价格可能不是最新。</div>}
            {listMode === 'search' && searching ? <div className="empty-state" role="status">正在搜索证券…</div>
              : <SecurityList items={items} selected={selected} onSelect={onSelect} quotes={listMode === 'watchlist' ? watchQuotes.quotes : undefined} emptyText={listMode === 'watchlist' ? '暂无自选证券。搜索并选中证券后，点击“加入自选”。' : searchedKey ? '未找到证券，请尝试其他名称或代码' : '输入关键字搜索证券'} />}
          </section>
          <section className="research-workspace" aria-label="个股研究">
            {selected ? <>
              <div className="security-head-wrap">
                <header className="security-header">
                  <div className="security-header-id">
                    <h2>{selected.name}</h2>
                    <span className="security-code-badge mono">{selected.ex_code}</span>
                    {securityMarketLabel(selected) && <span className="security-market-badge">{securityMarketLabel(selected)}</span>}
                  </div>
                  <div className="security-header-actions">
                    <button type="button" className="secondary-button security-ask-button" onClick={askCurrentSecurity}>
                      <MessageSquareText size={14} aria-hidden="true" />
                      向 AI 提问此股
                    </button>
                    <button type="button" className={watched ? 'watch-button is-watched' : 'watch-button'} aria-pressed={watched} aria-label={watched ? `将${selected.name}移出自选` : `将${selected.name}加入自选`} title={watched ? '点击移出自选' : '点击加入自选'} disabled={!ready || saving} onClick={toggleWatch}><Star size={14} fill={watched ? 'currentColor' : 'none'} aria-hidden="true" />{saving ? '保存中…' : watched ? '已加入自选' : '加入自选'}</button>
                  </div>
                </header>
                <div className="research-tabs" role="tablist" aria-label="个股研究栏目">{tabs.map((item, index) => <button key={item.id} id={`tab-${item.id}`} role="tab" aria-controls="research-panel" aria-selected={tab === item.id} tabIndex={tab === item.id ? 0 : -1} onKeyDown={e => tabKey(e, index)} onClick={() => setTab(item.id)}>{item.title}</button>)}</div>
              </div>
              <div className="research-panel" role="tabpanel" id="research-panel" aria-labelledby={`tab-${tab}`} key={`${selected.ex_code}-${tab}`}>
                <ErrorBoundary boundary="panel">{tab === 'overview' ? <Overview security={selected} interval={workspace.settings.refresh_seconds} />
                  : tab === 'technical' ? <Strategy code={selected.ex_code} />
                  : usStock && tab === 'announcements' ? <Filings code={selected.ex_code} />
                  : usStock && tab === 'company' ? <USCompany code={selected.ex_code} />
                  : hkStock && tab === 'company' ? <HKCompany code={selected.ex_code} />
                  : hkStock && tab === 'announcements' ? <Announcements code={selected.ex_code} compact hk />
                  : hkStock && tab === 'dividends' ? <HKDividends code={selected.ex_code} />
                  : hkStock && tab === 'financials' ? <HKFinancials code={selected.ex_code} />
                  : hkStock && tab === 'valuation' ? <Valuation code={selected.ex_code} />
                  : hkStock && tab === 'quality' ? <div className="empty-state">质量面板暂只支持沪深北 A 股和美国本土上市美股，港股暂不支持。</div>
                  : fund && tab === 'company' ? <FundOverview code={selected.ex_code} />
                  : usStock && tab === 'financials' ? <USFinancials code={selected.ex_code} name={selected.name} />
                  : usStock && tab === 'valuation' ? <Valuation code={selected.ex_code} />
                  : usStock && tab === 'quality' ? <Quality code={selected.ex_code} />
                  : usStock && tab === 'dividends' ? <USDividends code={selected.ex_code} />
                  : !aShare ? <div className="empty-state">此栏目暂仅支持沪深北 A 股，当前证券可在「行情」中查看行情。</div>
                  : tab === 'valuation' ? <Valuation code={selected.ex_code} />
                  : tab === 'quality' ? <Quality code={selected.ex_code} />
                  : tab === 'financials' ? <Financials security={selected} />
                  : tab === 'announcements' ? <Announcements code={selected.ex_code} compact />
                  : <SecurityDetails security={selected} tab={tab} />}</ErrorBoundary>
              </div>
            </> : <div className="welcome-state"><div className="welcome-symbol" aria-hidden="true">↗</div><h2>从一只证券开始研究</h2><p>搜索证券，或从自选列表中选择。<br />行情、公司资料、财报与公告都在这里。</p><div className="welcome-examples">试试 <button onClick={() => void onSearch('招商银行')}>招商银行</button><button onClick={() => void onSearch('腾讯控股')}>腾讯控股</button><button onClick={() => void onSearch('AAPL')}>AAPL</button></div></div>}
          </section>
        </div>}
        {askOpened && <div hidden={page !== 'ask'}><ErrorBoundary boundary="page"><AIChat security={selected} active={page === 'ask'} contextPulse={askContextPulse} /></ErrorBoundary></div>}
        <ErrorBoundary key={page} boundary="page">
        {page === 'simulate' && <ErrorBoundary boundary="page"><Simulate initialCode={selected?.ex_code} /></ErrorBoundary>}
        {page === 'macro' && <Macro />}
        {page === 'fx' && <Fx />}
        {page === 'metal' && <Metal />}
        {page === 'commodity' && <Commodity />}
        {page === 'ipo' && <IPOCalendar onSelect={openIPO} />}
        {page === 'announcements' && <div className="global-announcements page-panel"><div className="scope-bar"><span>公告范围</span><button aria-pressed={announcementScope === 'latest' || !aShare} onClick={() => setAnnouncementScope('latest')}>最新披露</button><button disabled={!aShare} aria-pressed={announcementScope === 'selected' && !!aShare} onClick={() => setAnnouncementScope('selected')}>{selected ? selected.name : '当前证券'}</button></div><ErrorBoundary key={announcementScope === 'selected' && aShare ? selected!.ex_code : 'latest'}><Announcements compact code={announcementScope === 'selected' && aShare ? selected!.ex_code : ''} /></ErrorBoundary></div>}
        {page === 'settings' && (ready ? <Settings settings={workspace.settings} saving={saving} onSave={saveSettings} /> : <div className="page-panel empty-state">读取本地数据后可修改设置</div>)}
        </ErrorBoundary>
        </div>
      </main>
    </div>
    {sidebarTooltip && sidebarTooltipContent && (
      <div
        id="sidebar-tooltip"
        className={`sidebar-tooltip sidebar-tooltip--${sidebarTooltip.position.placement}`}
        role="tooltip"
        style={{ left: `${sidebarTooltip.position.left}px`, top: `${sidebarTooltip.position.top}px` }}
      >
        <span>{sidebarTooltipContent.label}</span>
        {sidebarTooltipContent.badge !== null && (
          <span className="sidebar-tooltip-badge mono">{sidebarTooltipContent.badge}</span>
        )}
      </div>
    )}
  </div>
}
