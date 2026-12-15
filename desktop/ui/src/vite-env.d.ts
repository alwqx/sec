/// <reference types="vite/client" />

interface Window {
  secOpenRelease?: (url: string) => Promise<void>
  secOpenDownloadFolder?: () => Promise<void>
  secOpenDisclosure?: (url: string) => Promise<void>
  // Desktop 自动更新安装完成后启动新版本并关闭当前窗口。
  secRestartForUpdate?: () => Promise<void>
}
