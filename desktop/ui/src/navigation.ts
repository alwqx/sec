export type Page =
  | 'watch'
  | 'research'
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
