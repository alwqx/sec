import { useEffect, useRef, useState } from 'react'
import { Download, Share2, X } from 'lucide-react'
import { xIntentURL, xMaxWeight, xWeightedLength } from '../chartShare'
import type { SavedDownload as SavedFile } from '../types'
import SavedDownload from './SavedDownload'

interface Props {
  title: string
  // image 在弹层打开时就开始生成；按钮要等图片就绪，这样点击时能在同一个手势里同步写剪贴板。
  image: Promise<Blob>
  draft: string
  save: (image: Blob) => Promise<SavedFile>
  onShare: () => void
  onClose: () => void
}

// openShare 在系统浏览器打开 X 发帖页：Desktop 走 Go 绑定（WebView 不处理新窗口），sec web 直接开新标签页。
function openShare(url: string): Promise<void> {
  if (window.secOpenShare) return window.secOpenShare(url)
  // 带 noopener 时 window.open 总是返回 null，无法判断是否被拦截，所以这里不检查返回值。
  window.open(url, '_blank', 'noopener')
  return Promise.resolve()
}

// writeClipboard 在点击栈里同步发出剪贴板写入，返回写入结果；不支持图片剪贴板时直接失败。
function writeClipboard(image: Blob): Promise<void> {
  try {
    if (typeof ClipboardItem === 'undefined' || !navigator.clipboard?.write) return Promise.reject(new Error('unsupported'))
    return navigator.clipboard.write([new ClipboardItem({ 'image/png': image })])
  } catch (error) {
    return Promise.reject(error)
  }
}

// ChartShareDialog 预览分享图卡、编辑文案，然后复制图片并打开 X 发帖页；剪贴板不可用时把图片保存到下载目录。
export default function ChartShareDialog({ title, image, draft, save, onShare, onClose }: Props) {
  const [blob, setBlob] = useState<Blob | null>(null)
  const [preview, setPreview] = useState('')
  const [renderError, setRenderError] = useState('')
  const [text, setText] = useState(draft)
  const [notice, setNotice] = useState('')
  const [error, setError] = useState('')
  const [saved, setSaved] = useState<SavedFile | null>(null)
  const [saving, setSaving] = useState(false)
  const textarea = useRef<HTMLTextAreaElement>(null)

  useEffect(() => {
    let active = true, url = ''
    image.then(result => {
      if (!active) return
      url = URL.createObjectURL(result)
      setBlob(result)
      setPreview(url)
    }, e => { if (active) setRenderError(e instanceof Error ? e.message : String(e)) })
    return () => { active = false; if (url) URL.revokeObjectURL(url) }
  }, [image])
  useEffect(() => { textarea.current?.focus() }, [])
  useEffect(() => {
    const key = (event: KeyboardEvent) => { if (event.key === 'Escape') onClose() }
    window.addEventListener('keydown', key)
    return () => window.removeEventListener('keydown', key)
  }, [onClose])

  const weight = xWeightedLength(text)
  const tooLong = weight > xMaxWeight

  const saveImage = async (hint: string) => {
    if (!blob) return
    setSaving(true)
    setError('')
    try {
      setSaved(await save(blob))
      setNotice(hint)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally { setSaving(false) }
  }

  const share = () => {
    if (!blob || tooLong || !text.trim()) return
    setNotice('')
    setError('')
    setSaved(null)
    // 剪贴板写入和打开浏览器必须在同一个点击栈里同步发出，中间不能 await，否则会被当成弹窗拦截或丢失用户手势。
    const clip = writeClipboard(blob)
    const opened = openShare(xIntentURL(text.trim()))
    onShare()
    opened.catch(() => setError('无法打开 X，请在浏览器访问 x.com 发帖。'))
    clip.then(
      () => setNotice('图片已复制到剪贴板，在 X 发帖框按 ⌘V / Ctrl+V 粘贴即可。'),
      () => {
        void saveImage('当前环境无法复制图片，已保存到下载目录，请把它拖入 X 发帖框。')
        void window.secOpenDownloadFolder?.().catch(() => {})
      },
    )
  }

  return <div className="chart-share-backdrop" onMouseDown={event => { if (event.target === event.currentTarget) onClose() }}>
    <div className="chart-share-dialog card" role="dialog" aria-modal="true" aria-label={`分享${title}`}>
      <div className="section-caption"><h3>分享到 X · {title}</h3><button className="icon-button ghost-button" aria-label="关闭" onClick={onClose}><X size={16} /></button></div>
      <div className="chart-share-preview">
        {preview ? <img src={preview} alt={`${title}分享图卡预览`} /> : <div className={renderError ? 'error' : 'empty-state'} role={renderError ? 'alert' : 'status'}>{renderError || '正在生成图片…'}</div>}
      </div>
      <label className="chart-share-text">发帖文案
        <textarea ref={textarea} rows={3} value={text} onChange={event => setText(event.target.value)} />
        <span className={tooLong ? 'chart-share-count is-over' : 'chart-share-count'}>{weight} / {xMaxWeight}</span>
      </label>
      <p className="data-note">点击后图片会复制到剪贴板，并在浏览器打开 X 发帖页（文案已填好），按 ⌘V / Ctrl+V 粘贴图片后发布。X 按中文 2、英文 1 计字数。</p>
      {notice && <p className="data-note" role="status">{notice}</p>}
      {error && <p className="error" role="alert">{error}</p>}
      {saved && <SavedDownload file={saved} />}
      <div className="chart-share-actions">
        <button className="ghost-button" onClick={onClose}>关闭</button>
        <button className="secondary-button" disabled={!blob || saving} onClick={() => void saveImage('')}><Download size={14} />{saving ? '正在保存…' : '下载到本地'}</button>
        <button className="primary-button" disabled={!blob || tooLong || !text.trim()} onClick={share}><Share2 size={14} />复制图片并打开 X 发帖 ↗</button>
      </div>
    </div>
  </div>
}
