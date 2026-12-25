import { actionUnavailable } from '../nodeActions'
import type { NodeView } from '../types'
import { useMemo, useState } from 'react'
import { ArrowDown, ArrowUp, ArrowUpDown, FileText, ScrollText, Server, Terminal } from 'lucide-react'
import { formatBytes, formatCPU, formatMemTooltip } from '../api'
import type { ContainerInfo, ProjectSummary } from '../types'

interface ContainersPageProps {
  nodes: NodeView[]
  containers: ContainerInfo[]
  projects: ProjectSummary[]
  nodeMemTotals?: Record<string, number>
  search: string
  showNodeBadge?: boolean
  onOpenContainer: (project: ProjectSummary, containerId: string, tab: 'logs' | 'env') => void
  onOpenTerminal?: (container: ContainerInfo) => void
  onSelectNode?: (nodeId: string) => void
}

type SortField = 'default' | 'memory' | 'cpu'
type SortDir = 'desc' | 'asc'

export function ContainersPage({
  nodes, containers,
  projects,
  nodeMemTotals = {},
  search,
  showNodeBadge = false,
  onOpenContainer,
  onOpenTerminal,
  onSelectNode,
}: ContainersPageProps) {
  const [sortField, setSortField] = useState<SortField>('default')
  const [sortDir, setSortDir] = useState<SortDir>('desc')

  const toggleSort = (field: 'memory' | 'cpu') => {
    if (sortField !== field) {
      setSortField(field)
      setSortDir('desc')
    } else if (sortDir === 'desc') {
      setSortDir('asc')
    } else {
      setSortField('default')
    }
  }
  const nodeMap = useMemo(() => new Map(nodes.map(n => [n.id, n])), [nodes])
  const projectByContainer = useMemo(() => {
    const m = new Map<string, ProjectSummary>()
    for (const p of projects) {
      for (const c of p.containers) {
        m.set(`${p.node_id || 'local'}::${c.id}`, p)
      }
    }
    return m
  }, [projects])

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase()
    const list = !q
      ? containers
      : containers.filter((c) =>
          [
            c.name,
            c.node_name || '',
            c.node_id || '',
            c.image,
            c.compose_project || '',
            c.status,
            ...c.networks.map((n) => `${n.name} ${n.ip_address}`),
          ]
            .join(' ')
            .toLowerCase()
            .includes(q)
        )

    if (sortField === 'default') return list
    const dir = sortDir === 'desc' ? -1 : 1
    return [...list].sort((a, b) => {
      if (sortField === 'memory') {
        const diff = (a.mem_bytes || 0) - (b.mem_bytes || 0)
        return diff !== 0 ? diff * dir : a.name.localeCompare(b.name)
      }
      const av = a.cpu_percent ?? -1
      const bv = b.cpu_percent ?? -1
      const diff = av - bv
      return diff !== 0 ? diff * dir : (b.mem_bytes || 0) - (a.mem_bytes || 0)
    })
  }, [containers, search, sortField, sortDir])

  const renderSortIcon = (field: 'memory' | 'cpu') => {
    if (sortField !== field) return <ArrowUpDown className="w-3 h-3 opacity-45" />
    return sortDir === 'desc' ? (
      <ArrowDown className="w-3 h-3 text-indigo-600 dark:text-indigo-400" />
    ) : (
      <ArrowUp className="w-3 h-3 text-indigo-600 dark:text-indigo-400" />
    )
  }

  return (
    <div className="@container space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h1 className="text-lg font-semibold tracking-tight">全部容器</h1>
          <p className="text-xs text-zinc-500 dark:text-zinc-400 mt-0.5">
            {search && `匹配 ${filtered.length} 个 · `}共 {containers.length} 个容器（运行中{' '}
            {containers.filter((c) => c.state === 'running').length} 个）
          </p>
        </div>

        {/* Mobile Sort Controls */}
        <div className="flex @min-[66rem]:hidden items-center gap-1 p-1 rounded-lg bg-zinc-100 dark:bg-zinc-900 border border-zinc-200 dark:border-zinc-800 text-xs">
          <button
            type="button"
            onClick={() => toggleSort('memory')}
            className={`inline-flex items-center gap-1 px-2.5 py-1 rounded-md cursor-pointer ${
              sortField === 'memory'
                ? 'bg-white dark:bg-zinc-800 text-zinc-900 dark:text-zinc-100 font-medium shadow-2xs'
                : 'text-zinc-500 dark:text-zinc-400'
            }`}
          >
            <span>内存</span>
            {renderSortIcon('memory')}
          </button>
          <button
            type="button"
            onClick={() => toggleSort('cpu')}
            className={`inline-flex items-center gap-1 px-2.5 py-1 rounded-md cursor-pointer ${
              sortField === 'cpu'
                ? 'bg-white dark:bg-zinc-800 text-zinc-900 dark:text-zinc-100 font-medium shadow-2xs'
                : 'text-zinc-500 dark:text-zinc-400'
            }`}
          >
            <span>CPU</span>
            {renderSortIcon('cpu')}
          </button>
        </div>
      </div>

      {/* Mobile Card List */}
      <div className="@min-[66rem]:hidden space-y-2.5">
        {filtered.length === 0 ? (
          <div className="rounded-xl border border-dashed border-zinc-300 dark:border-zinc-800 p-8 text-center text-xs text-zinc-500">
            {search ? '没有匹配的容器' : '暂无容器'}
          </div>
        ) : (
          filtered.map((c) => {
            const cKey = `${c.node_id || 'local'}::${c.id}`
            const proj = projectByContainer.get(cKey)
            const node = nodeMap.get(c.node_id || 'local')
            const terminalReason = actionUnavailable(node, 'container')
            const logReason = actionUnavailable(node, 'logs')
            return (
              <div
                key={cKey}
                className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900/50 p-3.5 space-y-2.5 text-xs"
              >
                <div className="flex items-start justify-between gap-2">
                  <div className="min-w-0">
                    <div className="flex items-center gap-1.5">
                      <span
                        className={`w-2 h-2 rounded-full shrink-0 ${
                          node?.online && c.state === 'running' ? 'bg-emerald-500' : 'bg-zinc-400'
                        }`}
                      />
                      <span className="font-mono font-semibold text-zinc-900 dark:text-zinc-100 truncate">
                        {c.name}
                      </span>
                    </div>
                    <div className="text-[11px] text-zinc-500 dark:text-zinc-400 mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-0.5">
                      <span>{node?.online ? c.status : '离线 · 缓存'}</span>
                      <span className="font-mono text-[10px] text-zinc-400">{c.short_id}</span>
                      {c.restart_count > 0 && (
                        <span className="text-amber-600 dark:text-amber-400">
                          重启 {c.restart_count} 次
                        </span>
                      )}
                    </div>
                  </div>
                  {showNodeBadge && (
                    <button
                      type="button"
                      onClick={() => c.node_id && onSelectNode?.(c.node_id)}
                      className="inline-flex items-center gap-1 text-[11px] px-2 py-0.5 rounded bg-indigo-50 dark:bg-indigo-500/15 text-indigo-700 dark:text-indigo-300 font-medium cursor-pointer shrink-0"
                    >
                      <Server className="w-3 h-3 shrink-0" />
                      <span>{c.node_name || c.node_id || 'local'}</span>
                    </button>
                  )}
                </div>

                {/* Metrics & Project */}
                <div className="flex flex-wrap items-center gap-2 text-[11px] font-mono">
                  <span
                    className="px-2 py-0.5 rounded bg-zinc-100 dark:bg-zinc-800 text-zinc-700 dark:text-zinc-300"
                    title={formatMemTooltip(c.mem_bytes, c.mem_limit, nodeMemTotals[c.node_id || 'local'])}
                  >
                    内存: {c.state === 'running' && c.mem_bytes ? formatBytes(c.mem_bytes) : '-'}
                  </span>
                  <span className="px-2 py-0.5 rounded bg-zinc-100 dark:bg-zinc-800 text-zinc-700 dark:text-zinc-300">
                    CPU:{' '}
                    {c.state === 'running' && c.cpu_percent !== undefined
                      ? formatCPU(c.cpu_percent)
                      : '-'}
                  </span>
                  {c.compose_project && (
                    <span className="font-sans px-2 py-0.5 rounded bg-zinc-100 dark:bg-zinc-800 text-zinc-600 dark:text-zinc-300 truncate max-w-[160px]">
                      项目: {c.compose_project}
                    </span>
                  )}
                </div>

                <div className="font-mono text-[11px] text-zinc-500 dark:text-zinc-400 truncate" title={c.image}>
                  镜像: {c.image}
                </div>

                {(c.ports.length > 0 || c.networks.length > 0) && (
                  <div className="font-mono text-[11px] text-zinc-500 dark:text-zinc-400 space-y-0.5">
                    {c.ports.slice(0, 3).map((p, idx) => (
                      <div key={idx} className="truncate">
                        {p.public_port
                          ? `${p.ip || '0.0.0.0'}:${p.public_port}→${p.private_port}/${p.type}`
                          : `${p.private_port}/${p.type}`}
                      </div>
                    ))}
                    {c.networks.slice(0, 2).map((n) => (
                      <div key={n.name} className="text-zinc-400 truncate">
                        {n.name}: {n.ip_address || '-'}
                      </div>
                    ))}
                  </div>
                )}

                {(proj || (onOpenTerminal && c.state === 'running')) && (
                  <div className="pt-2 border-t border-zinc-100 dark:border-zinc-800/70 flex items-center gap-2">
                    {onOpenTerminal && c.state === 'running' && (
                      <button
                        disabled={!!terminalReason} title={terminalReason || '打开容器交互终端'} onClick={() => onOpenTerminal(c)}
                        className="flex-1 inline-flex items-center justify-center gap-1.5 px-2.5 py-1.5 rounded-lg border border-emerald-200 dark:border-emerald-500/30 bg-emerald-50/70 dark:bg-emerald-500/10 hover:bg-emerald-100 dark:hover:bg-emerald-500/20 text-emerald-700 dark:text-emerald-300 cursor-pointer"
                      >
                        <Terminal className="w-3.5 h-3.5 shrink-0" />
                        <span>进入终端</span>
                      </button>
                    )}
                    {proj && (
                      <>
                        <button
                          disabled={!!logReason} title={logReason || '查看日志'} onClick={() => onOpenContainer(proj, c.id, 'logs')}
                          className="flex-1 inline-flex items-center justify-center gap-1.5 px-2.5 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800 text-zinc-700 dark:text-zinc-300 cursor-pointer"
                        >
                          <ScrollText className="w-3.5 h-3.5 shrink-0" />
                          <span>查看日志</span>
                        </button>
                        <button
                          onClick={() => onOpenContainer(proj, c.id, 'env')}
                          className="flex-1 inline-flex items-center justify-center gap-1.5 px-2.5 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800 text-zinc-700 dark:text-zinc-300 cursor-pointer"
                        >
                          <FileText className="w-3.5 h-3.5 shrink-0" />
                          <span>环境变量</span>
                        </button>
                      </>
                    )}
                  </div>
                )}
              </div>
            )
          })
        )}
      </div>

      {/* Desktop Table */}
      <div className="hidden @min-[66rem]:block rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900/50 overflow-hidden">
        <div className="overflow-x-auto">
          <table className="w-full text-left text-xs">
            <thead className="bg-zinc-50 dark:bg-zinc-900 border-b border-zinc-200 dark:border-zinc-800 text-zinc-500 dark:text-zinc-400">
              <tr>
                {showNodeBadge && <th className="py-2.5 px-3.5 font-medium whitespace-nowrap">服务器</th>}
                <th className="py-2.5 px-3.5 font-medium whitespace-nowrap">容器名</th>
                <th className="py-2.5 px-3.5 font-medium whitespace-nowrap">状态</th>
                <th className="py-2.5 px-3.5 font-medium whitespace-nowrap">
                  <button
                    type="button"
                    onClick={() => toggleSort('memory')}
                    className="inline-flex items-center gap-1 hover:text-zinc-900 dark:hover:text-zinc-100 cursor-pointer"
                  >
                    <span>内存</span>
                    {renderSortIcon('memory')}
                  </button>
                </th>
                <th className="py-2.5 px-3.5 font-medium whitespace-nowrap">
                  <button
                    type="button"
                    onClick={() => toggleSort('cpu')}
                    className="inline-flex items-center gap-1 hover:text-zinc-900 dark:hover:text-zinc-100 cursor-pointer"
                  >
                    <span>CPU</span>
                    {renderSortIcon('cpu')}
                  </button>
                </th>
                <th className="py-2.5 px-3.5 font-medium whitespace-nowrap">镜像</th>
                <th className="py-2.5 px-3.5 font-medium whitespace-nowrap">所属项目</th>
                <th className="py-2.5 px-3.5 font-medium whitespace-nowrap">端口 / 网络</th>
                <th className="py-2.5 px-3.5 font-medium whitespace-nowrap text-right">快捷查看</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/70">
              {!filtered.length && <tr><td colSpan={9} className="p-8 text-center text-zinc-500">{search ? '没有匹配的容器' : '暂无容器'}</td></tr>}
              {filtered.map((c) => {
                const cKey = `${c.node_id || 'local'}::${c.id}`
                const proj = projectByContainer.get(cKey)
                const node = nodeMap.get(c.node_id || 'local')
                const terminalReason = actionUnavailable(node, 'container')
                const logReason = actionUnavailable(node, 'logs')
                return (
                  <tr
                    key={cKey}
                    className="hover:bg-zinc-50/70 dark:hover:bg-zinc-800/30 transition-colors"
                  >
                    {showNodeBadge && (
                      <td className="py-3 px-3.5 whitespace-nowrap">
                        <button
                          type="button"
                          onClick={() => c.node_id && onSelectNode?.(c.node_id)}
                          className="inline-flex items-center gap-1 text-[11px] px-2 py-0.5 rounded bg-indigo-50 dark:bg-indigo-500/15 text-indigo-700 dark:text-indigo-300 hover:bg-indigo-100 dark:hover:bg-indigo-500/25 font-medium cursor-pointer whitespace-nowrap"
                        >
                          <Server className="w-3 h-3 shrink-0" />
                          <span>{c.node_name || c.node_id || 'local'}</span>
                        </button>
                      </td>
                    )}
                    <td className="py-3 px-3.5 font-mono font-medium text-zinc-900 dark:text-zinc-100 whitespace-nowrap">
                      <div>{c.name}</div>
                      <div className="text-[10px] text-zinc-400 font-normal">{c.short_id}</div>
                    </td>
                    <td className="py-3 px-3.5 whitespace-nowrap">
                      <div className="flex items-center gap-1.5">
                        <span
                          className={`w-2 h-2 rounded-full shrink-0 ${
                            node?.online && c.state === 'running' ? 'bg-emerald-500' : 'bg-zinc-400'
                          }`}
                        />
                        <span className="text-zinc-700 dark:text-zinc-300">{node?.online ? c.status : '离线 · 缓存'}</span>
                      </div>
                      {c.restart_count > 0 && (
                        <div className="text-[10px] text-amber-600 dark:text-amber-400 mt-0.5">
                          重启 {c.restart_count} 次
                        </div>
                      )}
                    </td>
                    <td
                      className="py-3 px-3.5 font-mono whitespace-nowrap text-zinc-700 dark:text-zinc-200"
                      title={formatMemTooltip(c.mem_bytes, c.mem_limit, nodeMemTotals[c.node_id || 'local'])}
                    >
                      {c.state === 'running' && c.mem_bytes ? (
                        <span>{formatBytes(c.mem_bytes)}</span>
                      ) : (
                        <span className="text-zinc-400">-</span>
                      )}
                    </td>
                    <td className="py-3 px-3.5 font-mono whitespace-nowrap text-zinc-700 dark:text-zinc-200">
                      {c.state === 'running' && c.cpu_percent !== undefined ? (
                        <span>{formatCPU(c.cpu_percent)}</span>
                      ) : (
                        <span className="text-zinc-400">-</span>
                      )}
                    </td>
                    <td className="py-3 px-3.5 font-mono text-zinc-600 dark:text-zinc-400 max-w-[220px] truncate" title={c.image}>
                      {c.image}
                    </td>
                    <td className="py-3 px-3.5 text-zinc-600 dark:text-zinc-300 whitespace-nowrap">
                      {c.compose_project || '-'}
                    </td>
                    <td className="py-3 px-3.5 font-mono text-[11px] text-zinc-600 dark:text-zinc-400 space-y-0.5 whitespace-nowrap">
                      {c.ports.slice(0, 3).map((p, idx) => (
                        <div key={idx}>
                          {p.public_port
                            ? `${p.ip || '0.0.0.0'}:${p.public_port}→${p.private_port}/${p.type}`
                            : `${p.private_port}/${p.type}`}
                        </div>
                      ))}
                      {c.networks.map((n) => (
                        <div key={n.name} className="text-zinc-400">
                          {n.name}: {n.ip_address || '-'}
                        </div>
                      ))}
                    </td>
                    <td className="py-3 px-3.5 text-right whitespace-nowrap">
                      {(proj || (onOpenTerminal && c.state === 'running')) && (
                        <div className="inline-flex items-center gap-1.5">
                          {onOpenTerminal && c.state === 'running' && (
                            <button
                              disabled={!!terminalReason} title={terminalReason || '打开容器交互终端'} onClick={() => onOpenTerminal(c)}

                              className="inline-flex items-center gap-1 px-2 py-1 rounded-md border border-emerald-200 dark:border-emerald-500/30 bg-emerald-50/60 dark:bg-emerald-500/10 hover:bg-emerald-100 dark:hover:bg-emerald-500/20 text-emerald-700 dark:text-emerald-300 cursor-pointer whitespace-nowrap"
                            >
                              <Terminal className="w-3 h-3 shrink-0" />
                              终端
                            </button>
                          )}
                          {proj && (
                            <>
                              <button
                                disabled={!!logReason} title={logReason || '查看日志'} onClick={() => onOpenContainer(proj, c.id, 'logs')}
                                className="inline-flex items-center gap-1 px-2 py-1 rounded-md border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800 text-zinc-700 dark:text-zinc-300 cursor-pointer whitespace-nowrap"
                              >
                                <ScrollText className="w-3 h-3 shrink-0" />
                                日志
                              </button>
                              <button
                                onClick={() => onOpenContainer(proj, c.id, 'env')}
                                className="inline-flex items-center gap-1 px-2 py-1 rounded-md border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800 text-zinc-700 dark:text-zinc-300 cursor-pointer whitespace-nowrap"
                              >
                                <FileText className="w-3 h-3 shrink-0" />
                                Env
                              </button>
                            </>
                          )}
                        </div>
                      )}
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      </div>
    </div>
  )
}
