import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Copy, X } from 'lucide-react'
import QRCode from 'qrcode'
import { fetchJSON } from '../api'
export const card = 'rounded-xl border border-zinc-200 bg-white dark:border-zinc-800 dark:bg-zinc-900'
export const muted = 'text-xs leading-5 text-zinc-500 dark:text-zinc-400'
export const base =
  'inline-flex items-center justify-center gap-1.5 rounded-lg text-xs font-medium cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed transition-colors px-3 py-2'
export const primary = base + ' text-white bg-indigo-600 hover:bg-indigo-500'
export const button =
  base + ' border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800'
export const subtle =
  base + ' text-indigo-600 dark:text-indigo-400 hover:bg-indigo-50 dark:hover:bg-indigo-500/10'
export const danger = base + ' text-rose-600 dark:text-rose-400 hover:bg-rose-50 dark:hover:bg-rose-500/10'
export const input =
  'mt-1.5 block w-full rounded-lg border border-zinc-300 bg-transparent p-2.5 text-sm outline-none focus:border-indigo-500 dark:border-zinc-700 dark:bg-zinc-900'
export const date = (ts: number) => new Date(ts * 1000).toLocaleString('zh-CN', { hour12: false })
export const api = <T,>(path: string, body: unknown = {}, method = 'POST') =>
  fetchJSON<T>('/api/subhub/' + path, {
    method,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  })
export const message = (e: unknown) => (e instanceof Error ? e.message : '请求失败')

export function Modal({
  wide,
  title,
  children,
  close,
  busy,
}: {
  wide?: boolean
  title: string
  children: ReactNode
  close: () => void
  busy: boolean
}) {
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const el = ref.current!
    el.showModal()
    return () => el.close()
  }, [])
  return (
    <dialog
      ref={ref}
      aria-label={title}
      onCancel={(e) => {
        e.preventDefault()
        if (!busy) close()
      }}
      className={
        card +
        (wide ? ' w-[min(60rem,95vw)]' : ' w-[min(30rem,92vw)]') +
        ' m-auto max-h-[90dvh] overflow-y-auto p-5 text-sm text-inherit shadow-xl backdrop:bg-black/45'
      }
    >
      <div className="mb-5 flex items-center justify-between gap-3">
        <h2 className="break-all text-base font-semibold">{title}</h2>
        <button className={base} onClick={close} disabled={busy} aria-label="关闭">
          <X size={16} />
        </button>
      </div>
      {children}
    </dialog>
  )
}

export function SubscriptionLink({ url }: { url: string }) {
  const [qr, setQr] = useState('')
  const [hint, setHint] = useState('')
  useEffect(() => {
    QRCode.toDataURL(url, { width: 220, margin: 3 })
      .then(setQr)
      .catch(() => setHint('请手动复制链接'))
  }, [url])
  return (
    <div className="space-y-4">
      {qr && <img src={qr} className="mx-auto rounded-lg" alt="分享二维码" />}
      <div className="flex gap-2">
        <input
          aria-label="订阅链接"
          className={input + ' mt-0 min-w-0 font-mono text-xs'}
          readOnly
          value={url}
          onFocus={(e) => e.target.select()}
        />
        <button
          className={primary + ' shrink-0'}
          onClick={async () => {
            try {
              await navigator.clipboard.writeText(url)
              setHint('已复制')
            } catch {
              setHint('请选中链接手动复制')
            }
          }}
        >
          <Copy size={14} />
          复制
        </button>
      </div>
      {hint && (
        <p role="status" className="text-center text-xs">
          {hint}
        </p>
      )}
      <p className={muted}>
        {url.startsWith('vless://')
          ? '请在支持 VLESS 的客户端导入。'
          : '在 Mihomo 或 Clash Meta for Android 中从 URL 导入。'}
        链接包含访问凭据，请勿分享或上传至在线转换工具。
      </p>
      {location.protocol !== 'https:' && (
        <p className="text-xs text-amber-600">
          当前地址使用 HTTP。跨设备订阅请通过手机可访问的 HTTPS 域名打开 HostLens 后再复制。
        </p>
      )}
    </div>
  )
}

export function SecretPreview({
  title,
  load,
  close,
}: {
  title: string
  load: () => Promise<string>
  close: () => void
}) {
  const [text, setText] = useState(''),
    [busy, setBusy] = useState(false),
    [error, setError] = useState('')
  return (
    <Modal wide title={title} busy={busy} close={close}>
      <p className={muted}>内容含节点凭据，请避免截图、分享或上传到第三方。</p>
      {error && (
        <p role="alert" className="text-rose-500">
          {error}
        </p>
      )}
      {text ? (
        <textarea
          aria-label="配置内容"
          readOnly
          className={input + ' h-[60dvh] font-mono text-xs leading-5'}
          value={text}
        />
      ) : (
        <button
          className={button + ' mt-3'}
          disabled={busy}
          onClick={async () => {
            setBusy(true)
            try {
              setText(await load())
            } catch (e) {
              setError(message(e))
            } finally {
              setBusy(false)
            }
          }}
        >
          {busy ? '读取中…' : '显示完整内容'}
        </button>
      )}
    </Modal>
  )
}
