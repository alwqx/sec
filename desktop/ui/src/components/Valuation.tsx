import { useCallback, useEffect, useMemo, useRef, useState, type FormEvent, type KeyboardEvent, type PointerEvent } from 'react'
import { valuation } from '../api'
import { useResource } from '../hooks/useResource'
import type { ValuationDCF, ValuationDividends, ValuationYields, ValuationHistory, ValuationMultiple, ValuationPeers, ValuationResult } from '../types'
import { money } from '../format'
import ResourceState from './ResourceState'
import ValuationExplanation from './ValuationExplanation'

const multiples = { pe: 'PE（TTM）', pb: 'PB（MRQ）', ps: 'PS（TTM）' } as const
type MultipleKey = keyof typeof multiples
const levels = { low: '偏低', neutral: '中性', high: '偏高' }
// 留空时由后端决定默认值，实际使用的参数显示在结果里。
const dcfFields = [['growth', '增长率 %', '自动'], ['terminal', '永续增长率 %', '默认'], ['wacc', '折现率 %', '默认'], ['margin', '安全边际 %', '默认']] as const
const defaultParams: Record<string, string> = { growth: '', terminal: '', wacc: '', margin: '', base: '', wacc_source: '' }
// 现金基数与 sec valuation --dcf-base 一致，留空为所有者收益。
const baseOptions = [['', '所有者收益（默认）'], ['fcf', '自由现金流'], ['profit', '净利润 × 70%']] as const
const waccOptions = [['', '固定折现率'], ['treasury', '10 年期国债收益率']] as const

const fixed = (value: number | null | undefined, digits = 2) => value === null || value === undefined ? '—' : value.toFixed(digits)
const percent = (value: number | null | undefined, digits = 1) => value === null || value === undefined ? '—' : `${value.toFixed(digits)}%`
const signed = (value: number) => `${value > 0 ? '+' : ''}${value.toFixed(1)}%`
// unitOf 是金额单位：美股为美元，港股为港元。
function unitOf(data: ValuationResult) {
  if (data.currency === 'USD') return '美元'
  if (data.currency === 'HKD') return '港元'
  return '元'
}

function currentMultiple(item: ValuationMultiple) {
  if (item.current !== null) return item.current.toFixed(2)
  return item.raw !== null ? `不适用（上游值 ${item.raw.toFixed(2)}）` : '—'
}

function HistoryChart({ dates, item, label }: { dates: string[]; item: ValuationMultiple; label: string }) {
  if (!item.history) return <div className="empty-state">{item.note ? `${label}：${item.note}。` : `${label}没有可用的历史数据（亏损或净资产为负的交易日不计入）。`}</div>
  return <HistoryLines dates={dates} item={item} label={label} history={item.history} />
}

function HistoryLines({ dates, item, label, history }: { dates: string[]; item: ValuationMultiple; label: string; history: ValuationHistory }) {
  const container = useRef<HTMLDivElement>(null)
  const [width, setWidth] = useState(600)
  const [selected, setSelected] = useState<number | null>(null)
  useEffect(() => {
    if (!container.current) return
    const observer = new ResizeObserver(entries => setWidth(Math.max(240, entries[0].contentRect.width)))
    observer.observe(container.current)
    return () => observer.disconnect()
  }, [])
  const count = dates.length
  const left = 58, right = width - 14, top = 12, bottom = 200, height = 226
  const padding = (history.max - history.min) * .08 || history.max * .01 || 1
  const low = history.min - padding, high = history.max + padding
  const x = (index: number) => count === 1 ? (left + right) / 2 : left + index * (right - left) / (count - 1)
  const y = (value: number) => bottom - (value - low) / (high - low) * (bottom - top)
  // 移动光标只改变选中日期，路径不用重算。
  const { path, dots } = useMemo(() => {
    let continued = false
    const path = item.series.map((value, index) => {
      if (value === null) { continued = false; return '' }
      const command = continued ? 'L' : 'M'
      continued = true
      return `${command}${x(index)},${y(value)}`
    }).join(' ')
    const dots = item.series.flatMap((value, index) => value !== null && item.series[index - 1] == null && item.series[index + 1] == null ? [{ index, value }] : [])
    return { path, dots }
    // x 和 y 只由下面这些值决定。
  }, [item.series, width, low, high])
  const current = Math.max(0, Math.min(selected ?? count - 1, count - 1))
  const selectPointer = (event: PointerEvent<SVGSVGElement>) => {
    const bounds = event.currentTarget.getBoundingClientRect()
    const position = (event.clientX - bounds.left) * width / bounds.width
    setSelected(Math.max(0, Math.min(count - 1, Math.round((position - left) / (right - left) * (count - 1)))))
  }
  const selectKey = (event: KeyboardEvent<SVGSVGElement>) => {
    if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return
    event.preventDefault()
    setSelected(event.key === 'Home' ? 0 : event.key === 'End' ? count - 1 : Math.max(0, Math.min(count - 1, current + (event.key === 'ArrowLeft' ? -1 : 1))))
  }
  return <div className="history-chart" ref={container}>
    <div className="candle-detail"><time>{dates[current]}</time><span>{label} {fixed(item.series[current])}</span><span>中位 {history.median.toFixed(2)}</span></div>
    <svg width="100%" height={height} viewBox={`0 0 ${width} ${height}`} role="img" tabIndex={0} aria-label={`${label}历史，${count} 个交易日；左右方向键选择交易日`} onKeyDown={selectKey} onPointerMove={selectPointer} onPointerDown={selectPointer} onPointerLeave={() => setSelected(null)}>
      {[history.min, history.max].map((value, index) => <g key={index}><line className="chart-grid chart-grid--dashed" x1={left} x2={right} y1={y(value)} y2={y(value)} /><text x={left - 8} y={y(value) + 4} textAnchor="end">{value.toFixed(2)}</text></g>)}
      <line className="strategy-level" x1={left} x2={right} y1={y(history.median)} y2={y(history.median)} /><text x={left - 8} y={y(history.median) + 4} textAnchor="end">{history.median.toFixed(2)}</text>
      <path className="strategy-line strategy-line-0" d={path} />
      {dots.map(dot => <circle key={dot.index} className="valuation-dot" cx={x(dot.index)} cy={y(dot.value)} r={2} />)}
      {selected !== null && <line className="chart-grid" x1={x(current)} x2={x(current)} y1={top} y2={bottom} strokeDasharray="3 4" />}
      <text x={left} y={bottom + 18}>{dates[0]}</text><text x={right} y={bottom + 18} textAnchor="end">{dates[count - 1]}</text>
    </svg>
  </div>
}

function Summary({ data }: { data: ValuationResult }) {
  const us = data.currency === 'USD'
  const hk = data.currency === 'HKD'
  return <section className="research-card card" aria-label="核心估值指标">
    <dl className="quote-grid metrics-grid">
      <div><dt>收盘价{us ? '（美元）' : hk ? '（港元）' : ''}</dt><dd>{data.price.toFixed(2)}</dd></div>
      <div><dt>总市值</dt><dd>{money(data.market_cap, unitOf(data))}</dd></div>
      <div><dt>PE（TTM）</dt><dd>{currentMultiple(data.pe)}</dd></div>
      <div><dt>PB（MRQ）</dt><dd>{currentMultiple(data.pb)}</dd></div>
      <div><dt>PS（TTM）</dt><dd>{currentMultiple(data.ps)}</dd></div>
      <div><dt>PEG</dt><dd>{fixed(data.peg)}</dd></div>
      <div><dt>ROE（{data.roe_year || '—'} {us || hk ? '财年，期末权益' : '年报加权'}）</dt><dd>{percent(data.roe)}</dd></div>
      <div><dt>净利润 CAGR{data.growth.rate !== null && `（${data.growth.from_year}–${data.growth.to_year}）`}</dt><dd>{percent(data.growth.rate)}</dd></div>
      <div><dt>每股收益（TTM）</dt><dd>{fixed(data.eps)}</dd></div>
      <div><dt>每股净资产</dt><dd>{fixed(data.bvps)}</dd></div>
      <div><dt>格雷厄姆数</dt><dd>{fixed(data.graham)}</dd></div>
      <div><dt>格雷厄姆数相对收盘价</dt><dd>{data.graham_margin === null ? '—' : signed(data.graham_margin)}</dd></div>
    </dl>
    <p className="data-note">{data.industry || '行业未知'} · 数据日期 {data.trade_date} · {us ? '美股估值由 SEC XBRL 财务数据和新浪不复权日线计算：市值 = 收盘价 × 当时申报的流通股数（封面股数；只按类别申报时从申报封面页读取各类股数，按新浪的当前股数折算成所查这类股票；都没有时用季度稀释加权股数；拆股后按比例调整），PE、PS 用最近四个季度，PB 用最近一期股东权益，只用当天之前已经申报的数值，报告期后来被重述时用重述后的数字；美股没有同行业对比。' : hk ? '港股当前 PE、PB 来自东方财富行情，历史分位按每股口径由东方财富原币财报、不复权日线和公开汇率计算，港股暂无同行业对比，金融机构（银行、保险）只参考 PB 和股息率；' : 'PE、PB、PS 由东方财富按收盘价计算，'}每股收益和每股净资产由这些倍数反推，与年报披露的{us ? '稀释' : '基本'}每股收益口径不同。{data.growth.rate === null && data.growth.note && ` 增长率不可用：${data.growth.note}。`}</p>
  </section>
}

function Multiples({ data }: { data: ValuationResult }) {
  const hk = data.currency === 'HKD'
  const [key, setKey] = useState<MultipleKey>(() => data.pe.current === null && data.pe.history === null && data.pb.history !== null ? 'pb' : 'pe')
  const item = data[key]
  return <section className="research-card card" aria-label="历史估值">
    <div className="section-toolbar"><div className="segmented" role="group" aria-label="估值倍数">{(Object.keys(multiples) as MultipleKey[]).map(name => <button key={name} aria-pressed={key === name} onClick={() => setKey(name)}>{multiples[name]}</button>)}</div>
      {item.history && <span className="data-note">{item.history.since} 以来 {item.history.samples} 个交易日 · {item.history.short ? '样本不足，不计算分位和情景' : `当前分位 ${percent(item.history.percentile, 0)}`}</span>}</div>
    <HistoryChart key={key} dates={data.dates} item={item} label={multiples[key]} />
    {item.scenarios.length > 0 && <div className="table-scroll"><table className="data-table"><thead><tr><th>假设倍数</th><th className="num-col">对应股价</th><th className="num-col">相对收盘价</th></tr></thead>
      <tbody>{item.scenarios.map(row => <tr key={row.label}><td>{row.label}（{row.multiple.toFixed(2)}）</td><td className="num-col">{row.price.toFixed(2)}</td><td className="num-col">{signed(row.change)}</td></tr>)}</tbody></table></div>}
    <p className="data-note">分位是不高于当前值的交易日占比，亏损或净资产为负的交易日不计入，{hk ? '港股少于 3 年（720 个交易日）' : '少于 250 个交易日'}时不计算。情景只调整倍数，假设盈利、净资产和营收不变。</p>
  </section>
}

function Annuals({ data }: { data: ValuationResult }) {
  if (!data.annuals.length) return null
  return <section className="research-card card" aria-label="年报数据"><div className="section-caption"><h3>年报</h3></div>
    <div className="table-scroll valuation-annuals"><table className="data-table"><thead><tr><th>年度</th><th className="num-col">基本每股收益</th><th className="num-col">每股净资产</th><th className="num-col">加权 ROE</th><th className="num-col">营业总收入</th><th className="num-col">归母净利润</th></tr></thead>
      <tbody>{data.annuals.map(row => <tr key={row.year}><td className="mono">{row.year}</td><td className="num-col">{fixed(row.eps)}</td><td className="num-col">{fixed(row.bps)}</td><td className="num-col">{percent(row.roe)}</td><td className="num-col">{money(row.revenue, unitOf(data))}</td><td className="num-col">{money(row.profit, unitOf(data))}</td></tr>)}</tbody></table></div></section>
}

// 默认列出的公司数，按总市值排序。
const peerListSize = 10
const peerMultiple = (value: number | null) => value === null || value <= 0 ? '—' : value.toFixed(2)

function Peers({ peers, note }: { peers: ValuationPeers | null; note: string }) {
  const [all, setAll] = useState(false)
  if (!peers) return <section className="research-card card" aria-label="同行业对比"><div className="section-caption"><h3>同行业对比</h3></div><div className="empty-state">{note}</div></section>
  const items = all ? peers.items : peers.items.filter((item, index) => index < peerListSize || item.self)
  return <section className="research-card card" aria-label="同行业对比"><div className="section-caption"><h3>同行业对比：{peers.board}</h3><span>{peers.date} · 共 {peers.items.length} 家</span></div>
    <div className="table-scroll"><table className="data-table"><thead><tr><th>指标</th><th className="num-col">当前值</th><th className="num-col">行业中位</th><th className="num-col">相对中位</th><th className="num-col">排名（低到高）</th><th>分位</th><th className="num-col">参与比较</th></tr></thead>
      <tbody>{(Object.keys(multiples) as MultipleKey[]).map(key => { const item = peers[key]; const clamped = item.percentile !== null && Number.isFinite(item.percentile) ? Math.max(0, Math.min(100, item.percentile)) : null; return <tr key={key}><td className="cell-strong">{multiples[key]}</td><td className="num-col is-accent-text">{fixed(item.current)}</td><td className="num-col">{item.short ? '样本不足' : fixed(item.median)}</td><td className="num-col">{item.premium === null ? '—' : signed(item.premium)}</td><td className="num-col">{item.rank === null ? '—' : `${item.rank} / ${item.samples}`}</td><td>{clamped === null ? <span className="data-note">—</span> : <span className="percentile-cell num"><span className="percentile-track" aria-hidden="true"><span className="percentile-fill" style={{ width: `${clamped}%` }} /></span><span className="percentile-val">{percent(item.percentile, 0)}</span></span>}</td><td className="num-col">{item.samples} 家，排除 {item.excluded} 家</td></tr> })}</tbody></table></div>
    <div className="table-scroll valuation-peers"><table className="data-table"><thead><tr><th>公司</th><th>代码</th><th className="num-col">总市值</th><th className="num-col">PE</th><th className="num-col">PB</th><th className="num-col">PS</th></tr></thead>
      <tbody>{items.map(item => <tr key={item.code} className={item.self ? 'valuation-peer-self' : undefined}><td>{item.name}</td><td className="mono">{item.code}</td><td className="num-col">{money(item.market_cap)}</td><td className="num-col">{peerMultiple(item.pe)}</td><td className="num-col">{peerMultiple(item.pb)}</td><td className="num-col">{peerMultiple(item.ps)}</td></tr>)}</tbody></table></div>
    {peers.items.length > peerListSize && <button type="button" onClick={() => setAll(!all)}>{all ? `只看总市值前 ${peerListSize} 家` : `显示全部 ${peers.items.length} 家`}</button>}
    <p className="data-note">比较同一交易日、东方财富同一行业的公司。倍数小于等于 0 或缺失的公司不参与比较，中位数偏向盈利公司；少于 5 家时不计算中位数和排名。行业内公司的业务和增长可能差别很大。</p>
  </section>
}

function Dividends({ dividends, note, currency }: { dividends: ValuationDividends | null; note: string; currency: string }) {
  const us = currency === 'USD'
  const hk = currency === 'HKD'
  if (!dividends) return <section className="research-card card" aria-label="分红"><div className="section-caption"><h3>分红</h3></div><div className="empty-state">{note}</div></section>
  const { history, years, pending, mismatches } = dividends
  return <section className="research-card card" aria-label="分红"><div className="section-caption"><h3>分红</h3></div>
    <dl className="quote-grid metrics-grid">
      <div><dt>股息率{dividends.fiscal_year ? `（${dividends.fiscal_year} 财年）` : hk ? '（过去 12 个月除净）' : ''}</dt><dd>{percent(dividends.yield, 2)}</dd></div>
      <div><dt>每股分红</dt><dd>{dividends.per_share.toFixed(3)}</dd></div>
      <div><dt>近 5 个财年平均股息率</dt><dd>{percent(dividends.average_5y, 2)}</dd></div>
      <div><dt>历史中位</dt><dd>{percent(history?.median, 2)}</dd></div>
      <div><dt>历史范围</dt><dd>{history ? `${history.min.toFixed(2)}% ~ ${history.max.toFixed(2)}%` : '—'}</dd></div>
      <div><dt>历史分位</dt><dd>{history?.short ? '样本不足' : percent(history?.percentile, 0)}</dd></div>
      <div><dt>连续分红</dt><dd>{dividends.consecutive_years} 个财年</dd></div>
    </dl>
    {years.length > 0 ? <div className="table-scroll valuation-annuals"><table className="data-table"><thead><tr><th>财年</th><th className="num-col">每股现金分红</th><th className="num-col">{us ? '稀释每股收益' : '基本每股收益'}</th><th className="num-col">分红率</th></tr></thead>
      <tbody>{years.map(row => <tr key={row.year}><td className="mono">{row.year}</td><td className="num-col">{row.per_share.toFixed(3)}</td><td className="num-col">{fixed(row.eps)}</td><td className="num-col">{percent(row.payout)}</td></tr>)}</tbody></table></div> : <div className="empty-state">有分红记录，但没有实施过现金分红。</div>}
    {!us && !hk && !dividends.mismatch_checked && <p className="data-note">未能和新浪核对，东方财富可能缺少特别分红，股息率可能偏低。</p>}
    {mismatches.length > 0 && <p className="warning-notice" role="note">近 5 年有 {mismatches.length} 次分红和新浪记录不一致，股息率按东方财富计算，可能有偏差：{mismatches.map(item => `${item.ex_date} 新浪 ${item.sina.toFixed(4)}，东方财富 ${item.east_money === null ? '缺少' : item.east_money.toFixed(4)}`).join('；')}</p>}
    {pending.length > 0 && <p className="data-note">未除息，不计入股息率：{pending.map(item => `${item.report} ${item.progress} ${item.plan}`).join('；')}</p>}
    {us ? <p className="data-note">股息率是最近一个完整财年支付的现金股息总额（现金流量表）除以当前市值，不受拆股影响，上方的每股分红是支付总额除以当前股数；财年表的每股现金分红取年报披露的每股宣告股息，没有时用支付总额除以稀释股数；分红率 = 支付的股息 ÷ 归母净利润。历史分位只比较有分红的交易日，只用当天之前已经申报的年报。分红可能不持续。</p>
    : hk ? <p className="data-note">股息率是过去 12 个月除净的每股现金分红（港元）除以不复权收盘价，不含实物分派和送股。历史分位只比较有分红的交易日，样本少于 3 年（720 个交易日）时不计算。分红可能不持续。</p>
    : <p className="data-note">股息率是最近完整财年（年度分红已除息）的税前每股现金分红，按当前股本调整送转后除以收盘价，不含送转、配股和回购。最近一次分红超过 18 个月时按 0 计算。历史分位只比较有分红的交易日。东方财富可能缺少特别分红，近 5 年的记录会尽量和新浪核对，不一致或没能核对时在上方说明。分红可能不持续。财年表按报告期归属，金额和每股收益都是当时的股本口径；没有年度分红或财年内发生送转时不计算分红率。</p>}
  </section>
}

// DCFBaseYears 列出所有者收益和自由现金流用到的逐年科目，便于和现金流量表核对。
function DCFBaseYears({ dcf, unit }: { dcf: ValuationDCF; unit: string }) {
  const years = dcf.base_years ?? []
  if (!years.length) return null
  return <><div className="table-scroll valuation-annuals"><table className="data-table"><thead><tr><th>年度</th><th className="num-col">归母净利润</th><th className="num-col">折旧摊销</th><th className="num-col">资本支出</th><th className="num-col">维持性资本支出</th><th className="num-col">所有者收益</th><th className="num-col">经营现金流</th><th className="num-col">自由现金流</th><th>说明</th></tr></thead>
    <tbody>{years.map(row => <tr key={row.year}><td className="mono">{row.year}</td><td className="num-col">{money(row.net_profit, unit)}</td><td className="num-col">{money(row.da, unit)}</td><td className="num-col">{money(row.capex, unit)}</td><td className="num-col">{money(row.maintenance_capex, unit)}</td><td className="num-col">{money(row.owner_earnings, unit)}</td><td className="num-col">{money(row.ocf, unit)}</td><td className="num-col">{money(row.fcf, unit)}</td><td>{row.note ?? ''}</td></tr>)}</tbody></table></div>
    <p className="data-note">最近一年 {money(dcf.base_latest, unit)}，3 年平均 {money(dcf.base_average, unit)}，所用期间：{dcf.base_period}。维持性资本支出以折旧摊销近似，不超过实际资本支出；折旧摊销、资本支出和经营现金流来自合并现金流量表，含少数股东部分。</p></>
}

function DCFResult({ data, loading, error, errorStatus, retry }: { data: ValuationResult; loading: boolean; error: string; errorStatus?: number | null; retry: () => void }) {
  const dcf = data.dcf
  if (loading || error) return <ResourceState loading={loading} error={error} errorStatus={errorStatus} retry={retry} />
  const unit = unitOf(data)
  if (!dcf.applicable) return <><DCFBaseYears dcf={dcf} unit={unit} /><div className="empty-state">{dcf.note}</div></>
  return <>
    <dl className="quote-grid metrics-grid">
      <div><dt>每股价值</dt><dd>{fixed(dcf.per_share)}</dd></div>
      <div><dt>扣除安全边际后</dt><dd>{fixed(dcf.fair_price)}</dd></div>
      <div><dt>相对收盘价</dt><dd>{dcf.upside === null ? '—' : signed(dcf.upside)}</dd></div>
      <div><dt>反向 DCF 隐含 5 年增长率</dt><dd>{dcf.implied_growth === null ? '无解' : percent(dcf.implied_growth)}</dd></div>
      <div><dt>现金基数（{dcf.base_period}）</dt><dd>{money(dcf.base_cash, unit)}</dd></div>
      <div><dt>增长期现值</dt><dd>{money(dcf.growth_pv, unit)}</dd></div>
      <div><dt>终值现值（占 {dcf.terminal_share?.toFixed(0) ?? '—'}%）</dt><dd>{money(dcf.terminal_pv, unit)}</dd></div>
    </dl>
    <DCFBaseYears dcf={dcf} unit={unit} />
    <p className="data-note">现金基数：{dcf.base_label}。增长率 {percent(dcf.params.growth)}：{dcf.growth_source}。永续增长率 {percent(dcf.params.terminal_growth)}{dcf.terminal_growth_source ? `（${dcf.terminal_growth_source}）` : ''}，折现率 {percent(dcf.params.wacc, 2)}（{dcf.wacc_source}），安全边际 {percent(dcf.params.margin_of_safety)}。{dcf.note ? `${dcf.note}。` : ''}{dcf.implied_growth === null && dcf.implied_growth_note ? `反向 DCF：${dcf.implied_growth_note}。` : ''}</p>
  </>
}

const spread = (value: number | null) => value === null ? '—' : `${value > 0 ? '+' : ''}${value.toFixed(2)}`
const withNote = (basis: string, note?: string) => note ? `${basis}；${note}` : basis

// Yields 并列盈利收益率、所有者收益率、FCF 收益率与 10 年期国债收益率，与 sec valuation -m yield 一致，只做事实对照。
function Yields({ yields, unit }: { yields: ValuationYields | null; unit: string }) {
  if (!yields) return null
  const caption = <div className="section-caption"><h3>收益率与国债对照</h3></div>
  if (!yields.supported) return <section className="research-card card" aria-label="收益率与国债对照">{caption}<div className="empty-state">{yields.note}</div></section>
  const period = yields.cash_year ? `${yields.cash_year} 年报` : '最近一个财年年报'
  const treasury = yields.treasury
  const marketCap = yields.market_cap > 0 ? money(yields.market_cap, unit) : '不可用'
  const rows = [
    ['盈利收益率', yields.earnings_yield, yields.earnings_spread, withNote(`100 ÷ PE（TTM）${fixed(yields.pe)}`, yields.earnings_yield_note)],
    ['所有者收益率', yields.owner_yield, yields.owner_spread, withNote(`所有者收益 ${money(yields.owner_earnings, unit)} ÷ 市值，${period}`, yields.owner_yield_note)],
    ['FCF 收益率', yields.fcf_yield, yields.fcf_spread, withNote(`自由现金流 ${money(yields.fcf, unit)} ÷ 市值，${period}`, yields.fcf_yield_note)],
  ] as const
  return <section className="research-card card" aria-label="收益率与国债对照">{caption}
    {yields.warning && <p className="warning-notice" role="note">{yields.warning}</p>}
    <div className="table-scroll"><table className="data-table"><thead><tr><th>指标</th><th className="num-col">数值</th><th className="num-col">减国债（百分点）</th><th>口径</th></tr></thead>
      <tbody>{rows.map(([label, value, diff, basis]) => <tr key={label}><td className="cell-strong">{label}</td><td className="num-col">{percent(value, 2)}</td><td className="num-col">{spread(diff)}</td><td>{basis}</td></tr>)}
        <tr><td className="cell-strong">10 年期国债收益率</td><td className="num-col">{treasury ? percent(treasury.rate, 2) : '—'}</td><td className="num-col">—</td><td>{treasury ? `${treasury.source}，${treasury.date}` : yields.treasury_note}</td></tr></tbody></table></div>
    <p className="data-note">市值 {marketCap}（{yields.trade_date}）。所有者收益和自由现金流与 DCF 逐年科目同一口径，取最近一个财年，为负时收益率也为负。A 股用中债、美股用美国财政部 10 年期国债收益率。这里只并列事实，不判断高估低估；利差历史见命令行 sec valuation -m yield。</p>
  </section>
}

export default function Valuation({ code }: { code: string }) {
  const [draft, setDraft] = useState(defaultParams)
  const [params, setParams] = useState(defaultParams)
  const load = useCallback((signal: AbortSignal) => valuation({ code, ...params }, signal), [code, params])
  const resource = useResource(load)
  // 改 DCF 参数时保留已有内容，参数有误也不能让表单消失。
  const last = useRef<ValuationResult | null>(null)
  if (resource.data) last.current = resource.data
  const data = resource.data ?? last.current
  const submit = (event: FormEvent) => { event.preventDefault(); setParams({ ...draft }) }
  const reset = () => { setDraft(defaultParams); setParams(defaultParams) }
  return <div className="valuation-page">
    <ValuationExplanation key={code} code={code} params={params} data={resource.data} loading={resource.loading} error={resource.error} />
    {!data && <ResourceState {...resource} retry={resource.reload} />}
    {data && <>
      <Summary data={data} />
      <Multiples data={data} />
      <Peers peers={data.peers} note={data.peers_note} />
      <Dividends dividends={data.dividends} note={data.dividends_note} currency={data.currency} />
      <Yields yields={data.yields} unit={unitOf(data)} />
      <section className="research-card card" aria-label="规则汇总"><div className="section-caption"><h3>规则汇总：{data.assessment}</h3></div>
        {data.signals.length > 0 && <div className="table-scroll"><table className="data-table"><thead><tr><th>指标</th><th>判断</th><th>依据</th></tr></thead>
          <tbody>{data.signals.map(row => <tr key={row.name}><td>{row.name}</td><td>{levels[row.level]}</td><td>{row.rule}</td></tr>)}</tbody></table></div>}
        <p className="data-note">按上述规则的偏低、偏高个数比较得出，少于两条规则时显示数据不足；同行业参与比较的公司少于 10 家时不计入行业规则。这只是机械汇总，未考虑公司基本面。{data.peers_note && ` ${data.peers_note}。`}{data.dividends_note && ` ${data.dividends_note}。`}</p></section>
      <section className="research-card card" aria-label="DCF"><div className="section-caption"><h3>DCF 折现</h3></div>
        <form className="section-toolbar strategy-form" onSubmit={submit}>
          <label>现金基数<select aria-label="现金基数" value={draft.base} onChange={event => setDraft({ ...draft, base: event.target.value })}>{baseOptions.map(([value, label]) => <option key={value} value={value}>{label}</option>)}</select></label>
          <label>折现率来源<select aria-label="折现率来源" value={draft.wacc_source} onChange={event => setDraft({ ...draft, wacc_source: event.target.value })}>{waccOptions.map(([value, label]) => <option key={value} value={value}>{label}</option>)}</select></label>
          {dcfFields.map(([name, label, placeholder]) => <label key={name}>{label}<input aria-label={label} inputMode="decimal" placeholder={placeholder} value={draft[name]} onChange={event => setDraft({ ...draft, [name]: event.target.value })} /></label>)}
          <button type="submit" className="primary-button">应用</button><button type="button" onClick={reset}>恢复默认</button>
        </form>
        {data.dcf.warning && <p className="warning-notice" role="note">{data.dcf.warning}</p>}
        <DCFResult data={data} loading={resource.loading} error={resource.error} errorStatus={resource.errorStatus} retry={resource.reload} />
        <p className="data-note">两阶段股权现金流折现：5 年增长期加永续期，折现结果视为股权价值，未单独扣除净负债。现金基数默认为所有者收益（归母净利润 + 折旧摊销 − 维持性资本支出），可选自由现金流（经营现金流 − 全部资本支出）或旧口径（近四个季度归母净利润 × 70%）；所有者收益和自由现金流取近 3 个年报平均，港股暂只支持旧口径（未指定时自动回退为旧口径）。折现率可选 10 年期国债收益率（A 股中债，美股美国财政部），取不到时回退为固定折现率，此时折现率一栏是回退值；永续增长率留空且国债收益率低于 4% 时，会自动下调至不高于国债收益率 − 1 个百分点。增长率留空时取近 5 年净利润 CAGR，限制在 ±15%；填 0 表示零增长。反向 DCF 沿用其他参数，求每股价值等于收盘价的 5 年增长率。结果对参数高度敏感。</p></section>
      <Annuals data={data} />
      {data.shares_note && <p className="data-note">股数说明：{data.shares_note}</p>}
      <p className="data-note">{data.disclaimer} 命令行：sec valuation。</p>
    </>}
  </div>
}
