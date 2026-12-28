import { DeviceForm, legacySelection } from './DeviceForm'
import type { TemplateInfo } from './TemplatePanel'
import { SourceDetails, SourceUsage, expiry } from './SourceDetails'
import { ActionMenu } from './ActionMenu'
import { lazy, Suspense, useRef, useCallback, useEffect, useState } from 'react'
import {
  ArrowRight,
  Check,
  Layers,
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
  Trash2,
} from 'lucide-react'
import { XrayPanel } from './XrayPanel'
import {
  card,
  muted,
  base,
  primary,
  button,
  subtle,
  danger,
  input,
  date,
  api,
  message,
  Modal,
  SubscriptionLink,
  SecretPreview,
} from './subhubShared'
import { fetchJSON } from '../api'
import type { NodeView } from '../types'

const TemplatePanel = lazy(() => import('./TemplatePanel'))
export type Source = {
  hours?: number
  airport?: boolean
  history?: { at: number; duration: number; error?: string; added?: string[]; removed?: string[] }[]
  quota?: { used?: number; total: number; expire: number }
  managed?: boolean
  removed?: boolean
  id: string
  name: string
  remote: boolean
  hasOriginal: boolean
  nodeId: string
  fetchNodeId: string
  enabled: boolean
  updated: number
  error?: string
  skipped: number
  nodes: { name: string; type: string }[]
}
export type Device = {
  templateId?: string
  baseId?: string
  targets?: string[]
  extraRules?: string
  extraGroup?: string
  paused?: boolean
  current?: boolean
  issue?: string
  pulls?: number[]
  id: string
  name: string
  provider: boolean
  original: boolean
  sources: string[]
  count: number
  lastUsed: number
}
export type View = { templates?: TemplateInfo[]; sources: Source[]; devices: Device[]; count: number }
type Props = {
  nodes: NodeView[]
  search: string
  refreshTick: number
  onFiles: (id: string, path: string) => void
  onTerminal: (n: NodeView) => void
  onPolicy: (node: NodeView) => void
}
type Dialog =
  | { kind: 'source'; item?: Source; nodeId?: string }
  | { kind: 'device'; item?: Device; source?: Source }
  | { kind: 'preview'; title: string; load: () => Promise<string> }
  | { kind: 'link'; name: string; url: string }
type Tab = 'sources' | 'devices' | 'templates' | 'xray'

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
      <p className={muted}>
        支持公网 HTTPS 订阅、Clash YAML 和多行 VLESS、SS、Trojan、HY2 链接。设备订阅可选择原样分发。
      </p>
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
            首次导入或更换地址时拉取一次。暂停分发期间不自动更新。
            {item?.remote && via !== item.fetchNodeId && '仅更换出口不会拉取订阅，下次更新时生效。'}
          </p>
          <label className="block">
            自动更新
            <select className={input} name="hours" defaultValue={item?.hours || 0}>
              {[0, 1, 6, 12, 24, 48, 168].map((h) => (
                <option value={h} key={h}>
                  {h ? '每 ' + h + ' 小时' : '关闭 · 仅手动更新'}
                </option>
              ))}
            </select>
          </label>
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

export function SubHubPage({ nodes, search, refreshTick, onFiles, onTerminal, onPolicy }: Props) {
  const [view, setView] = useState<View>({ sources: [], devices: [], count: 0 })
  const [tab, setTab] = useState<Tab>('sources')
  const [dialog, setDialog] = useState<Dialog>()
  const [busy, setBusy] = useState(false)
  const [batch, setBatch] = useState('')
  const [loaded, setLoaded] = useState(false)
  const [error, setError] = useState('')
  const requestId = useRef(0)
  const load = useCallback(async () => {
    const seq = ++requestId.current
    const data = await fetchJSON<View>('/api/subhub')
    if (requestId.current !== seq) return
    setView(data)
    setLoaded(true)
  }, [])
  useEffect(() => {
    setError('')
    load().catch((e) => setError(message(e)))
  }, [load, refreshTick, tab])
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
    { key: 'templates', label: '配置模板', icon: Layers, count: view.templates?.length || 0 },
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
  const remote = view.sources.filter((s) => s.enabled && s.remote)
  const summary = [
    {
      key: 'sources',
      title: '订阅来源',
      icon: Rss,
      n: view.sources.length,
      hint: view.sources.filter((s) => expiry(s) <= 7).length + ' 个临近或已到期',
    },
    { key: 'sources', title: '节点池', icon: Network, n: view.count, hint: '已启用 · 自动去重' },
    {
      key: 'devices',
      title: '设备订阅',
      icon: MonitorSmartphone,
      n: view.devices.length,
      hint: view.devices.filter((d) => d.lastUsed && !d.current && !d.paused).length + ' 台待更新',
    },
    {
      key: 'xray',
      title: '托管 Xray',
      icon: Server,
      n: view.sources.filter((s) => s.managed && !s.removed).length,
      hint: nodes.length + ' 台服务器',
    },
  ] as const
  return (
    <div className="space-y-4 text-sm">
      <div className="grid grid-cols-2 gap-2 sm:gap-3 lg:grid-cols-4">
        {summary.map(({ title, icon: Icon, key, n, hint }) => (
          <button
            key={title}
            className={card + ' cursor-pointer p-3 text-left hover:border-indigo-400 sm:p-4'}
            aria-label={'查看' + title}
            onClick={() => setTab(key)}
          >
            <div className="flex items-center justify-between gap-1 text-xs font-medium">
              <span>{title}</span>
              <Icon size={16} className="text-indigo-500" />
            </div>
            <div className="mt-2 text-2xl font-semibold tabular-nums">{n}</div>
            <div className={muted}>{hint}</div>
          </button>
        ))}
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
      {(tab === 'sources' || tab === 'devices') && (
        <div className="flex flex-wrap items-center justify-end gap-2">
          {tab === 'sources' && (
            <>
              {' '}
              <span className={muted + ' mr-auto'}>{batch || '设备下载仅读取已保存的配置'}</span>
              {!!remote.length && (
                <button
                  className={button}
                  disabled={busy}
                  onClick={() =>
                    run(async () => {
                      let failed = 0
                      for (const [i, s] of remote.entries()) {
                        setBatch('正在更新 ' + (i + 1) + ' / ' + remote.length)
                        try {
                          await api('sources/' + s.id + '/refresh')
                        } catch {
                          failed++
                        }
                      }
                      setBatch('更新完成 · 成功 ' + (remote.length - failed) + ' · 失败 ' + failed)
                    })
                  }
                >
                  <RefreshCw size={14} />
                  全部更新
                </button>
              )}
              <button className={button} disabled={busy} onClick={() => open({ kind: 'source' })}>
                <Plus size={15} />
                添加来源
              </button>
            </>
          )}
          <button
            className={primary}
            disabled={busy || !view.sources.some((s) => s.enabled && !s.removed)}
            onClick={() => open({ kind: 'device' })}
          >
            <Link2 size={15} />
            创建设备订阅
          </button>
        </div>
      )}
      {tab === 'templates' && (
        <Suspense fallback={<p className={muted}>正在加载模板编辑器…</p>}>
          <TemplatePanel view={view} search={q} reload={load} />
        </Suspense>
      )}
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
                    {s.removed
                      ? '已卸载'
                      : s.managed
                        ? '托管 VLESS'
                        : s.remote
                          ? '远程订阅'
                          : s.nodeId
                            ? '自建 VLESS'
                            : '手动导入'}
                  </span>
                </div>
                <p className={muted + ' mt-1'}>
                  {s.enabled ? '分发中' : '已暂停分发'} · 更新于 {date(s.updated)}{' '}
                  {s.remote && (s.hours ? ' · 每 ' + s.hours + ' 小时更新' : ' · 手动更新')}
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
                {s.enabled && !s.removed && (
                  <button
                    className={subtle}
                    disabled={busy}
                    onClick={() => open({ kind: 'device', source: s })}
                  >
                    <Link2 size={14} />
                    创建订阅
                  </button>
                )}
                {s.nodeId && (
                  <button
                    className={subtle}
                    onClick={() => {
                      setTab('xray')
                      requestAnimationFrame(() => {
                        const server = document.getElementById('xray-' + s.nodeId)
                        const group = server?.closest('details')
                        if (group) group.open = true
                        server?.scrollIntoView({ block: 'center' })
                      })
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
                  disabled={busy || s.removed}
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
                  hidden={s.managed}
                  disabled={busy || s.managed}
                  aria-label={'编辑来源 ' + s.name}
                  onClick={() => open({ kind: 'source', item: s })}
                >
                  <Pencil size={15} />
                </button>
                <button
                  className={danger}
                  hidden={s.managed && !s.removed}
                  disabled={busy || (s.managed && !s.removed)}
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
            <SourceUsage source={s} />
            {s.hasOriginal && (
              <button
                className={subtle + ' mt-2'}
                onClick={() =>
                  open({
                    kind: 'preview',
                    title: s.name + ' · 订阅原文',
                    load: async () => (await api<{ body: string }>('sources/' + s.id + '/original')).body,
                  })
                }
              >
                查看原文
              </button>
            )}
            {s.error && <p className="mt-2 text-xs text-amber-600">{s.error}，继续使用上一次成功的配置。</p>}
            {!s.managed && !s.hasOriginal && (
              <p className={muted + ' mt-2'}>
                如需原样分发，请先{s.remote ? '点击「手动更新」' : '编辑来源并重新粘贴内容'}。
              </p>
            )}
            <SourceDetails source={s} />
          </div>
        ))}
      {tab === 'devices' &&
        devices.map((d) => (
          <div key={d.id} className={card + ' flex flex-wrap items-center justify-between gap-3 p-4'}>
            <div className="min-w-0">
              <h3 className="break-all font-semibold">
                {d.name} ·{' '}
                {d.baseId ? '机场配置增强' : d.original ? '原样分发' : d.provider ? '节点列表' : '完整配置'}
              </h3>
              <p className={muted + ' break-all'}>
                {!d.original &&
                  !d.provider &&
                  !d.baseId &&
                  (view.templates?.find((t) => t.id === (d.templateId || 'basic'))?.name || '基础配置') +
                    ' · '}
                {!d.original && `${d.count} 个节点 · `}
                {d.sources.length
                  ? view.sources
                      .filter((s) => s.id === d.baseId || d.sources.includes(s.id))
                      .map((s) => s.name)
                      .join('、')
                  : '全部来源'}
              </p>
              <p className={muted}>
                {d.paused ? '已暂停 · ' : ''}
                {d.lastUsed
                  ? (d.current ? '已拉取当前版本' : '待更新') + ' · ' + date(d.lastUsed)
                  : '尚无拉取记录'}
              </p>
              {legacySelection(d, view.sources) && (
                <p className="text-xs text-amber-600">
                  旧版订阅 · {d.sources.length ? '保留原来源组合' : '包含以后新增的所有来源'}
                </p>
              )}
              {!!d.pulls?.length && (
                <details className={muted}>
                  <summary className="cursor-pointer">拉取记录</summary>
                  {d.pulls.map((p, i) => (
                    <div key={i}>{date(p)}</div>
                  ))}
                </details>
              )}
              {!d.count && (
                <p className="text-xs text-amber-600">
                  {d.issue || (d.original ? '原文不可用' : '暂无节点')}，订阅将返回 503 以保留客户端原配置。
                </p>
              )}
            </div>
            <div className="flex flex-wrap gap-1">
              <button className={primary} disabled={busy} onClick={() => run(() => showLink(d.id, d.name))}>
                <QrCode size={15} />
                订阅链接
              </button>
              <button className={subtle} disabled={busy} onClick={() => open({ kind: 'device', item: d })}>
                编辑
              </button>
              <button
                className={subtle}
                disabled={busy}
                onClick={() =>
                  open({
                    kind: 'preview',
                    title: d.name + ' · 设备配置',
                    load: async () => (await api<{ body: string }>('preview', { device: d })).body,
                  })
                }
              >
                预览配置
              </button>
              <ActionMenu label={`管理订阅 ${d.name}`}>
                <button
                  className={base}
                  disabled={busy}
                  onClick={() =>
                    open({ kind: 'device', item: { ...d, id: '', paused: false, name: d.name + ' 副本' } })
                  }
                >
                  复制设备订阅
                </button>
                <button
                  className={base}
                  disabled={busy}
                  onClick={() => run(() => api('devices/' + d.id + '/pause', { paused: !d.paused }))}
                >
                  {d.paused ? '恢复订阅' : '暂停订阅'}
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
              </ActionMenu>
            </div>
          </div>
        ))}
      {tab === 'xray' && (
        <XrayPanel
          nodes={servers}
          searching={!!q}
          view={view}
          reload={load}
          refreshTick={refreshTick}
          onFiles={onFiles}
          onTerminal={onTerminal}
          onPolicy={onPolicy}
          onBind={(nodeId) => open({ kind: 'source', nodeId })}
        />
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
                  {
                    ...Object.fromEntries(values),
                    hours: Number(values.get('hours')),
                    enabled: dialog.item?.enabled ?? true,
                  },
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
        <Modal title={dialog.item?.id ? '编辑设备订阅' : '创建设备订阅'} busy={busy} close={() => open()}>
          <DeviceForm
            view={view}
            item={dialog.item}
            source={dialog.source}
            busy={busy}
            error={error}
            onChange={() => setError('')}
            onSave={(payload) => {
              const id = dialog.item?.id
              run(async () => {
                const result = await api<{ id: string }>(
                  id ? 'devices/' + id : 'devices',
                  payload,
                  id ? 'PUT' : 'POST',
                )
                setTab('devices')
                open()
                if (!id) await showLink(result.id, payload.name)
              })
            }}
          />
        </Modal>
      )}
      {dialog?.kind === 'preview' && (
        <SecretPreview title={dialog.title} load={dialog.load} close={() => open()} />
      )}
      {dialog?.kind === 'link' && (
        <Modal title={dialog.name + ' · 订阅链接'} busy={busy} close={() => open()}>
          <SubscriptionLink url={dialog.url} />
        </Modal>
      )}
    </div>
  )
}
