import { useCallback } from 'react'
import { hkDividends } from '../api'
import { useResource } from '../hooks/useResource'
import ResourceState from './ResourceState'
import type { HKDividend } from '../types'

const amount = (value: number) => String(Number(value.toFixed(6)))

// perShare 是派息币种的每股金额；实物分派、送股等没有金额，显示方案原文。
function perShare(d: HKDividend) {
  if (d.amount === null) return d.plan
  return `${d.currency} ${amount(d.amount)}${d.scrip ? '（可选以股代息）' : ''}`
}

// HKDividends 是港股的分红栏：东方财富港股 F10 的已宣派分配，和 CLI 的 sec info HK00700 -d 相同，按公告日期从新到旧。
export default function HKDividends({ code }: { code: string }) {
  const load = useCallback((signal: AbortSignal) => hkDividends(code, signal), [code])
  const resource = useResource(load)
  const rows = resource.data?.results
  return <section className="research-section">
    <ResourceState {...resource} retry={resource.reload} />
    {rows && (rows.length === 0 ? <div className="empty-state">东方财富没有这只港股的分配记录，可能不派息。</div> : <div className="table-scroll"><table className="data-table">
      <thead><tr><th>公告日期</th><th>财年</th><th>类型</th><th>每股派息</th><th className="num-col">折合港币</th><th>除净日</th><th>派息日</th></tr></thead>
      <tbody>{rows.map((d, i) => <tr key={`${d.notice_date}-${d.type}-${i}`}>
        <th scope="row" className="mono">{d.notice_date}</th><td className="mono">{d.fiscal_year}</td><td>{d.type}</td><td>{perShare(d)}</td>
        <td className="num-col">{d.hkd_amount === null ? '—' : (d.hkd_estimated ? '≈' : '') + amount(d.hkd_amount)}</td>
        <td className="mono">{d.ex_date || '—'}</td><td className="mono">{d.pay_date || '—'}</td>
      </tr>)}</tbody>
    </table></div>)}
    <p className="data-note">东方财富港股分红派息，未派发的期间不列出。每股派息按公司宣派的币种列出；≈ 表示东方财富按汇率折算的港币金额，不是公司公告的派息汇率。财年按财年结束的年份标注。</p>
  </section>
}
