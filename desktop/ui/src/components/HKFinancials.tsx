import { useCallback, useState } from 'react'
import { hkFinancials } from '../api'
import { useResource } from '../hooks/useResource'
import { hkAmount, hkOrgName, hkTTMColumn } from '../hkFinancials'
import ResourceState from './ResourceState'

const statements = { income: '利润表', balance: '资产负债表', cashflow: '现金流量表' } as const
type StatementKey = keyof typeof statements

// HKFinancials 是港股的财报栏：东方财富港股 F10 的原币报表，和 CLI 的 sec financials HK00700 相同。
// 报告期为列、从新到旧，利润表和现金流量表最前面是 TTM；标明列报币种和会计准则。
export default function HKFinancials({ code }: { code: string }) {
  const [statement, setStatement] = useState<StatementKey>('income')
  const [all, setAll] = useState(false)
  const load = useCallback((signal: AbortSignal) => hkFinancials(code, statement, all ? 'all' : 'annual', signal), [code, statement, all])
  const resource = useResource(load)
  const data = resource.data
  const report = data?.report
  const ttm = report?.ttm
  const ttmColumn = report ? hkTTMColumn(report) : false
  const cny = report?.periods.some(period => period.cny)
  return <section className="research-section">
    <div className="section-toolbar">
      <div className="segmented" role="group" aria-label="报表">{(Object.keys(statements) as StatementKey[]).map(item => <button key={item} type="button" aria-pressed={statement === item} onClick={() => setStatement(item)}>{statements[item]}</button>)}</div>
      <div className="segmented" role="group" aria-label="报告期">{[[false, '年报'], [true, '全部报告期']].map(([item, label]) => <button key={String(item)} type="button" aria-pressed={all === item} onClick={() => setAll(item as boolean)}>{label}</button>)}</div>
    </div>
    {data && <p className="data-note">{data.name} · {hkOrgName(data.org_type)} · 列报币种：{data.currency_name}（{data.currency}）· 会计准则：{data.standard} · 财年截止：{data.fiscal_year_end}</p>}
    <ResourceState {...resource} retry={resource.reload} />
    {data && report && (report.periods.length === 0 ? <div className="empty-state">没有这张报表的数据</div> : <div className="table-scroll"><table className="data-table us-financials-table">
      <thead><tr><th>项目<small>亿{data.currency_name}</small></th>
        {ttm && ttmColumn && <th title={ttm.basis}>TTM<small>{ttm.end}</small></th>}
        {report.periods.map(period => <th key={period.report_date}>{period.label}<small>{period.report_date}{period.currency !== data.currency ? `（${period.currency_name}）` : ''}</small></th>)}</tr></thead>
      <tbody>{report.lines.map(line => <tr key={line.key}><th scope="row">{line.label}{line.per_share && <small>{data.currency_name}</small>}</th>
        {ttm && ttmColumn && <td>{hkAmount(ttm.values[line.key], line)}</td>}
        {report.periods.map(period => {
          const raw = period.values[line.key]
          return <td key={period.report_date} className={raw !== undefined && raw !== null && raw < 0 ? 'down' : undefined}>{hkAmount(raw, line)}</td>
        })}</tr>)}</tbody>
    </table></div>)}
    <p className="data-note">东方财富港股 F10 原币报表，和公司公告一致。利润表、现金流量表是财年内累计数，财年按财年结束的年份标注；多数港股公司只发中报和年报。
      {ttm && ` TTM ${ttmColumn ? '= ' : '即 '}${ttm.basis}${ttm.fallback ? '（缺少上年同期，退回最近年报）' : ''}${ttmColumn ? '' : '，不单独列出'}。`}
      {statement === 'cashflow' && data && data.currency !== 'CNY' && ' 现金流量表只有人民币版本，按同一报告期利润表反推的期末汇率换回原币。'}
      {cny && ' 标（人民币）的报告期无法反推汇率，金额是人民币。'}</p>
  </section>
}
