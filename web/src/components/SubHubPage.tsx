import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react'
import {
  ArrowRight,
  Check,
  ChevronRight,
  Copy,
  FolderOpen,
  Link2,
  LockKeyhole,
  LoaderCircle,
  MonitorSmartphone,
  Network,
  Pencil,
  Plus,
  QrCode,
  RefreshCw,
  Rss,
  Server,
  Terminal,
  Trash2,
  X,
} from 'lucide-react'
import QRCode from 'qrcode'
import { fetchJSON } from '../api'
import type { NodeView } from '../types'

type Source = {
  id: string
  name: string
  remote: boolean
  nodeId: string
  fetchNodeId: string
  enabled: boolean
  updated: number
  error?: string
  skipped: number
  nodes: { name: string; type: string }[]
}
type Device = {
  id: string
  name: string
  provider: boolean
  sources: string[]
  count: number
  lastUsed: number
}
type View = { sources: Source[]; devices: Device[]; count: number }
type Xray = { active: string; sub: string; enabled: string }
type Props = {
  nodes: NodeView[]
  search: string
  refreshTick: number
  onFiles: (id: string, path: string) => void
  onTerminal: (n: NodeView) => void
  onNodes: () => void
}
type Dialog =
  | { kind: 'source'; item?: Source; nodeId?: string }
  | { kind: 'device'; item?: Device }
  | { kind: 'link'; name: string; url: string }
type Tab = 'sources' | 'devices' | 'xray'

const card = 'rounded-xl border border-zinc-200 bg-white dark:border-zinc-800 dark:bg-zinc-900'
const muted = 'text-xs leading-5 text-zinc-500 dark:text-zinc-400'
const base =
  'inline-flex items-center justify-center gap-1.5 rounded-lg text-xs font-medium cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed transition-colors px-3 py-2'
const primary = base + ' text-white bg-indigo-600 hover:bg-indigo-500'
const button = base + ' border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800'
const subtle = base + ' text-indigo-600 dark:text-indigo-400 hover:bg-indigo-50 dark:hover:bg-indigo-500/10'
const danger = base + ' text-rose-600 dark:text-rose-400 hover:bg-rose-50 dark:hover:bg-rose-500/10'
const input =
  'mt-1.5 block w-full rounded-lg border border-zinc-300 bg-transparent p-2.5 text-sm outline-none focus:border-indigo-500 dark:border-zinc-700 dark:bg-zinc-900'
const date = (ts: number) => new Date(ts * 1000).toLocaleString('zh-CN', { hour12: false })
const api = <T,>(path: string, body: unknown = {}, method = 'POST') =>
  fetchJSON<T>('/api/subhub/' + path, {
    method,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  })
const message = (e: unknown) => (e instanceof Error ? e.message : '请求失败')

function Modal({
  title,
  children,
  close,
  busy,
}: {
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
        ' m-auto max-h-[90dvh] w-[min(30rem,92vw)] overflow-y-auto p-5 text-sm text-inherit shadow-xl backdrop:bg-black/45'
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

function SubscriptionLink({ url }: { url: string }) {
  const [qr, setQr] = useState('')
  const [hint, setHint] = useState('')
  useEffect(() => {
    QRCode.toDataURL(url, { width: 220, margin: 3 })
      .then(setQr)
      .catch(() => setHint('请手动复制链接'))
  }, [url])
  return (
    <div className="space-y-4">
      {qr && <img src={qr} className="mx-auto rounded-lg" alt="设备订阅二维码" />}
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
        在 Mihomo 或 Clash Meta for Android 中从 URL 导入。链接包含访问凭据，请勿分享或上传至在线转换工具。
      </p>
      {location.protocol !== 'https:' && (
        <p className="text-xs text-amber-600">
          当前地址使用 HTTP。跨设备订阅请通过手机可访问的 HTTPS 域名打开 HostLens 后再复制。
        </p>
      )}
    </div>
  )
}

function relayIssue(node?: NodeView) {
  if (!node) return '未接入'
  if (!node.online) return '离线'
  if (!node.capabilities?.includes('subscription_tls')) return '需升级 Agent 或检查 WSS'
  return ''
}

function SourceFields({ item, nodeId, nodes }: { item?: Source; nodeId?: string; nodes: NodeView[] }) {
  const [kind, setKind] = useState<'remote' | 'manual' | null>(null)
  const [via, setVia] = useState(item?.fetchNodeId || '')
  const [bound, setBound] = useState(item?.nodeId || nodeId || '')
  const remote = kind ? kind === 'remote' : item ? item.remote : !nodeId
  const candidates = nodes.filter((n) => !n.is_local)
  const selected = candidates.find((n) => n.id === via)
  return (
    <>
      <label className="block">
        订阅地址或节点
        <textarea
          className={input + ' font-mono text-xs'}
          name="content"
          required={!item}
          rows={4}
          autoComplete="off"
          spellCheck={false}
          onChange={(e) => {
            const raw = e.currentTarget.value.trim()
            setKind(!raw ? null : raw.startsWith('https://') ? 'remote' : 'manual')
          }}
          placeholder={item ? '留空保留原内容，输入新内容将整组替换' : 'https://… 或 vless://…'}
        />
      </label>
      <p className={muted}>支持公网 HTTPS 订阅、Clash YAML 和多行 VLESS、SS、Trojan、HY2 链接。仅导入节点。</p>
      <input type="hidden" name="fetchNodeId" value={remote ? via : ''} />
      <input type="hidden" name="nodeId" value={remote ? '' : bound} />
      {remote ? (
        <>
          <label className="block">
            订阅拉取方式
            <select className={input} value={via} onChange={(e) => setVia(e.target.value)}>
              <option value="">本机直连 · HostLens Hub</option>
              {via && !selected && (
                <option disabled value={via}>
                  {via} · 未接入
                </option>
              )}
              {candidates.map((n) => (
                <option key={n.id} value={n.id} disabled={!!relayIssue(n)}>
                  {n.name}（{n.id}） · {relayIssue(n) || '加密转发'}
                </option>
              ))}
            </select>
          </label>
          <p className={muted}>
            {via
              ? 'Hub 通过所选服务器建立 HTTPS 连接。服务器只转发加密数据，离线时不会回退到直连。'
              : '由本机下载订阅。可选择已接入且支持加密转发的服务器作为出口。'}
            首次导入或更换订阅地址时拉取一次，后续仅手动更新。
            {item?.remote && via !== item.fetchNodeId && '仅更换出口不会拉取订阅，下次手动更新时生效。'}
          </p>
          {via && relayIssue(selected) && (
            <p className="text-xs text-amber-600">当前出口不可用 · {relayIssue(selected)}</p>
          )}
        </>
      ) : (
        <>
          <label className="block">
            关联 HostLens 服务器
            <select className={input} value={bound} onChange={(e) => setBound(e.target.value)}>
              <option value="">不关联</option>
              {nodes.map((n) => (
                <option key={n.id} value={n.id}>
                  {n.name}
                </option>
              ))}
            </select>
          </label>
          <p className={muted}>仅手动导入的 VLESS 节点可关联服务器。关联不会修改 Xray 配置。</p>
        </>
      )}
    </>
  )
}

export function SubHubPage({ nodes, search, refreshTick, onFiles, onTerminal, onNodes }: Props) {
  const [view, setView] = useState<View>({ sources: [], devices: [], count: 0 })
  const [tab, setTab] = useState<Tab>('sources')
  const [dialog, setDialog] = useState<Dialog>()
  const [busy, setBusy] = useState(false)
  const [loaded, setLoaded] = useState(false)
  const [error, setError] = useState('')
  const [states, setStates] = useState<Record<string, Xray>>({})
  const [all, setAll] = useState(true)
  const load = useCallback(async () => {
    const data = await fetchJSON<View>('/api/subhub')
    setView(data)
    setLoaded(true)
  }, [])
  useEffect(() => {
    setError('')
    load().catch((e) => setError(message(e)))
  }, [load, refreshTick])
  const open = (d?: Dialog) => {
    setError('')
    if (!d && dialog?.kind === 'link') load().catch((e) => setError(message(e)))
    setDialog(d)
  }
  const run = async (fn: () => Promise<unknown>) => {
    if (busy) return
    setBusy(true)
    setError('')
    try {
      await fn()
    } catch (e) {
      setError(message(e))
    } finally {
      try {
        await load()
      } catch (e) {
        setError(message(e))
      }
      setBusy(false)
    }
  }
  const showLink = async (id: string, name: string, rotate = false) => {
    const { path } = await api<{ path: string }>(`devices/${id}/${rotate ? 'rotate' : 'link'}`)
    open({ kind: 'link', name, url: location.origin + path })
  }
  const manage = (n: NodeView, action: string, label: string) => {
    if (
      action !== 'status' &&
      !confirm(`确认在「${n.name}」${label} xray.service？\n操作会影响这台服务器上的所有 Xray 连接。`)
    )
      return
    run(async () => {
      setStates((prev) => {
        const next = { ...prev }
        delete next[n.id]
        return next
      })
      const status = await api<Xray>('xray/' + encodeURIComponent(n.id), { action, confirm: action !== 'status' })
      setStates((prev) => ({ ...prev, [n.id]: status }))
    })
  }
  const q = search.trim().toLowerCase()
  const matches = (...parts: string[]) => parts.join(' ').toLowerCase().includes(q)
  const host = (id: string) => nodes.find((n) => n.id === id)?.name || id
  const sources = view.sources.filter((s) =>
    matches(s.name, host(s.nodeId), host(s.fetchNodeId), ...s.nodes.map((n) => n.name + ' ' + n.type)),
  )
  const devices = view.devices.filter((d) => matches(d.name))
  const servers = nodes.filter((n) => matches(n.name, n.id))
  const tabs = [
    { key: 'sources', label: '订阅源', icon: Rss, count: view.sources.length },
    { key: 'devices', label: '设备订阅', icon: MonitorSmartphone, count: view.devices.length },
    { key: 'xray', label: 'Xray 服务', icon: Server, count: nodes.length },
  ] as const
  const errorBox = error && (
    <p role="alert" className="rounded-lg bg-rose-500/10 p-3 text-xs text-rose-600 dark:text-rose-400">
      {error}
    </p>
  )
  const save = (
    <div className="flex items-center justify-end gap-2 pt-2">
      <button type="button" className={button} disabled={busy} onClick={() => open()}>
        取消
      </button>
      <button className={primary} disabled={busy}>
        {busy ? <LoaderCircle size={14} className="animate-spin" /> : <Check size={14} />}保存
      </button>
    </div>
  )
  return (
    <div className="space-y-4 text-sm">
      <div className={card + ' flex flex-wrap items-center justify-between gap-4 p-4 sm:p-5'}>
        <div className="flex items-center gap-3">
          <div className="rounded-xl bg-indigo-500/10 p-3 text-indigo-500">
            <Network size={22} />
          </div>
          <div>
            <h2 className="text-base font-semibold">
              节点池 <span className="ml-1.5 text-indigo-600 dark:text-indigo-400">{view.count}</span>
            </h2>
            <p className={muted}>已启用的节点自动去重 · 远程订阅仅手动更新</p>
          </div>
        </div>
        <div className="flex flex-wrap gap-2">
          <button className={button} disabled={busy} onClick={() => open({ kind: 'source' })}>
            <Plus size={15} />
            添加来源
          </button>
          <button
            className={primary}
            disabled={busy || !view.sources.length}
            onClick={() => {
              setAll(true)
              open({ kind: 'device' })
            }}
          >
            <Link2 size={15} />
            创建设备订阅
          </button>
        </div>
      </div>
      <div className="flex gap-1 overflow-x-auto border-b border-zinc-200 dark:border-zinc-800">
        {tabs.map(({ key, label, icon: Icon, count }) => (
          <button
            key={key}
            aria-pressed={tab === key}
            className={
              'flex shrink-0 cursor-pointer items-center gap-1.5 border-b-2 px-2 py-3 text-xs font-medium sm:px-4 sm:text-sm ' +
              (tab === key
                ? 'border-indigo-500 text-indigo-600 dark:text-indigo-400'
                : 'border-transparent text-zinc-500')
            }
            onClick={() => {
              setTab(key)
              setError('')
            }}
          >
            <Icon size={15} />
            {label}
            <span className="rounded bg-zinc-500/10 px-1.5 text-xs">{count}</span>
          </button>
        ))}
        {busy && <LoaderCircle size={16} className="my-auto ml-auto shrink-0 animate-spin text-indigo-500" />}
      </div>
      {!dialog && errorBox}
      {loaded &&
        ((tab === 'sources' && !sources.length) ||
          (tab === 'devices' && !devices.length) ||
          (tab === 'xray' && !servers.length)) && (
          <div className={card + ' px-4 py-12 text-center'}>
            <Rss className="mx-auto mb-3 text-indigo-500" />
            <p className="font-medium">
              {q
                ? '没有匹配结果'
                : tab === 'sources'
                  ? '添加第一个订阅源'
                  : tab === 'devices'
                    ? '为每台设备分配独立链接'
                    : '尚未接入服务器'}
            </p>
            {!q && tab !== 'xray' && (
              <p className={muted + ' mt-2'}>
                导入购买的订阅地址或自建 VLESS 链接，再为电脑和手机选择要使用的节点。
              </p>
            )}
          </div>
        )}
      {tab === 'sources' &&
        sources.map((s) => (
          <div key={s.id} className={card + ' p-4'}>
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="min-w-0">
                <div className="flex items-center gap-2">
                  <span
                    className={
                      'h-2 w-2 shrink-0 rounded-full ' +
                      (!s.enabled ? 'bg-zinc-400' : s.error ? 'bg-amber-500' : 'bg-emerald-500')
                    }
                  />
                  <h3 className="break-all font-semibold">{s.name}</h3>
                  <span className="shrink-0 rounded bg-zinc-500/10 px-2 py-0.5 text-xs">
                    {s.remote ? '远程订阅' : s.nodeId ? '自建 VLESS' : '手动导入'}
                  </span>
                </div>
                <p className={muted + ' mt-1'}>
                  {s.enabled ? '分发中' : '已暂停分发'} · 更新于 {date(s.updated)}
                </p>
                {s.remote && (
                  <p className={muted + ' mt-1 flex items-center gap-1'}>
                    {s.fetchNodeId ? (
                      <>
                        <LockKeyhole size={12} className="text-indigo-500" />
                        加密转发 · {host(s.fetchNodeId)}（{s.fetchNodeId}）
                        <span className="text-amber-600">
                          {relayIssue(nodes.find((n) => n.id === s.fetchNodeId))}
                        </span>
                      </>
                    ) : (
                      '本机直连 · HostLens Hub'
                    )}
                  </p>
                )}
              </div>
              <div className="flex flex-wrap items-center gap-1">
                {s.nodeId && (
                  <button
                    className={subtle}
                    onClick={() => {
                      setTab('xray')
                      requestAnimationFrame(() =>
                        document.getElementById('xray-' + s.nodeId)?.scrollIntoView({ block: 'center' }),
                      )
                    }}
                  >
                    <Server size={14} />
                    {host(s.nodeId)}
                    <ArrowRight size={13} />
                  </button>
                )}
                {s.remote && (
                  <button
                    disabled={busy}
                    className={subtle}
                    onClick={() => run(() => api('sources/' + s.id + '/refresh'))}
                  >
                    <RefreshCw size={14} />
                    手动更新
                  </button>
                )}
                <button
                  className={button}
                  disabled={busy}
                  onClick={() =>
                    run(() =>
                      api('sources/' + s.id, { name: s.name, enabled: !s.enabled, nodeId: s.nodeId }, 'PUT'),
                    )
                  }
                >
                  {s.enabled ? '暂停分发' : '恢复分发'}
                </button>
                <button
                  className={base}
                  disabled={busy}
                  aria-label={'编辑来源 ' + s.name}
                  onClick={() => open({ kind: 'source', item: s })}
                >
                  <Pencil size={15} />
                </button>
                <button
                  className={danger}
                  disabled={busy}
                  aria-label={'删除来源 ' + s.name}
                  onClick={() =>
                    confirm('删除来源「' + s.name + '」？不会修改 VPS 上的服务。') &&
                    run(() => api('sources/' + s.id, {}, 'DELETE'))
                  }
                >
                  <Trash2 size={15} />
                </button>
              </div>
            </div>
            {s.error && <p className="mt-2 text-xs text-amber-600">{s.error}，继续使用上一次成功的配置。</p>}
            <details className="group mt-3 border-t border-zinc-100 pt-3 dark:border-zinc-800">
              <summary className="flex cursor-pointer list-none items-center gap-1 text-xs">
                <ChevronRight size={14} className="group-open:rotate-90" />
                {s.nodes.length} 个节点{' '}
                {s.skipped > 0 && (
                  <span className="text-amber-600">· 已跳过 {s.skipped} 条无效或不支持的记录</span>
                )}
              </summary>
              <div className="mt-3 grid max-h-64 gap-2 overflow-auto sm:grid-cols-2 lg:grid-cols-3">
                {s.nodes.map((n, i) => (
                  <div
                    key={i}
                    className="flex items-center justify-between gap-2 rounded-lg bg-zinc-500/5 p-2 text-xs"
                  >
                    <span className="truncate" title={n.name}>
                      {n.name}
                    </span>
                    <span className="text-zinc-500 uppercase">{n.type}</span>
                  </div>
                ))}
              </div>
            </details>
          </div>
        ))}
      {tab === 'devices' &&
        devices.map((d) => (
          <div key={d.id} className={card + ' flex flex-wrap items-center justify-between gap-3 p-4'}>
            <div className="min-w-0">
              <h3 className="break-all font-semibold">
                {d.name} · {d.provider ? '节点列表' : '完整配置'}
              </h3>
              <p className={muted + ' break-all'}>
                {d.count} 个节点 ·{' '}
                {d.sources.length
                  ? view.sources
                      .filter((s) => d.sources.includes(s.id))
                      .map((s) => s.name)
                      .join('、')
                  : '全部来源'}
              </p>
              <p className={muted}>{d.lastUsed ? '最近拉取 ' + date(d.lastUsed) : '本次 Hub 启动后尚未拉取'}</p>
              {!d.count && <p className="text-xs text-amber-600">暂无节点，订阅将返回 503 以保留客户端原配置。</p>}
            </div>
            <div className="flex flex-wrap gap-1">
              <button className={primary} disabled={busy} onClick={() => run(() => showLink(d.id, d.name))}>
                <QrCode size={15} />
                订阅链接
              </button>
              <button
                className={subtle}
                disabled={busy}
                onClick={() => {
                  setAll(!d.sources.length)
                  open({ kind: 'device', item: d })
                }}
              >
                编辑
              </button>
              <button
                className={base}
                disabled={busy}
                onClick={() =>
                  confirm('重置「' + d.name + '」的链接？旧链接立即失效。') &&
                  run(() => showLink(d.id, d.name, true))
                }
              >
                重置
              </button>
              <button
                className={danger}
                disabled={busy}
                onClick={() =>
                  confirm('撤销「' + d.name + '」的订阅？已下载的节点凭据仍可使用。') &&
                  run(() => api('devices/' + d.id, {}, 'DELETE'))
                }
              >
                撤销
              </button>
            </div>
          </div>
        ))}
      {tab === 'xray' && (
        <>
          <p className={muted}>
            通过 HostLens Agent 管理 xray.service。启停会影响整台主机的 Xray 连接，与订阅分发状态相互独立。
          </p>
          {servers.map((n) => {
            const supported = n.is_local || n.capabilities?.includes('xray_systemd')
            const bound = view.sources.filter((s) => s.nodeId === n.id)
            const state = states[n.id]
            return (
              <div key={n.id} id={'xray-' + n.id} className={card + ' space-y-3 p-4'}>
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div>
                    <h3 className="font-semibold">
                      {n.name} <span className={muted}>{n.is_local ? '本机' : n.online ? '在线' : '离线'}</span>
                    </h3>
                    <p className={muted}>{bound.map((s) => s.name).join('、') || '尚未关联 VLESS 来源'}</p>
                  </div>
                  <div className="flex flex-wrap">
                    <button className={subtle} onClick={() => open({ kind: 'source', nodeId: n.id })}>
                      <Plus size={14} />
                      关联 VLESS
                    </button>
                    <button
                      className={base}
                      disabled={!n.online}
                      onClick={() => onFiles(n.id, '/usr/local/etc/xray')}
                    >
                      <FolderOpen size={14} />
                      配置目录
                    </button>
                    <button className={base} disabled={!n.online} onClick={() => onTerminal(n)}>
                      <Terminal size={14} />
                      终端
                    </button>
                  </div>
                </div>
                {supported ? (
                  <div className="flex flex-wrap items-center gap-2 border-t border-zinc-500/15 pt-3">
                    <span className={muted + ' mr-auto'}>
                      {state ? `${state.active} / ${state.sub} · ${state.enabled}` : '未查询服务状态'}
                    </span>
                    {Object.entries({ status: '查询状态', start: '启动', restart: '重启', stop: '停止' }).map(
                      ([action, label]) => (
                        <button
                          key={action}
                          disabled={busy || !n.online || (action !== 'status' && !!n.capabilities?.includes('verified_tls_v1') && !n.capabilities.includes('xray_control'))}
                          className={action === 'stop' ? danger : button}
                          onClick={() => manage(n, action, label)}
                        >
                          {label}
                        </button>
                      ),
                    )}
                  </div>
                ) : (
                  <button className={subtle} onClick={onNodes}>
                    升级此服务器的 Agent 后可管理 Xray <ArrowRight size={14} />
                  </button>
                )}
              </div>
            )
          })}
        </>
      )}
      {dialog?.kind === 'source' && (
        <Modal title={dialog.item ? '编辑来源' : '添加来源'} busy={busy} close={() => open()}>
          <form
            className="space-y-4"
            onSubmit={(event) => {
              event.preventDefault()
              const values = new FormData(event.currentTarget)
              const id = dialog.item?.id
              run(async () => {
                await api(
                  id ? 'sources/' + id : 'sources',
                  { ...Object.fromEntries(values), enabled: dialog.item?.enabled ?? true },
                  id ? 'PUT' : 'POST',
                )
                open()
                setTab('sources')
              })
            }}
          >
            <label className="block">
              来源名称
              <input
                className={input}
                name="name"
                defaultValue={dialog.item?.name}
                autoFocus
                required
                placeholder="例如 香港 VPS"
              />
            </label>
            <SourceFields nodes={nodes} item={dialog.item} nodeId={dialog.nodeId} />
            {errorBox}
            {save}
          </form>
        </Modal>
      )}
      {dialog?.kind === 'device' && (
        <Modal title={dialog.item ? '编辑设备订阅' : '创建设备订阅'} busy={busy} close={() => open()}>
          <form
            className="space-y-4"
            onSubmit={(event) => {
              event.preventDefault()
              const values = new FormData(event.currentTarget)
              const id = dialog.item?.id
              const name = String(values.get('name')).trim()
              const selected = all ? [] : values.getAll('source')
              if (!all && !selected.length) {
                setError('请选择至少一个来源')
                return
              }
              run(async () => {
                const result = await api<{ id: string }>(
                  id ? 'devices/' + id : 'devices',
                  { name, sources: selected, provider: values.get('format') === 'provider' },
                  id ? 'PUT' : 'POST',
                )
                setTab('devices')
                open()
                if (!id) await showLink(result.id, name)
              })
            }}
          >
            <label className="block">
              设备名称
              <input
                name="name"
                className={input}
                required
                autoFocus
                defaultValue={dialog.item?.name}
                placeholder="例如 Android 手机"
              />
            </label>
            <label className="block">
              订阅格式
              <select
                className={input}
                name="format"
                defaultValue={dialog.item?.provider ? 'provider' : 'profile'}
              >
                <option value="profile">完整配置 · Mihomo / Clash Meta for Android</option>
                <option value="provider">仅节点 · proxy-providers</option>
              </select>
            </label>
            <p className={muted}>
              完整配置默认自动测速，可手动选择节点。局域网直连，其他流量走代理。已有分流规则可选择仅节点模式。
            </p>
            <label className="flex gap-2">
              <input
                type="checkbox"
                className="accent-indigo-600"
                checked={all}
                onChange={(e) => setAll(e.target.checked)}
              />
              全部来源（含以后新增的来源）
            </label>
            {!all && (
              <div className="max-h-48 space-y-2 overflow-auto">
                {view.sources.map((s) => (
                  <label className="flex gap-2" key={s.id}>
                    <input
                      type="checkbox"
                      className="accent-indigo-600"
                      name="source"
                      value={s.id}
                      defaultChecked={dialog.item?.sources.includes(s.id)}
                    />
                    {s.name}
                    {!s.enabled && '（已暂停）'}
                  </label>
                ))}
              </div>
            )}
            {errorBox}
            {save}
          </form>
        </Modal>
      )}
      {dialog?.kind === 'link' && (
        <Modal title={dialog.name + ' · 订阅链接'} busy={busy} close={() => open()}>
          <SubscriptionLink url={dialog.url} />
        </Modal>
      )}
    </div>
  )
}
