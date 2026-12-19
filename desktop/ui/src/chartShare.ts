// 财报图表分享的纯函数：X 发帖字数、发帖链接、默认文案和报告期参数。导出图片的 DOM 部分在 chartExport.ts。

// ChartKind 与后端 POST /api/v1/financials/charts/download 的 chart 枚举一致。
export type ChartKind = 'sankey' | 'income_waterfall' | 'cash_waterfall' | 'trends'

// X 一条帖子的加权字数上限。
export const xMaxWeight = 280

// X 的计数规则：这些区间内的字符（拉丁、希腊、西里尔等以及常用标点）计 1，其他字符（中日韩文字、全角符号、Emoji）计 2。
const lightRanges: [number, number][] = [[0, 4351], [8192, 8205], [8208, 8223], [8242, 8247]]

function charWeight(char: string): number {
  const code = char.codePointAt(0) ?? 0
  return lightRanges.some(([low, high]) => code >= low && code <= high) ? 1 : 2
}

// xWeightedLength 按 X 的加权规则计算文本长度。Emoji 组合序列会被多算，只会让截断更保守。
export function xWeightedLength(text: string): number {
  let weight = 0
  for (const char of text) weight += charWeight(char)
  return weight
}

// truncateToXWeight 把文本截到加权长度以内，截断时末尾补省略号。
export function truncateToXWeight(text: string, maxWeight = xMaxWeight): string {
  if (xWeightedLength(text) <= maxWeight) return text
  const ellipsis = '…'
  const budget = maxWeight - charWeight(ellipsis)
  let weight = 0, out = ''
  for (const char of text) {
    const next = weight + charWeight(char)
    if (next > budget) break
    weight = next
    out += char
  }
  return out.trimEnd() + ellipsis
}

// xIntentURL 生成 X 发帖页链接，话题标签已经写在文案里，只带 text 参数。
export function xIntentURL(text: string): string {
  return `https://x.com/intent/post?${new URLSearchParams({ text })}`
}

// chartPeriodParam 把界面上的报告期标注转成下载接口的 period 参数：去掉准则切换标记 † 和空白，区间用连字符。
export function chartPeriodParam(first: string, last?: string): string {
  const clean = (label: string) => label.replace(/[†\s]/g, '')
  if (last === undefined || clean(first) === clean(last)) return clean(first)
  return `${clean(first)}-${clean(last)}`
}

// displayCode 是文案里的证券代码：A 股保留交易所前缀，美股用 $ 开头的 cashtag。
function displayCode(code: string): string {
  return code.startsWith('$') ? code.toUpperCase() : code
}

const yiText = (value: number, unit: string) => `${(value / 1e8).toLocaleString('zh-CN', { maximumFractionDigits: 2, minimumFractionDigits: 2 })} 亿${unit}`

export interface ShareDraftInput {
  chart: ChartKind
  code: string
  name?: string
  // period 是单期图的报告期（如 2025 年报、2025Q3），range 是趋势图的区间（如 2016 – 2025）。
  period?: string
  range?: string
  unit: string
  revenue?: number | null
  profit?: number | null
  netMargin?: number | null
  operatingCash?: number | null
}

// shareDraft 用固定规则拼出默认文案（不调用 AI），并预留约 40 字给用户补充观点。
export function shareDraft(input: ShareDraftInput): string {
  const us = input.code.startsWith('$')
  const who = input.name ? `${input.name} (${displayCode(input.code)})` : displayCode(input.code)
  const tags = us ? '#美股 #财报' : '#A股 #财报'
  const facts: string[] = []
  const has = (value: number | null | undefined): value is number => typeof value === 'number' && Number.isFinite(value)
  let body = ''
  switch (input.chart) {
    case 'sankey':
      if (has(input.revenue)) facts.push(`营业收入 ${yiText(input.revenue, input.unit)}`)
      if (has(input.profit)) facts.push(`归母净利润 ${yiText(input.profit, input.unit)}${has(input.netMargin) ? `（净利率 ${input.netMargin.toFixed(1)}%）` : ''}`)
      body = `${input.period ?? ''}利润构成${facts.length ? '：' + facts.join('，') : ''}`
      break
    case 'income_waterfall':
      body = `${input.period ?? ''}从收入到归母净利润${has(input.revenue) && has(input.profit) ? `：${yiText(input.revenue, input.unit)} → ${yiText(input.profit, input.unit)}` : ''}`
      break
    case 'cash_waterfall':
      body = `${input.period ?? ''}现金变动${has(input.operatingCash) ? `：经营活动现金流 ${yiText(input.operatingCash, input.unit)}` : ''}`
      break
    case 'trends':
      body = `${input.range ?? ''} 财务趋势：收入与利润、利润率、费用率、资产负债率与现金流`
      break
  }
  return truncateToXWeight(`${who} ${body.trim()} ${tags}`, xMaxWeight - 40)
}
