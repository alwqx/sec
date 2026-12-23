export type Page =
  | 'watch'
  | 'research'
  | 'simulate'
  | 'ask'
  | 'ipo'
  | 'announcements'
  | 'macro'
  | 'fx'
  | 'metal'
  | 'commodity'
  | 'settings'

export interface NavItem {
  readonly id: Page
  readonly title: string
}

export interface NavGroup {
  readonly id: string
  readonly title: string
  readonly items: readonly NavItem[]
}

// 侧栏按业务心智固定分为 3 组，设置单独固定在底部（见 docs/design-system.md）。
export const navGroups: readonly NavGroup[] = [
  {
    id: 'core',
    title: '核心研究',
    items: [
      { id: 'watch', title: '自选' },
      { id: 'research', title: '研究' },
      { id: 'simulate', title: '模拟投资' },
      { id: 'ask', title: 'AI 问答' },
    ],
  },
  {
    id: 'disclosure',
    title: '披露与发行',
    items: [
      { id: 'ipo', title: 'IPO' },
      { id: 'announcements', title: '公告中心' },
    ],
  },
  {
    id: 'macro-assets',
    title: '宏观与大类资产',
    items: [
      { id: 'macro', title: '宏观' },
      { id: 'fx', title: '汇率' },
      { id: 'metal', title: '贵金属' },
      { id: 'commodity', title: '大宗商品' },
    ],
  },
]

export const bottomNavItem: NavItem = { id: 'settings', title: '设置' }

export const allPages: readonly NavItem[] = [
  ...navGroups.flatMap(group => group.items),
  bottomNavItem,
]

export function findPage(id: Page): NavItem {
  return allPages.find(item => item.id === id) ?? allPages[0]
}

// 仅在本地工作区读取完成且存在自选时展示数量角标，避免加载前闪现 0。
export function watchNavBadge(ready: boolean, count: number): number | null {
  return ready && count > 0 ? count : null
}

// 与 index.css 的 @media (max-width: 680px) 断点保持一致。
export const NARROW_SIDEBAR_BREAKPOINT = 680

export type SidebarTooltipPlacement = 'right' | 'bottom' | 'bottom-start' | 'bottom-end'

export interface SidebarTooltipRect {
  readonly left: number
  readonly right: number
  readonly top: number
  readonly bottom: number
  readonly width: number
  readonly height: number
}

export interface SidebarTooltipPosition {
  readonly left: number
  readonly top: number
  readonly placement: SidebarTooltipPlacement
}

export function sidebarToggleText(collapsed: boolean): { label: string; tip: string } {
  return collapsed
    ? { label: '展开左侧菜单', tip: '点击展开菜单' }
    : { label: '隐藏左侧菜单', tip: '点击隐藏菜单' }
}

// 计算侧栏自绘悬浮提示坐标：桌面折叠态统一锚定在图标栏右侧，展开态切换按钮与窄屏横排导航锚定在按钮下方并防越界。
export function computeSidebarTooltipPosition(params: {
  kind: 'toggle' | 'nav'
  collapsed: boolean
  anchor: SidebarTooltipRect
  railRight: number
  viewportWidth: number
  viewportHeight: number
}): SidebarTooltipPosition {
  const { kind, collapsed, anchor, railRight, viewportWidth, viewportHeight } = params
  const narrow = viewportWidth <= NARROW_SIDEBAR_BREAKPOINT
  const maxX = Math.max(8, viewportWidth - 8)
  const maxY = Math.max(8, viewportHeight - 8)

  if (!narrow && collapsed) {
    const left = Math.min(Math.max(railRight, anchor.right) + 8, maxX)
    const centerY = anchor.top + anchor.height / 2
    const minCenterY = 20
    const maxCenterY = Math.max(minCenterY, viewportHeight - 20)
    return {
      left,
      top: Math.min(Math.max(minCenterY, centerY), maxCenterY),
      placement: 'right',
    }
  }

  const top = Math.min(anchor.bottom + 6, maxY)
  if (kind === 'toggle') {
    return {
      left: Math.min(Math.max(8, anchor.right), maxX),
      top,
      placement: 'bottom-end',
    }
  }

  const centerX = anchor.left + anchor.width / 2
  const edgeThreshold = 64
  if (centerX < edgeThreshold) {
    return { left: Math.max(8, anchor.left), top, placement: 'bottom-start' }
  }
  if (viewportWidth - centerX < edgeThreshold) {
    return { left: Math.min(Math.max(8, anchor.right), maxX), top, placement: 'bottom-end' }
  }
  return { left: centerX, top, placement: 'bottom' }
}
