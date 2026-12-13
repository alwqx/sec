import assert from 'node:assert/strict'
import test from 'node:test'
import { allPages, bottomNavItem, findPage, navGroups, watchNavBadge } from './navigation.ts'

test('侧栏导航按 v1.0 规范固定分为 3 组加底部设置，覆盖全部 10 个页面', () => {
  assert.deepEqual(
    navGroups.map(group => ({ title: group.title, ids: group.items.map(item => item.id) })),
    [
      { title: '核心研究', ids: ['watch', 'research', 'ask'] },
      { title: '披露与发行', ids: ['ipo', 'announcements'] },
      { title: '宏观与大类资产', ids: ['macro', 'fx', 'metal', 'commodity'] },
    ],
  )
  assert.deepEqual(bottomNavItem, { id: 'settings', title: '设置' })
  assert.equal(allPages.length, 10)
  assert.equal(new Set(allPages.map(page => page.id)).size, 10)
  assert.equal(findPage('research').title, '研究')
  assert.equal(findPage('settings').title, '设置')
})

test('watchNavBadge 在读取完成且有自选时返回数量，其余情况不展示角标', () => {
  assert.equal(watchNavBadge(false, 5), null)
  assert.equal(watchNavBadge(true, 0), null)
  assert.equal(watchNavBadge(true, 6), 6)
})
