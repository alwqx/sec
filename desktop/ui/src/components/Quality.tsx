import { useCallback } from 'react'
import { quality } from '../api'
import { useResource } from '../hooks/useResource'
import { money } from '../format'
import { pct, qualityColumns, qualityUnit, summaryText, summaryValue, times } from '../quality'
import type { QualityResult, QualityYear } from '../types'
import ResourceState from './ResourceState'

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
    {data.notes.length > 0 && <section aria-label="口径说明"><div className="section-caption"><h3>口径说明</h3></div>
      <ul className="data-note">{data.notes.map(note => <li key={note}>{note}</li>)}</ul></section>}
    <p className="data-note">{data.disclaimer} 命令行：sec quality。</p>
  </div>
}
