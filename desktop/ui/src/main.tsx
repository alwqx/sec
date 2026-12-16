import React from 'react'
import ReactDOM from 'react-dom/client'
import App from './App'
import ErrorBoundary from './components/ErrorBoundary'
import './index.css'
import { telemetrySettings } from './api'
import { initTelemetry } from './telemetry'

// 在挂载前读取使用统计开关，App 首次渲染就失败时错误边界事件也能发出。
initTelemetry(telemetrySettings)

ReactDOM.createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <ErrorBoundary boundary="app" message="应用显示失败，请重试。"><App /></ErrorBoundary>
  </React.StrictMode>,
)
