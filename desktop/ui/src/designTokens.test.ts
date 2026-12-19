import assert from 'node:assert/strict'
import { readdirSync, readFileSync } from 'node:fs'
import test from 'node:test'

const css = readFileSync(new URL('./index.css', import.meta.url), 'utf8')
const designDoc = readFileSync(new URL('../../../docs/design-system.md', import.meta.url), 'utf8')

// 直接解析 docs/design-system.md 中「标准 CSS 变量定义参考」的 :root 代码块以防止文档与实现漂移；
// 若后续调整设计文档中的 CSS 代码块格式，需同步更新这里的匹配模式。
function extractCssBlock(source: string, selectorPattern: RegExp): string {
  const match = source.match(selectorPattern)
  assert.ok(match, `未找到匹配的样式块：${selectorPattern}`)
  return match[1]
}

function parseCustomProps(block: string): Map<string, string> {
  const props = new Map<string, string>()
  for (const match of block.matchAll(/(--[a-z0-9-]+)\s*:\s*([^;]+);/gi)) {
    props.set(match[1], match[2].trim().toLowerCase())
  }
  return props
}

test('深色与浅色主题 CSS Token 与 docs/design-system.md 严格一致', () => {
  const docDark = parseCustomProps(extractCssBlock(designDoc, /:root,\s*:root\[data-theme='dark'\]\s*\{([\s\S]*?)\}/))
  const docLight = parseCustomProps(extractCssBlock(designDoc, /:root\[data-theme='light'\]\s*\{([\s\S]*?)\}/))
  const cssDark = parseCustomProps(extractCssBlock(css, /:root,\s*:root\[data-theme='dark'\]\s*\{([\s\S]*?)\}/))
  const cssLight = parseCustomProps(extractCssBlock(css, /:root\[data-theme='light'\]\s*\{([\s\S]*?)\}/))

  assert.ok(docDark.size >= 25, '设计文档深色 Token 数量异常')
  assert.ok(docLight.size >= 25, '设计文档浅色 Token 数量异常')

  for (const [token, expected] of docDark) {
    assert.equal(cssDark.get(token), expected, `深色主题 ${token} 与设计文档不一致`)
  }
  for (const [token, expected] of docLight) {
    assert.equal(cssLight.get(token), expected, `浅色主题 ${token} 与设计文档不一致`)
  }

  for (const extraToken of ['--border-strong', '--flat', '--warning-soft', '--danger', '--danger-soft']) {
    assert.ok(cssDark.has(extraToken), `深色主题缺少 ${extraToken}`)
    assert.ok(cssLight.has(extraToken), `浅色主题缺少 ${extraToken}`)
  }
})

test('index.css 主题定义块之外及 React 组件内无硬编码十六进制色值', () => {
  const withoutComments = css.replace(/\/\*[\s\S]*?\*\//g, '')
  const withoutThemeBlocks = withoutComments
    .replace(/:root,\s*:root\[data-theme='dark'\]\s*\{[\s\S]*?\}/, '')
    .replace(/:root\[data-theme='light'\]\s*\{[\s\S]*?\}/, '')
  const rawHex = withoutThemeBlocks.match(/#[0-9a-f]{3,8}\b/gi) ?? []
  assert.deepEqual(rawHex, [], `index.css 存在硬编码色值：${rawHex.join(', ')}`)

  const componentsDir = new URL('./components/', import.meta.url)
  const tsxFiles = [
    new URL('./App.tsx', import.meta.url),
    // 图表导出直接在 Canvas 上绘制，颜色同样只能取 CSS Token。
    new URL('./chartExport.ts', import.meta.url),
    new URL('./chartShare.ts', import.meta.url),
    ...readdirSync(componentsDir)
      .filter(name => name.endsWith('.tsx'))
      .map(name => new URL(`./components/${name}`, import.meta.url)),
  ]
  for (const file of tsxFiles) {
    const content = readFileSync(file, 'utf8')
    const hexInTsx = content.match(/#[0-9a-f]{3,8}\b/gi) ?? []
    assert.deepEqual(hexInTsx, [], `${file.pathname} 存在硬编码色值：${hexInTsx.join(', ')}`)
  }
})

test('告警与错误样式与行情红严格隔离，次要按钮悬停不再染浅蓝', () => {
  const errorBlock = extractCssBlock(css, /\.error\s*\{([^}]*)\}/)
  assert.equal(errorBlock.includes('var(--up)'), false, '.error 不应混用行情红 --up')
  assert.equal(errorBlock.includes('var(--danger)'), true, '.error 应使用 --danger')

  const warnBadgeBlock = extractCssBlock(css, /\.macro-warn-badge\s*\{([^}]*)\}/)
  assert.equal(warnBadgeBlock.includes('var(--up)'), false, '.macro-warn-badge 不应混用 --up')
  assert.equal(warnBadgeBlock.includes('var(--warning)'), true, '.macro-warn-badge 应使用 --warning')

  const staleNoticeBlock = extractCssBlock(css, /\.macro-stale-notice\s*\{([^}]*)\}/)
  assert.equal(staleNoticeBlock.includes('var(--up)'), false, '.macro-stale-notice 不应混用 --up')
  assert.equal(staleNoticeBlock.includes('var(--warning)'), true, '.macro-stale-notice 应使用 --warning')

  const buttonHoverBlock = extractCssBlock(css, /button:hover:not\(:disabled\)\s*\{([^}]*)\}/)
  assert.equal(buttonHoverBlock.includes('var(--accent-soft)'), false, '基础按钮 hover 不应统一染浅蓝')
  assert.equal(buttonHoverBlock.includes('var(--bg-hover)'), true, '基础按钮 hover 应使用 --bg-hover')
})
