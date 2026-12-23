import { useCallback, useEffect, useMemo, useState, type FormEvent, type KeyboardEvent, type PointerEvent } from 'react'
import { simulate } from '../api'
import { useResource } from '../hooks/useResource'
import { buildSimulateQuery, emptyDraft, eventNote, eventTypes, feeFields, isCNFundCode, referenceSeries, simulateCode, taxText, type SimulateDraft, type TaxMode } from '../simulate'
import { actionEvent, tracker } from '../telemetry'
import type { HoldPoint, HoldResult, SimulateResponse } from '../types'

const money = (value: number) => value.toLocaleString('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 2 })
const signedMoney = (value: number) => `${value > 0 ? '+' : ''}${money(value)}`
const percent = (value: number | null | undefined) => value == null ? '—' : `${value > 0 ? '+' : ''}${value.toFixed(2)}%`
const drawdown = (value: number) => value === 0 ? '0.00%' : `-${value.toFixed(2)}%`

const series = [
  { key: 'equity', label: '总资产', color: 'var(--series-1)' },
  { key: 'dividends', label: '累计分红（税前）', color: 'var(--series-2)' },
  { key: 'reference', label: '等比复权对照', color: 'var(--series-3)' },
] as const

// EquityChart 画总资产面积图，叠加累计分红线和等比复权对照线；悬停或左右方向键选择交易日。
function EquityChart({ curve, reference, invested, closeDigits = 2 }: { curve: HoldPoint[]; reference: (number | null)[]; invested: number; closeDigits?: number }) {
  const [node, setNode] = useState<HTMLDivElement | null>(null)
  const [width, setWidth] = useState(640)
  const [selected, setSelected] = useState<number | null>(null)
  useEffect(() => {
    if (!node) return
    const observer = new ResizeObserver(entries => setWidth(Math.max(260, entries[0].contentRect.width)))
    observer.observe(node)
    return () => observer.disconnect()
  }, [node])
  const hasReference = reference.some(value => value !== null)
  const left = 76, right = width - 12, top = 10, bottom = 220, height = 248
  const values = curve.flatMap(p => [p.equity, p.dividends_cum]).concat(reference.filter((v): v is number => v !== null), invested, 0)
  const low = Math.min(...values), high = Math.max(...values), pad = (high - low) * .06 || high * .01 || 1
  const y = (value: number) => bottom - (value - low) / (high + pad - low) * (bottom - top)
  const x = (index: number) => curve.length === 1 ? (left + right) / 2 : left + index * (right - left) / (curve.length - 1)
  const current = Math.max(0, Math.min(selected ?? curve.length - 1, curve.length - 1))
  const point = curve[current]
  const pick = (event: PointerEvent<SVGSVGElement>) => {
    const bounds = event.currentTarget.getBoundingClientRect()
    setSelected(Math.max(0, Math.min(curve.length - 1, Math.round(((event.clientX - bounds.left) * width / bounds.width - left) / (right - left) * (curve.length - 1)))))
  }
  const key = (event: KeyboardEvent<SVGSVGElement>) => {
    if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return
    event.preventDefault()
    setSelected(Math.max(0, Math.min(curve.length - 1, current + (event.key === 'ArrowLeft' ? -1 : 1))))
  }
  const equityPath = curve.map((p, i) => `${i ? 'L' : 'M'}${x(i)},${y(p.equity)}`).join(' ')
  const area = `${equityPath} L${x(curve.length - 1)},${y(low)} L${x(0)},${y(low)} Z`
  const dividendPath = curve.map((p, i) => `${i ? 'L' : 'M'}${x(i)},${y(p.dividends_cum)}`).join(' ')
  // 对照缺失的日子断开，不插值。
  let referencePath = '', open = false
  reference.forEach((value, i) => {
    if (value === null) { open = false; return }
    referencePath += `${open ? 'L' : 'M'}${x(i)},${y(value)} `
    open = true
  })
  const shown = hasReference ? series : series.slice(0, 2)
  const readout = { equity: point.equity, dividends: point.dividends_cum, reference: reference[current] }
  return <div className="chart-box" ref={setNode}>
    <div className="period-readout">
      <strong>{point.date}</strong>
      {shown.map(s => <span key={s.key}><b style={{ background: s.color }} />{s.label} {readout[s.key] == null ? '—' : money(readout[s.key]!)}</span>)}
      <span>持股 {point.shares.toLocaleString('zh-CN')} · 现金 {money(point.cash)} · 收盘 {point.close.toFixed(closeDigits)}</span>
    </div>
    <svg width={width} height={height} role="img" tabIndex={0} aria-label="总资产曲线，叠加累计分红和等比复权对照，左右方向键选择交易日" onPointerMove={pick} onPointerDown={pick} onPointerLeave={() => setSelected(null)} onKeyDown={key}>
      {[0, .5, 1].map(t => { const value = low + (high + pad - low) * t; return <g key={t}><line className="chart-grid chart-grid--dashed" x1={left} x2={right} y1={y(value)} y2={y(value)} /><text x={left - 6} y={y(value) + 4} textAnchor="end">{Math.round(value).toLocaleString('zh-CN')}</text></g> })}
      <line className="chart-axis" x1={left} x2={right} y1={y(invested)} y2={y(invested)} strokeDasharray="4 4" />
      <path className="simulate-area" d={area} />
      <path className="period-line" stroke="var(--series-1)" d={equityPath} />
      <path className="period-line" stroke="var(--series-2)" d={dividendPath} />
      {hasReference && <path className="period-line simulate-reference" stroke="var(--series-3)" d={referencePath} />}
      {selected !== null && <line className="chart-grid" x1={x(current)} x2={x(current)} y1={top} y2={bottom} />}
      <text x={left} y={height - 4}>{curve[0].date}</text><text x={right} y={height - 4} textAnchor="end">{curve[curve.length - 1].date}</text>
    </svg>
    <div className="chart-legend">{shown.map(s => <span key={s.key}><b style={{ background: s.color }} />{s.label}</span>)}<span>虚线为总投入</span></div>
  </div>
}

function Summary({ data }: { data: SimulateResponse }) {
  const r = data.result, s = r.summary
  const taxed = s.tax_paid != null
  const isUSD = data.currency === 'USD'
  const moneyUnit = isUSD ? 'USD' : '元'
  const isFund = isCNFundCode(data.ex_code)
  const shareUnit = isFund ? '份' : '股'
  const closeDigits = isFund ? 3 : 2
  const sellFeeNote = isFund
    ? `扣佣金 ${money(s.sell_fee)}，无印花税，只用于展示`
    : isUSD && r.options.fees.stamp_tax === 0
      ? `扣佣金 ${money(s.sell_fee)}，只用于展示`
      : `扣佣金和印花税 ${money(s.sell_fee)}，只用于展示`
  const tiles: [string, string, string?][] = [
    ['总投入', money(s.invested)],
    ['期末资产', money(s.final_equity), `现金 ${money(s.final_cash)} + ${isFund ? '持仓' : '持股'} ${s.final_shares.toLocaleString('zh-CN')}${isFund ? ' 份' : ''} × ${s.final_close.toFixed(closeDigits)}`],
    ['总收益', percent(s.total_return), `${signedMoney(s.final_equity - s.invested)} ${moneyUnit}`],
    ['年化收益', percent(s.annualized)],
    ['最大回撤', drawdown(s.max_drawdown), s.max_drawdown > 0 ? `${s.drawdown_start} 至 ${s.drawdown_end}` : undefined],
    [taxed ? '累计分红（税前）' : '累计现金分红', money(s.dividends), taxed ? `税后 ${money(s.dividends_after_tax ?? 0)}，红利税 ${money(s.tax_paid ?? 0)}` : undefined],
    ['股数', `${s.initial_shares.toLocaleString('zh-CN')} → ${s.final_shares.toLocaleString('zh-CN')}`],
    ['等比复权对照', r.reference ? percent(r.reference.total_return) : '—', r.reference ? `年化 ${percent(r.reference.annualized)}` : '取不到复权价格'],
  ]
  return <>
    <dl className="metrics-strip simulate-tiles">
      {tiles.map(([label, value, sub]) => <div key={label} className="metric-tile"><dt>{label}</dt><dd>{value}</dd>{sub && <dd className="simulate-tile-sub">{sub}</dd>}</div>)}
    </dl>
    <div className="table-scroll simulate-breakdown"><table className="data-table"><tbody>
      <tr><th>买入</th><td className="num-col">{s.begin}，{s.initial_shares.toLocaleString('zh-CN')} {shareUnit}，成交价 {s.buy_price.toFixed(3)}</td></tr>
      <tr><th>持仓市值变化</th><td className="num-col">{signedMoney(s.price_gain)}</td></tr>
      <tr><th>费用</th><td className="num-col">{money(s.fees)}</td></tr>
      {r.options.reinvest && <tr><th>再投入金额</th><td className="num-col">{money(s.reinvested)}</td></tr>}
      <tr><th>成本股息率</th><td className="num-col">{s.yield_on_cost.toFixed(2)}%<small>近 12 个月分红 ÷ 总投入</small></td></tr>
      <tr><th>期末卖出净额</th><td className="num-col">{money(s.liquidation_value)}<small>{sellFeeNote}</small></td></tr>
    </tbody></table></div>
    <p className="data-note">{taxed
      ? '总收益 = 累计分红（税前） + 持仓市值变化 − 费用 − 红利税；持仓市值变化 = 期末市值 − 买入成交额 − 再投入成交额。'
      : '总收益 = 累计现金分红 + 持仓市值变化 − 费用；持仓市值变化 = 期末市值 − 买入成交额 − 再投入成交额。'}
      {taxed && s.tax_note && ` 税制：${s.tax_note.replace(/。?$/, '。')}`}
      {r.reference && ' 等比复权对照按收盘买入、分红再投入计算，没有费用和取整。'}</p>
  </>
}

function Years({ result, closeDigits = 2 }: { result: HoldResult; closeDigits?: number }) {
  const taxed = result.summary.tax_paid != null
  return <div className="table-scroll"><table className="data-table">
    <thead><tr><th>年份</th><th className="num-col">年初资产</th><th className="num-col">年末资产</th><th className="num-col">年收益率</th><th className="num-col">当年分红</th>{taxed && <th className="num-col">红利税</th>}<th className="num-col">送转股数</th><th className="num-col">年末股数</th><th className="num-col">年末收盘</th></tr></thead>
    <tbody>{result.years.map(y => <tr key={y.year}><td className="mono">{y.year}</td><td className="num-col">{money(y.begin_equity)}</td><td className="num-col">{money(y.end_equity)}</td><td className="num-col">{percent(y.return)}</td><td className="num-col">{money(y.dividends)}</td>{taxed && <td className="num-col">{y.tax == null ? '—' : money(y.tax)}</td>}<td className="num-col">{y.bonus_shares.toLocaleString('zh-CN')}</td><td className="num-col">{y.end_shares.toLocaleString('zh-CN')}</td><td className="num-col">{y.end_close.toFixed(closeDigits)}</td></tr>)}</tbody>
  </table></div>
}

function Ledger({ result }: { result: HoldResult }) {
  const taxed = result.summary.tax_paid != null
  return <div className="table-scroll"><table className="data-table">
    <thead><tr><th>日期</th><th>类型</th><th className="num-col">股数变化</th><th className="num-col">持股</th><th className="num-col">价格</th><th className="num-col">金额</th><th className="num-col">费用</th>{taxed && <th className="num-col">税额</th>}<th className="num-col">现金</th><th>说明</th></tr></thead>
    <tbody>{result.ledger.map((e, i) => <tr key={`${e.date}-${e.type}-${i}`}>
      <td className="mono">{e.date}</td><td>{eventTypes[e.type] ?? e.type}</td>
      <td className="num-col">{e.shares === 0 ? '—' : `${e.shares > 0 ? '+' : ''}${e.shares.toLocaleString('zh-CN')}`}</td>
      <td className="num-col">{e.shares_after.toLocaleString('zh-CN')}</td>
      <td className="num-col">{e.price > 0 ? e.price.toFixed(3) : '—'}</td>
      <td className="num-col">{e.amount > 0 ? money(e.amount) : '—'}</td>
      <td className="num-col">{e.type === 'buy' || e.type === 'reinvest' ? money(e.fee) : '—'}</td>
      {taxed && <td className="num-col">{e.tax == null ? '—' : money(e.tax)}</td>}
      <td className="num-col">{money(e.cash_after)}</td><td>{eventNote(e)}</td>
    </tr>)}</tbody>
  </table></div>
}

function Result({ data }: { data: SimulateResponse }) {
  const r = data.result, s = r.summary
  const reference = useMemo(() => referenceSeries(r.curve, r.reference_curve), [r])
  const fees = r.options.fees
  const isUSD = data.currency === 'USD'
  const isFund = isCNFundCode(data.ex_code)
  const closeDigits = isFund ? 3 : 2
  const sourceDesc = isUSD || isFund ? '不复权日线 + 新浪差价复权因子反推事件' : '不复权日线 + 逐笔分红送转'
  const currencyDesc = isUSD ? '美元（USD，不换算汇率）' : '人民币元'
  const feeUnit = isUSD ? 'USD' : '元'
  const stampDesc = isFund
    ? '沪深基金卖出无印花税'
    : isUSD && fees.stamp_tax === 0
      ? '无印花税'
      : `期末卖出另计印花税 ${Number((fees.stamp_tax * 100).toFixed(4))}%`
  return <>
    <section className="page-panel" aria-label="模拟结果">
      <div className="section-caption"><h2>{data.name || data.ex_code} <span className="mono">{data.ex_code}</span></h2><span>{s.begin} 买入，持有到 {s.end}</span></div>
      <p className="data-note">口径：{sourceDesc}，{r.options.reinvest ? '现金分红当天按收盘价整手再投入' : '现金分红留作现金'}；{taxText(r)}；金额单位{currencyDesc}。成本：佣金 {Number((fees.commission * 100).toFixed(4))}%（最低 {fees.min_commission} {feeUnit}），滑点 {Number((fees.slippage * 100).toFixed(4))}%；{stampDesc}。</p>
      {r.warnings.length > 0 && <div className="simulate-warnings">{r.warnings.map(w => <p key={w} className="warning-notice" role="note">{w}</p>)}</div>}
      <Summary data={data} />
      {r.curve.length > 0 && <EquityChart curve={r.curve} reference={reference} invested={s.invested} closeDigits={closeDigits} />}
    </section>
    <section className="page-panel" aria-label="年度明细"><h2>年度明细</h2><Years result={r} closeDigits={closeDigits} /></section>
    <section className="page-panel" aria-label="事件流水"><h2>事件流水</h2><Ledger result={r} /></section>
  </>
}

// Simulate 是「模拟投资」页：某天买入一只沪深 A 股后一直持有，看总资产、分红和股数的变化。结果和 sec simulate --json 相同。
export default function Simulate({ initialCode }: { initialCode?: string }) {
  const [draft, setDraft] = useState<SimulateDraft>(() => ({ ...emptyDraft, code: simulateCode(initialCode) }))
  const [query, setQuery] = useState<Record<string, string> | null>(null)
  const [validation, setValidation] = useState('')
  const load = useCallback((signal: AbortSignal) => query ? simulate(query, signal) : Promise.resolve(null), [query])
  const resource = useResource(load)
  const set = <K extends keyof SimulateDraft>(name: K, value: SimulateDraft[K]) => setDraft(d => ({ ...d, [name]: value }))
  const submit = (event: FormEvent) => {
    event.preventDefault()
    const built = buildSimulateQuery(draft)
    if ('error' in built) { setValidation(built.error); return }
    setValidation('')
    setQuery(built.query)
    tracker.track(actionEvent('run_simulate', 'simulate'))
  }
  return <div className="simulate-page">
    <section className="page-panel" aria-label="模拟参数">
      <form className="simulate-form" onSubmit={submit}>
        <label>代码<input aria-label="代码" placeholder="SH600036 / SH510300 / $AAPL" value={draft.code} onChange={e => set('code', e.target.value)} /></label>
        <label>买入日<input aria-label="买入日" type="date" value={draft.date} onChange={e => set('date', e.target.value)} /></label>
        <label>股数<input aria-label="股数" inputMode="numeric" placeholder="整手，如 1000" value={draft.shares} onChange={e => set('shares', e.target.value)} /></label>
        <label>投入现金<input aria-label="投入现金" inputMode="decimal" placeholder="元" value={draft.cash} onChange={e => set('cash', e.target.value)} /></label>
        <label>成交价<input aria-label="成交价" inputMode="decimal" placeholder="可选" value={draft.price} onChange={e => set('price', e.target.value)} /></label>
        <label>成交时点<select aria-label="成交时点" value={draft.at} onChange={e => set('at', e.target.value as SimulateDraft['at'])}><option value="close">收盘</option><option value="open">开盘</option></select></label>
        <label>结束日<input aria-label="结束日" type="date" value={draft.end} onChange={e => set('end', e.target.value)} /></label>
        <label>税制<select aria-label="税制" value={draft.tax} onChange={e => set('tax', e.target.value as TaxMode)}><option value="none">税前</option><option value="cn">A 股差别化红利税</option><option value="fixed">固定税率</option></select></label>
        {draft.tax === 'fixed' && <label>税率 %<input aria-label="固定税率 %" inputMode="decimal" value={draft.taxRate} onChange={e => set('taxRate', e.target.value)} /></label>}
        <label className="simulate-check"><input type="checkbox" checked={draft.reinvest} onChange={e => set('reinvest', e.target.checked)} />分红再投入</label>
        <details className="simulate-fees">
          <summary>费率</summary>
          <div>{feeFields.map(([name, label, placeholder]) => <label key={name}>{label}<input aria-label={label} inputMode="decimal" placeholder={placeholder} value={draft[name]} onChange={e => set(name, e.target.value)} /></label>)}</div>
        </details>
        <button type="submit" className="primary-button" disabled={resource.loading && query !== null}>开始模拟</button>
      </form>
      <p className="data-note">股数和投入现金至少填一个：只填股数时投入 = 股数 × 成交价 + 费用；只填现金时按整手买到最多，零头留作现金；都填时买指定股数，剩余现金留作现金，总投入按现金计算。买入日不是交易日时顺延到下一个交易日；结束日留空为最新交易日。支持沪深 A 股个股、沪深 ETF/LOF（一手 100 份，卖出无印花税）和美股个股（一手 1 股，USD 计价，代码带 $ 前缀如 $AAPL）；沪深代码建议带 SH/SZ 前缀，只填六位数字时按搜索的第一个结果补交易所（如 000001 可能匹配到上证指数）。结束日留空时结果最多缓存 10 分钟。</p>
      {validation && <p className="error" role="alert">{validation}</p>}
    </section>
    {query && resource.loading && <div className="page-panel empty-state" role="status"><span className="loading-dot" />正在模拟…</div>}
    {query && !resource.loading && resource.error && <div className="page-panel empty-state"><p className="error" role="alert">{resource.error}</p>{resource.errorStatus !== 400 && <button type="button" onClick={resource.reload}>重新模拟</button>}</div>}
    {!query && <div className="page-panel empty-state">填写代码、买入日和股数（或投入现金）后开始模拟。</div>}
    {resource.data && !resource.loading && <Result data={resource.data} />}
    <p className="data-note">{resource.data && (resource.data.currency === 'USD' || isCNFundCode(resource.data.ex_code))
      ? '模拟按新浪差价复权因子反推的事件机械计算：拆合股/份额折算零碎部分向下取整，同日拆股与分红按先分红后拆股处理，红利税按所选税制估算、实际以券商代扣为准；不构成投资建议。'
      : '模拟按公开的分红送转记录或差价复权因子反推事件机械计算：送转与拆合股零碎部分向下取整，配股不认购也不修正，红利税按所选税制估算、实际以券商代扣为准；不构成投资建议。'}</p>
  </div>
}
