import { useCallback, useState } from 'react'
import { usFinancials } from '../api'
import { useResource } from '../hooks/useResource'
import ResourceState from './ResourceState'
import FinancialCharts from './FinancialCharts'
import type { USReport } from '../types'
import { legacyMark, legacyStandard } from '../accountingStandard'
import { usEmptyMessage, usPeriodLabel, usPeriods, type USPeriod } from '../usFinancials'

const statements = { income: '利润表', balance: '资产负债表', cashflow: '现金流量表' } as const
type StatementKey = keyof typeof statements

// unitLabel 返回行名后的单位：金额是亿加列报币种，每股金额是币种，股数是亿股。
function unitLabel(unit: string, report: USReport): string {
  if (unit === 'shares') return '亿股'
  if (unit.endsWith('/shares')) return report.currency_name
  return unit === report.currency ? `亿${report.currency_name}` : ''
}

// USFinancials 是美股的财报栏：财务报表和图表分析两种视图，图表和 A 股共用 FinancialCharts。
export default function USFinancials({ code, name }: { code: string; name?: string }) {
  const [view, setView] = useState<'statements' | 'charts'>('statements')
  return <div className="financials-page">
    <div className="segmented financial-views" aria-label="财报内容">
      <button aria-pressed={view === 'statements'} onClick={() => setView('statements')}>财务报表</button>
      <button aria-pressed={view === 'charts'} onClick={() => setView('charts')}>图表分析</button>
    </div>
    {view === 'statements' ? <USStatements code={code} /> : <FinancialCharts code={code} name={name} />}
  </div>
}

// USStatements 是 SEC XBRL 数据整理成的三张报表的主要项目，报告期为列，从新到旧。
function USStatements({ code }: { code: string }) {
  const [statement, setStatement] = useState<StatementKey>('income')
  const [period, setPeriod] = useState<USPeriod>('annual')
  const load = useCallback((signal: AbortSignal) => usFinancials(code, statement, period, signal), [code, statement, period])
  const resource = useResource(load)
  const report = resource.data?.report
  const value = (raw: number, unit: string) => unit.endsWith('/shares') ? raw.toFixed(2) : (raw / 1e8).toLocaleString('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 2 })
  const lines = report?.lines.filter(line => report.periods.some(period => period.values[line.key] !== undefined && period.values[line.key] !== null)) ?? []
  const derived = report?.periods.some(period => period.derived?.length)
  const transition = report?.transition
  const legacy = (standard?: string) => legacyStandard(standard, transition?.to)
  return <section className="research-section">
    <div className="section-toolbar">
      <div className="segmented" role="group" aria-label="报表">{(Object.keys(statements) as StatementKey[]).map(item => <button key={item} type="button" aria-pressed={statement === item} onClick={() => setStatement(item)}>{statements[item]}</button>)}</div>
      <div className="segmented" role="group" aria-label="报告期">{usPeriods.map(([item, label]) => <button key={item} type="button" aria-pressed={period === item} onClick={() => setPeriod(item)}>{label}</button>)}</div>
    </div>
    {resource.data && <p className="data-note">{resource.data.name}（{resource.data.ticker}，CIK {resource.data.cik}）· SEC EDGAR XBRL 财务数据（{report?.standard ?? 'US GAAP'}）{report && report.currency !== 'USD' && `，金额以${report.currency_name}列报`}</p>}
    <ResourceState {...resource} retry={resource.reload} />
    {report && (report.periods.length === 0 ? <div className="empty-state">{usEmptyMessage(report)}</div> : <div className="table-scroll"><table className="data-table us-financials-table">
      <thead><tr><th>项目</th>{report.periods.map(period => <th key={period.end} title={legacy(period.standard) ? `${transition?.from} 年报，口径和 ${transition?.to} 不同` : undefined}>{usPeriodLabel(report, period)}{legacy(period.standard) ? legacyMark : ''}<small>{period.end}</small></th>)}</tr></thead>
      <tbody>{lines.map(line => <tr key={line.key}><th scope="row">{line.label}<small>{unitLabel(line.unit, report)}</small></th>{report.periods.map(period => {
        const raw = period.values[line.key]
        const mark = period.derived?.includes(line.key)
        return <td key={period.end} className={raw !== undefined && raw !== null && raw < 0 ? 'down' : undefined} title={mark ? '推算值' : undefined}>{raw === undefined || raw === null ? '—' : value(raw, line.unit) + (mark ? '*' : '')}</td>
      })}</tr>)}</tbody>
    </table></div>)}
    <p className="data-note">同一报告期有重述时用最新申报的数值；财年按截止日所在年份标注。{transition && `${legacyMark} ${transition.from} 年报：FY${transition.fiscal_year} 起按 ${transition.to} 列报，之前为 ${transition.from}，两种准则的口径不同，跨准则的同比不可直接比较。`}{derived && report?.half_year && '* 推算值：公司没有直接申报下半年数时，H2 = 全年 - H1；自由现金流 = 经营活动现金流 - 资本支出。'}{derived && !report?.half_year && '* 推算值：没有单季数时用年初累计数相减（第四季度 = 全年 - 前三季度），自由现金流 = 经营活动现金流 - 资本支出，没有申报归母股东权益时 = 股东权益合计 - 少数股东权益。'}</p>
  </section>
}
