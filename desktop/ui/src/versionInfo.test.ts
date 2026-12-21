import assert from 'node:assert/strict'
import test from 'node:test'
import type { UpdateDetails, VersionDetails } from './types'
import { canAutoUpdate, footerNote, isWeb, platformLabel, restartNote, showInstaller, updateNote } from './versionInfo.ts'

const details: VersionDetails = { version: 'v0.4.10', build_time: '', git_commit: '', os: 'linux', arch: 'amd64', release_url: '' }
const asset = { name: 'sec-v0.4.10-desktop-darwin-arm64.dmg', browser_download_url: 'https://example.org/a.dmg', size: 1 }
const update = (withAsset: boolean): UpdateDetails => ({ latest_version: 'v0.4.10', status: 'current', release_url: '', asset: withAsset ? asset : null })

test('没有 mode 的旧后端按 Desktop 处理', () => {
  assert.equal(isWeb(details), false)
  assert.equal(isWeb(null), false)
  assert.equal(platformLabel(details), 'linux / amd64')
})

test('Web 模式标明 sec web，并提示用 sec upgrade 升级，不给安装包', () => {
  const web = { ...details, mode: 'web' as const }
  assert.equal(isWeb(web), true)
  assert.equal(platformLabel(web), 'Web（sec web）· linux / amd64')
  for (const withAsset of [true, false]) {
    assert.match(updateNote(true, update(withAsset)), /sec upgrade/)
    assert.equal(showInstaller(true, update(withAsset)), false)
  }
  assert.match(footerNote(true), /sec web/)
})

test('Desktop 有安装包时给出下载链接，没有时说明原因', () => {
  assert.equal(showInstaller(false, update(true)), true)
  assert.equal(updateNote(false, update(true)), '')
  assert.equal(showInstaller(false, update(false)), false)
  assert.match(updateNote(false, update(false)), /Desktop 安装包/)
  assert.match(footerNote(false), /退出应用/)
  assert.match(footerNote(false, 'darwin'), /自动更新会下载/)
  assert.match(footerNote(false, 'linux'), /暂不支持自动更新/)
  assert.match(footerNote(false, 'linux'), /退出应用/)
})

test('只有后端确认可以自动更新的 Desktop 新版本才给出自动更新按钮', () => {
  const available: UpdateDetails = { ...update(true), status: 'available', auto_update: true }
  assert.equal(canAutoUpdate(false, available), true)
  assert.equal(canAutoUpdate(true, available), false)
  assert.equal(canAutoUpdate(false, { ...available, auto_update: false }), false)
  assert.equal(canAutoUpdate(false, { ...available, auto_update: undefined }), false, '旧版后端没有该字段')
  assert.equal(canAutoUpdate(false, { ...available, status: 'current' }), false)
  assert.match(restartNote('v0.5.0', true), /重启应用/)
  assert.match(restartNote('v0.5.0', false), /退出并重新打开/)
})
