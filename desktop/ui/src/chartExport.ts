// 财报图表导出：在屏幕外按固定宽度重新渲染图表组件，把计算后的样式写成内联样式，
// 再用 Canvas 以 @2x 合成带页眉、图例和页脚的 PNG。颜色全部取自当前主题的 CSS Token，源码里不写色值。

import { createElement, type ReactElement } from 'react'
import { flushSync } from 'react-dom'
import { createRoot } from 'react-dom/client'

// 单期结构图（桑基图、瀑布图）的图表宽度，以及趋势总览里每张子图的宽度。
export const singleChartWidth = 1040
export const gridChartWidth = 600

const scale = 2

// 序列化前写入内联样式的属性：图形和文字两类。
const inlineProps = [
  'fill', 'fill-opacity', 'stroke', 'stroke-width', 'stroke-opacity', 'stroke-dasharray', 'stroke-linecap', 'stroke-linejoin',
  'opacity', 'paint-order', 'visibility', 'font-family', 'font-size', 'font-weight', 'font-variant-numeric', 'letter-spacing', 'text-anchor',
]

export interface PosterMeta {
  name?: string
  code: string
  title: string
  subtitle: string
  source: string
}

interface InlineItem { text: string; color?: string; line?: boolean; bold?: boolean }

interface Panel {
  title: string
  items: InlineItem[]
  image: HTMLImageElement
  width: number
  height: number
  note: string
}

interface Theme {
  surface: string
  border: string
  primary: string
  secondary: string
  muted: string
  accent: string
  accentSoft: string
  sans: string
  mono: string
}

function readTheme(): Theme {
  const style = getComputedStyle(document.documentElement)
  const token = (name: string) => style.getPropertyValue(name).trim()
  return {
    surface: token('--bg-surface'), border: token('--border-subtle'), primary: token('--text-primary'), secondary: token('--text-secondary'),
    muted: token('--text-muted'), accent: token('--accent'), accentSoft: token('--accent-soft'), sans: token('--font-sans') || 'sans-serif', mono: token('--font-mono') || 'monospace',
  }
}

function loadImage(src: string): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const image = new Image()
    image.onload = () => resolve(image)
    image.onerror = () => reject(new Error('图表图片加载失败'))
    image.src = src
  })
}

// svgImage 把屏幕外的 SVG 的计算样式写成内联样式，序列化后加载为图片。
async function svgImage(svg: SVGSVGElement): Promise<{ image: HTMLImageElement; width: number; height: number }> {
  const width = Number(svg.getAttribute('width')) || svg.getBoundingClientRect().width
  const height = Number(svg.getAttribute('height')) || svg.getBoundingClientRect().height
  for (const element of [svg, ...Array.from(svg.querySelectorAll<SVGElement>('*'))]) {
    const computed = getComputedStyle(element)
    for (const prop of inlineProps) {
      const value = computed.getPropertyValue(prop)
      if (value) element.style.setProperty(prop, value)
    }
  }
  svg.setAttribute('xmlns', 'http://www.w3.org/2000/svg')
  svg.setAttribute('width', String(width))
  svg.setAttribute('height', String(height))
  svg.setAttribute('viewBox', `0 0 ${width} ${height}`)
  svg.removeAttribute('tabindex')
  const markup = new XMLSerializer().serializeToString(svg)
  const image = await loadImage(`data:image/svg+xml;charset=utf-8,${encodeURIComponent(markup)}`)
  return { image, width, height }
}

// inlineItems 读取图例或读数行：色块（i 方块、b 线段）的颜色和文字。
function inlineItems(container: Element | null): InlineItem[] {
  if (!container) return []
  const items: InlineItem[] = []
  for (const child of Array.from(container.children)) {
    const swatch = child.querySelector('i, b')
    const text = child.textContent?.trim() ?? ''
    if (!text) continue
    items.push({ text, color: swatch ? getComputedStyle(swatch).backgroundColor : undefined, line: swatch?.tagName === 'B', bold: child.tagName === 'STRONG' })
  }
  return items
}

// renderPanels 在屏幕外挂载图表，按固定宽度同步渲染，读出每张图的标题、图例、SVG 和附注后卸载。
async function renderPanels(charts: ReactElement[], width: number): Promise<Panel[]> {
  const stage = document.createElement('div')
  stage.className = 'financial-charts chart-export-stage'
  stage.setAttribute('aria-hidden', 'true')
  document.body.appendChild(stage)
  const root = createRoot(stage)
  try {
    const hosts: HTMLDivElement[] = []
    flushSync(() => root.render(charts.map((chart, i) => createElement('div', { key: i, style: { width }, ref: (node: HTMLDivElement | null): void => { if (node) hosts[i] = node } }, chart))))
    const panels: Panel[] = []
    for (const host of hosts) {
      const svg = host.querySelector<SVGSVGElement>('.chart-box svg')
      if (!svg) continue
      const readout = host.querySelector('.period-readout')
      const { image, width: w, height: h } = await svgImage(svg)
      panels.push({
        title: host.querySelector('h4')?.textContent?.trim() ?? '',
        // 趋势子图的读数行已经带色块和最新一期数值，有读数行时不再画图例。
        items: inlineItems(readout ?? host.querySelector('.chart-legend')),
        image, width: w, height: h,
        note: host.querySelector('.data-note')?.textContent?.trim() ?? '',
      })
    }
    if (!panels.length) throw new Error('当前图表没有可导出的内容')
    return panels
  } finally {
    root.unmount()
    stage.remove()
  }
}

function font(theme: Theme, size: number, weight = 400, mono = false) {
  return `${weight} ${size}px ${mono ? theme.mono : theme.sans}`
}

// wrapText 按字符折行，中英文混排都适用。
function wrapText(ctx: CanvasRenderingContext2D, text: string, maxWidth: number): string[] {
  if (!text) return []
  const lines: string[] = []
  let line = ''
  for (const char of text) {
    if (line && ctx.measureText(line + char).width > maxWidth) {
      lines.push(line)
      line = char.trim() ? char : ''
    } else line += char
  }
  if (line) lines.push(line)
  return lines
}

const swatchGap = 5, itemGap = 14, lineHeight = 20

function itemWidth(ctx: CanvasRenderingContext2D, theme: Theme, item: InlineItem) {
  ctx.font = font(theme, 12, item.bold ? 600 : 400)
  return (item.color ? (item.line ? 14 : 10) + swatchGap : 0) + ctx.measureText(item.text).width
}

// layoutItems 把图例项排成多行，返回每行的项。
function layoutItems(ctx: CanvasRenderingContext2D, theme: Theme, items: InlineItem[], maxWidth: number): InlineItem[][] {
  const rows: InlineItem[][] = []
  let row: InlineItem[] = [], used = 0
  for (const item of items) {
    const w = itemWidth(ctx, theme, item)
    if (row.length && used + itemGap + w > maxWidth) {
      rows.push(row)
      row = []
      used = 0
    }
    used += (row.length ? itemGap : 0) + w
    row.push(item)
  }
  if (row.length) rows.push(row)
  return rows
}

function drawItems(ctx: CanvasRenderingContext2D, theme: Theme, rows: InlineItem[][], x: number, y: number) {
  rows.forEach((row, r) => {
    let cx = x
    const baseline = y + r * lineHeight + 14
    for (const item of row) {
      if (item.color) {
        ctx.fillStyle = item.color
        if (item.line) ctx.fillRect(cx, baseline - 5, 14, 2)
        else ctx.fillRect(cx, baseline - 9, 10, 10)
        cx += (item.line ? 14 : 10) + swatchGap
      }
      ctx.font = font(theme, 12, item.bold ? 600 : 400)
      ctx.fillStyle = item.bold || item.color ? theme.primary : theme.muted
      ctx.fillText(item.text, cx, baseline)
      cx += ctx.measureText(item.text).width + itemGap
    }
  })
}

function roundRect(ctx: CanvasRenderingContext2D, x: number, y: number, w: number, h: number, r: number) {
  ctx.beginPath()
  ctx.moveTo(x + r, y)
  ctx.arcTo(x + w, y, x + w, y + h, r)
  ctx.arcTo(x + w, y + h, x, y + h, r)
  ctx.arcTo(x, y + h, x, y, r)
  ctx.arcTo(x, y, x + w, y, r)
  ctx.closePath()
}

interface PanelLayout { panel: Panel; titleH: number; rows: InlineItem[][]; noteLines: string[]; height: number }

function measurePanel(ctx: CanvasRenderingContext2D, theme: Theme, panel: Panel, width: number, grid: boolean): PanelLayout {
  const rows = layoutItems(ctx, theme, panel.items, width)
  ctx.font = font(theme, 12)
  const noteLines = grid ? wrapText(ctx, panel.note, width) : []
  const titleH = grid && panel.title ? 28 : 0
  const itemsH = rows.length * lineHeight
  // 趋势子图：标题、读数、图、附注；单期图：图在上，图例在下。
  const height = titleH + (grid ? itemsH + 8 : 0) + panel.height + (grid ? 0 : 12 + itemsH) + (noteLines.length ? 6 + noteLines.length * 18 : 0)
  return { panel, titleH, rows, noteLines, height }
}

function drawPanel(ctx: CanvasRenderingContext2D, theme: Theme, layout: PanelLayout, x: number, y: number, grid: boolean) {
  const { panel, rows, noteLines } = layout
  if (layout.titleH) {
    ctx.font = font(theme, 14, 600)
    ctx.fillStyle = theme.primary
    ctx.fillText(panel.title, x, y + 18)
    y += layout.titleH
  }
  if (grid) {
    drawItems(ctx, theme, rows, x, y)
    y += rows.length * lineHeight + 8
  }
  ctx.drawImage(panel.image, x, y, panel.width, panel.height)
  y += panel.height
  if (!grid) {
    drawItems(ctx, theme, rows, x, y + 12)
    y += 12 + rows.length * lineHeight
  }
  if (noteLines.length) {
    ctx.font = font(theme, 12)
    ctx.fillStyle = theme.muted
    noteLines.forEach((line, i) => ctx.fillText(line, x, y + 6 + 13 + i * 18))
  }
}

// composePoster 把图表面板画进 @2x 画布：页眉（证券、标题）、图表、页脚（品牌、数据来源、免责声明）。
async function composePoster(meta: PosterMeta, panels: Panel[], grid: boolean): Promise<Blob> {
  const theme = readTheme()
  const pad = grid ? 48 : 40, gap = 24
  const columns = grid ? 2 : 1
  const cellW = grid ? gridChartWidth : singleChartWidth
  const W = pad * 2 + columns * cellW + (columns - 1) * gap
  const logo = await loadImage('/favicon.svg').catch(() => null)

  const canvas = document.createElement('canvas')
  const ctx = canvas.getContext('2d')
  if (!ctx) throw new Error('当前环境不支持生成图片')

  const layouts = panels.map(panel => measurePanel(ctx, theme, panel, cellW, grid))
  const rowHeights: number[] = []
  for (let i = 0; i < layouts.length; i += columns) rowHeights.push(Math.max(...layouts.slice(i, i + columns).map(item => item.height)))
  const headerH = 64, bodyGap = 24, rowGap = 28
  const bodyH = rowHeights.reduce((sum, h) => sum + h, 0) + rowGap * Math.max(0, rowHeights.length - 1)
  ctx.font = font(theme, 12)
  const brand = 'SEC · 研究工作台', repo = 'github.com/alwqx/sec'
  ctx.font = font(theme, 13, 600)
  const brandW = 20 + 8 + ctx.measureText(brand).width + 10
  ctx.font = font(theme, 12)
  const repoW = ctx.measureText(repo).width
  const sourceLines = wrapText(ctx, meta.source, W - pad * 2)
  const sourceInline = sourceLines.length === 1 && brandW + repoW + 32 + ctx.measureText(meta.source).width <= W - pad * 2
  const footerH = 1 + 16 + 20 + (sourceInline ? 0 : sourceLines.length * 18 + 6)
  const H = pad + headerH + bodyGap + bodyH + bodyGap + footerH + pad - 8

  canvas.width = W * scale
  canvas.height = Math.ceil(H * scale)
  ctx.scale(scale, scale)
  ctx.textBaseline = 'alphabetic'
  ctx.fillStyle = theme.surface
  ctx.fillRect(0, 0, W, H)

  // 页眉：证券简称 + 代码胶囊，下一行是图表标题和报告期。
  let x = pad, y = pad
  ctx.font = font(theme, 22, 600)
  ctx.fillStyle = theme.primary
  const name = meta.name || meta.code
  ctx.fillText(name, x, y + 24)
  if (meta.name) {
    const nameW = ctx.measureText(name).width
    ctx.font = font(theme, 13, 500, true)
    const codeW = ctx.measureText(meta.code).width + 16
    ctx.fillStyle = theme.accentSoft
    roundRect(ctx, x + nameW + 12, y + 6, codeW, 24, 6)
    ctx.fill()
    ctx.fillStyle = theme.accent
    ctx.fillText(meta.code, x + nameW + 20, y + 23)
  }
  ctx.font = font(theme, 14)
  ctx.fillStyle = theme.secondary
  ctx.fillText(`${meta.title} · ${meta.subtitle}`, x, y + 56)
  y += headerH + bodyGap

  // 主体：按行排列面板，趋势总览两列。
  rowHeights.forEach((rowH, r) => {
    layouts.slice(r * columns, r * columns + columns).forEach((layout, c) => drawPanel(ctx, theme, layout, pad + c * (cellW + gap), y, grid))
    y += rowH + rowGap
  })
  y += bodyGap - rowGap

  // 页脚：分割线，左侧品牌与仓库地址，右侧数据来源与免责声明（放不下时换到下一行）。
  ctx.fillStyle = theme.border
  ctx.fillRect(pad, y, W - pad * 2, 1)
  y += 17
  if (logo) ctx.drawImage(logo, pad, y, 20, 20)
  ctx.font = font(theme, 13, 600)
  ctx.fillStyle = theme.primary
  ctx.fillText(brand, pad + 28, y + 15)
  ctx.font = font(theme, 12)
  ctx.fillStyle = theme.muted
  ctx.fillText(repo, pad + brandW, y + 15)
  if (sourceInline) {
    ctx.textAlign = 'right'
    ctx.fillText(meta.source, W - pad, y + 15)
    ctx.textAlign = 'left'
  } else sourceLines.forEach((line, i) => ctx.fillText(line, pad, y + 20 + 6 + 13 + i * 18))

  return new Promise((resolve, reject) => canvas.toBlob(blob => blob ? resolve(blob) : reject(new Error('生成图片失败')), 'image/png'))
}

// renderChartPoster 生成单期结构图（layout = single）或趋势总览（layout = grid）的分享图卡 PNG。
export async function renderChartPoster(meta: PosterMeta, charts: ReactElement[], layout: 'single' | 'grid'): Promise<Blob> {
  const grid = layout === 'grid'
  const panels = await renderPanels(charts, grid ? gridChartWidth : singleChartWidth)
  return composePoster(meta, panels, grid)
}
