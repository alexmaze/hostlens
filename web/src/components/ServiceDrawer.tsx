import { Dialog } from './Dialog'
import { useDraft, type DraftRef } from './DraftGuard'
import { actionUnavailable } from '../nodeActions'
import type { NodeView } from '../types'
import { useEffect, useMemo, useRef, useState } from 'react'
import {
  Check,
  Copy,
  Cpu,
  ExternalLink,
  FileCode2,
  FolderGit2,
  FolderOpen,
  GitBranch,
  Globe,
  MemoryStick,
  Pause,
  Play,
  Plus,
  Save,
  Server,
  Terminal,
  Trash2,
  X,
} from 'lucide-react'
import { api, domainURL, formatBytes, formatCPU, formatMemTooltip } from '../api'
import type {
  ConfigFileContent,
  MetaLink,
  ProjectMeta,
  ProjectSummary,
  TerminalOpenRequest,
} from '../types'
import { StatusDot } from './OverviewPage'

export type DrawerTab = 'overview' | 'configs' | 'env' | 'logs'

interface ServiceDrawerProps {
  project: ProjectSummary
  node?: NodeView
  draft: DraftRef
  guard: (leave: () => void) => void
  hostMemTotal?: number
  initialTab?: DrawerTab
  initialContainerId?: string
  onClose: () => void
  onMetaSaved: (nodeId: string, projectId: string, meta: ProjectMeta) => void
  onOpenFiles?: (nodeId: string, path: string) => void
  onOpenTerminal?: (req: TerminalOpenRequest) => void
}

interface LogEntry {
  stream: string
  line: string
}

export function ServiceDrawer({
  project, node, draft, guard,
  hostMemTotal,
  initialTab = 'overview',
  initialContainerId,
  onClose,
  onMetaSaved,
  onOpenFiles,
  onOpenTerminal,
}: ServiceDrawerProps) {
  const [tab, setTab] = useState<DrawerTab>(initialTab)
  const [selectedContainerId, setSelectedContainerId] = useState<string>('')

  // Meta editor state
  const [note, setNote] = useState('')
  const [tagsText, setTagsText] = useState('')
  const [links, setLinks] = useState<MetaLink[]>([])
  const [savingMeta, setSavingMeta] = useState(false)
  const [saveError, setSaveError] = useState('')
  const [original, setOriginal] = useState(() => JSON.stringify([
    project.meta?.note || '', (project.meta?.tags || []).join(', '), project.meta?.links || [],
  ]))
  const logReason = actionUnavailable(node, 'logs')
  const [savedNotice, setSavedNotice] = useState(false)

  // Config viewer state
  const [selectedConfigPath, setSelectedConfigPath] = useState<string>('')
  const [configContent, setConfigContent] = useState<ConfigFileContent | null>(null)
  const [configLoading, setConfigLoading] = useState(false)
  const [configError, setConfigError] = useState('')
  const [copied, setCopied] = useState(false)

  // Env search
  const [envQuery, setEnvQuery] = useState('')

  // Logs SSE state
  const [logs, setLogs] = useState<LogEntry[]>([])
  const [logTail, setLogTail] = useState('200')
  const [logPaused, setLogPaused] = useState(false)
  const [logFilter, setLogFilter] = useState('')
  const [logStatus, setLogStatus] = useState<'idle' | 'connecting' | 'streaming' | 'error'>('idle')
  const logEndRef = useRef<HTMLDivElement>(null)
  const pausedRef = useRef(false)
  pausedRef.current = logPaused

  // Reset state when project changes
  useEffect(() => {
    if (!project) return
    setTab(initialTab)
    const cid =
      initialContainerId && project.containers.some((c) => c.id === initialContainerId)
        ? initialContainerId
        : project.containers[0]?.id || ''
    setSelectedContainerId(cid)

    setNote(project.meta?.note || '')
    setTagsText((project.meta?.tags || []).join(', '))
    setLinks(project.meta?.links || [])
    setSavedNotice(false)

    setSelectedConfigPath(project.config_files[0]?.path || (project.domains[0] ? '__caddy__' : ''))
    setConfigContent(null)
    setConfigError('')
    setEnvQuery('')
    setLogs([])
    setLogFilter('')
    setLogPaused(false)
  }, [project?.node_id, project?.id, initialTab, initialContainerId])

  useEffect(() => {
    if (!project || !node?.online || tab !== 'configs' || !selectedConfigPath || selectedConfigPath === '__caddy__') {
      return
    }
    const targetNodeId = project.node_id || 'local'
    let current = true
    setConfigLoading(true)
    setConfigContent(null)
    setConfigError('')
    api
      .getNodeConfigFile(targetNodeId, selectedConfigPath)
      .then(res => { if (current) setConfigContent(res) })
      .catch(err => { if (current) setConfigError(String(err)) })
      .finally(() => { if (current) setConfigLoading(false) })
    return () => { current = false }
  }, [project?.node_id, project?.id, tab, selectedConfigPath, node?.online])

  // Stream container logs via SSE
  useEffect(() => {
    if (!project || logReason || tab !== 'logs' || !selectedContainerId) {
      setLogStatus('idle')
      return
    }
    const targetNodeId = project.node_id || 'local'
    setLogs([])
    setLogStatus('connecting')

    const url = api.nodeContainerLogsURL(targetNodeId, selectedContainerId, logTail)
    const es = new EventSource(url)

    es.onopen = () => setLogStatus('streaming')
    es.onmessage = (ev) => {
      setLogStatus('streaming')
      if (pausedRef.current) return
      try {
        const parsed = JSON.parse(ev.data) as LogEntry
        setLogs((prev) => {
          const next = [...prev, parsed]
          return next.length > 2000 ? next.slice(next.length - 2000) : next
        })
      } catch {
        // ignore malformed frame
      }
    }
    es.onerror = () => {
      setLogStatus('error')
    }

    return () => {
      es.close()
    }
  }, [project?.node_id, project?.id, tab, selectedContainerId, logTail, logReason])

  useEffect(() => {
    if (tab === 'logs' && !logPaused) {
      logEndRef.current?.scrollIntoView({ behavior: 'auto' })
    }
  }, [logs, tab, logPaused])

  const selectedContainer = useMemo(
    () => project?.containers.find((c) => c.id === selectedContainerId) || project?.containers[0],
    [project, selectedContainerId]
  )

  const filteredEnv = useMemo(() => {
    const list = selectedContainer?.env || []
    const q = envQuery.trim().toLowerCase()
    if (!q) return list
    return list.filter((e) => e.toLowerCase().includes(q))
  }, [selectedContainer, envQuery])

  const filteredLogs = useMemo(() => {
    const q = logFilter.trim().toLowerCase()
    if (!q) return logs
    return logs.filter((l) => l.line.toLowerCase().includes(q))
  }, [logs, logFilter])

  const handleSaveMeta = async () => {
    setSaveError('')
    setSavingMeta(true)
    setSavedNotice(false)
    try {
      const tags = tagsText
        .split(/[,，]/)
        .map((s) => s.trim())
        .filter(Boolean)
      if (links.some(link => !!link.label.trim() !== !!link.url.trim())) {
        throw new Error('请同时填写链接名称与地址，或删除未完成的链接')
      }
      const cleanLinks = links.filter((l) => l.label.trim() && l.url.trim())
      const targetNodeId = project.node_id || 'local'
      const saved = await api.updateNodeMeta(targetNodeId, project.id, {
        note,
        tags,
        links: cleanLinks,
      })
      setOriginal(JSON.stringify([note, tagsText, links]))
      onMetaSaved(targetNodeId, project.id, saved)
      setSavedNotice(true)
      setTimeout(() => setSavedNotice(false), 2000)
    } finally {
      setSavingMeta(false)
    }
  }

  const dirty = JSON.stringify([note, tagsText, links]) !== original
  useDraft(draft, dirty || savingMeta ? {
    label: `「${project.name}」有未保存的备注、标签或链接`, save: handleSaveMeta, busy: savingMeta,
  } : null)
  const requestClose = () => guard(onClose)
  const copyText = (text: string) => {
    navigator.clipboard.writeText(text)
    setCopied(true)
    setTimeout(() => setCopied(false), 1500)
  }

  const caddyCombinedRaw = project.domains
    .map((d) => `# ${d.source_file}:${d.line_start}-${d.line_end}\n${d.raw_block}`)
    .join('\n\n')

  return (
    <Dialog aria-label="服务详情" onDismiss={() => requestClose()} className="fixed inset-0 z-50 flex justify-end">
      {/* Backdrop */}
      <div
        className="fixed inset-0 bg-black/40 backdrop-blur-[1px]"
        onClick={requestClose}
      />

      {/* Drawer panel */}
      <div className="relative w-full max-w-3xl bg-white dark:bg-zinc-950 sm:border-l border-zinc-200 dark:border-zinc-800 shadow-2xl flex flex-col h-full pt-[env(safe-area-inset-top)] pb-[env(safe-area-inset-bottom)]">
        {/* Header */}
        <div className="px-3.5 sm:px-5 py-3 sm:py-4 border-b border-zinc-200 dark:border-zinc-800 flex items-center justify-between gap-2 sm:gap-3 shrink-0">
          <div className="min-w-0">
            <div className="flex items-center gap-2">
              {node?.online ? <StatusDot status={project.status} /> : <span className="shrink-0 text-xs text-amber-600">离线缓存</span>}
              <h2 className="font-semibold text-base truncate">{project.name}</h2>
              {project.node_name && (
                <span className="inline-flex items-center gap-1 text-[11px] px-1.5 py-0.5 rounded bg-indigo-50 dark:bg-indigo-500/15 text-indigo-700 dark:text-indigo-300 font-medium shrink-0">
                  <Server className="w-3 h-3" />
                  {project.node_name}
                </span>
              )}
              <span className="text-[11px] font-mono px-1.5 py-0.5 rounded bg-zinc-100 dark:bg-zinc-800 text-zinc-500">
                {project.kind}
              </span>
            </div>
            {project.work_dir && (
              <div className="flex items-center gap-2 mt-0.5 min-w-0">
                <div className="text-xs font-mono text-zinc-500 truncate">
                  {project.work_dir}
                </div>
                {onOpenFiles && (
                  <button
                    disabled={!node?.online || !node.supports_file_manager}
                    onClick={() => guard(() => {
                      onOpenFiles(project.node_id || 'local', project.work_dir!)
                      onClose()
                    })}
                    title="在文件管理中打开此目录"
                    className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded text-[11px] bg-indigo-500/10 hover:bg-indigo-500/20 text-indigo-600 dark:text-indigo-400 shrink-0 cursor-pointer"
                  >
                    <FolderOpen className="w-3 h-3" />
                    浏览目录
                  </button>
                )}
                {onOpenTerminal && (
                  <button
                    disabled={!!actionUnavailable(node, 'host')}
                    onClick={() => guard(() => {
                      onOpenTerminal({
                        nodeId: project.node_id || 'local',
                        nodeName: project.node_name,
                        kind: 'host',
                        cwd: project.work_dir!,
                      })
                      onClose()
                    })}
                    title={actionUnavailable(node, 'host') || '在此目录打开宿主机终端'}
                    className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded text-[11px] bg-emerald-500/10 hover:bg-emerald-500/20 text-emerald-600 dark:text-emerald-400 shrink-0 cursor-pointer"
                  >
                    <Terminal className="w-3 h-3" />
                    终端
                  </button>
                )}
              </div>
            )}
          </div>
          <button
            onClick={requestClose}
            className="p-1.5 rounded-lg hover:bg-zinc-100 dark:hover:bg-zinc-900 text-zinc-500 cursor-pointer"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        {/* Tabs */}
        <div className="px-3.5 sm:px-5 border-b border-zinc-200 dark:border-zinc-800 flex items-center gap-4 sm:gap-5 text-xs shrink-0 overflow-x-auto no-scrollbar">
          {(
            [
              { id: 'overview', label: '概览与备注' },
              {
                id: 'configs',
                label: `配置文件 (${project.config_files.length + (project.domains.length > 0 ? 1 : 0)})`,
              },
              {
                id: 'env',
                label: '环境变量',
                hidden: project.containers.length === 0,
              },
              {
                id: 'logs',
                label: '实时日志',
                hidden: project.containers.length === 0 || !!logReason,
              },
            ] as const
          )
            .filter((t) => !('hidden' in t && t.hidden))
            .map((t) => (
              <button
                key={t.id}
                onClick={() => setTab(t.id)}
                className={`py-2.5 border-b-2 transition-colors cursor-pointer whitespace-nowrap shrink-0 ${
                  tab === t.id
                    ? 'border-indigo-600 text-indigo-600 dark:border-indigo-400 dark:text-indigo-400 font-medium'
                    : 'border-transparent text-zinc-500 hover:text-zinc-900 dark:hover:text-zinc-200'
                }`}
              >
                {t.label}
              </button>
            ))}
        </div>

        {/* Body */}
        <div className="flex-1 overflow-y-auto p-3.5 sm:p-5">
          {tab === 'overview' && (
            <div className="space-y-6 text-xs">
              {/* Resource Usage Summary */}
              {(Boolean(project.mem_bytes && project.mem_bytes > 0) ||
                project.cpu_percent !== undefined) && (
                <section className="flex flex-wrap items-center gap-3 rounded-lg border border-zinc-200 dark:border-zinc-800 px-3.5 py-2.5 bg-zinc-50/70 dark:bg-zinc-900/50 font-mono">
                  {project.mem_bytes && project.mem_bytes > 0 ? (
                    <div className="inline-flex items-center gap-1.5">
                      <MemoryStick className="w-3.5 h-3.5 text-emerald-500" />
                      <span className="text-zinc-500">内存:</span>
                      <span className="font-semibold text-zinc-900 dark:text-zinc-100">
                        {formatBytes(project.mem_bytes)}
                      </span>
                      {hostMemTotal && hostMemTotal > 0 ? (
                        <span className="text-zinc-400">
                          (占宿主机 {((project.mem_bytes / hostMemTotal) * 100).toFixed(1)}%)
                        </span>
                      ) : null}
                    </div>
                  ) : null}
                  {project.cpu_percent !== undefined && (
                    <div className="inline-flex items-center gap-1.5">
                      <Cpu className="w-3.5 h-3.5 text-indigo-500" />
                      <span className="text-zinc-500">CPU:</span>
                      <span className="font-semibold text-zinc-900 dark:text-zinc-100">
                        {formatCPU(project.cpu_percent)}
                      </span>
                    </div>
                  )}
                </section>
              )}

              {/* Domains */}
              {project.domains.length > 0 && (
                <section className="space-y-2">
                  <h3 className="font-semibold text-zinc-500 uppercase tracking-wider text-[11px]">
                    对外域名
                  </h3>
                  <div className="flex flex-wrap gap-2">
                    {project.domains.map((d) => (
                      <a
                        key={d.primary}
                        href={domainURL(d.primary)}
                        target="_blank"
                        rel="noreferrer"
                        className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg bg-indigo-50 text-indigo-700 hover:bg-indigo-100 dark:bg-indigo-500/10 dark:text-indigo-300 border border-indigo-200/70 dark:border-indigo-500/25"
                      >
                        <Globe className="w-3.5 h-3.5" />
                        <span className="font-medium">{d.primary}</span>
                        <span className="text-[10px] opacity-70 font-mono">
                          → {d.upstreams[0]?.target || d.target_summary}
                        </span>
                        <ExternalLink className="w-3 h-3 opacity-60" />
                      </a>
                    ))}
                  </div>
                </section>
              )}

              {/* Git Info */}
              {project.git?.is_repo && (
                <section className="space-y-2">
                  <h3 className="font-semibold text-zinc-500 uppercase tracking-wider text-[11px]">
                    Git 仓库状态
                  </h3>
                  <div className="rounded-lg border border-zinc-200 dark:border-zinc-800 p-3 space-y-1.5 bg-zinc-50/50 dark:bg-zinc-900/40">
                    <div className="flex items-center justify-between gap-2">
                      <span className="inline-flex items-center gap-1.5 font-mono font-medium">
                        <GitBranch className="w-3.5 h-3.5 text-indigo-500" />
                        {project.git.branch}
                        {project.git.dirty_count > 0 && (
                          <span className="text-amber-600 dark:text-amber-400">
                            ({project.git.dirty_count} 个未提交改动)
                          </span>
                        )}
                      </span>
                      <span className="font-mono text-zinc-400">{project.git.commit_date}</span>
                    </div>
                    <div className="font-mono text-zinc-600 dark:text-zinc-300">
                      <span className="text-indigo-600 dark:text-indigo-400 mr-1.5">
                        {project.git.commit_hash}
                      </span>
                      {project.git.commit_message}
                    </div>
                    {project.git.remote_url && (
                      <div className="font-mono text-[11px] text-zinc-400 truncate flex items-center gap-1">
                        <FolderGit2 className="w-3 h-3 shrink-0" />
                        {project.git.remote_url}
                      </div>
                    )}
                  </div>
                </section>
              )}

              {/* Containers Detail */}
              {project.containers.length > 0 && (
                <section className="space-y-2">
                  <h3 className="font-semibold text-zinc-500 uppercase tracking-wider text-[11px]">
                    容器详情 ({project.containers.length})
                  </h3>
                  <div className="space-y-2.5">
                    {project.containers.map((c) => (
                      <div
                        key={c.id}
                        className="rounded-lg border border-zinc-200 dark:border-zinc-800 p-3 space-y-2 bg-zinc-50/50 dark:bg-zinc-900/40"
                      >
                        <div className="flex items-center justify-between gap-2">
                          <div className="flex items-center gap-2 font-mono font-medium min-w-0">
                            <span
                              className={`w-2 h-2 rounded-full shrink-0 ${
                                c.state === 'running' ? 'bg-emerald-500' : 'bg-zinc-400'
                              }`}
                            />
                            <span className="truncate">{c.name}</span>
                            <span className="text-zinc-400 font-normal truncate">({c.image})</span>
                          </div>
                          <div className="flex items-center gap-2 shrink-0">
                            <span className="text-[11px] text-zinc-500">{c.status}</span>
                            {onOpenTerminal && c.state === 'running' && (
                              <button
                                disabled={!!actionUnavailable(node, 'container')}
                                onClick={() => guard(() => {
                                  onOpenTerminal({
                                    nodeId: project.node_id || 'local',
                                    nodeName: project.node_name,
                                    kind: 'container',
                                    containerId: c.id,
                                    containerName: c.name,
                                  })
                                  onClose()
                                })}
                                title={actionUnavailable(node, 'container') || '进入容器交互终端'}
                                className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded text-[11px] bg-emerald-500/10 hover:bg-emerald-500/20 text-emerald-600 dark:text-emerald-400 cursor-pointer"
                              >
                                <Terminal className="w-3 h-3" />
                                终端
                              </button>
                            )}
                          </div>
                        </div>

                        {c.state === 'running' &&
                          (Boolean(c.mem_bytes && c.mem_bytes > 0) || c.cpu_percent !== undefined) && (
                            <div className="flex flex-wrap items-center gap-3 text-[11px] font-mono text-zinc-600 dark:text-zinc-400">
                              {c.mem_bytes && c.mem_bytes > 0 ? (
                                <span
                                  className="inline-flex items-center gap-1"
                                  title={formatMemTooltip(c.mem_bytes, c.mem_limit, hostMemTotal)}
                                >
                                  <MemoryStick className="w-3 h-3 text-emerald-500/80" />
                                  <span className="text-zinc-800 dark:text-zinc-200">
                                    {formatBytes(c.mem_bytes)}
                                  </span>
                                  {c.mem_limit && c.mem_limit > 0 ? (
                                    <span className="text-zinc-400">
                                      / {formatBytes(c.mem_limit)} (
                                      {((c.mem_bytes / c.mem_limit) * 100).toFixed(0)}%)
                                    </span>
                                  ) : null}
                                  {hostMemTotal && hostMemTotal > 0 ? (
                                    <span className="text-zinc-400">
                                      · 宿主机 {((c.mem_bytes / hostMemTotal) * 100).toFixed(1)}%
                                    </span>
                                  ) : null}
                                </span>
                              ) : null}
                              {c.cpu_percent !== undefined && (
                                <span className="inline-flex items-center gap-1">
                                  <Cpu className="w-3 h-3 text-indigo-500/80" />
                                  <span className="text-zinc-800 dark:text-zinc-200">
                                    {formatCPU(c.cpu_percent)}
                                  </span>
                                </span>
                              )}
                            </div>
                          )}

                        {c.networks.length > 0 && (
                          <div className="text-[11px] font-mono text-zinc-500 flex flex-wrap gap-2">
                            {c.networks.map((n) => (
                              <span
                                key={n.name}
                                className="px-1.5 py-0.5 rounded bg-zinc-100 dark:bg-zinc-800"
                              >
                                {n.name}: {n.ip_address || '-'}
                              </span>
                            ))}
                          </div>
                        )}

                        {c.mounts.length > 0 && (
                          <div className="text-[11px] font-mono text-zinc-500 space-y-0.5 pt-1 border-t border-zinc-200/60 dark:border-zinc-800/60">
                            {c.mounts.map((m, idx) => (
                              <div key={idx} className="truncate" title={`${m.source} -> ${m.destination}`}>
                                {m.source} → {m.destination} ({m.rw ? 'rw' : 'ro'})
                              </div>
                            ))}
                          </div>
                        )}
                      </div>
                    ))}
                  </div>
                </section>
              )}

              {/* Host Ports */}
              {project.host_ports.length > 0 && (
                <section className="space-y-2">
                  <h3 className="font-semibold text-zinc-500 uppercase tracking-wider text-[11px]">
                    宿主机监听进程
                  </h3>
                  <div className="space-y-2">
                    {project.host_ports.map((hp, i) => (
                      <div
                        key={i}
                        className="rounded-lg border border-zinc-200 dark:border-zinc-800 p-3 font-mono text-[11px] space-y-1.5 bg-zinc-50/50 dark:bg-zinc-900/40"
                      >
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <span className="text-indigo-600 dark:text-indigo-400 font-semibold">
                              {hp.address}:{hp.port}
                            </span>
                            <span>
                              — {hp.process} (PID {hp.pid})
                            </span>
                            {hp.systemd_service && (
                              <span className="text-[10px] px-1.5 py-0.5 rounded bg-sky-50 dark:bg-sky-500/10 text-sky-700 dark:text-sky-300 border border-sky-200/60 dark:border-sky-500/20">
                                {hp.systemd_service}.service
                              </span>
                            )}
                          </div>
                          {(Boolean(hp.mem_bytes && hp.mem_bytes > 0) || hp.cpu_percent !== undefined) && (
                            <div className="flex items-center gap-2.5 text-zinc-600 dark:text-zinc-300">
                              {hp.mem_bytes && hp.mem_bytes > 0 ? (
                                <span
                                  className="inline-flex items-center gap-1"
                                  title={formatMemTooltip(hp.mem_bytes, undefined, hostMemTotal)}
                                >
                                  <MemoryStick className="w-3 h-3 text-emerald-500/80" />
                                  <span>{formatBytes(hp.mem_bytes)}</span>
                                  {hostMemTotal && hostMemTotal > 0 ? (
                                    <span className="text-zinc-400">
                                      ({((hp.mem_bytes / hostMemTotal) * 100).toFixed(1)}%)
                                    </span>
                                  ) : null}
                                </span>
                              ) : null}
                              {hp.cpu_percent !== undefined && (
                                <span className="inline-flex items-center gap-1">
                                  <Cpu className="w-3 h-3 text-indigo-500/80" />
                                  <span>{formatCPU(hp.cpu_percent)}</span>
                                </span>
                              )}
                            </div>
                          )}
                        </div>
                        {hp.cmdline && <div className="text-zinc-500 break-all">{hp.cmdline}</div>}
                      </div>
                    ))}
                  </div>
                </section>
              )}

              {/* Custom Metadata Editor */}
              <section className="space-y-3 pt-2 border-t border-zinc-200 dark:border-zinc-800">
                <div className="flex items-center justify-between">
                  <h3 className="font-semibold text-zinc-500 uppercase tracking-wider text-[11px]">
                    自定义备注、标签与链接{dirty && <span className="ml-2 text-amber-600">未保存</span>}
                  </h3>
                  <button
                    onClick={() => handleSaveMeta().catch(e => setSaveError(e.message || '保存失败，请重试'))}
                    disabled={savingMeta}
                    className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-700 text-white font-medium transition-colors cursor-pointer disabled:opacity-50"
                  >
                    {savedNotice ? <Check className="w-3.5 h-3.5" /> : <Save className="w-3.5 h-3.5" />}
                    <span>{savedNotice && !dirty ? '已保存' : savingMeta ? '保存中...' : '保存备注'}</span>
                  </button>
                </div>

                {saveError && <p role="alert" className="text-rose-500">{saveError}</p>}
                <div className="space-y-2.5">
                  <div>
                    <label className="block text-zinc-500 mb-1">备注说明</label>
                    <textarea
                      rows={3}
                      value={note}
                      onChange={(e) => setNote(e.target.value)}
                      placeholder="记录这个服务的用途、部署注意事项、账号提示等..."
                      className="w-full rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 px-3 py-2 text-xs focus:outline-none focus:ring-2 focus:ring-indigo-500/40"
                    />
                  </div>

                  <div>
                    <label className="block text-zinc-500 mb-1">标签（逗号分隔）</label>
                    <input
                      type="text"
                      value={tagsText}
                      onChange={(e) => setTagsText(e.target.value)}
                      placeholder="如: 生产, 自研, 核心, 代理"
                      className="w-full rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 px-3 py-1.5 text-xs focus:outline-none focus:ring-2 focus:ring-indigo-500/40"
                    />
                  </div>

                  <div>
                    <div className="flex items-center justify-between mb-1">
                      <label className="text-zinc-500">快捷链接</label>
                      <button
                        type="button"
                        onClick={() => setLinks([...links, { label: '', url: '' }])}
                        className="inline-flex items-center gap-1 text-indigo-600 dark:text-indigo-400 hover:underline cursor-pointer"
                      >
                        <Plus className="w-3 h-3" /> 添加链接
                      </button>
                    </div>
                    <div className="space-y-1.5">
                      {links.map((lk, idx) => (
                        <div key={idx} className="flex items-center gap-2">
                          <input
                            type="text"
                            placeholder="名称（如 GitHub / 文档）"
                            value={lk.label}
                            onChange={(e) => {
                              const next = [...links]
                              next[idx] = { ...next[idx], label: e.target.value }
                              setLinks(next)
                            }}
                            className="w-36 rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 px-2.5 py-1.5 text-xs"
                          />
                          <input
                            type="text"
                            placeholder="https://..."
                            value={lk.url}
                            onChange={(e) => {
                              const next = [...links]
                              next[idx] = { ...next[idx], url: e.target.value }
                              setLinks(next)
                            }}
                            className="flex-1 rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 px-2.5 py-1.5 text-xs font-mono"
                          />
                          <button
                            type="button"
                            onClick={() => setLinks(links.filter((_, i) => i !== idx))}
                            className="p-1.5 text-zinc-400 hover:text-rose-500 cursor-pointer"
                          >
                            <Trash2 className="w-3.5 h-3.5" />
                          </button>
                        </div>
                      ))}
                    </div>
                  </div>
                </div>
              </section>
            </div>
          )}

          {tab === 'configs' && (
            <div className="space-y-3 h-full flex flex-col">
              <div className="flex flex-wrap items-center justify-between gap-2 shrink-0">
                <div className="flex flex-wrap gap-1.5">
                  {project.config_files.map((cf) => (
                    <button
                      key={cf.path}
                      onClick={() => setSelectedConfigPath(cf.path)}
                      className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-md text-xs font-mono border cursor-pointer ${
                        selectedConfigPath === cf.path
                          ? 'border-indigo-500 bg-indigo-50 text-indigo-700 dark:bg-indigo-500/15 dark:text-indigo-300'
                          : 'border-zinc-200 dark:border-zinc-800 text-zinc-600 dark:text-zinc-400 hover:bg-zinc-100 dark:hover:bg-zinc-900'
                      }`}
                    >
                      <FileCode2 className="w-3 h-3" />
                      <span>{cf.name}</span>
                      <span className="text-[10px] opacity-60">{formatBytes(cf.size)}</span>
                    </button>
                  ))}
                  {project.domains.length > 0 && (
                    <button
                      onClick={() => setSelectedConfigPath('__caddy__')}
                      className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-md text-xs font-mono border cursor-pointer ${
                        selectedConfigPath === '__caddy__'
                          ? 'border-indigo-500 bg-indigo-50 text-indigo-700 dark:bg-indigo-500/15 dark:text-indigo-300'
                          : 'border-zinc-200 dark:border-zinc-800 text-zinc-600 dark:text-zinc-400 hover:bg-zinc-100 dark:hover:bg-zinc-900'
                      }`}
                    >
                      <Globe className="w-3 h-3" />
                      <span>Caddyfile 片段</span>
                    </button>
                  )}
                </div>

                {(selectedConfigPath === '__caddy__' || configContent) && (
                  <button
                    onClick={() =>
                      copyText(
                        selectedConfigPath === '__caddy__'
                          ? caddyCombinedRaw
                          : configContent?.content || ''
                      )
                    }
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded-md border border-zinc-200 dark:border-zinc-800 text-xs hover:bg-zinc-100 dark:hover:bg-zinc-900 cursor-pointer"
                  >
                    {copied ? <Check className="w-3 h-3 text-emerald-500" /> : <Copy className="w-3 h-3" />}
                    <span>{copied ? '已复制' : '复制全文'}</span>
                  </button>
                )}
              </div>

              {selectedConfigPath === '__caddy__' ? (
                <pre className="flex-1 p-4 rounded-xl bg-zinc-900 text-zinc-100 text-xs font-mono overflow-auto leading-relaxed">
                  {caddyCombinedRaw}
                </pre>
              ) : !selectedConfigPath ? (
                <div className="p-8 text-center text-xs text-zinc-500">未发现可预览的配置文件</div>
              ) : configLoading ? (
                <div className="p-8 text-center text-xs text-zinc-500">读取文件中...</div>
              ) : configError ? (
                <div className="p-4 rounded-lg bg-rose-50 dark:bg-rose-500/10 text-rose-600 dark:text-rose-400 text-xs">
                  {configError}
                </div>
              ) : configContent ? (
                <div className="flex-1 flex flex-col min-h-0 space-y-1.5">
                  <div className="text-[11px] font-mono text-zinc-500">
                    {configContent.path}
                    {configContent.truncated && ' (文件过大，已截断前 512KB)'}
                  </div>
                  <pre className="flex-1 p-4 rounded-xl bg-zinc-900 text-zinc-100 text-xs font-mono overflow-auto leading-relaxed">
                    {configContent.content}
                  </pre>
                </div>
              ) : null}
            </div>
          )}

          {tab === 'env' && (
            <div className="space-y-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                {project.containers.length > 1 && (
                  <select
                    value={selectedContainerId}
                    onChange={(e) => setSelectedContainerId(e.target.value)}
                    className="rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 px-2.5 py-1.5 text-xs font-mono"
                  >
                    {project.containers.map((c) => (
                      <option key={c.id} value={c.id}>
                        {c.name}
                      </option>
                    ))}
                  </select>
                )}
                <input
                  type="text"
                  value={envQuery}
                  onChange={(e) => setEnvQuery(e.target.value)}
                  placeholder="过滤环境变量..."
                  className="flex-1 max-w-xs rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 px-3 py-1.5 text-xs"
                />
                <button
                  onClick={() => copyText(filteredEnv.join('\n'))}
                  className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 text-xs hover:bg-zinc-100 dark:hover:bg-zinc-900 cursor-pointer"
                >
                  {copied ? <Check className="w-3 h-3 text-emerald-500" /> : <Copy className="w-3 h-3" />}
                  <span>{copied ? '已复制' : '复制全部'}</span>
                </button>
              </div>

              <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 overflow-x-auto">
                <table className="w-full text-left text-xs font-mono">
                  <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/70">
                    {filteredEnv.map((line, i) => {
                      const eq = line.indexOf('=')
                      const k = eq >= 0 ? line.slice(0, eq) : line
                      const v = eq >= 0 ? line.slice(eq + 1) : ''
                      return (
                        <tr key={i} className="hover:bg-zinc-50 dark:hover:bg-zinc-900/60">
                          <td className="py-2 px-2.5 sm:px-3 text-indigo-600 dark:text-indigo-400 break-all sm:whitespace-nowrap align-top">
                            {k}
                          </td>
                          <td className="py-2 px-2.5 sm:px-3 text-zinc-700 dark:text-zinc-300 break-all">
                            {v}
                          </td>
                        </tr>
                      )
                    })}
                  </tbody>
                </table>
              </div>
            </div>
          )}

          {tab === 'logs' && logReason && <p className="notice">{logReason}</p>}
          {tab === 'logs' && !logReason && (
            <div className="h-full flex flex-col gap-3">
              <div className="flex flex-wrap items-center justify-between gap-2 shrink-0 text-xs">
                <div className="flex flex-wrap items-center gap-2 w-full sm:w-auto">
                  {project.containers.length > 1 && (
                    <select
                      value={selectedContainerId}
                      onChange={(e) => setSelectedContainerId(e.target.value)}
                      className="rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 px-2.5 py-1.5 font-mono"
                    >
                      {project.containers.map((c) => (
                        <option key={c.id} value={c.id}>
                          {c.name}
                        </option>
                      ))}
                    </select>
                  )}

                  <select
                    value={logTail}
                    onChange={(e) => setLogTail(e.target.value)}
                    className="rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 px-2 py-1.5 font-mono"
                  >
                    <option value="100">Tail 100</option>
                    <option value="200">Tail 200</option>
                    <option value="500">Tail 500</option>
                  </select>

                  <input
                    type="text"
                    value={logFilter}
                    onChange={(e) => setLogFilter(e.target.value)}
                    placeholder="过滤关键字..."
                    className="flex-1 min-w-[120px] sm:flex-none sm:w-40 rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 px-2.5 py-1.5"
                  />
                </div>

                <div className="flex items-center gap-1.5">
                  <span className="text-[11px] font-mono text-zinc-400 mr-1">
                    {logStatus === 'streaming'
                      ? logPaused
                        ? '已暂停'
                        : '实时追踪中'
                      : logStatus === 'connecting'
                      ? '连接中...'
                      : logStatus === 'error'
                      ? '已断开'
                      : ''}
                  </span>
                  <button
                    onClick={() => setLogPaused((p) => !p)}
                    className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-100 dark:hover:bg-zinc-900 cursor-pointer"
                  >
                    {logPaused ? <Play className="w-3 h-3" /> : <Pause className="w-3 h-3" />}
                    <span>{logPaused ? '继续' : '暂停'}</span>
                  </button>
                  <button
                    onClick={() => setLogs([])}
                    className="px-2.5 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-100 dark:hover:bg-zinc-900 cursor-pointer"
                  >
                    清空
                  </button>
                </div>
              </div>

              <div className="flex-1 rounded-xl bg-zinc-950 text-zinc-200 p-3 font-mono text-[11px] leading-relaxed overflow-auto border border-zinc-800">
                {filteredLogs.length === 0 ? (
                  <div className="text-zinc-500">暂无日志输出...</div>
                ) : (
                  filteredLogs.map((l, idx) => (
                    <div
                      key={idx}
                      className={`whitespace-pre-wrap break-all ${
                        l.stream === 'stderr' ? 'text-amber-300/90' : 'text-zinc-200'
                      }`}
                    >
                      {l.line}
                    </div>
                  ))
                )}
                <div ref={logEndRef} />
              </div>
            </div>
          )}
        </div>
      </div>
    </Dialog>
  )
}
