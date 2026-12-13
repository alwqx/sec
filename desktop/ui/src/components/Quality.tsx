import { useCallback, useState } from 'react'
import { quality } from '../api'
import { useResource } from '../hooks/useResource'
import { money } from '../format'
import {
  pct, peerMedianText, peerMetricDescription, peerMetricValue, peerRankText,
  percentileText, qualityColumns, qualityUnit, shareChangeText, shareCount,
  summaryText, summaryValue, times, visiblePeerItems,
} from '../quality'
import type { QualityResult, QualityYear } from '../types'
import ResourceState from './ResourceState'

const peerListSize = 10

function cell(year: QualityYear, key: keyof QualityYear, format: 'pct' | 'times' | 'money', unit: string) {
  const value = year[key] as number | null
  return format === 'pct' ? pct(value) : format === 'times' ? times(value) : money(value, unit)
}

function PercentileBar({ value, short }: { value: number | null | undefined; short?: boolean }) {
  if (short || value === null || value === undefined || !Number.isFinite(value)) {
    return <span className="data-note">—</span>
  }
  const clamped = Math.max(0, Math.min(100, value))
  return (
    <span className="percentile-cell num">
      <span className="percentile-track" aria-hidden="true">
        <span className="percentile-fill" style={{ width: `${clamped}%` }} />
      </span>
      <span className="percentile-val">{percentileText(value)}</span>
    </span>
  )
}

function Retention({ data }: { data: QualityResult }) {
  const t = data.retention
  const unit = qualityUnit(data)
  return <section className="research-card card" aria-label="留存检验"><div className="section-caption"><h3>1 元留存检验</h3></div>
    {t.from_year && <div className="table-scroll"><table className="data-table"><thead><tr><th>项目</th><th className="num-col">数值</th><th>说明</th></tr></thead>
      <tbody>
        <tr><td>累计留存收益</td><td className="num-col">{money(t.retained, unit)}</td><td>{t.from_year}–{t.to_year} 共 {t.years} 年，归母净利润 − 现金分红</td></tr>
        <tr><td>期初市值</td><td className="num-col">{money(t.start_market_cap, unit)}</td><td>{t.base_year} 年末，收盘价日期 {t.start_date || '—'}</td></tr>
        <tr><td>期末市值</td><td className="num-col">{money(t.end_market_cap, unit)}</td><td>{t.to_year} 年末，收盘价日期 {t.end_date || '—'}</td></tr>
        <tr><td>市值增量</td><td className="num-col">{money(t.market_cap_change, unit)}</td><td /></tr>
        <tr><td>每留存 1 {unit}对应市值增加</td><td className="num-col is-accent-text">{times(t.per_dollar)}</td><td>市值增量 ÷ 累计留存收益</td></tr>
        <tr><td>增量 ROE</td><td className="num-col">{pct(t.incremental_roe)}</td><td>（{t.to_year} − {t.base_year} 年归母净利润）÷ {t.base_year} 起至 {t.to_year} 前一年的累计留存 {money(t.incremental_retained, unit)}</td></tr>
      </tbody></table></div>}
    <p className="data-note">{t.rule}{t.note && `。${t.note}`}</p>
  </section>
}

function Shares({ data }: { data: QualityResult }) {
  const s = data.shares
  const unit = qualityUnit(data)
  if (!s) return null
  return <section className="research-card card" aria-label="股本变化与回购"><div className="section-caption"><h3>股本变化与回购</h3></div>
    <p className="data-note">{[s.rule, s.note, s.buyback_rule].filter(Boolean).join('。')}</p>
    {s.years.length > 0 && <div className="table-scroll valuation-annuals"><table className="data-table"><thead><tr>
      <th>财年</th><th>统计日</th><th className="num-col">总股数</th><th className="num-col">调整倍数</th><th className="num-col">可比股数</th><th className="num-col">变化</th><th className="num-col">回购金额</th><th className="num-col">回购均价</th><th className="num-col">PE</th><th className="num-col">PE 分位</th><th className="num-col">PB</th><th className="num-col">PB 分位</th></tr></thead>
      <tbody>{[...s.years].reverse().map(y => <tr key={y.year}><td className="mono">{y.year}</td><td className="mono">{y.date || '—'}</td><td className="num-col">{shareCount(y.shares)}</td><td className="num-col">{times(y.factor)}</td><td className="num-col">{shareCount(y.adjusted)}</td>
        <td className="num-col">{shareChangeText(y)}</td><td className="num-col">{money(y.buyback, unit)}</td><td className="num-col">{times(y.buyback_price)}</td><td className="num-col">{times(y.pe)}</td><td className="num-col">{percentileText(y.pe_percentile)}</td>
        <td className="num-col">{times(y.pb)}</td><td className="num-col">{percentileText(y.pb_percentile)}</td></tr>)}</tbody></table></div>}
    {s.events.length > 0 && <p className="data-note">拆股/送转：{s.events.map(e => `${e.date} ${e.detail}`).join('；')}</p>}
    {s.programs.length > 0 && <div className="table-scroll"><table className="data-table"><thead><tr><th>首次公告</th><th>回购期间</th><th>进度</th><th className="num-col">归属财年</th><th className="num-col">已回购金额</th><th className="num-col">股数</th><th className="num-col">均价</th><th>用途</th></tr></thead>
      <tbody>{s.programs.map(p => <tr key={`${p.notice_date}-${p.start_date}`}><td className="mono">{p.notice_date}</td><td className="mono">{p.start_date || '—'} ~ {p.end_date || '—'}</td><td>{p.status}</td><td className="num-col">{p.fiscal_year || '—'}</td>
        <td className="num-col">{money(p.amount, unit)}</td><td className="num-col">{shareCount(p.shares)}</td><td className="num-col">{times(p.avg_price)}</td><td>{p.purpose}</td></tr>)}</tbody></table></div>}
    {s.notes.length > 0 && <ul className="data-note">{s.notes.map(note => <li key={note}>{note}</li>)}</ul>}
  </section>
}

function Peers({ data }: { data: QualityResult }) {
  const [all, setAll] = useState(false)
  const p = data.peers
  if (!p && !data.peers_note) return null
  if (!p) {
    return <section className="research-card card" aria-label="行业内质量分位"><div className="section-caption"><h3>行业内质量分位</h3></div><div className="empty-state">{data.peers_note}</div></section>
  }
  const items = visiblePeerItems(p.items, all, peerListSize)
  const canToggle = p.items.length > visiblePeerItems(p.items, false, peerListSize).length
  return <section className="research-card card" aria-label="行业内质量分位">
    <div className="section-caption">
      <h3>行业内质量分位 · {p.scheme_label} · {p.industry}（{p.industry_code}）</h3>
      <span>归属日期 {p.date}{p.data_date ? `（分类更新 ${p.data_date}）` : ''} · {p.year ? `${p.year} 年报` : '暂无可比财年'} · 共 {p.total} 家（{p.available} 家有该年年报）</span>
    </div>
    <div className="table-scroll"><table className="data-table"><thead><tr><th>对比维度</th><th className="num-col">本公司</th><th className="num-col">行业中位数</th><th className="num-col">行业排名</th><th>行业分位</th><th className="num-col">有效样本</th><th>说明</th></tr></thead>
      <tbody>{p.metrics.map(m => <tr key={m.key}>
        <td className="cell-strong">{m.name}</td>
        <td className="num-col is-accent-text">{peerMetricValue(m, m.value)}</td>
        <td className="num-col">{peerMedianText(m)}</td>
        <td className="num-col">{peerRankText(m)}</td>
        <td><PercentileBar value={m.percentile} short={m.short} /></td>
        <td className="num-col">{m.samples} 家（排除 {m.excluded} 家）</td>
        <td>{peerMetricDescription(m)}</td>
      </tr>)}</tbody></table></div>
    {items.length > 0 && <div className="table-scroll valuation-peers"><table className="data-table"><thead><tr><th>公司</th><th>代码</th><th className="num-col">财年</th><th className="num-col">ROE</th><th className="num-col">毛利率</th><th className="num-col">净利率</th><th className="num-col">现金/净利</th><th>说明</th></tr></thead>
      <tbody>{items.map(item => <tr key={item.code} className={item.self ? 'valuation-peer-self' : undefined}>
        <td>{item.name || '—'}</td>
        <td className="mono">{item.code}</td>
        <td className="num-col">{item.year || '—'}</td>
        <td className="num-col">{pct(item.roe)}</td>
        <td className="num-col">{pct(item.gross_margin)}</td>
        <td className="num-col">{pct(item.net_margin)}</td>
        <td className="num-col">{times(item.cash_to_profit)}</td>
        <td>{item.note || ''}</td>
      </tr>)}</tbody></table></div>}
    {canToggle && <button type="button" onClick={() => setAll(!all)}>{all ? `只看前 ${peerListSize} 家及本公司` : `显示全部 ${p.items.length} 家`}</button>}
    {p.notes.length > 0 && <ul className="data-note">{p.notes.map(note => <li key={note}>{note}</li>)}</ul>}
  </section>
}

export default function Quality({ code }: { code: string }) {
  const load = useCallback((signal: AbortSignal) => quality(code, signal), [code])
  const resource = useResource(load)
  const data = resource.data
  if (!data) return <div className="research-card card"><ResourceState {...resource} retry={resource.reload} /></div>
  const unit = qualityUnit(data)
  const columns = qualityColumns(data.financial)
  const kpis = data.summaries.slice(0, 3)
  return <div className="valuation-page quality-page">
    <section className="research-card card" aria-label="质量概览">
      <div className="section-caption">
        <h3>{data.name} · 经营质量面板 · {data.from_year}–{data.to_year}（{data.years.length} 年）</h3>
        <span className="pill pill-neutral mono">sec quality</span>
      </div>
      <p className="data-note">回答“这门生意好不好、能好多久”；“现在贵不贵”请看估值栏目。来源：{data.source} · 金额单位：{unit}。{data.financial && '金融企业不计毛利率、现金含量、资本支出和有息负债，改看成本收入比。'}{data.short && `年报少于 ${data.expected} 年，样本不足。`}</p>
      <dl className="quality-kpi-grid num">
        {kpis.map(item => (
          <div key={item.key} className="metric-tile">
            <dt>{item.name}（均值）</dt>
            <dd className={item.key === 'roe' ? 'quality-kpi-value is-accent-text' : 'quality-kpi-value'}>{summaryValue(item, item.mean)}</dd>
            <dd className="quality-kpi-sub">最低 {summaryValue(item, item.min)} · 标准差 {times(item.std_dev)}</dd>
          </div>
        ))}
        <div className="metric-tile">
          <dt>每留存 1 {unit}市值增量</dt>
          <dd className="quality-kpi-value">{times(data.retention.per_dollar)}</dd>
          <dd className="quality-kpi-sub">增量 ROE {pct(data.retention.incremental_roe)}</dd>
        </div>
      </dl>
    </section>
    <section className="research-card card" aria-label="汇总与规则">
      <div className="section-caption"><h3>汇总与规则事实</h3><span>确定性计算 · 不做主观评分</span></div>
      <div className="table-scroll"><table className="data-table"><thead><tr><th>指标</th><th className="num-col">均值</th><th className="num-col">最低</th><th className="num-col">标准差</th><th className="num-col">累计</th><th>规则事实说明</th></tr></thead>
        <tbody>{data.summaries.map(item => <tr key={item.key}><td className="cell-strong">{item.name}</td><td className="num-col is-accent-text">{summaryValue(item, item.mean)}</td><td className="num-col">{summaryValue(item, item.min)}</td><td className="num-col">{times(item.std_dev)}</td><td className="num-col">{times(item.cumulative)}</td><td>{summaryText(item)}</td></tr>)}</tbody></table></div>
    </section>
    <Peers data={data} />
    <section className="research-card card" aria-label="逐年数据"><div className="section-caption"><h3>逐年数据</h3></div>
      <div className="table-scroll valuation-annuals"><table className="data-table"><thead><tr><th>财年</th>{columns.map(column => <th key={column.key} className="num-col">{column.label}</th>)}</tr></thead>
        <tbody>{[...data.years].reverse().map(year => <tr key={year.end}><td className="mono">{year.year}</td>{columns.map(column => <td key={column.key} className="num-col">{cell(year, column.key, column.format, unit)}</td>)}</tr>)}</tbody></table></div>
    </section>
    <Retention data={data} />
    <Shares data={data} />
    {data.notes.length > 0 && <section className="research-card card" aria-label="口径说明"><div className="section-caption"><h3>口径说明</h3></div>
      <ul className="data-note">{data.notes.map(note => <li key={note}>{note}</li>)}</ul></section>}
    <p className="data-note">{data.disclaimer} 命令行：sec quality。</p>
  </div>
}
