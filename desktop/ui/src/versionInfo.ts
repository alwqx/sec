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

// canAutoUpdate 决定是否给出「自动更新」按钮：后端确认当前 Desktop 可以原地替换为该版本。
export function canAutoUpdate(web: boolean, update: UpdateDetails): boolean {
  return !web && update.status === 'available' && update.auto_update === true
}

// restartNote 返回新版本安装后、重启前的说明；canRestart 表示窗口提供了重启入口。
export function restartNote(version: string, canRestart: boolean): string {
  return canRestart
    ? `${version} 已安装，重启应用后生效。`
    : `${version} 已安装，请退出并重新打开应用后生效。`
}

export function footerNote(web: boolean, os?: string): string {
  if (web) return '仅在点击时检查更新；Web 版的服务由终端里的 sec web 提供，关闭终端或按 Ctrl+C 即停止。'
  if (os && os !== 'darwin' && os !== 'windows') {
    return '仅在点击时检查更新；当前平台暂不支持自动更新，请下载官方安装包手动替换，替换前请退出应用。'
  }
  return '仅在点击时检查更新；自动更新会下载官方安装包、校验 sha256 后替换当前应用，重启后生效。也可下载安装包手动安装，安装前请退出应用。'
}
