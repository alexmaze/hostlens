import { useEffect, useRef, useState } from 'react'
import { Check, Copy, Loader2, Plus, RefreshCw, Trash2 } from 'lucide-react'
import { api, APIError } from '../api'
import type { NodePolicy, NodePolicyView, NodeView } from '../types'

interface Permission {
  key: string
  label: string
  description: string
  risk?: boolean
}
const groups: { name: string; items: Permission[] }[] = [
  {
    name: '监控与日志',
    items: [
      { key: 'monitoring', label: '主机监控', description: '上报主机指标、服务、定时任务和快照' },
      { key: 'container_logs', label: '容器日志', description: '查看容器输出和实时日志' },
    ],
  },
  {
    name: '文件管理',
    items: [
      { key: 'file_read', label: '文件读取', description: '浏览、读取和下载授权目录中的文件' },
      { key: 'file_write', label: '文件写入', description: '上传、修改、删除文件和更改权限', risk: true },
    ],
  },
  {
    name: '终端访问',
    items: [
      { key: 'host_terminal', label: '宿主机终端', description: '以 Agent 的系统身份执行命令', risk: true },
      {
        key: 'docker_terminal',
        label: '容器终端',
        description: '在容器中执行命令，特权容器可能影响宿主机',
        risk: true,
      },
    ],
  },
  {
    name: '配置与升级',
    items: [
      { key: 'config_read', label: '配置读取', description: '查看服务配置及脱敏后的 Agent 配置' },
      { key: 'config_write', label: '配置写入', description: '调整 Agent 心跳和快照采集间隔', risk: true },
      {
        key: 'self_upgrade',
        label: '程序升级',
        description: '接收并安装经签名验证的 Agent 版本',
        risk: true,
      },
    ],
  },
  {
    name: 'Xray 管理',
    items: [
      { key: 'xray_control', label: '服务控制', description: '启动、停止和重启 Xray', risk: true },
      {
        key: 'xray_manage',
        label: '托管服务',
        description: '部署、配置、分享凭据、升级和卸载 Xray',
        risk: true,
      },
      { key: 'xray_firewall', label: '防火墙管理', description: '允许托管服务修改端口放行规则', risk: true },
    ],
  },
  {
    name: '订阅转发',
    items: [{ key: 'subscription_relay', label: '订阅转发', description: '通过此节点拉取远程订阅' }],
  },
]
const hubGroups = groups
  .map((g) => ({ ...g, items: g.items.filter((i) => ['xray_manage', 'xray_firewall'].includes(i.key)) }))
  .filter((g) => g.items.length)
const button =
  'inline-flex items-center justify-center gap-1.5 rounded-lg border border-zinc-200 dark:border-zinc-700 px-3 py-2 hover:bg-zinc-100 dark:hover:bg-zinc-800 disabled:opacity-50 cursor-pointer disabled:cursor-default'
const primary =
  'inline-flex items-center justify-center gap-1.5 rounded-lg bg-indigo-600 px-4 py-2 text-white hover:bg-indigo-700 disabled:opacity-50 cursor-pointer disabled:cursor-default'
const warning =
  'rounded-lg bg-amber-50 text-amber-800 dark:bg-amber-500/10 dark:text-amber-300 p-3 leading-relaxed'
const errorStyle =
  'rounded-lg bg-rose-50 text-rose-700 dark:bg-rose-500/10 dark:text-rose-300 p-3 break-words'
const stateText = (enabled: boolean) => (enabled ? '开启' : '关闭')
const sameRoots = (a: string[] | null, b: string[] | null) =>
  JSON.stringify(a ?? []) === JSON.stringify(b ?? [])

function validateRoots({ permissions: p, allowed_roots }: NodePolicy) {
  const roots = allowed_roots ?? []
  if ((p.file_read || p.file_write) && !roots.length) return '启用文件操作需要至少一个授权目录。'
  if (
    roots.some((r) => !r.startsWith('/') || /^\/+$/u.test(r) || r.trim() !== r || r.split('/').includes('..'))
  )
    return '请输入绝对目录，请勿使用根目录、上级路径或首尾空格。'
  if (new Set(roots).size !== roots.length) return '请删除重复的授权目录。'
  return ''
}

interface Props {
  node: NodeView
  onDirty: (dirty: boolean) => void
  onBusy: (busy: boolean) => void
  onSaved: (message: string) => void
}

export function NodePolicyPanel({ node, onDirty, onBusy, onSaved }: Props) {
  const local = node.is_local
  const visible = local ? hubGroups : groups
  const items = visible.flatMap((g) => g.items)
  const [view, setView] = useState<NodePolicyView>()
  const [draft, setDraft] = useState<NodePolicy>()
  const [reload, setReload] = useState(0)
  const [error, setError] = useState('')
  const [progress, setProgress] = useState('')
  const [confirming, setConfirming] = useState(false)
  const [copied, setCopied] = useState(false)
  const [checkRequired, setCheckRequired] = useState(false)
  const stopped = useRef(false)
  const changed = items.filter(
    (i) => draft && view && draft.permissions[i.key] !== view.policy.permissions[i.key],
  )
  const rootsChanged = !!draft && !!view && !sameRoots(draft.allowed_roots, view.policy.allowed_roots)
  const dirty = changed.length > 0 || rootsChanged
  const unavailable = local
    ? ''
    : !node.online
      ? '节点离线，重连后请刷新。'
      : !node.capabilities?.includes('verified_tls_v1') || !node.capabilities.includes('policy_v1')
        ? '当前 Agent 不支持权限策略管理，请升级并完成安全迁移。'
        : ''

  useEffect(() => {
    onDirty(dirty)
  }, [dirty, onDirty])
  useEffect(() => {
    stopped.current = false
    const controller = new AbortController()
    setError('')
    setCheckRequired(false)
    setCopied(false)
    setView(undefined)
    setDraft(undefined)
    api
      .getNodePolicy(node.id, controller.signal)
      .then((res) => {
        if (!controller.signal.aborted) {
          setView(res)
          setDraft(res.policy)
        }
      })
      .catch((e) => {
        if (!controller.signal.aborted) setError(e.message)
      })
    return () => {
      stopped.current = true
      controller.abort()
    }
  }, [node.id, reload])

  const refresh = (
    <button
      type="button"
      className={button + ' shrink-0'}
      disabled={!!progress}
      onClick={() => {
        if (!dirty || window.confirm('刷新会放弃未保存的修改，继续吗？')) {
          setConfirming(false)
          setReload((v) => v + 1)
        }
      }}
    >
      <RefreshCw size={13} />
      刷新
    </button>
  )
  if (!view || !draft)
    return (
      <div className="flex gap-3 justify-between items-center text-xs py-5">
        <span role="status">{unavailable || error || '读取权限策略中…'}</span>
        {refresh}
      </div>
    )

  const p = draft.permissions
  const roots = draft.allowed_roots ?? []
  const active = view.active
  const validation = local ? '' : validateRoots(draft)
  const editable = view.editable && !unavailable && !checkRequired
  const pending = view.revision !== view.active_revision
  const pendingChanges = items.filter((i) => active.permissions[i.key] !== view.policy.permissions[i.key])
  const pendingRoots = !local && !sameRoots(active.allowed_roots, view.policy.allowed_roots)
  const yaml =
    [
      'permissions:',
      ...items.map((i) => '  ' + i.key + ': ' + p[i.key]),
      ...(local
        ? []
        : roots.length
          ? ['allowed_roots:', ...roots.map((r) => '  - ' + JSON.stringify(r))]
          : ['allowed_roots: []']),
    ].join('\n') + '\n'

  function change(next: NodePolicy) {
    setDraft(next)
    setError('')
    setCopied(false)
  }
  const save = async () => {
    onBusy(true)
    setProgress('正在验证并保存…')
    setError('')
    try {
      const result = await api.updateNodePolicy(node.id, {
        revision: view.revision,
        permissions: Object.fromEntries(changed.map((i) => [i.key, p[i.key]])),
        ...(rootsChanged ? { allowed_roots: roots } : {}),
      })
      setProgress('已保存，正在等待服务重启并核对运行策略…')
      setCheckRequired(true)
      const deadline = Date.now() + 40000
      while (!stopped.current && Date.now() < deadline) {
        await new Promise((resolve) => setTimeout(resolve, 1200))
        if (stopped.current) return
        try {
          const current = await api.getNodePolicy(node.id, AbortSignal.timeout(4000))
          if (current.revision === result.revision && current.active_revision === result.revision) {
            if (!stopped.current) onSaved('节点「' + node.name + '」权限策略已保存并生效')
            return
          }
        } catch {
          /* The service is restarting. */
        }
      }
      setError(
        '已保存，尚未确认生效。请刷新核对或在目标机检查 systemctl status ' +
          (local ? 'hostlens' : 'hostlens-agent') +
          '，必要时用 policy.yaml.bak 恢复并重启。',
      )
    } catch (e) {
      const uncertain = e instanceof TypeError || (e instanceof APIError && e.status >= 500)
      if (uncertain || (e instanceof APIError && [403, 409].includes(e.status))) setCheckRequired(true)
      setError(uncertain ? '未能确认保存结果，请刷新后核对。' + String(e) : (e as Error).message)
    } finally {
      onBusy(false)
      setProgress('')
      setConfirming(false)
    }
  }

  if (confirming)
    return (
      <div className="space-y-4 text-xs">
        <h4 className="font-semibold text-sm">确认修改「{node.name}」的权限策略</h4>
        <div className="space-y-2 rounded-lg border border-zinc-200 dark:border-zinc-800 p-3">
          {changed.map((i) => (
            <div key={i.key} className="flex justify-between gap-2">
              <span>{i.label}</span>
              <strong className={i.risk && p[i.key] ? 'text-rose-600 dark:text-rose-400' : ''}>
                {stateText(!p[i.key])} → {stateText(p[i.key])}
                {i.risk && p[i.key] ? ' · 高风险' : ''}
              </strong>
            </div>
          ))}
          {rootsChanged && (
            <div className="break-all space-y-1">
              <div>原授权目录　{view.policy.allowed_roots?.join('、') || '无'}</div>
              <div className="text-amber-700 dark:text-amber-300">新授权目录　{roots.join('、') || '无'}</div>
            </div>
          )}
        </div>
        <div className={warning}>
          {local
            ? '重启 Hub 将中断当前操作，所有 Agent 会短暂重连。'
            : '重启 Agent 将中断该节点正在进行的终端会话和文件传输。'}{' '}
          保存前会备份原文件为 policy.yaml.bak，并要求一次性动态码验证。
        </div>
        {pending && (
          <div className={warning}>
            <p>磁盘已有尚未加载的改动。请同时核对以下运行值与重启后的最终值。</p>
            {pendingChanges.map(({ key, label, risk }) => (
              <div key={key} className="mt-1">
                {label}　{stateText(active.permissions[key])} → {stateText(p[key])}
                {risk && !active.permissions[key] && p[key] && <strong> · 高风险</strong>}
              </div>
            ))}
            {pendingRoots && (
              <p className="break-all mt-1">
                授权目录　{active.allowed_roots?.join('、') || '无'} → {roots.join('、') || '无'}
              </p>
            )}
            {!pendingChanges.length && !pendingRoots && <p>适用的策略字段没有待生效的变化。</p>}
          </div>
        )}
        {progress ? (
          <div role="status" className="flex items-center gap-2">
            <Loader2 size={15} className="animate-spin" />
            {progress}
          </div>
        ) : (
          <div className="flex justify-end gap-2">
            <button className={button} onClick={() => setConfirming(false)}>
              返回编辑
            </button>
            <button className={primary} disabled={!editable} onClick={save}>
              确认保存并重启
            </button>
          </div>
        )}
        {!progress && unavailable && <p role="alert">{unavailable}</p>}
      </div>
    )

  return (
    <div className="space-y-3 text-xs">
      <div className="flex items-center justify-between gap-2">
        <div className="space-y-1.5 min-w-0">
          <div className="font-mono text-zinc-500 dark:text-zinc-400 break-all">{view.path}</div>
          <div className="flex gap-2 flex-wrap font-medium">
            <span
              className={
                pending ? 'text-amber-600 dark:text-amber-400' : 'text-emerald-600 dark:text-emerald-400'
              }
            >
              {pending ? '磁盘与运行版本不同' : view.exists ? '已生效' : '使用默认策略'}
            </span>
            <span>{editable ? '可编辑' : '只读'}</span>
          </div>
        </div>
        {refresh}
      </div>
      {unavailable && <div className={warning}>{unavailable} 以下为上次读取结果。</div>}
      {!view.editable && (
        <div className={warning}>
          {!view.exists && '尚未创建策略文件。'}如需网页编辑，请在目标机的 policy.yaml 顶层加入{' '}
          <code className="font-semibold">allow_web_edit: true</code>，设为 0600 并重启{' '}
          {local ? 'Hub' : 'Agent'}。
          {!local && '仅向可信 Hub 授权，授权后管理员可开启宿主机终端等高风险权限。'}
        </div>
      )}
      {local && (
        <p className="text-zinc-500 dark:text-zinc-400">本机 Hub 仅使用以下两项策略。其他字段会保留。</p>
      )}
      {pending && <div className={warning}>表单显示磁盘设置，差异项标有运行值。重启后才会加载新版本。</div>}
      {visible.map((group) => (
        <section
          key={group.name}
          className="rounded-xl border border-zinc-200 dark:border-zinc-800 overflow-hidden"
        >
          <h4 className="bg-zinc-50 dark:bg-zinc-900 py-2 px-3 font-semibold">{group.name}</h4>
          <div className="divide-y divide-zinc-100 dark:divide-zinc-800">
            {group.items.map(({ key, label, description, risk }) => {
              const hint =
                key.endsWith('_terminal') && !view.terminal_enabled
                  ? '主配置已禁用终端'
                  : key === 'xray_firewall' && !p.xray_manage
                    ? '需要先授权托管服务'
                    : key === 'file_write' && !p.file_read
                      ? '网页文件管理还需要读取权限'
                      : key === 'config_write' && !p.config_read
                        ? '网页配置编辑还需要读取权限'
                        : ''
              return (
                <div key={key} className="flex gap-3 justify-between items-center p-3">
                  <div className="min-w-0">
                    <div className="flex gap-1.5 items-center flex-wrap">
                      <span className="font-medium">{label}</span>
                      <code className="text-[11px] text-zinc-500 dark:text-zinc-400">{key}</code>
                      {risk && (
                        <span className="text-[10px] rounded bg-rose-50 dark:bg-rose-500/10 text-rose-600 dark:text-rose-400 px-1">
                          高风险
                        </span>
                      )}
                      {active.permissions[key] !== view.policy.permissions[key] && (
                        <span className="text-amber-600">运行中{stateText(active.permissions[key])}</span>
                      )}
                    </div>
                    <div className="mt-1 text-zinc-500 dark:text-zinc-400">{description}</div>
                    {p[key] && hint && <div className="text-amber-600 dark:text-amber-400 mt-1">{hint}</div>}
                  </div>
                  <button
                    type="button"
                    role="switch"
                    aria-label={label}
                    aria-checked={p[key]}
                    disabled={!editable}
                    onClick={() => change({ ...draft, permissions: { ...p, [key]: !p[key] } })}
                    className={`shrink-0 rounded-full w-9 p-0.5 transition-colors cursor-pointer disabled:cursor-default disabled:opacity-65 ${p[key] ? 'bg-indigo-600' : 'bg-zinc-300 dark:bg-zinc-700'}`}
                  >
                    <span
                      className={`block size-4 rounded-full shadow-sm bg-white transition-transform ${p[key] ? 'translate-x-4' : ''}`}
                    />
                  </button>
                </div>
              )
            })}
            {group.items.some((i) => i.key === 'file_read') && (
              <div className="p-3 space-y-2">
                <div className="flex items-center justify-between">
                  <span className="font-medium">
                    授权目录 <code className="text-zinc-500 text-[11px]">allowed_roots</code>
                  </span>
                  {editable && (
                    <button
                      className="inline-flex gap-1 items-center text-indigo-600 dark:text-indigo-400"
                      onClick={() => change({ ...draft, allowed_roots: [...roots, ''] })}
                    >
                      <Plus size={14} />
                      添加目录
                    </button>
                  )}
                </div>
                {!roots.length && <p className="text-zinc-500">未指定授权目录</p>}
                {roots.map((root, index) => (
                  <div key={index} className="flex gap-2">
                    <input
                      aria-label={'授权目录 ' + (index + 1)}
                      className="min-w-0 flex-1 rounded-lg border border-zinc-200 dark:border-zinc-700 bg-transparent p-2 font-mono"
                      readOnly={!editable}
                      value={root}
                      placeholder="/srv/apps"
                      onChange={(e) =>
                        change({
                          ...draft,
                          allowed_roots: roots.map((v, i) => (i === index ? e.target.value : v)),
                        })
                      }
                    />
                    {editable && (
                      <button
                        className="p-2 text-zinc-500 hover:text-rose-500"
                        aria-label={'移除目录 ' + (index + 1)}
                        onClick={() =>
                          change({ ...draft, allowed_roots: roots.filter((_, i) => i !== index) })
                        }
                      >
                        <Trash2 size={14} />
                      </button>
                    )}
                  </div>
                ))}
                {pendingRoots && (
                  <div className="text-amber-600 break-all">
                    运行中目录　{active.allowed_roots?.join('、') || '无'}
                  </div>
                )}
              </div>
            )}
          </div>
        </section>
      ))}
      <details className="rounded-lg bg-zinc-100 dark:bg-zinc-900 p-3">
        <summary className="cursor-pointer font-medium">YAML 预览 · 仅显示适用的策略字段</summary>
        <button
          className={button + ' mt-2'}
          onClick={async () => {
            try {
              await navigator.clipboard.writeText(yaml)
              setCopied(true)
            } catch {
              setError('复制失败，请手动选择预览内容复制。')
            }
          }}
        >
          {copied ? <Check size={13} /> : <Copy size={13} />}
          {copied ? '已复制' : '复制'}
        </button>
        <pre className="mt-2 overflow-x-auto leading-relaxed">{yaml}</pre>
      </details>
      <div className="sticky -bottom-4 sm:-bottom-5 py-3 bg-white dark:bg-zinc-950 space-y-2 border-t border-zinc-200 dark:border-zinc-800">
        {validation && (
          <p role="alert" className={warning}>
            {validation}
          </p>
        )}
        {error && (
          <p role="alert" className={errorStyle}>
            {error}
          </p>
        )}
        {(editable || dirty) && (
          <div className="flex justify-end gap-2">
            <button className={button} disabled={!dirty} onClick={() => change(view.policy)}>
              放弃修改
            </button>
            <button
              className={primary}
              disabled={!editable || !dirty || !!validation}
              onClick={() => setConfirming(true)}
            >
              保存并重启生效
            </button>
          </div>
        )}
      </div>
    </div>
  )
}
