import assert from 'node:assert/strict'
import { test } from 'node:test'
import { annualSummaryMeta, formatGrowthCN, formatNextPlanTarget, formatYuanCN, isAShareAnnualReport, pageRangeLink, targetRuleText } from './annualReport.ts'

test('只有带 annual_year 且可读取 PDF 的公告行启用年报专项面板', () => {
  assert.equal(isAShareAnnualReport({ id: '1', title: '2025年年度报告', date: '2026-04-17', code: '600519', name: '贵州茅台', url: 'https://static.cninfo.com.cn/finalpage/2026-04-17/1.PDF', summarizable: true, annual_year: 2025 }), true)
  assert.equal(isAShareAnnualReport({ id: '2', title: '2025年年度报告摘要', date: '2026-04-17', code: '600519', name: '贵州茅台', url: 'https://static.cninfo.com.cn/finalpage/2026-04-17/2.PDF', summarizable: true }), false)
  assert.equal(isAShareAnnualReport({ id: '3', title: '2025年年度报告', date: '2026-04-17', code: '600519', name: '贵州茅台', url: 'https://www.cninfo.com.cn/detail', summarizable: false, annual_year: 2025 }), false)
})

test('年报摘要元信息与金额增速格式保持缺失为破折号', () => {
  assert.equal(
    annualSummaryMeta({ report_year: 2024, section_title: '第三节 管理层讨论与分析', start_page: 7, end_page: 21, page_count: 143, as_of: '2025-04-03' }),
    '2024 年报 · 第三节 管理层讨论与分析（PDF 第 7–21 页，共 143 页）· 披露日期 2025-04-03',
  )
  assert.equal(formatYuanCN(null), '—')
  assert.equal(formatYuanCN(1741.44e8), '1741.44 亿元')
  assert.equal(formatGrowthCN(null), '—')
  assert.equal(formatGrowthCN(15.66), '+15.66%')
  assert.equal(formatGrowthCN(-1.2), '-1.20%')
})

test('页码链接与对照说明拼接', () => {
  assert.deepEqual(pageRangeLink('https://static.cninfo.com.cn/finalpage/2025-04-03/1.PDF', 21, 21), {
    text: 'PDF 第 21 页',
    url: 'https://static.cninfo.com.cn/finalpage/2025-04-03/1.PDF#page=21',
  })
  assert.equal(targetRuleText({ rule: '计划增长 9.00%', note: '备注说明' }), '计划增长 9.00%；备注说明')
  assert.equal(formatNextPlanTarget({
    metric: 'revenue', metric_label: '营业总收入', kind: 'growth_range', comparator: 'range',
    raw_text: '同比增长5%-12%', target_amount: null, target_growth: null, target_growth_min: 5, target_growth_max: 12,
  }), '营业总收入 计划同比增长 5.00%–12.00%')
})
