import { useState } from 'react'
import { annualReportPlan, summarizeAnnualReport } from '../api'
import { annualSummaryMeta, formatGrowthCN, formatNextPlanTarget, formatYuanCN, pageRangeLink, targetRuleText } from '../annualReport'
import { openDisclosure } from '../disclosure'
import { useSummaryRequest } from '../hooks/useSummaryRequest'
import type { AIProfileView, AnnualPlanReport, AnnualReportSummary } from '../types'
import { PDFSections } from './AnnouncementSummary'
import SummaryPanel from './SummaryPanel'

// AnnualReportActions 是 A 股年度报告全文公告行的专项面板：
// 1. 「管理层讨论摘要」只提取“管理层讨论与分析 / 未来发展展望”章节生成带页码与数字核对的 AI 摘要；
// 2. 「经营计划对照」确定性地提取上一年年报中的“下一年经营计划”并与本年财报实际结果对照（无需启用 AI）。
export default function AnnualReportActions({ code, year, url, profile, unavailable }: {
  code: string
  year: number
  url: string
  profile: AIProfileView | undefined
  unavailable: string
}) {
  const { result: plan, error: planError, busy: planBusy, generate: runPlan, cancel: cancelPlan } = useSummaryRequest<AnnualPlanReport>(
    signal => annualReportPlan(code, year, url, signal),
    [code, year, url],
  )
  const [openError, setOpenError] = useState('')
  const open = openDisclosure(() => setOpenError('打开原文失败，请使用原文链接打开或复制链接。'))

  return <>
    <SummaryPanel<AnnualReportSummary>
      label="AI 年报管理层讨论摘要"
      verb="管理层讨论摘要"
      title="定位年报 PDF 中的“管理层讨论与分析 / 未来发展展望”章节并生成带页码的摘要"
      busyNote="正在定位“管理层讨论与分析”章节并按页分块生成摘要，大体积年报可能需要一到两分钟。"
      openError="打开原文失败，请使用公告原文链接。"
      url={url}
      profile={profile}
      unavailable={unavailable}
      run={summarizeAnnualReport}
      meta={annualSummaryMeta}
      sections={(result, openPage) => <PDFSections sourceURL={result.source_url} sections={result.sections} open={openPage} />}
    />
    <div className="announcement-summary" aria-label="经营计划兑现对照">
      {!plan && <div className="announcement-actions">
        <button disabled={planBusy} title="确定性提取上一年年报中的“下一年经营计划”并与本年财报实际数据对照，不调用 AI 模型" onClick={() => { setOpenError(''); void runPlan() }}>{planBusy ? '对照中…' : '经营计划对照'}</button>
        {planBusy && <button onClick={cancelPlan}>取消对照</button>}
      </div>}
      {planBusy && <p className="data-note" role="status">正在读取 {year - 1} 年与 {year} 年年报 PDF 并核对财务报表实际数据…</p>}
      {planError && <p className="error" role="alert">{planError}</p>}
      {openError && <p className="error" role="alert">{openError}</p>}
      {plan && <div className="explanation-result" role="status">
        {plan.comparisons.map(comp => {
          const link = pageRangeLink(comp.source_url, comp.plan_start_page, comp.plan_end_page)
          return <div key={comp.target_year}>
            <p className="data-note">
              <strong>{comp.target_year} 年度经营计划兑现对照</strong> · 计划出自 {comp.source_year} 年报{comp.source_date ? `（披露日 ${comp.source_date}）` : ''}
              {comp.source_url && <> · <a href={link.url ?? comp.source_url} target="_blank" rel="noopener noreferrer" onClick={open(link.url ?? comp.source_url)}>{link.text ? `上年年报 ${link.text} ↗` : '上年年报原文 ↗'}</a></>}
            </p>
            {(comp.actual_revenue !== null || comp.actual_parent_net_profit !== null) && <p className="data-note">
              本年财报实际（{comp.actual_report_date || `${comp.target_year}-12-31`}）：营业总收入 {formatYuanCN(comp.actual_revenue)}（同比 {formatGrowthCN(comp.actual_revenue_growth)}），归母净利润 {formatYuanCN(comp.actual_parent_net_profit)}（同比 {formatGrowthCN(comp.actual_profit_growth)}）
            </p>}
            {comp.plan_excerpt && <p className="explanation-text"><strong>上年计划摘录：</strong>{comp.plan_excerpt}</p>}
            {comp.items.length > 0 && <ol>{comp.items.map((item, i) => <li key={`${item.metric}-${i}`}>
              <strong>{item.metric_label}</strong>：{item.raw_target}<br />
              <span className="data-note">{targetRuleText(item)}</span>
            </li>)}</ol>}
            {comp.notes.map((note, i) => <p key={`${i}-${note}`} className="data-note">{note}</p>)}
          </div>
        })}
        {plan.next_plan && (() => {
          const np = plan.next_plan
          const link = pageRangeLink(np.source_url, np.start_page, np.end_page)
          return <div>
            <p className="data-note">
              <strong>{np.target_year} 年度经营计划（出自本份 {np.report_year} 年报{np.heading ? ` · ${np.heading}` : ''}）</strong>
              {link.url && <> · <a href={link.url} target="_blank" rel="noopener noreferrer" onClick={open(link.url)}>{link.text} ↗</a></>}
            </p>
            {np.excerpt && <p className="explanation-text">{np.excerpt}</p>}
            {np.targets.length > 0 && <ul>{np.targets.map((target, i) => <li key={`${target.metric}-${i}`}>{formatNextPlanTarget(target)}（原文：{target.raw_text}）</li>)}</ul>}
            {np.notes.map((note, i) => <p key={`${i}-${note}`} className="data-note">{note}</p>)}
          </div>
        })()}
        {plan.notes.map((note, i) => <p key={`${i}-${note}`} className="data-note">{note}</p>)}
        <p className="data-note">{plan.disclaimer}</p>
      </div>}
    </div>
  </>
}
