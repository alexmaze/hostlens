import { useMemo, useState } from 'react'
import {
  ArrowDownWideNarrow,
  Box,
  Cpu,
  ExternalLink,
  FolderGit2,
  GitBranch,
  Globe,
  Lock,
  MemoryStick,
  Server,
  StickyNote,
  Terminal,
} from 'lucide-react'
import { domainURL, formatBytes, formatCPU, formatMemTooltip } from '../api'
import type { ProjectSummary } from '../types'

interface OverviewPageProps {
  offlineIds: Set<string>
  projects: ProjectSummary[]
  nodeMemTotals?: Record<string, number>
  search: string
  showNodeBadge?: boolean
  onSelectProject: (p: ProjectSummary) => void
  onSelectNode?: (nodeId: string) => void
}

type StatusFilter = 'all' | 'running' | 'stopped' | 'workspace'
type SortBy = 'default' | 'memory' | 'cpu'

export function OverviewPage({
  offlineIds,
  projects,
  nodeMemTotals = {},
  search,
  showNodeBadge = false,
  onSelectProject,
  onSelectNode,
}: OverviewPageProps) {
  const [filter, setFilter] = useState<StatusFilter>('all')
  const [sortBy, setSortBy] = useState<SortBy>('default')

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase()
    const list = projects.filter((p) => {
      if (filter === 'running' && p.status !== 'running' && p.status !== 'partial') return false
      if (filter === 'stopped' && p.status !== 'stopped') return false
      if (filter === 'workspace' && p.kind !== 'workspace') return false
      if (!q) return true
      const haystack = [
        p.name,
        p.node_name || '',
        p.node_id || '',
        p.work_dir || '',
        p.meta?.note || '',
        ...(p.meta?.tags || []),
        ...p.domains.flatMap((d) => d.domains),
        ...p.containers.map((c) => `${c.name} ${c.image}`),
        ...p.host_ports.map((hp) => `${hp.port} ${hp.process} ${hp.systemd_service || ''}`),
      ]
        .join(' ')
        .toLowerCase()
      return haystack.includes(q)
    })

    if (sortBy === 'memory') {
      return [...list].sort((a, b) => (b.mem_bytes || 0) - (a.mem_bytes || 0) || a.name.localeCompare(b.name))
    }
    if (sortBy === 'cpu') {
      return [...list].sort(
        (a, b) => (b.cpu_percent ?? -1) - (a.cpu_percent ?? -1) || (b.mem_bytes || 0) - (a.mem_bytes || 0)
      )
    }
    return list
  }, [projects, filter, search, sortBy])

  const counts = useMemo(
    () => ({
      all: projects.length,
      running: projects.filter((p) => p.status === 'running' || p.status === 'partial').length,
      stopped: projects.filter((p) => p.status === 'stopped').length,
      workspace: projects.filter((p) => p.kind === 'workspace').length,
    }),
    [projects]
  )

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-lg font-semibold tracking-tight">服务全景</h1>
          <p className="text-xs text-zinc-500 dark:text-zinc-400 mt-0.5">
            按项目聚合展示容器、Caddy 对外域名、代码仓库、配置与备注，点击任意卡片查看详情与实时日志
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <div className="flex items-center gap-1 p-1 rounded-lg bg-zinc-100 dark:bg-zinc-900 border border-zinc-200 dark:border-zinc-800 text-xs max-w-full overflow-x-auto no-scrollbar">
            <ArrowDownWideNarrow className="w-3.5 h-3.5 text-zinc-400 ml-1.5 mr-0.5" />
            {(
              [
                { id: 'default', label: '默认' },
                { id: 'memory', label: '内存' },
                { id: 'cpu', label: 'CPU' },
              ] as const
            ).map((opt) => (
              <button
                key={opt.id}
                onClick={() => setSortBy(opt.id)}
                className={`px-2 py-1 rounded-md transition-colors cursor-pointer ${
                  sortBy === opt.id
                    ? 'bg-white dark:bg-zinc-800 text-zinc-900 dark:text-zinc-100 font-medium shadow-2xs'
                    : 'text-zinc-500 dark:text-zinc-400 hover:text-zinc-900 dark:hover:text-zinc-200'
                }`}
              >
                {opt.label}
              </button>
            ))}
          </div>

          <div className="flex items-center gap-1 p-1 rounded-lg bg-zinc-100 dark:bg-zinc-900 border border-zinc-200 dark:border-zinc-800 text-xs max-w-full overflow-x-auto no-scrollbar">
            {(
              [
                { id: 'all', label: '全部', count: counts.all },
                { id: 'running', label: '运行中', count: counts.running },
                { id: 'stopped', label: '已停止', count: counts.stopped },
                { id: 'workspace', label: '本地项目', count: counts.workspace },
              ] as const
            ).map((tab) => (
              <button
                key={tab.id}
                onClick={() => setFilter(tab.id)}
                className={`px-2.5 py-1 rounded-md transition-colors cursor-pointer ${
                  filter === tab.id
                    ? 'bg-white dark:bg-zinc-800 text-zinc-900 dark:text-zinc-100 font-medium shadow-2xs'
                    : 'text-zinc-500 dark:text-zinc-400 hover:text-zinc-900 dark:hover:text-zinc-200'
                }`}
              >
                {tab.label}
                <span className="ml-1 font-mono text-[11px] opacity-70">{tab.count}</span>
              </button>
            ))}
          </div>
        </div>
      </div>

      {filtered.length === 0 ? (
        <div className="rounded-xl border border-dashed border-zinc-300 dark:border-zinc-800 p-12 text-center text-sm text-zinc-500">
          {search || filter !== 'all' ? '没有匹配的服务或项目' : '暂无服务或项目'}
        </div>
      ) : (
        <div className="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-4">
          {filtered.map((p) => {
            const hostMemTotal = nodeMemTotals[p.node_id || 'local']
            const hasResource = Boolean(p.mem_bytes && p.mem_bytes > 0) || p.cpu_percent !== undefined
            return (
            <div
              key={`${p.node_id || 'local'}::${p.id}`}
              onClick={() => onSelectProject(p)}
              className="group rounded-xl border border-zinc-200 dark:border-zinc-800/90 bg-white dark:bg-zinc-900/50 hover:border-indigo-400/70 dark:hover:border-indigo-500/60 hover:shadow-sm transition-all p-4 flex flex-col justify-between gap-3 cursor-pointer"
            >
              <div className="space-y-3">
                {/* Header */}
                <div className="flex items-start justify-between gap-2">
                  <div className="flex items-center gap-2 min-w-0">
                    {offlineIds.has(p.node_id || 'local')
                      ? <span className="shrink-0 text-[11px] text-zinc-500">离线缓存</span>
                      : <StatusDot status={p.status} />}
                    <h2 className="font-semibold text-sm truncate group-hover:text-indigo-600 dark:group-hover:text-indigo-400 transition-colors">
                      <button className="max-w-full truncate align-middle">{p.name}</button>
                    </h2>
                  </div>
                  <div className="flex items-center gap-1.5 shrink-0">
                    {showNodeBadge && p.node_name && (
                      <button
                        type="button"
                        onClick={(e) => {
                          e.stopPropagation()
                          if (p.node_id && onSelectNode) onSelectNode(p.node_id)
                        }}
                        title={`切换到节点 ${p.node_name}`}
                        className="inline-flex items-center gap-1 text-[10px] px-1.5 py-0.5 rounded bg-indigo-50 dark:bg-indigo-500/15 text-indigo-700 dark:text-indigo-300 hover:bg-indigo-100 dark:hover:bg-indigo-500/25 font-medium cursor-pointer"
                      >
                        <Server className="w-2.5 h-2.5" />
                        <span>{p.node_name}</span>
                      </button>
                    )}
                    <KindBadge kind={p.kind} />
                  </div>
                </div>

                {/* Resource Summary (Memory & CPU) */}
                {hasResource && (
                  <div className="flex items-center gap-3 text-[11px] font-mono text-zinc-600 dark:text-zinc-400">
                    {p.mem_bytes && p.mem_bytes > 0 ? (
                      <span
                        className="inline-flex items-center gap-1"
                        title={formatMemTooltip(p.mem_bytes, undefined, hostMemTotal)}
                      >
                        <MemoryStick className="w-3 h-3 text-emerald-500/80 shrink-0" />
                        <span className="text-zinc-800 dark:text-zinc-200 font-medium">
                          {formatBytes(p.mem_bytes)}
                        </span>
                      </span>
                    ) : null}
                    {p.cpu_percent !== undefined && (
                      <span
                        className="inline-flex items-center gap-1"
                        title="CPU 占用（单核 100% 口径）"
                      >
                        <Cpu className="w-3 h-3 text-indigo-500/80 shrink-0" />
                        <span className="text-zinc-800 dark:text-zinc-200 font-medium">
                          {formatCPU(p.cpu_percent)}
                        </span>
                      </span>
                    )}
                  </div>
                )}

                {/* Domains */}
                {p.domains.length > 0 && (
                  <div className="flex flex-wrap gap-1.5">
                    {p.domains.map((d) => (
                      <a
                        key={d.primary}
                        href={domainURL(d.primary)}
                        target="_blank"
                        rel="noreferrer"
                        onClick={(e) => e.stopPropagation()}
                        className="inline-flex items-center gap-1 px-2 py-0.5 rounded-md text-xs font-medium bg-indigo-50 text-indigo-700 hover:bg-indigo-100 dark:bg-indigo-500/10 dark:text-indigo-300 dark:hover:bg-indigo-500/20 border border-indigo-200/70 dark:border-indigo-500/25 transition-colors"
                      >
                        <Globe className="w-3 h-3 shrink-0" />
                        <span className="truncate max-w-[200px]">{d.primary}</span>
                        {d.has_basic_auth && (
                          <Lock className="w-2.5 h-2.5 opacity-70" aria-label="Basic Auth" />
                        )}
                        <ExternalLink className="w-2.5 h-2.5 opacity-60" />
                      </a>
                    ))}
                  </div>
                )}

                {/* Containers or Host Ports */}
                {p.containers.length > 0 && (
                  <div className="flex flex-wrap gap-1.5">
                    {p.containers.map((c) => {
                      const memTip = formatMemTooltip(c.mem_bytes, c.mem_limit, hostMemTotal)
                      const cpuTip = c.cpu_percent !== undefined ? `CPU: ${formatCPU(c.cpu_percent)}` : ''
                      const title = [`${c.image} — ${c.status}`, memTip, cpuTip].filter(Boolean).join('\n')
                      return (
                        <span
                          key={c.id}
                          className="inline-flex items-center gap-1.5 px-2 py-0.5 rounded-md text-[11px] font-mono bg-zinc-100 dark:bg-zinc-800/80 text-zinc-700 dark:text-zinc-300"
                          title={title}
                        >
                          <span
                            className={`w-1.5 h-1.5 rounded-full ${
                              c.state === 'running' ? 'bg-emerald-500' : 'bg-zinc-400'
                            }`}
                          />
                          <span>{c.name}</span>
                          {c.state === 'running' && c.mem_bytes ? (
                            <span className="text-[10px] text-zinc-500 dark:text-zinc-400">
                              {formatBytes(c.mem_bytes)}
                            </span>
                          ) : null}
                        </span>
                      )
                    })}
                  </div>
                )}

                {p.host_ports.length > 0 && (
                  <div className="flex flex-wrap gap-1.5">
                    {p.host_ports.map((hp) => {
                      const memTip = formatMemTooltip(hp.mem_bytes, undefined, hostMemTotal)
                      const cpuTip = hp.cpu_percent !== undefined ? `CPU: ${formatCPU(hp.cpu_percent)}` : ''
                      const svcTip = hp.systemd_service
                        ? `systemd: ${hp.systemd_service}.service (进程 ${hp.process} #${hp.pid})`
                        : `进程: ${hp.process || 'host'} #${hp.pid}`
                      const title = [svcTip, memTip, cpuTip].filter(Boolean).join('\n')
                      return (
                        <span
                          key={`${hp.proto}-${hp.port}`}
                          title={title}
                          className="inline-flex items-center gap-1 px-2 py-0.5 rounded-md text-[11px] font-mono bg-sky-50 dark:bg-sky-500/10 text-sky-700 dark:text-sky-300 border border-sky-200/60 dark:border-sky-500/20"
                        >
                          <Terminal className="w-3 h-3 shrink-0" />
                          <span>
                            :{hp.port} ({hp.systemd_service ? `${hp.systemd_service}.service` : hp.process || 'host'})
                          </span>
                          {hp.mem_bytes ? (
                            <span className="text-[10px] text-sky-600/80 dark:text-sky-400/80">
                              {formatBytes(hp.mem_bytes)}
                            </span>
                          ) : null}
                        </span>
                      )
                    })}
                  </div>
                )}

                {/* Custom Note & Tags */}
                {(p.meta?.note || (p.meta?.tags && p.meta.tags.length > 0)) && (
                  <div className="space-y-1.5 pt-0.5">
                    {p.meta.note && (
                      <p className="text-xs text-zinc-600 dark:text-zinc-400 line-clamp-2 flex items-start gap-1.5">
                        <StickyNote className="w-3.5 h-3.5 shrink-0 mt-0.5 text-amber-500/80" />
                        <span>{p.meta.note}</span>
                      </p>
                    )}
                    {p.meta.tags && p.meta.tags.length > 0 && (
                      <div className="flex flex-wrap gap-1">
                        {p.meta.tags.map((t) => (
                          <span
                            key={t}
                            className="px-1.5 py-0.5 rounded text-[10px] bg-zinc-100 dark:bg-zinc-800 text-zinc-600 dark:text-zinc-400"
                          >
                            #{t}
                          </span>
                        ))}
                      </div>
                    )}
                  </div>
                )}
              </div>

              {/* Footer: Path + Git */}
              <div className="pt-2.5 border-t border-zinc-100 dark:border-zinc-800/70 flex items-center justify-between gap-2 text-[11px] text-zinc-500 dark:text-zinc-400">
                <span className="truncate font-mono flex items-center gap-1" title={p.work_dir || ''}>
                  {p.work_dir ? (
                    <>
                      <FolderGit2 className="w-3 h-3 shrink-0 opacity-70" />
                      <span className="truncate">{p.work_dir}</span>
                    </>
                  ) : (
                    <>
                      <Box className="w-3 h-3 shrink-0 opacity-70" />
                      <span>无挂载目录</span>
                    </>
                  )}
                </span>

                {p.git?.is_repo && (
                  <span className="shrink-0 inline-flex items-center gap-1 font-mono">
                    <GitBranch className="w-3 h-3 opacity-70" />
                    <span>{p.git.branch || 'HEAD'}</span>
                    {p.git.dirty_count > 0 && (
                      <span className="text-amber-600 dark:text-amber-400">
                        *{p.git.dirty_count}
                      </span>
                    )}
                  </span>
                )}
              </div>
            </div>
            )
          })}
        </div>
      )}
    </div>
  )
}

export function StatusDot({ status }: { status: ProjectSummary['status'] }) {
  const colors: Record<ProjectSummary['status'], string> = {
    running: 'bg-emerald-500 shadow-[0_0_0_3px_rgba(16,185,129,0.18)]',
    partial: 'bg-amber-500 shadow-[0_0_0_3px_rgba(245,158,11,0.18)]',
    stopped: 'bg-rose-500/80',
    idle: 'bg-zinc-400 dark:bg-zinc-600',
  }
  return <span className={`w-2 h-2 rounded-full shrink-0 ${colors[status]}`} title={status} />
}

function KindBadge({ kind }: { kind: ProjectSummary['kind'] }) {
  const map: Record<ProjectSummary['kind'], { label: string; cls: string }> = {
    compose: {
      label: 'Compose',
      cls: 'bg-zinc-100 text-zinc-600 dark:bg-zinc-800 dark:text-zinc-300',
    },
    container: {
      label: 'Docker',
      cls: 'bg-blue-50 text-blue-700 dark:bg-blue-500/10 dark:text-blue-300',
    },
    host: {
      label: 'Host',
      cls: 'bg-sky-50 text-sky-700 dark:bg-sky-500/10 dark:text-sky-300',
    },
    workspace: {
      label: 'Workspace',
      cls: 'bg-zinc-100 text-zinc-500 dark:bg-zinc-800/60 dark:text-zinc-400',
    },
  }
  const item = map[kind]
  return <span className={`text-[10px] px-1.5 py-0.5 rounded font-medium shrink-0 ${item.cls}`}>{item.label}</span>
}
