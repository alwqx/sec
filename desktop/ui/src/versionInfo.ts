import type { UpdateDetails, VersionDetails } from './types'

// Desktop 与 sec web 的版本栏文案。后端没有 mode 字段（旧版）时按 Desktop 处理。
export function isWeb(details: VersionDetails | null | undefined): boolean {
  return details?.mode === 'web'
}

export function platformLabel(details: VersionDetails): string {
  return `${isWeb(details) ? 'Web（sec web）· ' : ''}${details.os} / ${details.arch}`
}

// updateNote 返回检查更新结果下方的说明；Desktop 有匹配的安装包时不需要说明，返回空字符串。
export function updateNote(web: boolean, update: UpdateDetails): string {
  if (web) return 'Web 版随 sec 命令行发布：在终端运行 sec upgrade 升级后重新执行 sec web。'
  if (!update.asset) return '最新版本未提供匹配当前平台的 Desktop 安装包，请在 Release 页面查看可用文件。'
  return ''
}

// showInstaller 决定是否给出 Desktop 安装包下载链接：Web 版用 sec upgrade 升级，不给安装包。
export function showInstaller(web: boolean, update: UpdateDetails): boolean {
  return !web && update.asset !== null
}

export function footerNote(web: boolean): string {
  return web
    ? '仅在点击时检查更新；Web 版的服务由终端里的 sec web 提供，关闭终端或按 Ctrl+C 即停止。'
    : '仅在点击时检查更新；下载和安装通过系统浏览器进行，安装前请退出应用。'
}
