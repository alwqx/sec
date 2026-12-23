import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import {
  allPages,
  bottomNavItem,
  computeSidebarTooltipPosition,
  findPage,
  navGroups,
  sidebarToggleText,
  watchNavBadge,
} from './navigation.ts'

test('侧栏导航按 v1.0 规范固定分为 3 组加底部设置，覆盖全部 11 个页面', () => {
  assert.deepEqual(
    navGroups.map(group => ({ title: group.title, ids: group.items.map(item => item.id) })),
    [
      { title: '核心研究', ids: ['watch', 'research', 'simulate', 'ask'] },
      { title: '披露与发行', ids: ['ipo', 'announcements'] },
      { title: '宏观与大类资产', ids: ['macro', 'fx', 'metal', 'commodity'] },
    ],
  )
  assert.deepEqual(bottomNavItem, { id: 'settings', title: '设置' })
  assert.equal(allPages.length, 11)
  assert.equal(new Set(allPages.map(page => page.id)).size, 11)
  assert.equal(findPage('research').title, '研究')
  assert.equal(findPage('settings').title, '设置')
})

test('watchNavBadge 在读取完成且有自选时返回数量，其余情况不展示角标', () => {
  assert.equal(watchNavBadge(false, 5), null)
  assert.equal(watchNavBadge(true, 0), null)
  assert.equal(watchNavBadge(true, 6), 6)
})

test('sidebarToggleText 按折叠状态返回准确的无障碍标签和悬浮提示', () => {
  assert.deepEqual(sidebarToggleText(false), { label: '隐藏左侧菜单', tip: '点击隐藏菜单' })
  assert.deepEqual(sidebarToggleText(true), { label: '展开左侧菜单', tip: '点击展开菜单' })
})

test('computeSidebarTooltipPosition 在桌面折叠态、展开态与窄屏横排态下均正确定位并防越界', () => {
  // 桌面展开态切换按钮：锚定在按钮右下方，避免遮挡页头标题
  assert.deepEqual(
    computeSidebarTooltipPosition({
      kind: 'toggle',
      collapsed: false,
      anchor: { left: 166, right: 196, top: 13, bottom: 43, width: 30, height: 30 },
      railRight: 208,
      viewportWidth: 1280,
      viewportHeight: 800,
    }),
    { left: 196, top: 49, placement: 'bottom-end' },
  )

  // 桌面折叠态图标栏（切换按钮与导航项）：统一对齐图标栏右侧 8px，且纵向夹紧在视口内
  assert.deepEqual(
    computeSidebarTooltipPosition({
      kind: 'toggle',
      collapsed: true,
      anchor: { left: 15, right: 45, top: 13, bottom: 43, width: 30, height: 30 },
      railRight: 60,
      viewportWidth: 1280,
      viewportHeight: 800,
    }),
    { left: 68, top: 28, placement: 'right' },
  )
  assert.deepEqual(
    computeSidebarTooltipPosition({
      kind: 'nav',
      collapsed: true,
      anchor: { left: 10, right: 50, top: 770, bottom: 806, width: 40, height: 36 },
      railRight: 60,
      viewportWidth: 1280,
      viewportHeight: 800,
    }),
    { left: 68, top: 780, placement: 'right' },
  )

  // 窄屏（<=680px）横排图标栏：左侧项左对齐、中间项居中、右侧项右对齐
  assert.deepEqual(
    computeSidebarTooltipPosition({
      kind: 'nav',
      collapsed: true,
      anchor: { left: 8, right: 42, top: 48, bottom: 80, width: 34, height: 32 },
      railRight: 480,
      viewportWidth: 480,
      viewportHeight: 800,
    }),
    { left: 8, top: 86, placement: 'bottom-start' },
  )
  assert.deepEqual(
    computeSidebarTooltipPosition({
      kind: 'nav',
      collapsed: true,
      anchor: { left: 200, right: 234, top: 48, bottom: 80, width: 34, height: 32 },
      railRight: 480,
      viewportWidth: 480,
      viewportHeight: 800,
    }),
    { left: 217, top: 86, placement: 'bottom' },
  )
  assert.deepEqual(
    computeSidebarTooltipPosition({
      kind: 'nav',
      collapsed: true,
      anchor: { left: 436, right: 470, top: 48, bottom: 80, width: 34, height: 32 },
      railRight: 480,
      viewportWidth: 480,
      viewportHeight: 800,
    }),
    { left: 470, top: 86, placement: 'bottom-end' },
  )
})

test('App.tsx 将侧栏折叠按钮置于左侧品牌区 SEC 右侧，并在收起时保留图标栏而非隐藏整栏', () => {
  const appSource = readFileSync(new URL('./App.tsx', import.meta.url), 'utf8')
  const brandSection = appSource.match(/<div className="brand">([\s\S]*?)<\/div>\s*<nav className="side-nav"/)
  assert.ok(brandSection, '未找到侧栏 .brand 区块')
  assert.equal(brandSection[1].includes('sidebar-toggle'), true, '.sidebar-toggle 应位于左侧菜单栏顶部 .brand 内')

  const headerSection = appSource.match(/<header className="app-header">([\s\S]*?)<\/header>/)
  assert.ok(headerSection, '未找到 .app-header 区块')
  assert.equal(headerSection[1].includes('sidebar-toggle'), false, '.app-header 内不应再保留 .sidebar-toggle')

  assert.equal(appSource.includes('hidden={sidebarHidden}'), false, '收起侧栏时不应通过 hidden 完全隐藏 .sidebar')
  assert.equal(appSource.includes('sidebar--collapsed'), true, '收起侧栏时应切换为 .sidebar--collapsed 图标栏样式')

  const cssSource = readFileSync(new URL('./index.css', import.meta.url), 'utf8')
  for (const placement of ['right', 'bottom', 'bottom-start', 'bottom-end']) {
    assert.equal(
      cssSource.includes(`.sidebar-tooltip--${placement}`),
      true,
      `index.css 缺少 .sidebar-tooltip--${placement} 样式规则`,
    )
  }
})
