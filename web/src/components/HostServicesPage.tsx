import { useEffect, useMemo, useState } from 'react'
import { ArrowDown, ArrowUp, ArrowUpDown } from 'lucide-react'
import { api, formatBytes, formatCPU, formatMemTooltip } from '../api'
import type { HostServicesData, NodeView } from '../types'

interface HostServicesPageProps {
  nodeId: string
  nodes: NodeView[]
  onSelectNode: (id: string) => void
  search: string
  refreshTick: number
}

export function HostServicesPage({
  nodeId,
  nodes,
  onSelectNode,
  search,
  refreshTick,
}: HostServicesPageProps) {
  const effectiveNodeId = useMemo(() => {
    if (nodeId !== 'all') return nodeId
    return nodes.find((n) => n.online)?.id || nodes[0]?.id || 'local'
  }, [nodeId, nodes])

  const effectiveNode = useMemo(
    () => nodes.find((n) => n.id === effectiveNodeId) || null,
    [nodes, effectiveNodeId]
  )

  const [data, setData] = useState<HostServicesData | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [subTab, setSubTab] = useState<'ports' | 'systemd' | 'pm2'>('ports')
  const [systemdFilter, setSystemdFilter] = useState<'active' | 'failed' | 'all'>('active')
  const [portSort, setPortSort] = useState<{ field: 'default' | 'memory' | 'cpu'; dir: 'desc' | 'asc' }>({
    field: 'default',
    dir: 'desc',
  })
  const [systemdSort, setSystemdSort] = useState<{ field: 'default' | 'memory' | 'cpu'; dir: 'desc' | 'asc' }>({
    field: 'default',
    dir: 'desc',
  })

  const toggleSort = (
    setter: React.Dispatch<React.SetStateAction<{ field: 'default' | 'memory' | 'cpu'; dir: 'desc' | 'asc' }>>,
    field: 'memory' | 'cpu'
  ) => {
    setter((prev) => {
      if (prev.field !== field) return { field, dir: 'desc' }
      if (prev.dir === 'desc') return { field, dir: 'asc' }
      return { field: 'default', dir: 'desc' }
    })
  }

  const renderSortIcon = (
    state: { field: 'default' | 'memory' | 'cpu'; dir: 'desc' | 'asc' },
    field: 'memory' | 'cpu'
  ) => {
    if (state.field !== field) return <ArrowUpDown className="w-3 h-3 opacity-45" />
    return state.dir === 'desc' ? (
      <ArrowDown className="w-3 h-3 text-indigo-600 dark:text-indigo-400" />
    ) : (
      <ArrowUp className="w-3 h-3 text-indigo-600 dark:text-indigo-400" />
    )
  }

  const hostMemTotal = effectiveNode?.host?.mem_total_bytes

  useEffect(() => {
    if (!effectiveNodeId) return
    setLoading(true)
    setError('')
    api
      .getNodeHostServices(effectiveNodeId)
      .then((res) => {
        setData(res)
        setError('')
      })
      .catch((err) => {
        setData(null)
        setError(String(err))
      })
      .finally(() => setLoading(false))
  }, [effectiveNodeId, refreshTick])

  const q = search.trim().toLowerCase()

  const ports = useMemo(() => {
    const raw = data?.listening_ports || []
    const list = !q
      ? raw
      : raw.filter((p) =>
          `${p.port} ${p.address} ${p.process} ${p.systemd_service || ''} ${p.cmdline || ''} ${p.cwd || ''}`
            .toLowerCase()
            .includes(q)
        )
    if (portSort.field === 'default') return list
    const dir = portSort.dir === 'desc' ? -1 : 1
    return [...list].sort((a, b) => {
      if (portSort.field === 'memory') {
        const diff = (a.mem_bytes || 0) - (b.mem_bytes || 0)
        return diff !== 0 ? diff * dir : a.port - b.port
      }
      const diff = (a.cpu_percent ?? -1) - (b.cpu_percent ?? -1)
      return diff !== 0 ? diff * dir : (b.mem_bytes || 0) - (a.mem_bytes || 0)
    })
  }, [data, q, portSort])

  const systemd = useMemo(() => {
    const raw = data?.systemd || []
    const list = raw.filter((s) => {
      if (systemdFilter === 'active' && s.active_state !== 'active') return false
      if (systemdFilter === 'failed' && s.active_state !== 'failed') return false
      if (!q) return true
      return `${s.name} ${s.description} ${s.sub_state}`.toLowerCase().includes(q)
    })
    if (systemdSort.field === 'default') return list
    const dir = systemdSort.dir === 'desc' ? -1 : 1
    return [...list].sort((a, b) => {
      if (systemdSort.field === 'memory') {
        const diff = (a.mem_bytes || 0) - (b.mem_bytes || 0)
        return diff !== 0 ? diff * dir : a.name.localeCompare(b.name)
      }
      const diff = (a.cpu_percent ?? -1) - (b.cpu_percent ?? -1)
      return diff !== 0 ? diff * dir : (b.mem_bytes || 0) - (a.mem_bytes || 0)
    })
  }, [data, systemdFilter, q, systemdSort])

  const pm2 = useMemo(() => {
    const list = data?.pm2 || []
    if (!q) return list
    return list.filter((p) => `${p.name} ${p.script || ''} ${p.cwd || ''}`.toLowerCase().includes(q))
  }, [data, q])

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <div className="flex items-center gap-2">
            <h1 className="text-lg font-semibold tracking-tight">宿主机服务与监听端口</h1>
            {effectiveNode && (
              <span className="text-xs px-2 py-0.5 rounded-md bg-indigo-50 dark:bg-indigo-500/15 text-indigo-700 dark:text-indigo-300 font-medium">
                {effectiveNode.name}
              </span>
            )}
          </div>
          <p className="text-xs text-zinc-500 dark:text-zinc-400 mt-0.5">
            查看宿主机开放的 TCP/UDP 端口、systemd 服务与 PM2 进程
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {nodeId === 'all' && nodes.length > 1 && (
            <select
              value={effectiveNodeId}
              onChange={(e) => onSelectNode(e.target.value)}
              className="rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 px-2.5 py-1.5 text-xs cursor-pointer"
            >
              {nodes.map((n) => (
                <option key={n.id} value={n.id}>
                  {n.online ? '● ' : '○ '}
                  {n.name}
                </option>
              ))}
            </select>
          )}
          <div className="flex items-center gap-1 p-1 rounded-lg bg-zinc-100 dark:bg-zinc-900 border border-zinc-200 dark:border-zinc-800 text-xs max-w-full overflow-x-auto no-scrollbar">
          {(
            [
              { id: 'ports', label: '监听端口', count: data?.listening_ports.length ?? 0 },
              { id: 'systemd', label: 'systemd 服务', count: data?.systemd.length ?? 0 },
              { id: 'pm2', label: 'PM2 进程', count: data?.pm2.length ?? 0 },
            ] as const
          ).map((t) => (
            <button
              key={t.id}
              onClick={() => setSubTab(t.id)}
              className={`px-2.5 py-1 rounded-md transition-colors cursor-pointer ${
                subTab === t.id
                  ? 'bg-white dark:bg-zinc-800 text-zinc-900 dark:text-zinc-100 font-medium shadow-2xs'
                  : 'text-zinc-500 dark:text-zinc-400 hover:text-zinc-900 dark:hover:text-zinc-200'
              }`}
            >
              {t.label}
              <span className="ml-1 font-mono text-[11px] opacity-70">{t.count}</span>
            </button>
          ))}
        </div>
        </div>
      </div>

      {error ? (
        <div className="rounded-xl border border-rose-200 dark:border-rose-500/30 bg-rose-50 dark:bg-rose-500/10 p-6 text-center text-xs text-rose-600 dark:text-rose-400">
          {error}
        </div>
      ) : loading && !data ? (
        <div className="p-8 text-center text-xs text-zinc-500">采集宿主机服务信息中...</div>
      ) : subTab === 'ports' ? (
        <div className="space-y-3">
          {/* Mobile Sort Bar */}
          <div className="flex md:hidden items-center gap-1.5 text-xs">
            <span className="text-zinc-400">排序:</span>
            <button
              type="button"
              onClick={() => toggleSort(setPortSort, 'memory')}
              className={`inline-flex items-center gap-1 px-2.5 py-1 rounded-md border cursor-pointer ${
                portSort.field === 'memory'
                  ? 'border-indigo-500 bg-indigo-50 text-indigo-700 dark:bg-indigo-500/15 dark:text-indigo-300'
                  : 'border-zinc-200 dark:border-zinc-800 text-zinc-500'
              }`}
            >
              <span>内存</span>
              {renderSortIcon(portSort, 'memory')}
            </button>
            <button
              type="button"
              onClick={() => toggleSort(setPortSort, 'cpu')}
              className={`inline-flex items-center gap-1 px-2.5 py-1 rounded-md border cursor-pointer ${
                portSort.field === 'cpu'
                  ? 'border-indigo-500 bg-indigo-50 text-indigo-700 dark:bg-indigo-500/15 dark:text-indigo-300'
                  : 'border-zinc-200 dark:border-zinc-800 text-zinc-500'
              }`}
            >
              <span>CPU</span>
              {renderSortIcon(portSort, 'cpu')}
            </button>
          </div>

          {/* Mobile Ports Cards */}
          <div className="md:hidden space-y-2.5">
            {ports.length === 0 ? (
              <div className="rounded-xl border border-dashed border-zinc-300 dark:border-zinc-800 p-8 text-center text-xs text-zinc-500">
                没有匹配的监听端口
              </div>
            ) : (
              ports.map((p, idx) => (
                <div
                  key={idx}
                  className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900/50 p-3.5 space-y-2 text-xs"
                >
                  <div className="flex items-start justify-between gap-2">
                    <div className="flex items-center gap-2 min-w-0">
                      <span className="font-mono font-semibold text-sm text-indigo-600 dark:text-indigo-400 shrink-0">
                        :{p.port}
                      </span>
                      <span className="uppercase font-mono text-[10px] px-1.5 py-0.5 rounded bg-zinc-100 dark:bg-zinc-800 text-zinc-600 dark:text-zinc-300 shrink-0">
                        {p.proto}
                      </span>
                      <span className="font-mono text-[11px] text-zinc-500 truncate">{p.address}</span>
                    </div>
                    <div className="font-mono text-[11px] text-zinc-700 dark:text-zinc-200 shrink-0">
                      <span>{p.process || '-'}</span>
                      {p.pid > 0 && <span className="text-zinc-400 ml-1">#{p.pid}</span>}
                    </div>
                  </div>

                  <div className="flex flex-wrap items-center gap-1.5 text-[11px] font-mono">
                    {p.systemd_service && (
                      <span className="text-[10px] px-1.5 py-0.5 rounded bg-sky-50 dark:bg-sky-500/10 text-sky-700 dark:text-sky-300">
                        {p.systemd_service}.service
                      </span>
                    )}
                    <span className="px-2 py-0.5 rounded bg-zinc-100 dark:bg-zinc-800 text-zinc-700 dark:text-zinc-300">
                      内存: {p.mem_bytes ? formatBytes(p.mem_bytes) : '-'}
                    </span>
                    <span className="px-2 py-0.5 rounded bg-zinc-100 dark:bg-zinc-800 text-zinc-700 dark:text-zinc-300">
                      CPU: {p.cpu_percent !== undefined ? formatCPU(p.cpu_percent) : '-'}
                    </span>
                  </div>

                  {(p.cwd || p.cmdline) && (
                    <div className="font-mono text-[11px] text-zinc-500 dark:text-zinc-400 space-y-0.5 pt-1.5 border-t border-zinc-100 dark:border-zinc-800/70">
                      {p.cwd && <div className="break-all text-zinc-700 dark:text-zinc-300">{p.cwd}</div>}
                      {p.cmdline && <div className="break-all opacity-75">{p.cmdline}</div>}
                    </div>
                  )}
                </div>
              ))
            )}
          </div>

          {/* Desktop Ports Table */}
          <div className="hidden md:block rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900/50 overflow-hidden">
          <div className="overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead className="bg-zinc-50 dark:bg-zinc-900 border-b border-zinc-200 dark:border-zinc-800 text-zinc-500 dark:text-zinc-400">
                <tr>
                  <th className="py-2.5 px-4 font-medium whitespace-nowrap">端口</th>
                  <th className="py-2.5 px-4 font-medium whitespace-nowrap">协议 / 监听地址</th>
                  <th className="py-2.5 px-4 font-medium whitespace-nowrap">进程 / 服务</th>
                  <th className="py-2.5 px-4 font-medium whitespace-nowrap">
                    <button
                      type="button"
                      onClick={() => toggleSort(setPortSort, 'memory')}
                      className="inline-flex items-center gap-1 hover:text-zinc-900 dark:hover:text-zinc-100 cursor-pointer"
                    >
                      <span>内存</span>
                      {renderSortIcon(portSort, 'memory')}
                    </button>
                  </th>
                  <th className="py-2.5 px-4 font-medium whitespace-nowrap">
                    <button
                      type="button"
                      onClick={() => toggleSort(setPortSort, 'cpu')}
                      className="inline-flex items-center gap-1 hover:text-zinc-900 dark:hover:text-zinc-100 cursor-pointer"
                    >
                      <span>CPU</span>
                      {renderSortIcon(portSort, 'cpu')}
                    </button>
                  </th>
                  <th className="py-2.5 px-4 font-medium whitespace-nowrap">工作目录 / 命令</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/70">
                {ports.map((p, idx) => (
                  <tr key={idx} className="hover:bg-zinc-50/70 dark:hover:bg-zinc-800/30">
                    <td className="py-2.5 px-4 font-mono font-semibold text-indigo-600 dark:text-indigo-400 whitespace-nowrap">
                      :{p.port}
                    </td>
                    <td className="py-2.5 px-4 font-mono text-zinc-600 dark:text-zinc-300 whitespace-nowrap">
                      <span className="uppercase text-[10px] px-1.5 py-0.5 rounded bg-zinc-100 dark:bg-zinc-800 mr-1.5">
                        {p.proto}
                      </span>
                      {p.address}
                    </td>
                    <td className="py-2.5 px-4 font-mono whitespace-nowrap">
                      <div>
                        <span className="text-zinc-900 dark:text-zinc-100">{p.process || '-'}</span>
                        {p.pid > 0 && <span className="text-zinc-400 ml-1.5">#{p.pid}</span>}
                      </div>
                      {p.systemd_service && (
                        <div className="mt-0.5">
                          <span className="inline-block text-[10px] px-1.5 py-0.5 rounded bg-sky-50 dark:bg-sky-500/10 text-sky-700 dark:text-sky-300">
                            {p.systemd_service}.service
                          </span>
                        </div>
                      )}
                    </td>
                    <td
                      className="py-2.5 px-4 font-mono whitespace-nowrap text-zinc-700 dark:text-zinc-200"
                      title={formatMemTooltip(p.mem_bytes, undefined, hostMemTotal)}
                    >
                      {p.mem_bytes ? formatBytes(p.mem_bytes) : <span className="text-zinc-400">-</span>}
                    </td>
                    <td className="py-2.5 px-4 font-mono whitespace-nowrap text-zinc-700 dark:text-zinc-200">
                      {p.cpu_percent !== undefined ? (
                        formatCPU(p.cpu_percent)
                      ) : (
                        <span className="text-zinc-400">-</span>
                      )}
                    </td>
                    <td className="py-2.5 px-4 font-mono text-[11px] text-zinc-500 dark:text-zinc-400 max-w-md">
                      {p.cwd && <div className="truncate text-zinc-700 dark:text-zinc-300">{p.cwd}</div>}
                      {p.cmdline && <div className="truncate opacity-75">{p.cmdline}</div>}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          </div>
        </div>
      ) : subTab === 'systemd' ? (
        <div className="space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
            <div className="flex flex-wrap items-center gap-1.5">
              {(['active', 'failed', 'all'] as const).map((f) => (
                <button
                  key={f}
                  onClick={() => setSystemdFilter(f)}
                  className={`px-2.5 py-1 rounded-md border cursor-pointer ${
                    systemdFilter === f
                      ? 'border-indigo-500 bg-indigo-50 text-indigo-700 dark:bg-indigo-500/15 dark:text-indigo-300'
                      : 'border-zinc-200 dark:border-zinc-800 text-zinc-500'
                  }`}
                >
                  {f === 'active' ? '运行中 (active)' : f === 'failed' ? '异常 (failed)' : '全部'}
                </button>
              ))}
            </div>

            <div className="flex md:hidden items-center gap-1.5">
              <button
                type="button"
                onClick={() => toggleSort(setSystemdSort, 'memory')}
                className={`inline-flex items-center gap-1 px-2 py-1 rounded-md border cursor-pointer ${
                  systemdSort.field === 'memory'
                    ? 'border-indigo-500 bg-indigo-50 text-indigo-700 dark:bg-indigo-500/15 dark:text-indigo-300'
                    : 'border-zinc-200 dark:border-zinc-800 text-zinc-500'
                }`}
              >
                <span>内存</span>
                {renderSortIcon(systemdSort, 'memory')}
              </button>
              <button
                type="button"
                onClick={() => toggleSort(setSystemdSort, 'cpu')}
                className={`inline-flex items-center gap-1 px-2 py-1 rounded-md border cursor-pointer ${
                  systemdSort.field === 'cpu'
                    ? 'border-indigo-500 bg-indigo-50 text-indigo-700 dark:bg-indigo-500/15 dark:text-indigo-300'
                    : 'border-zinc-200 dark:border-zinc-800 text-zinc-500'
                }`}
              >
                <span>CPU</span>
                {renderSortIcon(systemdSort, 'cpu')}
              </button>
            </div>
          </div>

          {/* Mobile Systemd Cards */}
          <div className="md:hidden space-y-2.5">
            {systemd.length === 0 ? (
              <div className="rounded-xl border border-dashed border-zinc-300 dark:border-zinc-800 p-8 text-center text-xs text-zinc-500">
                没有匹配的 systemd 服务
              </div>
            ) : (
              systemd.map((s) => (
                <div
                  key={s.name}
                  className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900/50 p-3.5 space-y-2 text-xs"
                >
                  <div className="flex items-start justify-between gap-2">
                    <span className="font-mono font-medium text-zinc-900 dark:text-zinc-100 break-all">
                      {s.name}
                    </span>
                    <span
                      className={`inline-flex items-center px-2 py-0.5 rounded-full text-[11px] font-mono shrink-0 ${
                        s.active_state === 'active'
                          ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-500/10 dark:text-emerald-400'
                          : s.active_state === 'failed'
                          ? 'bg-rose-50 text-rose-700 dark:bg-rose-500/10 dark:text-rose-400'
                          : 'bg-zinc-100 text-zinc-500 dark:bg-zinc-800 dark:text-zinc-400'
                      }`}
                    >
                      {s.active_state} ({s.sub_state})
                    </span>
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5 text-[11px] font-mono">
                    <span className="px-2 py-0.5 rounded bg-zinc-100 dark:bg-zinc-800 text-zinc-700 dark:text-zinc-300">
                      内存: {s.mem_bytes ? formatBytes(s.mem_bytes) : '-'}
                    </span>
                    <span className="px-2 py-0.5 rounded bg-zinc-100 dark:bg-zinc-800 text-zinc-700 dark:text-zinc-300">
                      CPU: {s.cpu_percent !== undefined ? formatCPU(s.cpu_percent) : '-'}
                    </span>
                  </div>
                  {s.description && (
                    <div className="text-[11px] text-zinc-500 dark:text-zinc-400">
                      {s.description}
                    </div>
                  )}
                </div>
              ))
            )}
          </div>

          {/* Desktop Systemd Table */}
          <div className="hidden md:block rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900/50 overflow-hidden">
            <div className="overflow-x-auto">
              <table className="w-full text-left text-xs">
                <thead className="bg-zinc-50 dark:bg-zinc-900 border-b border-zinc-200 dark:border-zinc-800 text-zinc-500 dark:text-zinc-400">
                  <tr>
                    <th className="py-2.5 px-4 font-medium whitespace-nowrap">服务名</th>
                    <th className="py-2.5 px-4 font-medium whitespace-nowrap">状态</th>
                    <th className="py-2.5 px-4 font-medium whitespace-nowrap">
                      <button
                        type="button"
                        onClick={() => toggleSort(setSystemdSort, 'memory')}
                        className="inline-flex items-center gap-1 hover:text-zinc-900 dark:hover:text-zinc-100 cursor-pointer"
                      >
                        <span>内存</span>
                        {renderSortIcon(systemdSort, 'memory')}
                      </button>
                    </th>
                    <th className="py-2.5 px-4 font-medium whitespace-nowrap">
                      <button
                        type="button"
                        onClick={() => toggleSort(setSystemdSort, 'cpu')}
                        className="inline-flex items-center gap-1 hover:text-zinc-900 dark:hover:text-zinc-100 cursor-pointer"
                      >
                        <span>CPU</span>
                        {renderSortIcon(systemdSort, 'cpu')}
                      </button>
                    </th>
                    <th className="py-2.5 px-4 font-medium whitespace-nowrap">描述</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/70">
                  {systemd.map((s) => (
                    <tr key={s.name} className="hover:bg-zinc-50/70 dark:hover:bg-zinc-800/30">
                      <td className="py-2.5 px-4 font-mono font-medium text-zinc-900 dark:text-zinc-100 whitespace-nowrap">
                        {s.name}
                      </td>
                      <td className="py-2.5 px-4 font-mono whitespace-nowrap">
                        <span
                          className={`inline-flex items-center px-2 py-0.5 rounded-full text-[11px] whitespace-nowrap ${
                            s.active_state === 'active'
                              ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-500/10 dark:text-emerald-400'
                              : s.active_state === 'failed'
                              ? 'bg-rose-50 text-rose-700 dark:bg-rose-500/10 dark:text-rose-400'
                              : 'bg-zinc-100 text-zinc-500 dark:bg-zinc-800 dark:text-zinc-400'
                          }`}
                        >
                          {s.active_state} ({s.sub_state})
                        </span>
                      </td>
                      <td
                        className="py-2.5 px-4 font-mono whitespace-nowrap text-zinc-700 dark:text-zinc-200"
                        title={formatMemTooltip(s.mem_bytes, undefined, hostMemTotal)}
                      >
                        {s.mem_bytes ? formatBytes(s.mem_bytes) : <span className="text-zinc-400">-</span>}
                      </td>
                      <td className="py-2.5 px-4 font-mono whitespace-nowrap text-zinc-700 dark:text-zinc-200">
                        {s.cpu_percent !== undefined ? (
                          formatCPU(s.cpu_percent)
                        ) : (
                          <span className="text-zinc-400">-</span>
                        )}
                      </td>
                      <td className="py-2.5 px-4 text-zinc-600 dark:text-zinc-400">{s.description}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        </div>
      ) : pm2.length === 0 ? (
        <div className="rounded-xl border border-dashed border-zinc-300 dark:border-zinc-800 p-10 text-center text-xs text-zinc-500">
          未检测到 PM2 或当前没有运行中的 PM2 进程
        </div>
      ) : (
        <>
          {/* Mobile PM2 Cards */}
          <div className="md:hidden space-y-2.5">
            {pm2.map((p) => (
              <div
                key={p.pm_id}
                className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900/50 p-3.5 space-y-2 text-xs"
              >
                <div className="flex items-center justify-between gap-2">
                  <span className="font-mono font-medium text-zinc-900 dark:text-zinc-100 truncate">
                    {p.name} <span className="text-zinc-400">#{p.pid}</span>
                  </span>
                  <span className="px-2 py-0.5 rounded-full text-[11px] bg-zinc-100 dark:bg-zinc-800 text-zinc-700 dark:text-zinc-300 shrink-0">
                    {p.status}
                  </span>
                </div>
                <div className="font-mono text-[11px] text-zinc-600 dark:text-zinc-300">
                  CPU: {p.cpu}% · 内存: {formatBytes(p.memory)}
                </div>
                {(p.cwd || p.script) && (
                  <div className="font-mono text-[11px] text-zinc-500 pt-1.5 border-t border-zinc-100 dark:border-zinc-800/70 space-y-0.5 break-all">
                    {p.cwd && <div>{p.cwd}</div>}
                    {p.script && <div className="opacity-70">{p.script}</div>}
                  </div>
                )}
              </div>
            ))}
          </div>

          {/* Desktop PM2 Table */}
          <div className="hidden md:block rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900/50 overflow-hidden">
          <div className="overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead className="bg-zinc-50 dark:bg-zinc-900 border-b border-zinc-200 dark:border-zinc-800 text-zinc-500 dark:text-zinc-400">
                <tr>
                  <th className="py-2.5 px-4 font-medium whitespace-nowrap">名称</th>
                  <th className="py-2.5 px-4 font-medium whitespace-nowrap">状态</th>
                  <th className="py-2.5 px-4 font-medium whitespace-nowrap">CPU / 内存</th>
                  <th className="py-2.5 px-4 font-medium whitespace-nowrap">目录 / 脚本</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/70">
                {pm2.map((p) => (
                  <tr key={p.pm_id}>
                    <td className="py-2.5 px-4 font-mono font-medium whitespace-nowrap">
                      {p.name} <span className="text-zinc-400">#{p.pid}</span>
                    </td>
                    <td className="py-2.5 px-4 whitespace-nowrap">{p.status}</td>
                    <td className="py-2.5 px-4 font-mono whitespace-nowrap">
                      {p.cpu}% / {formatBytes(p.memory)}
                    </td>
                    <td className="py-2.5 px-4 font-mono text-[11px] text-zinc-500">
                      <div>{p.cwd}</div>
                      <div className="opacity-70">{p.script}</div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          </div>
        </>
      )}
    </div>
  )
}
