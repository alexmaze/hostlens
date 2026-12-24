import { useState, useEffect, useRef, useCallback } from 'react'
import {
  ArrowRight,
  Check,
  CircleAlert,
  Download,
  FolderOpen,
  LoaderCircle,
  RefreshCw,
  Server,
  Settings2,
  Terminal,
  QrCode,
} from 'lucide-react'
import { fetchJSON, APIError } from '../api'
import type { NodeView } from '../types'
import type { View } from './SubHubPage'
import {
  card,
  muted,
  base,
  primary,
  button,
  subtle,
  danger,
  input,
  api,
  message,
  Modal,
  SubscriptionLink,
} from './subhubShared'

type Settings = {
  name: string
  address: string
  port: number
  target: string
  sni: string
  enabled: boolean
  firewall: boolean
}
type Task = { id: string; action: string; state: string; message: string; steps?: string[] }
type Info = {
  status: string
  active: string
  since: string
  version: string
  revision: string
  settings: Settings
  firewall: string
  canFirewall: boolean
  backups: number
  task: Task
  pending: boolean
  port?: number
  logs?: string
}
type Props = {
  nodes: NodeView[]
  view: View
  refreshTick: number
  reload: () => Promise<void>
  onBind: (id: string) => void
  onFiles: (id: string, path: string) => void
  onTerminal: (n: NodeView) => void
  onNodes: () => void
}
type Pane = '部署' | '配置' | '凭据' | '分享' | '日志' | '版本' | '卸载'
const route = (id: string) => 'xray/' + encodeURIComponent(id)
const get = <T,>(id: string, path: string) => fetchJSON<T>('/api/subhub/' + route(id) + '/' + path)
const managed = (n: NodeView) => n.is_local || n.capabilities?.includes('xray_manage_v1')
const status = (n: NodeView, i?: Info) => {
  if (!n.online) return '离线'
  if (!managed(n) || i?.status === 'denied') return '未授权'
  if (!i) return '查询中'
  if (i.task?.state === 'running' || i.status === 'busy') return '执行中'
  if (i.status === 'external') return '外部安装'
  if (i.status === 'empty') return '未部署'
  if (i.status === 'conflict') return '配置冲突'
  return i.active === 'active' ? '运行中' : i.active === 'inactive' ? '已停止' : '异常'
}
export function XrayPanel(props: Props) {
  const { nodes, view, refreshTick, reload, onFiles, onTerminal, onBind, onNodes } = props
  const [infos, setInfos] = useState<Record<string, Info>>({})
  const [errors, setErrors] = useState<Record<string, string>>({})
  const [legacy, setLegacy] = useState<Record<string, string>>({})
  const [filter, setFilter] = useState('')
  const [dialog, setDialog] = useState<{ id: string; pane: Pane; info: Info }>()
  const [busy, setBusy] = useState('')
  const [reach, setReach] = useState<Record<string, string>>({})
  const [versions, setVersions] = useState<Record<string, string>>({})
  const [tick, setTick] = useState(0)
  const serial = useRef<Record<string, number>>({})
  const fail = (id: string, text: string) => setErrors((prev) => ({ ...prev, [id]: text }))
  const update = useCallback(
    async (id: string, task?: string) => {
      const seq = (serial.current[id] = (serial.current[id] || 0) + 1)
      try {
        let info = await get<Info>(id, task ? 'tasks/' + encodeURIComponent(task) : 'info')
        if (task && info.task.state !== 'running') info = await get<Info>(id, 'info')
        if (seq !== serial.current[id]) return
        setInfos((prev) => ({ ...prev, [id]: info }))
        fail(id, '')
        if (!info.pending && info.task.state !== 'running' && task) await reload()
      } catch (e) {
        if (seq !== serial.current[id]) return
        if (task && e instanceof APIError && e.status === 404) {
          setTick((t) => t + 1)
          return
        }
        if (!task)
          setInfos((prev) => ({
            ...prev,
            [id]: { status: e instanceof APIError && e.status === 403 ? 'denied' : 'error' } as Info,
          }))
        fail(id, message(e))
      }
    },
    [reload],
  )
  const online = JSON.stringify(nodes.filter((n) => n.online && managed(n)).map((n) => n.id))
  useEffect(() => {
    for (const id of JSON.parse(online)) void update(id)
  }, [online, refreshTick, tick, update])
  const polling = JSON.stringify(
    nodes
      .filter((n) => n.online && (infos[n.id]?.task?.state === 'running' || infos[n.id]?.pending))
      .map((n) => [n.id, infos[n.id].task?.id]),
  )
  useEffect(() => {
    if (polling === '[]') return
    const timer = setInterval(() => {
      for (const [id, task] of JSON.parse(polling)) void update(id, task)
    }, 2000)
    return () => clearInterval(timer)
  }, [polling, update])
  const run = async (n: NodeView, action: string, label: string) => {
    const id = n.id
    if (
      ['stop', 'restart', 'start'].includes(action) &&
      !confirm('确认在「' + n.name + '」' + label + ' Xray？将影响整台主机的代理连接。')
    )
      return
    setBusy(id)
    fail(id, '')
    try {
      if (action === 'sync') {
        await api(route(id) + '/sync')
        await reload()
      } else if (action === 'reach') {
        const test = await api<{ reachable: boolean }>(route(id) + '/reachability')
        setReach((prev) => ({
          ...prev,
          [id]: test.reachable ? 'Hub 可连接公网端口' : 'Hub 无法连接，请检查云安全组、主机防火墙及地址',
        }))
      } else {
        const r = await api<{ active: string; sub: string; enabled: string }>(route(id), {
          action,
          confirm: action !== 'status',
        })
        setLegacy((prev) => ({ ...prev, [id]: [r.active, r.sub, r.enabled].join(' / ') }))
      }
      if (managed(n) && infos[id]?.status !== 'denied') await update(id)
    } catch (e) {
      fail(id, message(e))
    } finally {
      setBusy('')
    }
  }
  const current = nodes.find((n) => n.id === dialog?.id)
  const visible = nodes.filter((n) => !filter || filter === status(n, infos[n.id]))
  const count = (state: string) => nodes.filter((n) => status(n, infos[n.id]) === state).length
  const [checking, setChecking] = useState(false)
  const checkVersions = async () => {
    setChecking(true)
    try {
      await Promise.all(
        nodes
          .filter((n) => n.online && infos[n.id]?.status === 'managed')
          .map(async (n) => {
            try {
              const r = await get<{ version: string }>(n.id, 'release')
              setVersions((prev) => ({ ...prev, [n.id]: r.version }))
              fail(n.id, '')
            } catch (e) {
              fail(n.id, message(e))
            }
          }),
      )
    } finally {
      setChecking(false)
    }
  }
  const updates = nodes.filter(
    (n) => versions[n.id] && infos[n.id]?.version && versions[n.id] !== infos[n.id]?.version,
  ).length
  return (
    <>
      <div className="flex flex-wrap items-center gap-3">
        <span className={muted}>
          已托管 {nodes.filter((n) => infos[n.id]?.status === 'managed').length} · 运行中 {count('运行中')} ·
          可升级 {Object.keys(versions).length ? updates : '待检查'}
        </span>
        {nodes.some((n) => n.online && infos[n.id]?.status === 'managed') && (
          <button className={subtle} onClick={checkVersions} disabled={checking}>
            {checking ? '检查中…' : '检查版本'}
          </button>
        )}
        <select
          aria-label="按 Xray 状态筛选"
          className={button + ' ml-auto bg-transparent dark:bg-zinc-900'}
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
        >
          <option value="">全部状态</option>
          {['运行中', '已停止', '未部署', '执行中', '异常', '配置冲突', '外部安装', '离线', '未授权'].map((k) => (
            <option key={k}>{k}</option>
          ))}
        </select>
        <button
          className={button}
          onClick={() => {
            setTick((t) => t + 1)
            setReach({})
          }}
        >
          <RefreshCw size={14} />
          刷新
        </button>
      </div>
      {filter && !visible.length && <p className={muted}>没有符合该状态的服务器</p>}
      {visible.map((n) => {
        const id = n.id,
          i = infos[id],
          state = status(n, i),
          task = i?.task
        const bound = view.sources.filter((s) => s.nodeId === id)
        const source = bound.find((s) => s.managed)
        const devices = view.devices.filter((d) => source && (!d.sources.length || d.sources.includes(source.id)))
        const locked = !n.online || !!busy || task?.state === 'running' || i?.pending
        const open = (pane: Pane) => setDialog({ id, pane, info: i })
        const supported = n.is_local || n.capabilities?.includes('xray_systemd')
        const canControl =
          n.is_local || !n.capabilities?.includes('verified_tls_v1') || n.capabilities.includes('xray_control')
        const isOwned = i?.status === 'managed'
        return (
          <section key={id} id={'xray-' + id} className={card + ' space-y-3 p-4'}>
            <header className="flex flex-wrap items-center justify-between gap-3">
              <div className="flex min-w-0 items-center gap-3">
                <div className="rounded-xl bg-indigo-500/10 p-2.5 text-indigo-500">
                  <Server size={18} />
                </div>
                <div className="min-w-0">
                  <h3 className="break-all font-semibold">{n.name}</h3>
                  <p className={muted}>
                    {n.is_local ? '本机' : 'Agent'} · {n.os || 'Linux'} · {n.arch || '未知架构'}
                  </p>
                </div>
              </div>
              <span
                className={
                  'rounded-full px-2.5 py-1 text-xs ' +
                  (state === '运行中'
                    ? 'bg-emerald-500/10 text-emerald-600'
                    : state === '异常' || state === '配置冲突'
                      ? 'bg-rose-500/10 text-rose-500'
                      : 'bg-zinc-500/10 text-zinc-500')
                }
              >
                {state}
              </span>
            </header>
            {isOwned && (
              <>
                <div className="grid gap-2 rounded-lg bg-zinc-500/5 p-3 sm:grid-cols-2">
                  <div>
                    <p className="break-all font-mono text-xs">
                      {i.settings.address}:{i.settings.port}
                    </p>
                    <p className={muted}>
                      VLESS · REALITY · Vision · {i.version}{' '}
                      {versions[id] && versions[id] !== i.version ? ' · 可升级' : ''}
                    </p>
                  </div>
                  <div>
                    <p className="text-xs">
                      {i.settings.enabled ? '开机自启' : '手动启动'} · {source?.enabled ? '分发中' : '暂停分发'} ·{' '}
                      {devices.length} 台设备
                    </p>
                    <p className={muted}>
                      {i.active === 'active' && i.since ? '启动于 ' + i.since : '服务状态 ' + i.active}
                    </p>
                  </div>
                </div>
                <div className="flex flex-wrap gap-2">
                  <button className={primary} disabled={locked} onClick={() => open('配置')}>
                    <Settings2 size={14} />
                    管理配置
                  </button>
                  <button className={button} disabled={locked} onClick={() => open('分享')}>
                    <QrCode size={14} />
                    分享
                  </button>
                  {(['凭据', '日志', '版本', '卸载'] as Pane[]).map((p) => (
                    <button
                      key={p}
                      className={p === '卸载' ? danger : button}
                      disabled={locked && p !== '日志'}
                      onClick={() => open(p)}
                    >
                      {p}
                    </button>
                  ))}
                  <button className={subtle} disabled={locked} onClick={() => run(n, 'reach', '')}>
                    检测公网端口
                  </button>
                </div>
                <p className={muted}>
                  {reach[id] || '公网可达性未检测，请确认云安全组已放行 TCP ' + i.settings.port} ·{' '}
                  {source?.name || '等待订阅同步'}
                  {devices.length ? ' · ' + devices.map((d) => d.name).join('、') : ''}
                </p>
              </>
            )}
            {state === '未部署' && (
              <div className="flex flex-wrap items-center justify-between gap-2">
                <p className={muted}>VLESS + TCP + REALITY + Vision</p>
                <button disabled={locked} className={primary} onClick={() => open('部署')}>
                  <Download size={14} />
                  一键部署 Xray
                </button>
              </div>
            )}
            {state === '外部安装' && <p className={muted}>已检测到其他安装，保留现有服务与配置。</p>}
            {state === '配置冲突' && (
              <p className="text-xs text-amber-600">
                托管文件有外部改动，自动写入已停用。请核对服务单元、程序和配置。
              </p>
            )}
            {state === '未授权' && (
              <div className={muted}>
                {n.capabilities?.includes('xray_policy_v1') || n.is_local
                  ? '在配置目录的 policy.yaml 中启用 permissions.xray_manage 并重启 HostLens。'
                  : '请升级 Agent 后在本机授权管理。'}{' '}
                {!n.is_local && (
                  <button className={subtle} onClick={onNodes}>
                    服务器总览
                    <ArrowRight size={13} />
                  </button>
                )}
              </div>
            )}
            {task?.id && (
              <div
                role="status"
                className={
                  'rounded-lg p-3 text-xs ' +
                  (task.state === 'failed'
                    ? 'bg-rose-500/10 text-rose-500'
                    : 'bg-indigo-500/5 text-indigo-600 dark:text-indigo-300')
                }
              >
                <span className="flex items-center gap-2">
                  {task.state === 'running' ? (
                    <LoaderCircle size={14} className="animate-spin" />
                  ) : task.state === 'failed' ? (
                    <CircleAlert size={14} />
                  ) : (
                    <Check size={14} />
                  )}
                  {task.message}
                  {i.pending && task.state !== 'running' && (
                    <>
                      {' '}
                      · 订阅待同步
                      <button className={subtle} onClick={() => run(n, 'sync', '')}>
                        重试
                      </button>
                    </>
                  )}
                </span>
                {!!task.steps?.length && <p className={muted + ' mt-1'}>{task.steps.join(' → ')}</p>}
              </div>
            )}
            {errors[id] && (
              <p role="alert" className="text-xs text-rose-500">
                {errors[id]}
              </p>
            )}
            {state !== '未部署' && state !== '执行中' && (
              <div className="flex flex-wrap items-center gap-1 border-t border-zinc-500/15 pt-3">
                {supported &&
                  Object.entries({ status: '查询状态', start: '启动', restart: '重启', stop: '停止' }).map(
                    ([a, l]) => (
                      <button
                        key={a}
                        className={a === 'stop' ? danger : button}
                        disabled={locked || (a !== 'status' && !canControl)}
                        onClick={() => run(n, a, l)}
                      >
                        {l}
                      </button>
                    ),
                  )}
                {!isOwned && (
                  <>
                    <button className={subtle} onClick={() => onBind(id)}>
                      关联 VLESS
                    </button>
                    <button
                      className={base}
                      disabled={!n.online}
                      onClick={() => onFiles(id, '/usr/local/etc/xray')}
                    >
                      <FolderOpen size={14} />
                      配置目录
                    </button>
                    <button className={base} disabled={!n.online} onClick={() => onTerminal(n)}>
                      <Terminal size={14} />
                      终端
                    </button>
                  </>
                )}
                {legacy[id] && !isOwned && <span className={muted}>{legacy[id]}</span>}
                {!isOwned &&
                  bound.map((s) => (
                    <span className={muted} key={s.id}>
                      {s.name}
                    </span>
                  ))}
              </div>
            )}
          </section>
        )
      })}
      {dialog && current && infos[current.id] && (
        <XrayDialog
          pane={dialog.pane}
          node={current}
          view={view}
          info={dialog.info}
          close={() => setDialog(undefined)}
          version={(v) => setVersions((prev) => ({ ...prev, [current.id]: v }))}
          submitted={(i) => {
            serial.current[current.id] = (serial.current[current.id] || 0) + 1
            setFilter('')
            setInfos((prev) => ({ ...prev, [current.id]: i }))
            setReach((prev) => ({ ...prev, [current.id]: '' }))
            setDialog(undefined)
          }}
        />
      )}
    </>
  )
}

function XrayDialog({
  pane,
  node,
  info,
  view,
  close,
  submitted,
  version,
}: {
  pane: Pane
  node: NodeView
  info: Info
  view: View
  close: () => void
  submitted: (i: Info) => void
  version: (v: string) => void
}) {
  const install = pane === '部署'
  const [form, setForm] = useState<Settings>(
    install
      ? {
          name: node.name,
          address: node.host?.public_ip || '',
          port: 443,
          target: 'www.microsoft.com:443',
          sni: 'www.microsoft.com',
          enabled: true,
          firewall: false,
        }
      : info.settings,
  )
  const [publish, setPublish] = useState(true)
  const [firewall, setFirewall] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [text, setText] = useState('')
  const [installVersion, setInstallVersion] = useState('')
  const [verified, setVerified] = useState('')
  const [rotation, setRotation] = useState('uuid')
  const [confirmed, setConfirmed] = useState(false)
  const source = view.sources.find((s) => s.nodeId === node.id && s.managed)
  const devices = view.devices.filter((d) => !d.sources.length || (source && d.sources.includes(source.id)))
  const path = route(node.id) + '/'
  const run = async (fn: () => Promise<void>) => {
    setError('')
    setBusy(true)
    try {
      await fn()
    } catch (e) {
      setError(message(e))
    } finally {
      setBusy(false)
    }
  }
  const checkSettings = async (settings: Settings) => {
    const r = await api<Info>(path + 'preflight', {
      settings,
      version: installVersion,
    })
    setVerified(r.version || '通过')
  }
  const load = () =>
    run(async () => {
      if (pane === '分享') {
        setText((await api<{ url: string }>(path + 'share')).url)
      }
      if (pane === '日志') {
        setText((await get<Info>(node.id, 'logs')).logs || '暂无日志')
      }
      if (pane === '版本') {
        const v = (await get<{ version: string }>(node.id, 'release')).version
        setText(v)
        version(v)
      }
      if (install || pane === '配置') {
        const r = await get<Info>(node.id, 'suggest')
        setFirewall(r.firewall)
        if (install && r.port) {
          const defaults = { ...form, port: r.port }
          setForm(defaults)
          if (defaults.address) await checkSettings(defaults)
        }
      }
    })
  const started = useRef(false)
  useEffect(() => {
    if (!started.current) {
      started.current = true
      void load()
    }
  }, [])
  const change = (patch: Partial<Settings>) => {
    setVerified('')
    setForm((prev) => ({ ...prev, ...patch }))
  }
  const submit = (action: string) =>
    run(async () => {
      const body = {
        revision: info.revision,
        rotate: rotation,
        settings: form,
        publish,
        version: action === 'upgrade' ? text : install ? verified : '',
      }
      submitted(await api<Info>(path + action, body, action === 'config' ? 'PUT' : 'POST'))
    })
  const preflight = () => run(() => checkSettings(form))
  const fields = {
    name: '节点名称',
    address: '连接地址',
    port: '监听端口',
    target: 'REALITY 目标站点',
    sni: 'SNI 域名',
    enabled: '开机自启',
    firewall: '自动放行主机 TCP 端口',
  }
  const changed = (Object.keys(fields) as (keyof Settings)[]).filter((k) => info.settings[k] !== form[k])
  return (
    <Modal title={node.name + ' · ' + (install ? '一键部署 Xray' : pane)} busy={busy} close={close}>
      <div className="space-y-4">
        {(install || pane === '配置') && (
          <>
            <p className={muted}>
              VLESS · TCP · REALITY · Vision · Chrome 指纹{install ? '。自动生成 UUID、密钥和 Short ID。' : ''}
            </p>
            {install && (
              <label className="block">
                安装版本
                <select
                  className={input}
                  disabled={busy}
                  value={installVersion}
                  onChange={(e) => {
                    setInstallVersion(e.target.value)
                    setVerified('')
                  }}
                >
                  <option value="">官方最新稳定版</option>
                  <option value="v26.3.27">历史版本 · v26.3.27</option>
                </select>
                {installVersion && (
                  <span className="mt-1 block text-xs text-amber-600">历史版本不包含后续修复。</span>
                )}
              </label>
            )}
            <fieldset disabled={busy} className="grid grid-cols-2 gap-3">
              {(['name', 'address', 'port', 'target', 'sni'] as const).map((k) => (
                <label
                  className={['name', 'sni', 'target'].includes(k) ? 'col-span-2 min-w-0' : 'min-w-0'}
                  key={k}
                >
                  {fields[k]}
                  <input
                    className={input}
                    type={k === 'port' ? 'number' : 'text'}
                    min={1}
                    max={65535}
                    required
                    value={form[k]}
                    onChange={(e) => {
                      const v = e.target.value
                      if (k === 'target' && form.sni === form.target.split(':')[0])
                        change({ target: v, sni: v.split(':')[0] })
                      else change({ [k]: k === 'port' ? Number(v) : v })
                    }}
                  />
                </label>
              ))}
              <div className="col-span-2 space-y-2">
                <p className={muted}>
                  连接地址供设备访问。目标站点需支持 TLS 1.3，格式为域名:端口。云安全组需自行放行 TCP {form.port}。
                </p>
                <label className="flex items-center gap-2">
                  <input
                    type="checkbox"
                    checked={form.enabled}
                    onChange={(e) => change({ enabled: e.target.checked })}
                  />
                  开机自动启动
                </label>
                <label className="flex items-center gap-2">
                  <input
                    type="checkbox"
                    disabled={!info.canFirewall || (!firewall && !form.firewall)}
                    checked={form.firewall}
                    onChange={(e) => change({ firewall: e.target.checked })}
                  />
                  {fields.firewall} {firewall}
                </label>
                {!firewall && (
                  <p className={muted}>
                    {info.canFirewall
                      ? '未识别唯一活动的 UFW 或 firewalld，请手动放行。'
                      : '需要在本机授权 xray_firewall。'}
                  </p>
                )}
                {install && (
                  <label className="flex items-center gap-2">
                    <input type="checkbox" checked={publish} onChange={(e) => setPublish(e.target.checked)} />
                    部署成功后立即分发到订阅
                  </label>
                )}
              </div>
            </fieldset>
            {verified && (
              <p className="rounded-lg bg-emerald-500/10 p-3 text-xs text-emerald-600">
                检查通过 · {verified} · TCP {form.port}
                {!install && ' · ' + (changed.map((k) => fields[k]).join('、') || '重新检测并应用目标地址')}
              </p>
            )}
          </>
        )}
        {pane === '分享' && text && <SubscriptionLink url={text} />}
        {pane === '日志' && (
          <>
            <p className={muted}>最近 200 条脱敏服务日志</p>
            <pre className="max-h-96 overflow-auto rounded-lg bg-zinc-950 p-3 text-xs whitespace-pre-wrap text-zinc-200">
              {text}
            </pre>
          </>
        )}
        {pane === '凭据' && (
          <>
            <p>所有设备共享本节点凭据，重置后旧配置失效，请刷新设备订阅。设备订阅地址保持不变。</p>
            <select
              aria-label="重置项目"
              className={input}
              value={rotation}
              onChange={(e) => setRotation(e.target.value)}
            >
              <option value="uuid">UUID</option>
              <option value="reality">REALITY 密钥对</option>
              <option value="shortId">Short ID</option>
              <option value="all">全部节点凭据</option>
            </select>
          </>
        )}
        {pane === '版本' && (
          <>
            <p>
              当前版本 {info.version} · 可用备份 {info.backups} 份
            </p>
            {text && (
              <p>
                官方稳定版{' '}
                <a
                  className="text-indigo-500 underline"
                  target="_blank"
                  rel="noreferrer"
                  href={'https://github.com/XTLS/Xray-core/releases/tag/' + encodeURIComponent(text)}
                >
                  {text} ↗
                </a>{' '}
                {text === info.version ? '已是最新版本' : ''}
              </p>
            )}
            <p className={muted}>使用 Mihomo 的设备请先刷新 HostLens 订阅，升级后再验证连接。</p>
            <p className={muted}>升级失败自动恢复。回滚会恢复上一份配置及对应程序，保留当前凭据。</p>
          </>
        )}
        {pane === '卸载' && (
          <p>
            停止并删除托管程序、配置、凭据、备份及 HostLens 新增的防火墙规则。订阅来源将暂停分发，保留设备选择。
          </p>
        )}
        {pane !== '日志' && pane !== '分享' && (
          <div className={muted + ' rounded-lg bg-zinc-500/5 p-3'}>
            {install && !publish ? (
              '将创建暂停分发的来源'
            ) : (
              <>
                {!install && !source?.enabled ? '来源暂停分发 · ' : ''}
                {install ? '将分发至' : '已关联'} {devices.length} 台设备 {devices.map((d) => d.name).join('、')}
              </>
            )}
          </div>
        )}
        {(pane === '卸载' || pane === '凭据') && (
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={confirmed} onChange={(e) => setConfirmed(e.target.checked)} />
            我确认对「{node.name}」执行{pane === '卸载' ? '卸载' : '凭据重置'}
          </label>
        )}
        {error && (
          <p className="break-all text-xs text-rose-500" role="alert">
            {error}
          </p>
        )}
        <div className="flex flex-wrap items-center justify-end gap-2">
          {busy && <LoaderCircle className="animate-spin text-indigo-500" size={16} />}
          <button disabled={busy} className={button} onClick={close}>
            关闭
          </button>
          {(install || pane === '配置') &&
            (verified ? (
              <button className={primary} disabled={busy} onClick={() => submit(install ? 'install' : 'config')}>
                {install ? '确认部署' : '确认应用'}
              </button>
            ) : (
              <button className={primary} disabled={busy} onClick={preflight}>
                检查环境与配置
              </button>
            ))}
          {(pane === '日志' || pane === '版本' || (pane === '分享' && !!error)) && (
            <button className={button} disabled={busy} onClick={load}>
              {pane === '版本' ? '检查更新' : '刷新'}
            </button>
          )}
          {pane === '版本' && (
            <>
              <button
                className={danger}
                disabled={busy || !info.backups}
                onClick={() => confirm('恢复上一份配置和对应程序？服务可能短暂中断。') && submit('rollback')}
              >
                回滚
              </button>
              <button
                className={primary}
                disabled={busy || !text || text === info.version}
                onClick={() => confirm('升级至 ' + text + '？服务将短暂中断。') && submit('upgrade')}
              >
                升级
              </button>
            </>
          )}
          {(pane === '卸载' || pane === '凭据') && (
            <button
              className={danger}
              disabled={busy || !confirmed}
              onClick={() => submit(pane === '卸载' ? 'uninstall' : 'rotate')}
            >
              {pane === '卸载' ? '确认卸载' : '确认重置'}
            </button>
          )}
        </div>
      </div>
    </Modal>
  )
}
