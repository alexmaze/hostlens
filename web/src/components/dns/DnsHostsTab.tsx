import { Dialog } from '../Dialog'
import { useCallback, useEffect, useRef, useState } from 'react'
import {
  AlertTriangle,
  ArrowRight,
  CheckCircle2,
  HardDrive,
  Link2,
  Plus,
  RefreshCw,
  Server,
  Trash2,
  Upload,
  X,
} from 'lucide-react'
import { dnsApi, providerLabel } from '../../dns/api'
import type {
  DnsHost,
  DnsHostAddress,
  DnsHostImportRow,
  DnsHostMatchItem,
  DnsHostUsageRow,
  DnsRolloutPlan,
  DnsRolloutResult,
} from '../../dns/types'

interface DnsHostsTabProps {
  refreshTick: number
  search: string
  onOpenZone: (zoneId: string) => void
  onSelectNode?: (nodeId: string) => void
}

export function DnsHostsTab({ refreshTick, search, onOpenZone, onSelectNode }: DnsHostsTabProps) {
  const [hosts, setHosts] = useState<DnsHost[]>([])
  const [sourceFilter, setSourceFilter] = useState<'all' | 'node' | 'custom'>('all')
  const [loading, setLoading] = useState(false)
  const [selectedHost, setSelectedHost] = useState<DnsHost | null>(null)
  const [usage, setUsage] = useState<DnsHostUsageRow[]>([])
  const [error, setError] = useState('')

  // Create external host modal
  const [createOpen, setCreateOpen] = useState(false)
  const [newName, setNewName] = useState('')
  const [newIps, setNewIps] = useState('')
  const [newTags, setNewTags] = useState('')
  const [newRemark, setNewRemark] = useState('')

  // Add extra IP to selected host/node
  const [extraIp, setExtraIp] = useState('')

  // Batch paste import modal
  const [importOpen, setImportOpen] = useState(false)
  const [importText, setImportText] = useState('')
  const [importPreview, setImportPreview] = useState<DnsHostImportRow[] | null>(null)

  // IP match modal
  const [matchOpen, setMatchOpen] = useState(false)
  const [matches, setMatches] = useState<DnsHostMatchItem[]>([])
  const [selectedMatches, setSelectedMatches] = useState<Record<string, string>>({})

  // Rollout modal
  const [rolloutTarget, setRolloutTarget] = useState<{
    host: DnsHost
    addr: DnsHostAddress
  } | null>(null)
  const [rolloutNewIp, setRolloutNewIp] = useState('')
  const [rolloutPlan, setRolloutPlan] = useState<DnsRolloutPlan | null>(null)
  const [rolloutResult, setRolloutResult] = useState<DnsRolloutResult | null>(null)
  const [rolloutBusy, setRolloutBusy] = useState(false)

  const lastRequest = useRef(0)
  const loadHosts = useCallback(async () => {
    const request = ++lastRequest.current
    setError('')
    setLoading(true)
    try {
      const list = await dnsApi.listHosts({
        q: search.trim() || undefined,
        source: sourceFilter === 'all' ? undefined : sourceFilter,
      })
      if (request !== lastRequest.current) return
      setHosts(list || [])
      if (selectedHost) {
        const updated = (list || []).find((h) => h.id === selectedHost.id)
        if (updated) setSelectedHost(updated)
      }
    } catch (err) {
      if (request === lastRequest.current) setError(err instanceof Error ? err.message : '加载主机列表失败')
    } finally {
      if (request === lastRequest.current) setLoading(false)
    }
  }, [search, sourceFilter, selectedHost?.id])

  useEffect(() => {
    loadHosts()
  }, [loadHosts, refreshTick])

  const openHostDetail = async (h: DnsHost) => {
    setSelectedHost(h)
    setExtraIp('')
    try {
      const rows = await dnsApi.getHostUsage(h.id)
      setUsage(rows || [])
    } catch {
      setUsage([])
    }
  }

  const handleCreateHost = async (e: React.FormEvent) => {
    e.preventDefault()
    setError('')
    const ips = newIps
      .split(/[\s,]+/)
      .map((s) => s.trim())
      .filter(Boolean)
    if (ips.length === 0) {
      setError('请至少输入一个 IP 地址')
      return
    }
    try {
      await dnsApi.createHost({
        name: newName.trim(),
        remark: newRemark.trim(),
        tags: newTags
          .split(/[,，]/)
          .map((t) => t.trim())
          .filter(Boolean),
        addresses: ips.map((ip, i) => ({ ip, isPrimary: i === 0 })),
      })
      setCreateOpen(false)
      setNewName('')
      setNewIps('')
      setNewTags('')
      setNewRemark('')
      loadHosts()
    } catch (err) {
      setError(err instanceof Error ? err.message : '创建主机失败')
    }
  }

  const handleDeleteHost = async (h: DnsHost) => {
    if (!confirm(`确定删除外部主机「${h.name}」？`)) return
    try {
      await dnsApi.deleteHost(h.id, false)
      if (selectedHost?.id === h.id) setSelectedHost(null)
      loadHosts()
    } catch (err) {
      const msg = err instanceof Error ? err.message : '删除失败'
      if (msg.includes('绑定') && confirm(`${msg}\n\n是否强制删除（同时解除本地绑定，不删云端记录）？`)) {
        await dnsApi.deleteHost(h.id, true)
        if (selectedHost?.id === h.id) setSelectedHost(null)
        loadHosts()
      } else {
        setError(msg)
      }
    }
  }

  const handleAddExtraIp = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!selectedHost || !extraIp.trim()) return
    setError('')
    try {
      const updated = await dnsApi.addHostAddress(selectedHost.id, { ip: extraIp.trim() })
      setSelectedHost(updated)
      setExtraIp('')
      loadHosts()
    } catch (err) {
      setError(err instanceof Error ? err.message : '添加 IP 失败')
    }
  }

  const handleRemoveAddress = async (hostId: string, addrId: string) => {
    setError('')
    try {
      const updated = await dnsApi.removeHostAddress(hostId, addrId)
      setSelectedHost(updated)
      loadHosts()
    } catch (err) {
      setError(err instanceof Error ? err.message : '移除 IP 失败')
    }
  }

  const handlePreviewImport = async () => {
    try {
      const rows = await dnsApi.previewHostImport(importText)
      setImportPreview(rows)
    } catch (err) {
      setError(err instanceof Error ? err.message : '预览失败')
    }
  }

  const handleConfirmImport = async () => {
    try {
      await dnsApi.confirmHostImport(importText)
      setImportOpen(false)
      setImportText('')
      setImportPreview(null)
      loadHosts()
    } catch (err) {
      setError(err instanceof Error ? err.message : '导入失败')
    }
  }

  const openMatchModal = async () => {
    setMatchOpen(true)
    setError('')
    try {
      const items = await dnsApi.getHostMatchSuggestions()
      setMatches(items || [])
      const defaults: Record<string, string> = {}
      for (const m of items || []) {
        if (!m.ambiguous && m.candidates.length === 1) {
          defaults[`${m.zoneId}:${m.remoteId}`] = m.candidates[0].addressId
        }
      }
      setSelectedMatches(defaults)
    } catch (err) {
      setError(err instanceof Error ? err.message : '扫描匹配失败')
    }
  }

  const handleBindMatches = async () => {
    const payload = Object.entries(selectedMatches)
      .filter(([, addrId]) => Boolean(addrId))
      .map(([key, addressId]) => {
        const [zoneId, remoteId] = key.split(':')
        return { zoneId, remoteId, addressId }
      })
    if (payload.length === 0) return
    try {
      await dnsApi.bindHostMatches(payload)
      setMatchOpen(false)
      loadHosts()
    } catch (err) {
      setError(err instanceof Error ? err.message : '批量绑定失败')
    }
  }

  const openRollout = (host: DnsHost, addr: DnsHostAddress) => {
    setRolloutTarget({ host, addr })
    setRolloutNewIp(addr.autoCollected ? '' : addr.ip)
    setRolloutPlan(null)
    setRolloutResult(null)
  }

  const handlePlanRollout = async () => {
    if (!rolloutTarget) return
    setRolloutBusy(true)
    setError('')
    try {
      const plan = await dnsApi.planRollout(
        rolloutTarget.host.id,
        rolloutTarget.addr.id,
        rolloutNewIp.trim()
      )
      setRolloutPlan(plan)
    } catch (err) {
      setError(err instanceof Error ? err.message : '生成同步计划失败')
    } finally {
      setRolloutBusy(false)
    }
  }

  const handleApplyRollout = async () => {
    if (!rolloutTarget || !rolloutPlan) return
    setRolloutBusy(true)
    setError('')
    try {
      const res = await dnsApi.applyRollout(
        rolloutTarget.host.id,
        rolloutTarget.addr.id,
        rolloutPlan.newIp,
        rolloutPlan.affectedCount
      )
      setRolloutResult(res)
      loadHosts()
      if (selectedHost) {
        const rows = await dnsApi.getHostUsage(selectedHost.id)
        setUsage(rows || [])
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : '执行同步失败')
    } finally {
      setRolloutBusy(false)
    }
  }

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-1.5">
          {(['all', 'node', 'custom'] as const).map((s) => (
            <button
              key={s}
              type="button"
              onClick={() => setSourceFilter(s)}
              className={`px-2.5 py-1 rounded-lg text-xs font-medium cursor-pointer ${
                sourceFilter === s
                  ? 'bg-indigo-600 text-white'
                  : 'bg-zinc-100 dark:bg-zinc-800/80 text-zinc-600 dark:text-zinc-300 hover:bg-zinc-200 dark:hover:bg-zinc-800'
              }`}
            >
              {s === 'all' ? '全部主机' : s === 'node' ? 'HostLens 节点' : '外部主机'}
            </button>
          ))}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            onClick={openMatchModal}
            className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800 text-xs font-medium cursor-pointer"
          >
            <Link2 className="w-3.5 h-3.5 text-indigo-500" />
            按 IP 匹配记录
          </button>
          <button
            type="button"
            onClick={() => {
              setImportOpen(true)
              setImportPreview(null)
            }}
            className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800 text-xs font-medium cursor-pointer"
          >
            <Upload className="w-3.5 h-3.5" />
            批量导入
          </button>
          <button
            type="button"
            onClick={() => setCreateOpen(true)}
            className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium cursor-pointer"
          >
            <Plus className="w-3.5 h-3.5" />
            新增外部主机
          </button>
        </div>
      </div>

      {error && (
        <div className="rounded-lg border border-rose-300 dark:border-rose-500/30 bg-rose-50 dark:bg-rose-500/10 px-3 py-2 text-xs text-rose-700 dark:text-rose-300 flex items-center justify-between">
          <span>{error}</span>
          <button type="button" onClick={() => setError('')} className="cursor-pointer">
            <X className="w-3.5 h-3.5" />
          </button>
        </div>
      )}

      <div className="grid grid-cols-1 lg:grid-cols-3 gap-4">
        <div className="lg:col-span-2 space-y-2.5">
          {loading && hosts.length === 0 ? (
            <div className="p-8 text-center text-xs text-zinc-500">加载主机中...</div>
          ) : hosts.length === 0 ? (
            <div className="rounded-xl border border-dashed border-zinc-300 dark:border-zinc-800 p-8 text-center text-xs text-zinc-500">
              没有匹配的主机
            </div>
          ) : (
            hosts.map((h) => {
              const active = selectedHost?.id === h.id
              return (
                <div
                  key={h.id}
                  onClick={() => openHostDetail(h)}
                  className={`rounded-xl border p-3.5 cursor-pointer transition-colors ${
                    active
                      ? 'border-indigo-500 bg-indigo-50/40 dark:bg-indigo-500/10'
                      : 'border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900/50 hover:border-zinc-300 dark:hover:border-zinc-700'
                  }`}
                >
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0">
                      <div className="flex items-center gap-2 flex-wrap">
                        {h.source === 'node' ? (
                          <HardDrive className="w-4 h-4 text-indigo-500 shrink-0" />
                        ) : (
                          <Server className="w-4 h-4 text-zinc-500 shrink-0" />
                        )}
                        <span className="font-semibold text-sm">{h.name}</span>
                        <span
                          className={`px-1.5 py-0.5 rounded text-[10px] font-medium ${
                            h.source === 'node'
                              ? 'bg-indigo-50 dark:bg-indigo-500/15 text-indigo-700 dark:text-indigo-300'
                              : 'bg-zinc-100 dark:bg-zinc-800 text-zinc-600 dark:text-zinc-400'
                          }`}
                        >
                          {h.source === 'node' ? 'HostLens 节点' : '外部主机'}
                        </span>
                        {h.source === 'node' && (
                          <span
                            className={`w-2 h-2 rounded-full ${
                              h.online ? 'bg-emerald-500' : 'bg-zinc-400'
                            }`}
                            title={h.online ? '在线' : '离线'}
                          />
                        )}
                        {h.driftCount > 0 && (
                          <span className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded text-[10px] bg-amber-50 dark:bg-amber-500/15 text-amber-700 dark:text-amber-300 font-medium">
                            <AlertTriangle className="w-3 h-3" />
                            {h.driftCount} 条漂移
                          </span>
                        )}
                      </div>
                      {h.remark && (
                        <div className="text-xs text-zinc-500 mt-0.5 truncate">{h.remark}</div>
                      )}
                    </div>
                    <div className="flex items-center gap-2 shrink-0 text-xs">
                      <span className="px-2 py-0.5 rounded bg-zinc-100 dark:bg-zinc-800 text-zinc-600 dark:text-zinc-300">
                        {h.recordCount} 条解析
                      </span>
                      {h.source === 'custom' && (
                        <button
                          type="button"
                          onClick={(e) => {
                            e.stopPropagation()
                            handleDeleteHost(h)
                          }}
                          className="p-1 rounded hover:bg-rose-50 dark:hover:bg-rose-500/15 text-zinc-400 hover:text-rose-500 cursor-pointer"
                          title="删除外部主机"
                        >
                          <Trash2 className="w-3.5 h-3.5" />
                        </button>
                      )}
                    </div>
                  </div>

                  <div className="mt-2.5 flex flex-wrap gap-1.5">
                    {h.addresses.length === 0 ? (
                      <span className="text-[11px] text-zinc-400">暂无 IP（可点右侧补充）</span>
                    ) : (
                      h.addresses.map((a) => (
                        <span
                          key={a.id}
                          className="inline-flex items-center gap-1 px-2 py-0.5 rounded-md bg-zinc-100 dark:bg-zinc-800/90 text-[11px] font-mono"
                        >
                          <span>{a.ip}</span>
                          <span className="text-[10px] text-zinc-400">
                            {a.scope === 'PUBLIC' ? '公网' : '内网'}
                          </span>
                        </span>
                      ))
                    )}
                  </div>
                </div>
              )
            })
          )}
        </div>

        {/* Right Detail Panel */}
        <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900/50 p-4 space-y-4 h-fit">
          {!selectedHost ? (
            <div className="py-12 text-center text-xs text-zinc-500">
              选择节点或外部主机，查看 IP 地址、关联域名及同步操作
            </div>
          ) : (
            <>
              <div className="flex items-start justify-between gap-2">
                <div>
                  <h3 className="text-sm font-semibold">{selectedHost.name}</h3>
                  <div className="text-[11px] text-zinc-500 mt-0.5">
                    {selectedHost.source === 'node'
                      ? '自动同步自 HostLens 节点，可补充额外 IP（如 IPv6 / 弹性公网 IP）'
                      : '外部自定义主机'}
                  </div>
                </div>
                {selectedHost.source === 'node' && selectedHost.nodeId && onSelectNode && (
                  <button
                    type="button"
                    onClick={() => onSelectNode(selectedHost.nodeId!)}
                    className="text-[11px] text-indigo-600 dark:text-indigo-400 hover:underline cursor-pointer shrink-0"
                  >
                    查看节点 →
                  </button>
                )}
              </div>

              <div className="space-y-2">
                <div className="text-xs font-medium text-zinc-700 dark:text-zinc-300">IP 地址列表</div>
                {selectedHost.addresses.map((addr) => (
                  <div
                    key={addr.id}
                    className="rounded-lg border border-zinc-200 dark:border-zinc-800 p-2.5 flex items-center justify-between gap-2 text-xs"
                  >
                    <div className="min-w-0">
                      <div className="font-mono font-medium truncate">{addr.ip}</div>
                      <div className="text-[10px] text-zinc-400">
                        IPv{addr.version} · {addr.scope === 'PUBLIC' ? '公网' : '内网'}
                        {addr.autoCollected ? ' · 节点自动采集' : ' · 手动录入'}
                      </div>
                    </div>
                    <div className="flex items-center gap-1 shrink-0">
                      <button
                        type="button"
                        onClick={() => openRollout(selectedHost, addr)}
                        className="px-2 py-1 rounded bg-indigo-50 dark:bg-indigo-500/15 text-indigo-700 dark:text-indigo-300 hover:bg-indigo-100 dark:hover:bg-indigo-500/25 text-[11px] font-medium cursor-pointer"
                      >
                        {addr.autoCollected ? '同步漂移' : '改 IP 同步'}
                      </button>
                      {!addr.autoCollected && (
                        <button
                          type="button"
                          onClick={() => handleRemoveAddress(selectedHost.id, addr.id)}
                          className="p-1 rounded hover:bg-rose-50 dark:hover:bg-rose-500/15 text-zinc-400 hover:text-rose-500 cursor-pointer"
                          title="移除地址"
                        >
                          <Trash2 className="w-3.5 h-3.5" />
                        </button>
                      )}
                    </div>
                  </div>
                ))}

                <form onSubmit={handleAddExtraIp} className="flex gap-1.5 pt-1">
                  <input
                    value={extraIp}
                    onChange={(e) => setExtraIp(e.target.value)}
                    placeholder="补充新 IPv4 / IPv6..."
                    className="flex-1 rounded-lg border border-zinc-200 dark:border-zinc-700 bg-transparent px-2.5 py-1 text-xs font-mono focus:outline-none focus:ring-2 focus:ring-indigo-500/40"
                  />
                  <button
                    type="submit"
                    className="px-2.5 py-1 rounded-lg bg-zinc-900 dark:bg-zinc-100 text-white dark:text-zinc-900 text-xs font-medium cursor-pointer"
                  >
                    添加
                  </button>
                </form>
              </div>

              <div className="space-y-2 pt-2 border-t border-zinc-200 dark:border-zinc-800">
                <div className="text-xs font-medium text-zinc-700 dark:text-zinc-300">
                  指向该主机的 DNS 记录（{usage.length}）
                </div>
                {usage.length === 0 ? (
                  <div className="text-xs text-zinc-400 py-3 text-center">暂无绑定记录</div>
                ) : (
                  <div className="space-y-1.5 max-h-72 overflow-y-auto">
                    {usage.map((u) => (
                      <div
                        key={`${u.zoneId}:${u.remoteId}`}
                        onClick={() => onOpenZone(u.zoneId)}
                        className="rounded-lg border border-zinc-200 dark:border-zinc-800 p-2 text-xs hover:bg-zinc-50 dark:hover:bg-zinc-800/40 cursor-pointer"
                      >
                        <div className="flex items-center justify-between gap-2">
                          <span className="font-mono font-medium text-indigo-600 dark:text-indigo-400 truncate">
                            {u.fqdn}
                          </span>
                          <span className="px-1.5 py-0.5 rounded bg-zinc-100 dark:bg-zinc-800 text-[10px] font-mono">
                            {u.type}
                          </span>
                        </div>
                        <div className="mt-1 flex items-center justify-between text-[11px] text-zinc-500">
                          <span className="font-mono">{u.value}</span>
                          {u.drift !== 'NONE' && (
                            <span className="text-amber-600 dark:text-amber-400 font-medium">
                              {u.drift === 'VALUE_CHANGED' ? '值不一致' : '记录已删除'}
                            </span>
                          )}
                        </div>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            </>
          )}
        </div>
      </div>

      {/* Create External Host Modal */}
      {createOpen && (
        <Dialog aria-label="创建主机" onDismiss={() => setCreateOpen(false)} className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4">
          <div className="w-full max-w-md rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 shadow-xl">
            <div className="flex items-center justify-between px-4 py-3 border-b border-zinc-200 dark:border-zinc-800">
              <h3 className="text-sm font-semibold">新增外部主机</h3>
              <button type="button" onClick={() => setCreateOpen(false)} className="cursor-pointer">
                <X className="w-4 h-4" />
              </button>
            </div>
            <form onSubmit={handleCreateHost} className="p-4 space-y-3 text-xs">
              <div>
                <label className="block text-zinc-500 mb-1">主机名</label>
                <input
                  required
                  value={newName}
                  onChange={(e) => setNewName(e.target.value)}
                  placeholder="例如：home-nas / jp-edge-01"
                  className="w-full rounded-lg border border-zinc-200 dark:border-zinc-700 bg-transparent px-3 py-1.5"
                />
              </div>
              <div>
                <label className="block text-zinc-500 mb-1">IP 地址（多个用逗号或空格分隔）</label>
                <input
                  required
                  value={newIps}
                  onChange={(e) => setNewIps(e.target.value)}
                  placeholder="例如：1.2.3.4, 2408:8207::1"
                  className="w-full rounded-lg border border-zinc-200 dark:border-zinc-700 bg-transparent px-3 py-1.5 font-mono"
                />
              </div>
              <div>
                <label className="block text-zinc-500 mb-1">标签（逗号分隔，可选）</label>
                <input
                  value={newTags}
                  onChange={(e) => setNewTags(e.target.value)}
                  placeholder="nas, hk"
                  className="w-full rounded-lg border border-zinc-200 dark:border-zinc-700 bg-transparent px-3 py-1.5"
                />
              </div>
              <div>
                <label className="block text-zinc-500 mb-1">备注（可选）</label>
                <input
                  value={newRemark}
                  onChange={(e) => setNewRemark(e.target.value)}
                  className="w-full rounded-lg border border-zinc-200 dark:border-zinc-700 bg-transparent px-3 py-1.5"
                />
              </div>
              <div className="flex justify-end gap-2 pt-2">
                <button
                  type="button"
                  onClick={() => setCreateOpen(false)}
                  className="px-3 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-700 cursor-pointer"
                >
                  取消
                </button>
                <button
                  type="submit"
                  className="px-3 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white font-medium cursor-pointer"
                >
                  保存
                </button>
              </div>
            </form>
          </div>
        </Dialog>
      )}

      {/* Batch Import Modal */}
      {importOpen && (
        <Dialog aria-label="导入主机" onDismiss={() => setImportOpen(false)} className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4">
          <div className="w-full max-w-lg rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 shadow-xl">
            <div className="flex items-center justify-between px-4 py-3 border-b border-zinc-200 dark:border-zinc-800">
              <h3 className="text-sm font-semibold">批量导入外部主机</h3>
              <button type="button" onClick={() => setImportOpen(false)} className="cursor-pointer">
                <X className="w-4 h-4" />
              </button>
            </div>
            <div className="p-4 space-y-3 text-xs">
              <p className="text-zinc-500">
                每行一条，格式：<code className="font-mono">主机名 IP1,IP2 备注</code>
              </p>
              <textarea
                rows={6}
                value={importText}
                onChange={(e) => {
                  setImportText(e.target.value)
                  setImportPreview(null)
                }}
                placeholder={'edge-hk 1.2.3.4 香港边缘\nhome-nas 10.0.0.5,2408::1 家庭 NAS'}
                className="w-full rounded-lg border border-zinc-200 dark:border-zinc-700 bg-transparent p-2.5 font-mono"
              />
              {importPreview && (
                <div className="max-h-48 overflow-y-auto rounded-lg border border-zinc-200 dark:border-zinc-800 divide-y divide-zinc-200 dark:divide-zinc-800">
                  {importPreview.map((r) => (
                    <div key={r.line} className="px-2.5 py-1.5 flex items-center justify-between gap-2">
                      <div>
                        <span className="font-medium">{r.name || '(空)'}</span>{' '}
                        <span className="font-mono text-zinc-500">{r.ips?.join(', ')}</span>
                        {r.error && <span className="ml-2 text-rose-500">{r.error}</span>}
                      </div>
                      <span
                        className={`px-1.5 py-0.5 rounded text-[10px] ${
                          r.action === 'error'
                            ? 'bg-rose-50 text-rose-600'
                            : r.action === 'update'
                              ? 'bg-amber-50 text-amber-700'
                              : 'bg-emerald-50 text-emerald-700'
                        }`}
                      >
                        {r.action === 'error' ? '错误' : r.action === 'update' ? '合并更新' : '新建'}
                      </span>
                    </div>
                  ))}
                </div>
              )}
              <div className="flex justify-end gap-2">
                <button
                  type="button"
                  onClick={handlePreviewImport}
                  className="px-3 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-700 cursor-pointer"
                >
                  预览
                </button>
                <button
                  type="button"
                  disabled={!importPreview || importPreview.every((r) => r.action === 'error')}
                  onClick={handleConfirmImport}
                  className="px-3 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white font-medium disabled:opacity-40 cursor-pointer"
                >
                  确认导入
                </button>
              </div>
            </div>
          </div>
        </Dialog>
      )}

      {/* Match By IP Modal */}
      {matchOpen && (
        <Dialog aria-label="匹配记录" onDismiss={() => setMatchOpen(false)} className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4">
          <div className="w-full max-w-2xl rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 shadow-xl">
            <div className="flex items-center justify-between px-4 py-3 border-b border-zinc-200 dark:border-zinc-800">
              <h3 className="text-sm font-semibold">按 IP 扫描并批量绑定历史记录</h3>
              <button type="button" onClick={() => setMatchOpen(false)} className="cursor-pointer">
                <X className="w-4 h-4" />
              </button>
            </div>
            <div className="p-4 space-y-3 text-xs">
              {matches.length === 0 ? (
                <div className="py-8 text-center text-zinc-500">
                  未发现可按 IP 匹配的未绑定 A/AAAA 记录（请先同步域名记录）
                </div>
              ) : (
                <div className="max-h-96 overflow-y-auto divide-y divide-zinc-200 dark:divide-zinc-800 border border-zinc-200 dark:border-zinc-800 rounded-lg">
                  {matches.map((m) => {
                    const key = `${m.zoneId}:${m.remoteId}`
                    const chosen = selectedMatches[key] || ''
                    return (
                      <div key={key} className="p-2.5 flex flex-wrap items-center justify-between gap-2">
                        <div className="min-w-0">
                          <div className="font-mono font-medium">{m.fqdn}</div>
                          <div className="text-[11px] text-zinc-500">
                            {m.type} · <span className="font-mono">{m.value}</span> · {providerLabel(m.provider)}
                            {m.ambiguous && (
                              <span className="ml-1.5 text-amber-600">（多台主机共享此 IP，请手动选择）</span>
                            )}
                          </div>
                        </div>
                        <select
                          value={chosen}
                          onChange={(e) =>
                            setSelectedMatches((prev) => ({ ...prev, [key]: e.target.value }))
                          }
                          className="rounded-lg border border-zinc-200 dark:border-zinc-700 bg-white dark:bg-zinc-900 px-2 py-1 text-xs"
                        >
                          <option value="">不绑定</option>
                          {m.candidates.map((c) => (
                            <option key={c.addressId} value={c.addressId}>
                              {c.hostName} ({c.hostSource === 'node' ? '节点' : '外部'})
                            </option>
                          ))}
                        </select>
                      </div>
                    )
                  })}
                </div>
              )}
              <div className="flex justify-end gap-2">
                <button
                  type="button"
                  onClick={() => setMatchOpen(false)}
                  className="px-3 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-700 cursor-pointer"
                >
                  关闭
                </button>
                <button
                  type="button"
                  disabled={Object.values(selectedMatches).filter(Boolean).length === 0}
                  onClick={handleBindMatches}
                  className="px-3 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white font-medium disabled:opacity-40 cursor-pointer"
                >
                  绑定选中（{Object.values(selectedMatches).filter(Boolean).length}）
                </button>
              </div>
            </div>
          </div>
        </Dialog>
      )}

      {/* Rollout Modal */}
      {rolloutTarget && (
        <Dialog aria-label="同步 IP" onDismiss={() => !rolloutBusy && setRolloutTarget(null)} className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4">
          <div className="w-full max-w-xl rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 shadow-xl">
            <div className="flex items-center justify-between px-4 py-3 border-b border-zinc-200 dark:border-zinc-800">
              <h3 className="text-sm font-semibold">
                {rolloutTarget.addr.autoCollected ? '同步漂移记录到当前节点 IP' : '修改主机 IP 并同步到云端'}
              </h3>
              <button
                type="button"
                disabled={rolloutBusy}
                onClick={() => setRolloutTarget(null)}
                className="cursor-pointer"
              >
                <X className="w-4 h-4" />
              </button>
            </div>
            <div className="p-4 space-y-3 text-xs">
              <div className="flex items-center gap-2 text-zinc-600 dark:text-zinc-300">
                <span>主机：{rolloutTarget.host.name}</span>
                <span>·</span>
                <span className="font-mono">当前 IP：{rolloutTarget.addr.ip}</span>
              </div>

              {!rolloutTarget.addr.autoCollected && (
                <div>
                  <label className="block text-zinc-500 mb-1">新 IP 地址（IPv{rolloutTarget.addr.version}）</label>
                  <div className="flex gap-2">
                    <input
                      value={rolloutNewIp}
                      onChange={(e) => {
                        setRolloutNewIp(e.target.value)
                        setRolloutPlan(null)
                      }}
                      className="flex-1 rounded-lg border border-zinc-200 dark:border-zinc-700 bg-transparent px-3 py-1.5 font-mono"
                    />
                    <button
                      type="button"
                      disabled={rolloutBusy}
                      onClick={handlePlanRollout}
                      className="px-3 py-1.5 rounded-lg bg-zinc-900 dark:bg-zinc-100 text-white dark:text-zinc-900 font-medium cursor-pointer"
                    >
                      预览影响
                    </button>
                  </div>
                </div>
              )}

              {rolloutTarget.addr.autoCollected && !rolloutPlan && (
                <button
                  type="button"
                  disabled={rolloutBusy}
                  onClick={handlePlanRollout}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-indigo-600 text-white font-medium cursor-pointer"
                >
                  <RefreshCw className={`w-3.5 h-3.5 ${rolloutBusy ? 'animate-spin' : ''}`} />
                  检查受影响的漂移记录
                </button>
              )}

              {rolloutPlan && (
                <div className="space-y-2">
                  <div className="text-zinc-600 dark:text-zinc-300">
                    将更新 <strong>{rolloutPlan.affectedCount}</strong> 条云端解析记录至{' '}
                    <code className="font-mono text-indigo-600 dark:text-indigo-400">
                      {rolloutPlan.newIp}
                    </code>
                  </div>
                  {rolloutPlan.hasReadonly && (
                    <div className="rounded-lg bg-amber-50 dark:bg-amber-500/10 p-2 text-amber-700 dark:text-amber-300">
                      受影响记录中包含只读账号，无法执行批量更新。
                    </div>
                  )}
                  <div className="max-h-56 overflow-y-auto rounded-lg border border-zinc-200 dark:border-zinc-800 divide-y divide-zinc-200 dark:divide-zinc-800">
                    {rolloutPlan.items.length === 0 ? (
                      <div className="p-4 text-center text-zinc-500">所有绑定记录均已是目标 IP</div>
                    ) : (
                      rolloutPlan.items.map((it) => (
                        <div key={`${it.zoneId}:${it.remoteId}`} className="p-2 flex items-center justify-between gap-2">
                          <span className="font-mono font-medium">{it.fqdn}</span>
                          <span className="font-mono text-zinc-500 flex items-center gap-1">
                            {it.currentIp} <ArrowRight className="w-3 h-3" /> {it.newIp}
                          </span>
                        </div>
                      ))
                    )}
                  </div>
                </div>
              )}

              {rolloutResult && (
                <div className="rounded-lg border border-zinc-200 dark:border-zinc-800 p-3 space-y-2">
                  <div className="flex items-center gap-2 font-medium">
                    <CheckCircle2 className="w-4 h-4 text-emerald-500" />
                    完成：成功 {rolloutResult.succeeded} 条，失败 {rolloutResult.failed} 条
                    {rolloutResult.hostUpdated && '（主机 IP 已更新）'}
                  </div>
                  {rolloutResult.results
                    .filter((r) => !r.ok)
                    .map((r) => (
                      <div key={r.remoteId} className="text-rose-600 dark:text-rose-400">
                        {r.fqdn}: {r.errorMessage} {r.providerCode && `(${r.providerCode})`}
                      </div>
                    ))}
                </div>
              )}

              <div className="flex justify-end gap-2 pt-2">
                <button
                  type="button"
                  onClick={() => setRolloutTarget(null)}
                  className="px-3 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-700 cursor-pointer"
                >
                  关闭
                </button>
                {rolloutPlan && !rolloutResult && !rolloutPlan.hasReadonly && (
                  <button
                    type="button"
                    disabled={rolloutBusy}
                    onClick={handleApplyRollout}
                    className="px-3 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white font-medium disabled:opacity-40 cursor-pointer"
                  >
                    {rolloutBusy ? '逐条同步中...' : '确认执行同步'}
                  </button>
                )}
              </div>
            </div>
          </div>
        </Dialog>
      )}
    </div>
  )
}
