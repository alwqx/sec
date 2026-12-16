import { useCallback, useEffect, useState } from 'react'
import { resetTelemetryID, setTelemetryEnabled, telemetrySettings } from '../api'
import { useResource } from '../hooks/useResource'
import { telemetryCollected, telemetryDisabledNote, telemetryNeverCollected, tracker, type TelemetrySettings as Settings } from '../telemetry'
import ResourceState from './ResourceState'

// 使用统计开关：和命令行 sec config telemetry 共用 ~/.sec/telemetry/state.json，默认关闭。
export default function TelemetrySettings() {
  const load = useCallback((signal: AbortSignal) => telemetrySettings(signal), [])
  const resource = useResource(load)
  const [changed, setChanged] = useState<Settings | null>(null)
  const data = changed ?? resource.data
  // 应用运行中用 CLI 改了开关时，打开设置页即同步到前端上报。
  useEffect(() => { if (data) tracker.setEnabled(data.enabled) }, [data])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [confirmReset, setConfirmReset] = useState(false)

  const apply = async (change: () => Promise<Settings>) => {
    setBusy(true); setError('')
    try {
      const next = await change()
      setChanged(next)
      tracker.setEnabled(next.enabled)
      return true
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
      return false
    } finally { setBusy(false) }
  }

  const envNote = data ? telemetryDisabledNote(data) : ''
  return <section className="page-panel settings-panel" aria-labelledby="telemetry-settings-title">
    <h2 id="telemetry-settings-title">使用统计与性能改进</h2>
    <p className="data-note">帮助了解常用功能和页面耗时，用于确定改进方向。默认关闭，开启后才记录；和命令行 sec config telemetry 共用 ~/.sec/telemetry/state.json，待发送记录可用 sec telemetry inspect 查看。</p>
    <ResourceState {...resource} retry={() => { setChanged(null); resource.reload() }} />
    {data && <>
      <div className="setting-row"><div><span>发送匿名使用统计</span><p className="data-note">{envNote || (data.config_enabled ? '已开启，可随时关闭。' : '未开启。')}</p></div>
        <button aria-pressed={data.config_enabled} disabled={busy || !!data.disabled_by_env} onClick={() => void apply(() => setTelemetryEnabled(!data.config_enabled))}>{data.config_enabled ? '关闭' : '开启'}</button>
      </div>
      <div className="setting-row"><div><span>安装标识</span><p className="data-note">随机生成，不含设备或个人信息。重置后旧标识下未发送的记录一并清空。{data.install_id ? '' : '开启统计后生成。'}</p>{data.install_id && <p className="data-note telemetry-id">{data.install_id}</p>}</div>
        {confirmReset
          ? <div className="version-actions"><button disabled={busy} onClick={async () => { if (await apply(resetTelemetryID)) setConfirmReset(false) }}>确认重置</button><button onClick={() => setConfirmReset(false)}>取消</button></div>
          : <button disabled={busy || !data.install_id} onClick={() => setConfirmReset(true)}>重置安装标识</button>}
      </div>
      {data.queue_count > 0 && <p className="data-note">本机待发送 {data.queue_count} 条记录。</p>}
      {data.state_error && <p className="error" role="alert">{data.state_error}</p>}
      <div className="telemetry-scope">
        <div><h3>会收集</h3><ul>{telemetryCollected.map(item => <li key={item}>{item}</li>)}</ul></div>
        <div><h3>绝不收集</h3><ul>{telemetryNeverCollected.map(item => <li key={item}>{item}</li>)}</ul></div>
      </div>
    </>}
    {error && <p className="error" role="alert">{error}</p>}
  </section>
}
