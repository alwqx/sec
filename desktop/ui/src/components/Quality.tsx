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

function Retention({ data }: { data: QualityResult }) {
  const t = data.retention
  const unit = qualityUnit(data)
  return <section aria-label="留存检验"><div className="section-caption"><h3>1 元留存检验</h3></div>
    {t.from_year && <div className="table-scroll"><table className="data-table"><thead><tr><th>项目</th><th>数值</th><th>说明</th></tr></thead>
      <tbody>
        <tr><td>累计留存收益</td><td>{money(t.retained, unit)}</td><td>{t.from_year}–{t.to_year} 共 {t.years} 年，归母净利润 − 现金分红</td></tr>
        <tr><td>期初市值</td><td>{money(t.start_market_cap, unit)}</td><td>{t.base_year} 年末，收盘价日期 {t.start_date || '—'}</td></tr>
        <tr><td>期末市值</td><td>{money(t.end_market_cap, unit)}</td><td>{t.to_year} 年末，收盘价日期 {t.end_date || '—'}</td></tr>
        <tr><td>市值增量</td><td>{money(t.market_cap_change, unit)}</td><td /></tr>
        <tr><td>每留存 1 {unit}对应市值增加</td><td>{times(t.per_dollar)}</td><td>市值增量 ÷ 累计留存收益</td></tr>
        <tr><td>增量 ROE</td><td>{pct(t.incremental_roe)}</td><td>（{t.to_year} − {t.base_year} 年归母净利润）÷ {t.base_year} 起至 {t.to_year} 前一年的累计留存 {money(t.incremental_retained, unit)}</td></tr>
      </tbody></table></div>}
    <p className="data-note">{t.rule}{t.note && `。${t.note}`}</p>
  </section>
}

function Shares({ data }: { data: QualityResult }) {
  const s = data.shares
  const unit = qualityUnit(data)
  if (!s) return null
  return <section aria-label="股本变化与回购"><div className="section-caption"><h3>股本变化与回购</h3></div>
    <p className="data-note">{[s.rule, s.note, s.buyback_rule].filter(Boolean).join('。')}</p>
    {s.years.length > 0 && <div className="table-scroll valuation-annuals"><table className="data-table"><thead><tr>
      <th>财年</th><th>统计日</th><th>总股数</th><th>调整倍数</th><th>可比股数</th><th>变化</th><th>回购金额</th><th>回购均价</th><th>PE</th><th>PE 分位</th><th>PB</th><th>PB 分位</th></tr></thead>
      <tbody>{[...s.years].reverse().map(y => <tr key={y.year}><td>{y.year}</td><td>{y.date || '—'}</td><td>{shareCount(y.shares)}</td><td>{times(y.factor)}</td><td>{shareCount(y.adjusted)}</td>
        <td>{shareChangeText(y)}</td><td>{money(y.buyback, unit)}</td><td>{times(y.buyback_price)}</td><td>{times(y.pe)}</td><td>{percentileText(y.pe_percentile)}</td>
        <td>{times(y.pb)}</td><td>{percentileText(y.pb_percentile)}</td></tr>)}</tbody></table></div>}
    {s.events.length > 0 && <p className="data-note">拆股/送转：{s.events.map(e => `${e.date} ${e.detail}`).join('；')}</p>}
    {s.programs.length > 0 && <div className="table-scroll"><table className="data-table"><thead><tr><th>首次公告</th><th>回购期间</th><th>进度</th><th>归属财年</th><th>已回购金额</th><th>股数</th><th>均价</th><th>用途</th></tr></thead>
      <tbody>{s.programs.map(p => <tr key={`${p.notice_date}-${p.start_date}`}><td>{p.notice_date}</td><td>{p.start_date || '—'} ~ {p.end_date || '—'}</td><td>{p.status}</td><td>{p.fiscal_year || '—'}</td>
        <td>{money(p.amount, unit)}</td><td>{shareCount(p.shares)}</td><td>{times(p.avg_price)}</td><td>{p.purpose}</td></tr>)}</tbody></table></div>}
    {s.notes.length > 0 && <ul className="data-note">{s.notes.map(note => <li key={note}>{note}</li>)}</ul>}
  </section>
}

function Peers({ data }: { data: QualityResult }) {
  const [all, setAll] = useState(false)
  const p = data.peers
  if (!p && !data.peers_note) return null
  if (!p) {
    return <section aria-label="行业内质量分位"><div className="section-caption"><h3>行业内质量分位</h3></div><div className="empty-state">{data.peers_note}</div></section>
  }
  const items = visiblePeerItems(p.items, all, peerListSize)
  const canToggle = p.items.length > visiblePeerItems(p.items, false, peerListSize).length
  return <section aria-label="行业内质量分位">
    <div className="section-caption">
      <h3>行业内质量分位：{p.scheme_label} · {p.industry}（{p.industry_code}）</h3>
      <span>归属日期 {p.date}{p.data_date ? `（分类更新 ${p.data_date}）` : ''} · {p.year ? `${p.year} 年报` : '暂无可比财年'} · 共 {p.total} 家（{p.available} 家有该年年报）</span>
    </div>
    <div className="table-scroll"><table className="data-table"><thead><tr><th>指标</th><th>本公司</th><th>行业中位数</th><th>排名（高到低）</th><th>行业分位</th><th>有效样本</th><th>说明</th></tr></thead>
      <tbody>{p.metrics.map(m => <tr key={m.key}>
        <td>{m.name}</td>
        <td>{peerMetricValue(m, m.value)}</td>
        <td>{peerMedianText(m)}</td>
        <td>{peerRankText(m)}</td>
        <td>{m.short ? '—' : percentileText(m.percentile)}</td>
        <td>{m.samples} 家（排除 {m.excluded} 家）</td>
        <td>{peerMetricDescription(m)}</td>
      </tr>)}</tbody></table></div>
    {items.length > 0 && <div className="table-scroll valuation-peers"><table className="data-table"><thead><tr><th>公司</th><th>代码</th><th>财年</th><th>ROE</th><th>毛利率</th><th>净利率</th><th>现金/净利</th><th>说明</th></tr></thead>
      <tbody>{items.map(item => <tr key={item.code} className={item.self ? 'valuation-peer-self' : undefined}>
        <td>{item.name || '—'}</td>
        <td>{item.code}</td>
        <td>{item.year || '—'}</td>
        <td>{pct(item.roe)}</td>
        <td>{pct(item.gross_margin)}</td>
        <td>{pct(item.net_margin)}</td>
        <td>{times(item.cash_to_profit)}</td>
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
  if (!data) return <ResourceState {...resource} retry={resource.reload} />
  const unit = qualityUnit(data)
  const columns = qualityColumns(data.financial)
  return <div className="valuation-page quality-page">
    <section aria-label="质量概览"><div className="section-caption"><h3>{data.name} · {data.from_year}–{data.to_year}（{data.years.length} 年）</h3></div>
      <p className="data-note">回答“这门生意好不好、能好多久”；“现在贵不贵”请看估值栏目。来源：{data.source}。金额单位：{unit}。{data.financial && '金融企业不计毛利率、现金含量、资本支出和有息负债，改看成本收入比。'}{data.short && `年报少于 ${data.expected} 年，样本不足。`}</p></section>
    <section aria-label="汇总与规则"><div className="section-caption"><h3>汇总与规则</h3></div>
      <div className="table-scroll"><table className="data-table"><thead><tr><th>指标</th><th>均值</th><th>最低</th><th>标准差</th><th>累计</th><th>说明</th></tr></thead>
        <tbody>{data.summaries.map(item => <tr key={item.key}><td>{item.name}</td><td>{summaryValue(item, item.mean)}</td><td>{summaryValue(item, item.min)}</td><td>{times(item.std_dev)}</td><td>{times(item.cumulative)}</td><td>{summaryText(item)}</td></tr>)}</tbody></table></div></section>
    <section aria-label="逐年数据"><div className="section-caption"><h3>逐年数据</h3></div>
      <div className="table-scroll valuation-annuals"><table className="data-table"><thead><tr><th>财年</th>{columns.map(column => <th key={column.key}>{column.label}</th>)}</tr></thead>
        <tbody>{[...data.years].reverse().map(year => <tr key={year.end}><td>{year.year}</td>{columns.map(column => <td key={column.key}>{cell(year, column.key, column.format, unit)}</td>)}</tr>)}</tbody></table></div></section>
    <Retention data={data} />
    <Shares data={data} />
    <Peers data={data} />
    {data.notes.length > 0 && <section aria-label="口径说明"><div className="section-caption"><h3>口径说明</h3></div>
      <ul className="data-note">{data.notes.map(note => <li key={note}>{note}</li>)}</ul></section>}
    <p className="data-note">{data.disclaimer} 命令行：sec quality。</p>
  </div>
}
