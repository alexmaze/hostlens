import { useEffect, useMemo, useRef, useState } from 'react'
import {
  AlertCircle,
  ArrowDownUp,
  ArrowUpCircle,
  Box,
  Check,
  CheckCircle2,
  Copy,
  Cpu,
  Edit3,
  FileCode2,
  FolderOpen,
  Globe,
  HardDrive,
  KeyRound,
  Layers,
  Loader2,
  MemoryStick,
  Network,
  Plus,
  RefreshCw,
  ShieldCheck,
  Server,
  Terminal,
  Trash2,
  X,
} from 'lucide-react'
import { NodePolicyPanel } from './NodePolicyPanel'
import { api, formatBytes, formatBytesPerSec, formatRelativeTime, formatUptime } from '../api'
import type { HubReleaseInfo, NodeView, UpgradeStatus } from '../types'

interface NodesPageProps {
  initialPolicyNode: NodeView | null
  onPolicyOpened: () => void
  nodes: NodeView[]
  search: string
  hubVersion: string
  hubCommit?: string
  hubBuildTime?: string
  publicUrl: string
  onSelectNode: (nodeId: string) => void
  onOpenFiles: (nodeId: string) => void
  onOpenTerminal: (node: NodeView) => void
  onNodesChanged: () => void
}

export function NodesPage({
  initialPolicyNode,
  onPolicyOpened,
  nodes,
  search,
  hubVersion,
  hubCommit,
  hubBuildTime,
  publicUrl,
  onSelectNode,
  onOpenFiles,
  onOpenTerminal,
  onNodesChanged,
}: NodesPageProps) {
  const [groupFilter, setGroupFilter] = useState<string>('all')
  const [showAddModal, setShowAddModal] = useState(false)
  const [editingNode, setEditingNode] = useState<NodeView | null>(initialPolicyNode)
  const [openPolicy, setOpenPolicy] = useState(!!initialPolicyNode)
  useEffect(() => {
    if (initialPolicyNode) onPolicyOpened()
  }, [initialPolicyNode, onPolicyOpened])
  const [installInfo, setInstallInfo] = useState<{
    title: string
    nodeName: string
    token: string
    command: string
  } | null>(null)
  const [legacyUpgradeNode, setLegacyUpgradeNode] = useState<NodeView | null>(null)
  const [deletingId, setDeletingId] = useState<string | null>(null)
  const [upgradingIds, setUpgradingIds] = useState<Record<string, boolean>>({})
  const [upgradingAll, setUpgradingAll] = useState(false)
  const [dismissedUpgrades, setDismissedUpgrades] = useState<Record<string, boolean>>({})
  const [actionError, setActionError] = useState('')
  const [actionNotice, setActionNotice] = useState('')

  const [hubRelease, setHubRelease] = useState<HubReleaseInfo | null>(null)
  const [checkingHubRelease, setCheckingHubRelease] = useState(false)
  const [hubUpgrading, setHubUpgrading] = useState(false)
  const [hubUpgradeStatus, setHubUpgradeStatus] = useState<UpgradeStatus | null>(null)

  const checkHubRelease = async (force = false) => {
    setCheckingHubRelease(true)
    try {
      const info = await api.getHubRelease(force)
      setHubRelease(info)
      if (info.upgrade) {
        setHubUpgradeStatus(info.upgrade)
      }
      if (force) {
        if (info.check_error) {
          setActionError(`检查 Hub 更新失败：${info.check_error}`)
        } else if (info.update_available && info.latest_version) {
          setActionNotice(`发现 Hub 新版本 v${info.latest_version}，可在本机 Hub 卡片一键更新`)
        } else if (info.latest_version) {
          setActionNotice(`当前 Hub v${info.current_version} 已是最新版本`)
        }
      }
    } catch (err) {
      if (force) {
        setActionError(`检查 Hub 更新失败：${String(err)}`)
      }
    } finally {
      setCheckingHubRelease(false)
    }
  }

  useEffect(() => {
    void checkHubRelease(false)
  }, [])

  // Poll Hub upgrade status while downloading/restarting, then wait for new version via /api/health
  useEffect(() => {
    const state = hubUpgradeStatus?.state
    if (state !== 'downloading' && state !== 'restarting') return

    let cancelled = false
    const targetVer = hubUpgradeStatus?.target_version || hubRelease?.latest_version || ''

    const timer = window.setInterval(async () => {
      if (cancelled) return
      if (state === 'downloading') {
        try {
          const info = await api.getHubRelease(false)
          if (cancelled) return
          setHubRelease(info)
          if (info.upgrade) {
            setHubUpgradeStatus(info.upgrade)
          }
        } catch {
          // Hub may have already started restarting
          if (!cancelled) {
            setHubUpgradeStatus((prev) =>
              prev
                ? {
                    ...prev,
                    state: 'restarting',
                    message: `Hub 正在重启至 v${targetVer || '最新版'}，等待服务恢复...`,
                    updated_at: new Date().toISOString(),
                  }
                : prev
            )
          }
        }
        return
      }

      // state === 'restarting': poll /api/health until Hub comes back up
      try {
        const health = await api.getHealth()
        if (cancelled) return
        if (!targetVer || health.version === targetVer) {
          setHubUpgradeStatus({
            state: 'success',
            target_version: health.version,
            message: `Hub 已更新至 v${health.version}，正在刷新页面...`,
            updated_at: new Date().toISOString(),
          })
          onNodesChanged()
          window.setTimeout(() => {
            window.location.reload()
          }, 1200)
        }
      } catch {
        // still restarting
      }
    }, 1500)

    return () => {
      cancelled = true
      window.clearInterval(timer)
    }
  }, [hubUpgradeStatus?.state, hubUpgradeStatus?.target_version, hubRelease?.latest_version, onNodesChanged])

  const handleUpgradeHub = async () => {
    const targetVer = hubRelease?.latest_version
    if (!targetVer) return
    if (
      !confirm(
        `确定要将本机 Hub 从 v${hubVersion} 更新至 v${targetVer} 吗？\n\n更新会自动下载并校验 amd64/arm64 二进制、更新 dist-bins/ 并重启 Hub 服务（预计中断 2~5 秒）。`
      )
    ) {
      return
    }
    setActionError('')
    setActionNotice('')
    setHubUpgrading(true)
    try {
      const res = await api.upgradeHub(hubRelease?.tag_name)
      setHubUpgradeStatus(res.upgrade)
    } catch (err) {
      setActionError(String(err))
    } finally {
      setHubUpgrading(false)
    }
  }

  const groups = useMemo(() => {
    const s = new Set<string>()
    for (const n of nodes) {
      if (n.group) s.add(n.group)
    }
    return Array.from(s).sort()
  }, [nodes])

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase()
    return nodes.filter((n) => {
      if (groupFilter !== 'all' && n.group !== groupFilter) return false
      if (!q) return true
      return [
        n.id,
        n.name,
        n.group,
        n.note,
        n.hostname || '',
        n.host?.public_ip || '',
        ...(n.tags || []),
      ]
        .join(' ')
        .toLowerCase()
        .includes(q)
    })
  }, [nodes, groupFilter, search])

  const summary = useMemo(() => {
    let online = 0
    let projects = 0
    let domains = 0
    let containers = 0
    let runningContainers = 0
    for (const n of nodes) {
      if (n.online) online++
      projects += n.counts.projects
      domains += n.counts.domains
      containers += n.counts.containers
      runningContainers += n.counts.running_containers
    }
    return {
      total: nodes.length,
      online,
      offline: nodes.length - online,
      projects,
      domains,
      containers,
      runningContainers,
    }
  }, [nodes])

  const autoUpdatableNodes = useMemo(
    () =>
      nodes.filter(
        (n) =>
          !n.is_local &&
          n.online &&
          n.update_available &&
          n.supports_self_upgrade &&
          n.upgrade?.state !== 'downloading' &&
          n.upgrade?.state !== 'restarting'
      ),
    [nodes]
  )

  const handleUpgradeNode = async (n: NodeView) => {
    setActionError('')
    setActionNotice('')
    setUpgradingIds((prev) => ({ ...prev, [n.id]: true }))
    try {
      await api.upgradeNode(n.id)
      onNodesChanged()
    } catch (err) {
      setActionError(String(err))
    } finally {
      setUpgradingIds((prev) => {
        const next = { ...prev }
        delete next[n.id]
        return next
      })
    }
  }

  const handleUpgradeAll = async () => {
    if (autoUpdatableNodes.length === 0) return
    if (
      !confirm(
        `确定要并发更新 ${autoUpdatableNodes.length} 台在线节点的 Agent 至 Hub v${hubVersion} 吗？`
      )
    ) {
      return
    }
    setActionError('')
    setActionNotice('')
    setUpgradingAll(true)
    try {
      const res = await api.upgradeAllNodes(autoUpdatableNodes.map(n => n.id))
      if (res.started.length > 0) {
        setActionNotice(`已向 ${res.started.length} 台节点下发更新任务，正在后台升级并重连...`)
      } else if (res.skipped.length > 0) {
        setActionError(
          `没有可自动更新的节点：${res.skipped.map((s) => `${s.name}(${s.reason})`).join('；')}`
        )
      }
      onNodesChanged()
    } catch (err) {
      setActionError(String(err))
    } finally {
      setUpgradingAll(false)
    }
  }

  const handleRotateToken = async (n: NodeView, revoke = false) => {
    const online = n.online && n.capabilities?.includes('rotate_v1') && !revoke
    const action = !n.enrolled ? '重新签发注册码' : online ? '在线轮换凭据并短暂重连' : '立即撤销凭据并要求在目标机重新注册'
    if (!confirm(`确定为「${n.name}」${action}？`)) return
    setActionError('')
    try {
      const res = n.enrolled ? await api.rotateNodeToken(n.id, !online) : await api.reissueEnrollment(n.id)
      if ('reconnecting' in res) {
        setActionNotice('凭据已轮换，等待 Agent 重新连接')
      } else {
        setInstallInfo({title: '重新注册', nodeName: n.name, token: res.enrollment_code, command: res.install_command})
      }
      onNodesChanged()
    } catch (err) {
      setActionError(String(err))
    }
  }

  const handleDeleteNode = async (n: NodeView) => {
    if (!confirm(`确定要删除节点「${n.name}」吗？该节点的离线快照与项目备注将一并清除。`)) {
      return
    }
    setDeletingId(n.id)
    setActionError('')
    try {
      await api.deleteNode(n.id)
      onNodesChanged()
    } catch (err) {
      setActionError(String(err))
    } finally {
      setDeletingId(null)
    }
  }

  return (
    <div className="space-y-5">
      {/* Header */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-lg font-semibold tracking-tight">服务器总览</h1>
          <p className="text-xs text-zinc-500 dark:text-zinc-400 mt-0.5">
            点击服务器卡片查看单机服务，或在「节点资源」中选择「全部服务器」跨机检索
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <button
            onClick={() => checkHubRelease(true)}
            disabled={checkingHubRelease}
            title={
              hubRelease?.checked_at
                ? `上次检查：${formatRelativeTime(hubRelease.checked_at)}`
                : '从 GitHub Releases 检查 Hub 新版本'
            }
            className="inline-flex items-center gap-1.5 px-3 py-2 rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 hover:bg-zinc-50 dark:hover:bg-zinc-800 text-zinc-700 dark:text-zinc-300 text-xs font-medium transition-colors cursor-pointer disabled:opacity-50"
          >
            <RefreshCw className={`w-3.5 h-3.5 ${checkingHubRelease ? 'animate-spin' : ''}`} />
            <span>检查更新</span>
          </button>
          {autoUpdatableNodes.length > 0 && (
            <button
              onClick={handleUpgradeAll}
              disabled={upgradingAll}
              className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-lg bg-amber-500 hover:bg-amber-600 text-white text-xs font-medium shadow-xs transition-colors cursor-pointer disabled:opacity-50"
            >
              {upgradingAll ? (
                <Loader2 className="w-3.5 h-3.5 animate-spin" />
              ) : (
                <ArrowUpCircle className="w-3.5 h-3.5" />
              )}
              <span>一键更新全部 ({autoUpdatableNodes.length})</span>
            </button>
          )}
          <button
            onClick={() => setShowAddModal(true)}
            className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-700 text-white text-xs font-medium shadow-xs transition-colors cursor-pointer"
          >
            <Plus className="w-3.5 h-3.5" />
            <span>添加服务器</span>
          </button>
        </div>
      </div>

      {actionNotice && (
        <div className="rounded-lg border border-indigo-200 dark:border-indigo-500/30 bg-indigo-50 dark:bg-indigo-500/10 px-3.5 py-2.5 text-xs text-indigo-700 dark:text-indigo-300 flex items-center justify-between">
          <span>{actionNotice}</span>
          <button onClick={() => setActionNotice('')} className="cursor-pointer">
            <X className="w-3.5 h-3.5" />
          </button>
        </div>
      )}

      {actionError && (
        <div className="rounded-lg border border-rose-200 dark:border-rose-500/30 bg-rose-50 dark:bg-rose-500/10 px-3.5 py-2.5 text-xs text-rose-700 dark:text-rose-300 flex items-center justify-between">
          <span>{actionError}</span>
          <button onClick={() => setActionError('')} className="cursor-pointer">
            <X className="w-3.5 h-3.5" />
          </button>
        </div>
      )}

      {/* Cluster KPI Strip */}
      <div className="grid grid-cols-2 sm:grid-cols-4 gap-3">
        <KpiCard
          icon={<Server className="w-4 h-4 text-indigo-500" />}
          label="节点状态"
          value={`${summary.online} / ${summary.total}`}
          sub={summary.offline > 0 ? `${summary.offline} 台离线` : '全部在线'}
        />
        <KpiCard
          icon={<Layers className="w-4 h-4 text-sky-500" />}
          label="全网项目"
          value={String(summary.projects)}
          sub="Compose / 宿主 / 工作区"
        />
        <KpiCard
          icon={<Globe className="w-4 h-4 text-emerald-500" />}
          label="对外域名"
          value={String(summary.domains)}
          sub="Caddy 路由汇总"
        />
        <KpiCard
          icon={<Box className="w-4 h-4 text-amber-500" />}
          label="容器运行"
          value={`${summary.runningContainers} / ${summary.containers}`}
          sub={hubVersion ? `Hub v${hubVersion}` : 'Hub'}
        />
      </div>

      {/* Group filter */}
      {groups.length > 1 && (
        <div className="flex flex-wrap items-center gap-1.5 text-xs">
          <button
            onClick={() => setGroupFilter('all')}
            className={`px-2.5 py-1 rounded-md border transition-colors cursor-pointer ${
              groupFilter === 'all'
                ? 'border-indigo-500 bg-indigo-50 text-indigo-700 dark:bg-indigo-500/15 dark:text-indigo-300 font-medium'
                : 'border-zinc-200 dark:border-zinc-800 text-zinc-500 hover:text-zinc-800 dark:hover:text-zinc-200'
            }`}
          >
            全部分组 ({nodes.length})
          </button>
          {groups.map((g) => (
            <button
              key={g}
              onClick={() => setGroupFilter(g)}
              className={`px-2.5 py-1 rounded-md border transition-colors cursor-pointer ${
                groupFilter === g
                  ? 'border-indigo-500 bg-indigo-50 text-indigo-700 dark:bg-indigo-500/15 dark:text-indigo-300 font-medium'
                  : 'border-zinc-200 dark:border-zinc-800 text-zinc-500 hover:text-zinc-800 dark:hover:text-zinc-200'
              }`}
            >
              {g} ({nodes.filter((n) => n.group === g).length})
            </button>
          ))}
        </div>
      )}

      {/* Node Cards */}
      {filtered.length === 0 ? (
        <div className="rounded-xl border border-dashed border-zinc-300 dark:border-zinc-800 p-12 text-center text-sm text-zinc-500">
          没有匹配的服务器节点
        </div>
      ) : (
        <div className="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-4">
          {filtered.map((n) => {
            const rootDisk = n.host?.disks?.[0]
            return (
              <div
                key={n.id}
                onClick={() => onSelectNode(n.id)}
                className="group rounded-xl border border-zinc-200 dark:border-zinc-800/90 bg-white dark:bg-zinc-900/50 hover:border-indigo-400/70 dark:hover:border-indigo-500/60 hover:shadow-sm transition-all p-4 flex flex-col justify-between gap-3.5 cursor-pointer"
              >
                <div className="space-y-3">
                  {/* Card Header */}
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-2">
                        <span
                          className={`w-2.5 h-2.5 rounded-full shrink-0 ${
                            n.online
                              ? 'bg-emerald-500 shadow-[0_0_0_3px_rgba(16,185,129,0.18)]'
                              : 'bg-zinc-400 dark:bg-zinc-600'
                          }`}
                          title={n.online ? '在线' : '离线'}
                        />
                        <h2 className="font-semibold text-sm truncate group-hover:text-indigo-600 dark:group-hover:text-indigo-400 transition-colors">
                          {n.name}
                        </h2>
                        {n.is_local && (
                          <span className="text-[10px] px-1.5 py-0.5 rounded bg-indigo-50 dark:bg-indigo-500/15 text-indigo-700 dark:text-indigo-300 font-medium shrink-0">
                            本机 Hub
                          </span>
                        )}
                      </div>
                      <div className="flex flex-wrap items-center gap-1.5 mt-1 text-[11px] font-mono text-zinc-500 dark:text-zinc-400">
                        <span>{n.host?.public_ip || n.hostname || n.id}</span>
                        {n.group && (
                          <span className="px-1.5 py-0.2 rounded bg-zinc-100 dark:bg-zinc-800 text-zinc-600 dark:text-zinc-400 font-sans">
                            {n.group}
                          </span>
                        )}
                        {n.is_local && (n.agent_version || hubVersion) && (() => {
                          const ver = n.agent_version || hubVersion
                          const commit = hubCommit || hubRelease?.current_commit
                          const buildTime = hubBuildTime || hubRelease?.current_build_time
                          const metaParts = [
                            `Hub v${ver}`,
                            n.os && n.arch ? `${n.os}/${n.arch}` : '',
                            commit && commit !== 'unknown' ? `commit ${commit}` : '',
                            buildTime && buildTime !== 'unknown' ? `built ${buildTime}` : '',
                            hubRelease?.update_available && hubRelease.latest_version
                              ? `可更新至 v${hubRelease.latest_version}`
                              : '',
                          ].filter(Boolean)
                          return (
                            <span
                              title={metaParts.join(' · ')}
                              className={`px-1.5 py-0.2 rounded text-[10px] ${
                                hubRelease?.update_available
                                  ? 'bg-amber-50 dark:bg-amber-500/15 text-amber-700 dark:text-amber-300'
                                  : 'bg-zinc-100 dark:bg-zinc-800 text-zinc-500 dark:text-zinc-400'
                              }`}
                            >
                              v{ver}
                            </span>
                          )
                        })()}
                        {!n.is_local && n.agent_version && (
                          <span
                            title={
                              n.binary_sha256
                                ? `Agent v${n.agent_version} (${n.os}/${n.arch} · ${n.binary_sha256.slice(0, 8)})`
                                : `Agent v${n.agent_version}`
                            }
                            className={`px-1.5 py-0.2 rounded text-[10px] ${
                              n.update_available
                                ? 'bg-amber-50 dark:bg-amber-500/15 text-amber-700 dark:text-amber-300'
                                : 'bg-zinc-100 dark:bg-zinc-800 text-zinc-500 dark:text-zinc-400'
                            }`}
                          >
                            v{n.agent_version}
                          </span>
                        )}
                      </div>
                    </div>

                    {/* Quick Actions */}
                    <div
                      className="flex items-center gap-1 shrink-0"
                      onClick={(e) => e.stopPropagation()}
                    >
                      <button
                        onClick={() => { setOpenPolicy(false); setEditingNode(n) }}
                        title="编辑节点信息"
                        className="p-1.5 rounded-md text-zinc-400 hover:text-zinc-800 dark:hover:text-zinc-200 hover:bg-zinc-100 dark:hover:bg-zinc-800 cursor-pointer"
                      >
                        <Edit3 className="w-3.5 h-3.5" />
                      </button>
                      {n.online && (
                        <>
                          <button
                            disabled={!n.is_local && !n.capabilities?.includes(n.capabilities.includes("verified_tls_v1") ? "host_terminal" : "terminal")}
                            onClick={() => onOpenTerminal(n)}
                            title={
                              n.is_local || n.capabilities?.includes('terminal')
                                ? '打开宿主机终端'
                                : '未授权宿主机终端'
                            }
                            className="p-1.5 rounded-md text-zinc-400 hover:text-emerald-600 dark:hover:text-emerald-400 hover:bg-zinc-100 dark:hover:bg-zinc-800 cursor-pointer"
                          >
                            <Terminal className="w-3.5 h-3.5" />
                          </button>
                          <button
                            disabled={!n.supports_file_manager}
                            onClick={() => onOpenFiles(n.id)}
                            title="浏览该节点文件"
                            className="p-1.5 rounded-md text-zinc-400 hover:text-indigo-600 dark:hover:text-indigo-400 hover:bg-zinc-100 dark:hover:bg-zinc-800 cursor-pointer"
                          >
                            <FolderOpen className="w-3.5 h-3.5" />
                          </button>
                        </>
                      )}
                      {n.is_local &&
                        hubRelease?.update_available &&
                        hubRelease.latest_version &&
                        hubUpgradeStatus?.state !== 'downloading' &&
                        hubUpgradeStatus?.state !== 'restarting' && (
                          <button
                            onClick={handleUpgradeHub}
                            disabled={hubUpgrading}
                            title={`更新 Hub: v${hubVersion} -> v${hubRelease.latest_version}`}
                            className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-amber-500/15 hover:bg-amber-500/25 text-amber-700 dark:text-amber-300 text-[11px] font-medium transition-colors cursor-pointer disabled:opacity-50"
                          >
                            {hubUpgrading ? (
                              <Loader2 className="w-3 h-3 animate-spin" />
                            ) : (
                              <ArrowUpCircle className="w-3 h-3" />
                            )}
                            <span>更新至 v{hubRelease.latest_version}</span>
                          </button>
                        )}
                      {!n.is_local && (
                        <>
                          {n.online &&
                            n.update_available &&
                            n.upgrade?.state !== 'downloading' &&
                            n.upgrade?.state !== 'restarting' &&
                            (n.supports_self_upgrade ? (
                              <button
                                onClick={() => handleUpgradeNode(n)}
                                disabled={!!upgradingIds[n.id]}
                                title={
                                  n.update_reason === 'build'
                                    ? `检测到 Hub 新构建，点击更新至最新 v${hubVersion}`
                                    : `更新 Agent: v${n.agent_version} -> v${hubVersion}`
                                }
                                className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-amber-500/15 hover:bg-amber-500/25 text-amber-700 dark:text-amber-300 text-[11px] font-medium transition-colors cursor-pointer disabled:opacity-50"
                              >
                                {upgradingIds[n.id] ? (
                                  <Loader2 className="w-3 h-3 animate-spin" />
                                ) : (
                                  <ArrowUpCircle className="w-3 h-3" />
                                )}
                                <span>更新</span>
                              </button>
                            ) : (
                              <button
                                onClick={() => setLegacyUpgradeNode(n)}
                                title={`当前 Agent v${n.agent_version} 需手动升级一次以支持网页远程更新`}
                                className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-zinc-100 hover:bg-amber-500/15 dark:bg-zinc-800 text-amber-700 dark:text-amber-300 text-[11px] font-medium transition-colors cursor-pointer"
                              >
                                <Terminal className="w-3 h-3" />
                                <span>手动升级</span>
                              </button>
                            ))}
                          <button
                            onClick={() => handleRotateToken(n)}
                            title="轮换凭据 / 重新注册"
                            className="p-1.5 rounded-md text-zinc-400 hover:text-amber-600 dark:hover:text-amber-400 hover:bg-zinc-100 dark:hover:bg-zinc-800 cursor-pointer"
                          >
                            <KeyRound className="w-3.5 h-3.5" />
                          </button>
                          <button
                            onClick={() => handleDeleteNode(n)}
                            disabled={deletingId === n.id}
                            title="删除节点"
                            className="p-1.5 rounded-md text-zinc-400 hover:text-rose-600 dark:hover:text-rose-400 hover:bg-zinc-100 dark:hover:bg-zinc-800 cursor-pointer disabled:opacity-50"
                          >
                            <Trash2 className="w-3.5 h-3.5" />
                          </button>
                        </>
                      )}
                    </div>
                  </div>

                  {!n.is_local && <div className="flex flex-wrap items-center gap-2 text-[11px] text-zinc-500">
                    <span>{!n.online ? '离线 · 连接未验证' : n.capabilities?.includes('verified_tls_v1') ? 'WSS · Agent 已验证证书' : '旧版 · 证书校验未验证'}</span>
                    <span>{n.capabilities?.includes('signed_upgrade_v1') ? '支持验签' : '待迁移'}</span>
                    <button className="hover:underline text-indigo-600 dark:text-indigo-400" onClick={e => {
                      e.stopPropagation()
                      setOpenPolicy(true)
                      setEditingNode(n)
                    }}>权限策略 · {n.capabilities?.includes('host_terminal') ? '宿主机终端已授权' : n.capabilities?.includes('verified_tls_v1') ? '受本地策略限制' : '权限未验证'}</button>
                    <span>{n.rotated_at ? '凭据更新 ' + formatRelativeTime(n.rotated_at) : n.enrolled ? '旧凭据' : '待注册'}</span>
                    {n.enrolled && n.online && <button className="text-rose-600" onClick={e => {e.stopPropagation(); void handleRotateToken(n, true)}}>紧急撤销</button>}
                  </div>}

                  {/* Hub Upgrade Status Banner */}
                  {n.is_local &&
                    hubUpgradeStatus &&
                    !dismissedUpgrades[`hub:${hubUpgradeStatus.state}:${hubUpgradeStatus.updated_at || ''}`] && (
                      <div
                        onClick={(e) => e.stopPropagation()}
                        className={`rounded-lg px-2.5 py-1.5 text-[11px] flex items-center justify-between gap-2 ${
                          hubUpgradeStatus.state === 'failed'
                            ? 'bg-rose-50 dark:bg-rose-500/10 text-rose-700 dark:text-rose-300 border border-rose-200 dark:border-rose-500/30'
                            : hubUpgradeStatus.state === 'success'
                              ? 'bg-emerald-50 dark:bg-emerald-500/10 text-emerald-700 dark:text-emerald-300 border border-emerald-200 dark:border-emerald-500/30'
                              : 'bg-indigo-50 dark:bg-indigo-500/10 text-indigo-700 dark:text-indigo-300 border border-indigo-200 dark:border-indigo-500/30'
                        }`}
                      >
                        <div className="flex items-center gap-1.5 min-w-0">
                          {hubUpgradeStatus.state === 'failed' ? (
                            <AlertCircle className="w-3.5 h-3.5 shrink-0" />
                          ) : hubUpgradeStatus.state === 'success' ? (
                            <CheckCircle2 className="w-3.5 h-3.5 shrink-0" />
                          ) : (
                            <Loader2 className="w-3.5 h-3.5 shrink-0 animate-spin" />
                          )}
                          <span className="truncate" title={hubUpgradeStatus.message}>
                            {hubUpgradeStatus.message || hubUpgradeStatus.state}
                          </span>
                        </div>
                        <div className="flex items-center gap-1 shrink-0">
                          {hubUpgradeStatus.state === 'failed' && hubRelease?.update_available && (
                            <button
                              onClick={handleUpgradeHub}
                              disabled={hubUpgrading}
                              className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-rose-600 hover:bg-rose-700 text-white text-[10px] font-medium cursor-pointer disabled:opacity-50"
                            >
                              <RefreshCw className="w-2.5 h-2.5" />
                              <span>重试</span>
                            </button>
                          )}
                          {(hubUpgradeStatus.state === 'success' || hubUpgradeStatus.state === 'failed') && (
                            <button
                              onClick={() => {
                                const key = `hub:${hubUpgradeStatus.state}:${hubUpgradeStatus.updated_at || ''}`
                                setDismissedUpgrades((prev) => ({ ...prev, [key]: true }))
                              }}
                              title="关闭提示"
                              className="p-0.5 rounded hover:bg-black/10 dark:hover:bg-white/10 cursor-pointer"
                            >
                              <X className="w-3 h-3" />
                            </button>
                          )}
                        </div>
                      </div>
                    )}

                  {/* Upgrade Status Banner */}
                  {!n.is_local &&
                    n.upgrade &&
                    !dismissedUpgrades[`${n.id}:${n.upgrade.state}:${n.upgrade.updated_at || ''}`] && (
                    <div
                      onClick={(e) => e.stopPropagation()}
                      className={`rounded-lg px-2.5 py-1.5 text-[11px] flex items-center justify-between gap-2 ${
                        n.upgrade.state === 'failed'
                          ? 'bg-rose-50 dark:bg-rose-500/10 text-rose-700 dark:text-rose-300 border border-rose-200 dark:border-rose-500/30'
                          : n.upgrade.state === 'success'
                            ? 'bg-emerald-50 dark:bg-emerald-500/10 text-emerald-700 dark:text-emerald-300 border border-emerald-200 dark:border-emerald-500/30'
                            : 'bg-indigo-50 dark:bg-indigo-500/10 text-indigo-700 dark:text-indigo-300 border border-indigo-200 dark:border-indigo-500/30'
                      }`}
                    >
                      <div className="flex items-center gap-1.5 min-w-0">
                        {n.upgrade.state === 'failed' ? (
                          <AlertCircle className="w-3.5 h-3.5 shrink-0" />
                        ) : n.upgrade.state === 'success' ? (
                          <CheckCircle2 className="w-3.5 h-3.5 shrink-0" />
                        ) : (
                          <Loader2 className="w-3.5 h-3.5 shrink-0 animate-spin" />
                        )}
                        <span className="truncate" title={n.upgrade.message}>
                          {n.upgrade.message || n.upgrade.state}
                        </span>
                      </div>
                      <div className="flex items-center gap-1 shrink-0">
                        {n.upgrade.state === 'failed' && n.online && n.supports_self_upgrade && (
                          <button
                            onClick={() => handleUpgradeNode(n)}
                            disabled={!!upgradingIds[n.id]}
                            className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-rose-600 hover:bg-rose-700 text-white text-[10px] font-medium cursor-pointer disabled:opacity-50"
                          >
                            <RefreshCw className="w-2.5 h-2.5" />
                            <span>重试</span>
                          </button>
                        )}
                        {(n.upgrade.state === 'success' || n.upgrade.state === 'failed') && (
                          <button
                            onClick={() => {
                              const key = `${n.id}:${n.upgrade!.state}:${n.upgrade!.updated_at || ''}`
                              setDismissedUpgrades((prev) => ({ ...prev, [key]: true }))
                            }}
                            title="关闭提示"
                            className="p-0.5 rounded hover:bg-black/10 dark:hover:bg-white/10 cursor-pointer"
                          >
                            <X className="w-3 h-3" />
                          </button>
                        )}
                      </div>
                    </div>
                  )}

                  {!n.is_local && !n.upgrade && n.update_unavailable_reason && (
                    <div
                      onClick={(e) => e.stopPropagation()}
                      className="rounded-lg px-2.5 py-1.5 text-[11px] bg-zinc-100 dark:bg-zinc-800/70 text-zinc-500 dark:text-zinc-400 flex items-center gap-1.5"
                      title={n.update_unavailable_reason}
                    >
                      <AlertCircle className="w-3.5 h-3.5 shrink-0 text-amber-500" />
                      <span className="truncate">{n.update_unavailable_reason}</span>
                    </div>
                  )}

                  {/* Resource Bars */}
                  {n.host ? (
                    <div className="space-y-2 text-[11px]">
                      <MetricBar
                        icon={<Cpu className="w-3 h-3 text-indigo-500" />}
                        label="CPU"
                        value={`${n.host.cpu_percent.toFixed(1)}%`}
                        detail={`${n.host.cpu_cores} vCPU · Load ${n.host.load1.toFixed(2)}`}
                        percent={n.host.cpu_percent}
                        barColor="bg-indigo-500"
                      />
                      <MetricBar
                        icon={<MemoryStick className="w-3 h-3 text-emerald-500" />}
                        label="内存"
                        value={`${n.host.mem_percent.toFixed(0)}%`}
                        detail={`${formatBytes(n.host.mem_used_bytes)} / ${formatBytes(n.host.mem_total_bytes)}`}
                        percent={n.host.mem_percent}
                        barColor="bg-emerald-500"
                      />
                      {rootDisk && (
                        <MetricBar
                          icon={<HardDrive className="w-3 h-3 text-amber-500" />}
                          label="磁盘"
                          value={`${rootDisk.used_percent.toFixed(0)}%`}
                          detail={`${formatBytes(rootDisk.used_bytes)} / ${formatBytes(rootDisk.total_bytes)}`}
                          percent={rootDisk.used_percent}
                          barColor="bg-amber-500"
                        />
                      )}
                      {(n.host.disk_io || n.host.net_io) && (
                        <div className="pt-1.5 border-t border-zinc-100 dark:border-zinc-800/60 space-y-1">
                          {n.host.disk_io && (
                            <div
                              className="flex items-center justify-between gap-2"
                              title={`磁盘实时 IO · 读 ${formatBytesPerSec(n.host.disk_io.read_bytes_per_sec)} / 写 ${formatBytesPerSec(n.host.disk_io.write_bytes_per_sec)}`}
                            >
                              <span className="flex items-center gap-1 text-zinc-600 dark:text-zinc-400 shrink-0">
                                <ArrowDownUp className="w-3 h-3 text-violet-500" />
                                <span>磁盘 IO</span>
                              </span>
                              <span className="font-mono text-zinc-700 dark:text-zinc-300 truncate">
                                读 {formatBytesPerSec(n.host.disk_io.read_bytes_per_sec)} · 写{' '}
                                {formatBytesPerSec(n.host.disk_io.write_bytes_per_sec)}
                              </span>
                            </div>
                          )}
                          {n.host.net_io && (
                            <div
                              className="flex items-center justify-between gap-2"
                              title={`网络实时流量 · 下行 ${formatBytesPerSec(n.host.net_io.rx_bytes_per_sec)} / 上行 ${formatBytesPerSec(n.host.net_io.tx_bytes_per_sec)}`}
                            >
                              <span className="flex items-center gap-1 text-zinc-600 dark:text-zinc-400 shrink-0">
                                <Network className="w-3 h-3 text-cyan-500" />
                                <span>网络</span>
                              </span>
                              <span className="font-mono text-zinc-700 dark:text-zinc-300 truncate">
                                ↓ {formatBytesPerSec(n.host.net_io.rx_bytes_per_sec)} · ↑{' '}
                                {formatBytesPerSec(n.host.net_io.tx_bytes_per_sec)}
                              </span>
                            </div>
                          )}
                        </div>
                      )}
                    </div>
                  ) : (
                    <div className="rounded-lg border border-dashed border-zinc-200 dark:border-zinc-800 p-3 text-center text-[11px] text-zinc-400">
                      等待 Agent 首次连接上报数据...
                    </div>
                  )}

                  {/* Note & Tags */}
                  {(n.note || (n.tags && n.tags.length > 0)) && (
                    <div className="space-y-1">
                      {n.note && (
                        <p className="text-xs text-zinc-500 dark:text-zinc-400 line-clamp-2">
                          {n.note}
                        </p>
                      )}
                      {n.tags && n.tags.length > 0 && (
                        <div className="flex flex-wrap gap-1">
                          {n.tags.map((t) => (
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

                {/* Footer: Counts + Status */}
                <div className="pt-2.5 border-t border-zinc-100 dark:border-zinc-800/70 flex items-center justify-between text-[11px] text-zinc-500 dark:text-zinc-400">
                  <div className="flex items-center gap-3 font-mono">
                    <span title="项目数">{n.counts.projects} 项目</span>
                    <span title="域名数">{n.counts.domains} 域名</span>
                    <span title="运行中 / 总容器">
                      {n.counts.running_containers}/{n.counts.containers} 容器
                    </span>
                  </div>
                  <div className="font-mono text-[10px] shrink-0">
                    {n.online
                      ? n.host
                        ? `Up ${formatUptime(n.host.uptime_seconds)}`
                        : '在线'
                      : `离线 · ${formatRelativeTime(n.last_seen_at)}`}
                  </div>
                </div>
              </div>
            )
          })}
        </div>
      )}

      {/* Add Node Modal */}
      {showAddModal && (
        <AddNodeModal
          onClose={() => setShowAddModal(false)}
          onCreated={(res) => {
            setShowAddModal(false)
            setInstallInfo({
              title: '服务器节点已创建',
              nodeName: res.node.name,
              token: res.enrollment_code,
              command: res.install_command,
            })
            onNodesChanged()
          }}
        />
      )}

      {/* Edit Node Modal */}
      {editingNode && (
        <EditNodeModal
          node={nodes.find(n => n.id === editingNode.id) ?? editingNode}
          initialPolicy={openPolicy}
          onClose={() => setEditingNode(null)}
          onSaved={(notice) => {
            setEditingNode(null)
            if (notice) setActionNotice(notice)
            onNodesChanged()
          }}
        />
      )}

      {/* Install Command Modal */}
      {installInfo && (
        <InstallCommandModal
          title={installInfo.title}
          nodeName={installInfo.nodeName}
          token={installInfo.token}
          command={installInfo.command}
          onClose={() => setInstallInfo(null)}
        />
      )}

      {/* Legacy Agent One-Time Manual Upgrade Modal */}
      {legacyUpgradeNode && (
        <LegacyUpgradeModal
          node={legacyUpgradeNode}
          hubVersion={hubVersion}
          publicUrl={publicUrl || window.location.origin}
          onClose={() => setLegacyUpgradeNode(null)}
        />
      )}
    </div>
  )
}

function KpiCard({
  icon,
  label,
  value,
  sub,
}: {
  icon: React.ReactNode
  label: string
  value: string
  sub: string
}) {
  return (
    <div className="rounded-xl border border-zinc-200 dark:border-zinc-800/90 bg-white dark:bg-zinc-900/50 p-3.5 flex items-center justify-between gap-3">
      <div>
        <div className="text-[11px] text-zinc-500 dark:text-zinc-400">{label}</div>
        <div className="text-lg font-semibold font-mono mt-0.5 tracking-tight">{value}</div>
        <div className="text-[11px] text-zinc-400 dark:text-zinc-500 mt-0.5">{sub}</div>
      </div>
      <div className="w-9 h-9 rounded-lg bg-zinc-50 dark:bg-zinc-800/80 flex items-center justify-center shrink-0">
        {icon}
      </div>
    </div>
  )
}

function MetricBar({
  icon,
  label,
  value,
  detail,
  percent,
  barColor,
}: {
  icon: React.ReactNode
  label: string
  value: string
  detail: string
  percent: number
  barColor: string
}) {
  const clamped = Math.max(0, Math.min(100, percent || 0))
  const color = clamped >= 85 ? 'bg-rose-500' : barColor
  return (
    <div className="space-y-1">
      <div className="flex items-center justify-between gap-2">
        <span className="inline-flex items-center gap-1.5 text-zinc-600 dark:text-zinc-300">
          {icon}
          <span>{label}</span>
          <span className="font-mono font-medium text-zinc-900 dark:text-zinc-100">{value}</span>
        </span>
        <span className="font-mono text-[10px] text-zinc-400 truncate">{detail}</span>
      </div>
      <div className="h-1.5 w-full rounded-full bg-zinc-100 dark:bg-zinc-800 overflow-hidden">
        <div className={`h-full rounded-full transition-all ${color}`} style={{ width: `${clamped}%` }} />
      </div>
    </div>
  )
}

function AddNodeModal({
  onClose,
  onCreated,
}: {
  onClose: () => void
  onCreated: (res: { node: NodeView; enrollment_code: string; install_command: string }) => void
}) {
  const [name, setName] = useState('')
  const [id, setId] = useState('')
  const [group, setGroup] = useState('default')
  const [tagsText, setTagsText] = useState('')
  const [note, setNote] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState('')

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!name.trim()) {
      setError('请填写服务器名称')
      return
    }
    setSubmitting(true)
    setError('')
    try {
      const tags = tagsText
        .split(/[,，]/)
        .map((s) => s.trim())
        .filter(Boolean)
      const res = await api.createNode({
        name: name.trim(),
        id: id.trim() || undefined,
        group: group.trim() || 'default',
        tags,
        note: note.trim(),
      })
      onCreated(res)
    } catch (err) {
      setError(String(err))
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center p-4">
      <div className="fixed inset-0 bg-black/50 backdrop-blur-[1px]" onClick={onClose} />
      <div className="relative w-full max-w-md max-h-[90dvh] overflow-y-auto rounded-2xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-950 shadow-2xl p-4 sm:p-5 space-y-4">
        <div className="flex items-center justify-between">
          <h3 className="font-semibold text-sm">添加云服务器节点</h3>
          <button
            onClick={onClose}
            className="p-1 rounded-lg hover:bg-zinc-100 dark:hover:bg-zinc-900 text-zinc-500 cursor-pointer"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        <form onSubmit={handleSubmit} className="space-y-3 text-xs">
          <div>
            <label className="block text-zinc-500 mb-1">服务器名称 *</label>
            <input
              type="text"
              autoFocus
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="如: 东京-JP / 香港轻量 / 美西-LA"
              className="w-full rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 px-3 py-2 focus:outline-none focus:ring-2 focus:ring-indigo-500/40"
            />
          </div>

          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="block text-zinc-500 mb-1">节点 ID（可选，自动生成）</label>
              <input
                type="text"
                value={id}
                onChange={(e) => setId(e.target.value)}
                placeholder="如: jp-01"
                className="w-full rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 px-3 py-2 font-mono focus:outline-none focus:ring-2 focus:ring-indigo-500/40"
              />
            </div>
            <div>
              <label className="block text-zinc-500 mb-1">分组</label>
              <input
                type="text"
                value={group}
                onChange={(e) => setGroup(e.target.value)}
                placeholder="default / prod / proxy"
                className="w-full rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 px-3 py-2 focus:outline-none focus:ring-2 focus:ring-indigo-500/40"
              />
            </div>
          </div>

          <div>
            <label className="block text-zinc-500 mb-1">标签（逗号分隔）</label>
            <input
              type="text"
              value={tagsText}
              onChange={(e) => setTagsText(e.target.value)}
              placeholder="如: 阿里云, 新加坡, 2C4G"
              className="w-full rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 px-3 py-2 focus:outline-none focus:ring-2 focus:ring-indigo-500/40"
            />
          </div>

          <div>
            <label className="block text-zinc-500 mb-1">备注</label>
            <textarea
              rows={2}
              value={note}
              onChange={(e) => setNote(e.target.value)}
              placeholder="机器用途、到期日或厂商信息..."
              className="w-full rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 px-3 py-2 focus:outline-none focus:ring-2 focus:ring-indigo-500/40"
            />
          </div>

          {error && <div className="text-rose-500">{error}</div>}

          <div className="flex justify-end gap-2 pt-2">
            <button
              type="button"
              onClick={onClose}
              className="px-3.5 py-2 rounded-lg border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-100 dark:hover:bg-zinc-900 cursor-pointer"
            >
              取消
            </button>
            <button
              type="submit"
              disabled={submitting}
              className="px-4 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-700 text-white font-medium cursor-pointer disabled:opacity-50"
            >
              {submitting ? '创建中...' : '创建并生成安装命令'}
            </button>
          </div>
        </form>
      </div>
    </div>
  )
}

function EditNodeModal({
  initialPolicy,
  node,
  onClose,
  onSaved,
}: {
  node: NodeView
  onClose: () => void
  initialPolicy: boolean
  onSaved: (notice?: string) => void
}) {
  const [tab, setTab] = useState<'info' | 'config' | 'policy'>(initialPolicy ? 'policy' : 'info')
  const [policyDirty, setPolicyDirty] = useState(false)
  const [policyBusy, setPolicyBusy] = useState(false)
  const canLeavePolicy = () => !policyBusy && (!policyDirty || window.confirm('要放弃未保存的权限策略修改吗？'))
  const close = () => {
    if (!savingConfig && canLeavePolicy()) onClose()
  }
  const switchTab = (next: typeof tab) => {
    if (next === tab || !canLeavePolicy()) return
    if (next === 'policy' && isDirty) {
      if (!window.confirm('切换到权限策略将放弃未保存的 HostLens 配置，继续吗？')) return
      setYamlContent(originalYaml)
    }
    setPolicyDirty(false)
    setTab(next)
  }

  // Basic info tab state
  const [name, setName] = useState(node.name)
  const [group, setGroup] = useState(node.group)
  const [tagsText, setTagsText] = useState((node.tags || []).join(', '))
  const [note, setNote] = useState(node.note || '')
  const [savingInfo, setSavingInfo] = useState(false)
  const [infoError, setInfoError] = useState('')

  // HostLens config tab state
  const [configLoaded, setConfigLoaded] = useState(false)
  const [configLoading, setConfigLoading] = useState(false)
  const [configPath, setConfigPath] = useState('')
  const [originalYaml, setOriginalYaml] = useState('')
  const [yamlContent, setYamlContent] = useState('')
  const [configError, setConfigError] = useState('')
  const [savingConfig, setSavingConfig] = useState(false)
  const [restartingMsg, setRestartingMsg] = useState('')
  const unmountedRef = useRef(false)

  useEffect(() => {
    unmountedRef.current = false
    return () => {
      unmountedRef.current = true
    }
  }, [])

  const canManageConfig = node.is_local || (node.online && node.supports_config_manage)
  const canEditConfig = node.is_local || !!node.capabilities?.includes('config_write')
  const isDirty = configLoaded && yamlContent !== originalYaml

  const loadConfig = async () => {
    setConfigLoading(true)
    setConfigError('')
    try {
      const res = await api.getNodeHostLensConfig(node.id)
      if (unmountedRef.current) return
      setConfigPath(res.path || '')
      setOriginalYaml(res.content || '')
      setYamlContent(res.content || '')
      setConfigLoaded(true)
    } catch (err) {
      if (unmountedRef.current) return
      setConfigError(err instanceof Error ? err.message : String(err))
    } finally {
      if (!unmountedRef.current) {
        setConfigLoading(false)
      }
    }
  }

  useEffect(() => {
    if (tab === 'config' && !configLoaded && !configLoading && canManageConfig) {
      void loadConfig()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tab])

  const handleInfoSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    setSavingInfo(true)
    setInfoError('')
    try {
      const tags = tagsText
        .split(/[,，]/)
        .map((s) => s.trim())
        .filter(Boolean)
      await api.updateNode(node.id, {
        name: name.trim(),
        group: group.trim(),
        tags,
        note: note.trim(),
      })
      onSaved()
    } catch (err) {
      setInfoError(err instanceof Error ? err.message : String(err))
    } finally {
      setSavingInfo(false)
    }
  }

  const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms))

  const waitForHubRestart = async () => {
    setRestartingMsg('配置已保存，本机 Hub 正在重启，等待服务恢复...')
    await sleep(1500)
    const deadline = Date.now() + 30_000
    while (!unmountedRef.current && Date.now() < deadline) {
      try {
        await api.getHealth()
        if (!unmountedRef.current) {
          onSaved(`本机 Hub 配置已保存并重启生效`)
        }
        return
      } catch {
        // still restarting
      }
      await sleep(1000)
    }
    if (!unmountedRef.current) {
      setRestartingMsg('')
      setConfigError('等待 Hub 重启恢复超时，请稍后刷新页面或检查 systemctl status hostlens')
    }
  }

  const waitForAgentRestart = async () => {
    setRestartingMsg(`配置已保存，节点「${node.name}」的 Agent 正在重启并重新连回 Hub...`)
    await sleep(2000)
    const startAt = Date.now()
    const deadline = startAt + 35_000
    let sawOffline = false
    while (!unmountedRef.current && Date.now() < deadline) {
      try {
        const res = await api.getNodes()
        const cur = (res.nodes || []).find((n) => n.id === node.id)
        if (cur) {
          if (!cur.online) {
            sawOffline = true
          } else if (sawOffline || Date.now() - startAt >= 4500) {
            if (!unmountedRef.current) {
              onSaved(`节点「${node.name}」配置已保存并重启生效`)
            }
            return
          }
        }
      } catch {
        // ignore transient poll error
      }
      await sleep(1200)
    }
    if (!unmountedRef.current) {
      setRestartingMsg('')
      setConfigError(
        `等待节点「${node.name}」重启重连超时，请检查目标机 systemctl status hostlens-agent`
      )
    }
  }

  const handleConfigSave = async (e: React.FormEvent) => {
    e.preventDefault()
    setSavingConfig(true)
    setConfigError('')
    try {
      await api.updateNodeHostLensConfig(node.id, yamlContent)
      if (unmountedRef.current) return
      setSavingConfig(false)
      if (node.is_local) {
        await waitForHubRestart()
      } else {
        await waitForAgentRestart()
      }
    } catch (err) {
      if (!unmountedRef.current) {
        setConfigError(err instanceof Error ? err.message : String(err))
        setSavingConfig(false)
      }
    }
  }

  const handleYamlKeyDown = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === 'Tab') {
      e.preventDefault()
      const el = e.currentTarget
      const start = el.selectionStart
      const end = el.selectionEnd
      const next = yamlContent.slice(0, start) + '  ' + yamlContent.slice(end)
      setYamlContent(next)
      requestAnimationFrame(() => {
        el.selectionStart = el.selectionEnd = start + 2
      })
    }
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center p-4">
      <div
        className="fixed inset-0 bg-black/50 backdrop-blur-[1px]"
        onClick={close}
      />
      <div
        className={`relative w-full ${
          tab !== 'info' ? 'max-w-2xl' : 'max-w-md'
        } max-h-[90dvh] overflow-y-auto rounded-2xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-950 shadow-2xl p-4 sm:p-5 space-y-4 transition-all`}
      >
        <div className="flex items-center justify-between gap-3">
          <div className="min-w-0">
            <h3 className="font-semibold text-sm truncate">
              编辑节点：{node.name}
              <span className="ml-1.5 font-mono text-xs font-normal text-zinc-400">
                ({node.id})
              </span>
            </h3>
          </div>
          <button
            onClick={close}
            aria-label="关闭编辑节点"
            disabled={savingConfig || policyBusy}
            className="p-1 rounded-lg hover:bg-zinc-100 dark:hover:bg-zinc-900 text-zinc-500 cursor-pointer disabled:opacity-40"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        <div className="flex items-center gap-1 p-1 rounded-lg bg-zinc-100 dark:bg-zinc-900 border border-zinc-200 dark:border-zinc-800 text-xs">
          {([
            ['info', '基本信息', Edit3, false],
            ['config', 'HostLens 配置', FileCode2, isDirty],
            ['policy', '权限策略', ShieldCheck, policyDirty],
          ] as const).map(([key, label, Icon, dirty]) => (
            <button
              type="button"
              key={key}
              disabled={savingInfo || savingConfig || !!restartingMsg || policyBusy}
              onClick={() => switchTab(key)}
              aria-pressed={tab === key}
              className={`flex-auto sm:flex-1 inline-flex items-center justify-center gap-1 sm:gap-1.5 px-1 py-1.5 rounded-md whitespace-nowrap transition-colors cursor-pointer disabled:opacity-50 ${
                tab === key
                  ? 'bg-white dark:bg-zinc-800 text-zinc-900 dark:text-zinc-100 font-medium shadow-2xs'
                  : 'text-zinc-500 dark:text-zinc-400 hover:text-zinc-900 dark:hover:text-zinc-200'
              }`}
            >
              <Icon className="hidden sm:block w-3.5 h-3.5" />
              {label}
              {dirty && <span className="w-1.5 h-1.5 rounded-full bg-amber-500" title="有未保存修改" />}
            </button>
          ))}
        </div>

        {tab === 'policy' ? (
          <NodePolicyPanel node={node} onSaved={onSaved} onDirty={setPolicyDirty} onBusy={setPolicyBusy} />
        ) : tab === 'info' ? (
          <form onSubmit={handleInfoSubmit} className="space-y-3 text-xs">
            <div>
              <label className="block text-zinc-500 mb-1">服务器名称</label>
              <input
                type="text"
                value={name}
                onChange={(e) => setName(e.target.value)}
                className="w-full rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 px-3 py-2"
              />
            </div>
            <div>
              <label className="block text-zinc-500 mb-1">分组</label>
              <input
                type="text"
                value={group}
                onChange={(e) => setGroup(e.target.value)}
                className="w-full rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 px-3 py-2"
              />
            </div>
            <div>
              <label className="block text-zinc-500 mb-1">标签（逗号分隔）</label>
              <input
                type="text"
                value={tagsText}
                onChange={(e) => setTagsText(e.target.value)}
                className="w-full rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 px-3 py-2"
              />
            </div>
            <div>
              <label className="block text-zinc-500 mb-1">备注</label>
              <textarea
                rows={2}
                value={note}
                onChange={(e) => setNote(e.target.value)}
                className="w-full rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 px-3 py-2"
              />
            </div>

            {infoError && <div className="text-rose-500">{infoError}</div>}

            <div className="flex justify-end gap-2 pt-2">
              <button
                type="button"
                onClick={close}
                className="px-3.5 py-2 rounded-lg border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-100 dark:hover:bg-zinc-900 cursor-pointer"
              >
                取消
              </button>
              <button
                type="submit"
                disabled={savingInfo}
                className="px-4 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-700 text-white font-medium cursor-pointer disabled:opacity-50"
              >
                {savingInfo ? '保存中...' : '保存修改'}
              </button>
            </div>
          </form>
        ) : !node.is_local && !node.online ? (
          <div className="rounded-xl border border-dashed border-zinc-300 dark:border-zinc-800 p-6 text-center space-y-2 text-xs text-zinc-500 dark:text-zinc-400">
            <AlertCircle className="w-5 h-5 mx-auto text-zinc-400" />
            <div className="font-medium text-zinc-700 dark:text-zinc-300">节点当前离线</div>
            <p>该远程节点未连接到 Hub，无法读取或修改其 Agent 配置文件。</p>
          </div>
        ) : !node.is_local && !node.supports_config_manage ? (
          <div className="rounded-xl border border-dashed border-amber-300/70 dark:border-amber-500/30 bg-amber-50/40 dark:bg-amber-500/5 p-6 text-center space-y-2 text-xs text-zinc-600 dark:text-zinc-400">
            <AlertCircle className="w-5 h-5 mx-auto text-amber-500" />
            <div className="font-medium text-zinc-800 dark:text-zinc-200">
              当前 Agent 版本 (v{node.agent_version || '未知'}) 暂不支持远程配置管理
            </div>
            <p>请检查节点本地策略是否开启配置读取，并确认 Agent 已完成迁移。</p>
          </div>
        ) : (
          <form onSubmit={handleConfigSave} className="space-y-3 text-xs">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2 min-w-0">
                <span className="text-zinc-500 shrink-0">配置文件：</span>
                <code className="font-mono text-[11px] px-2 py-0.5 rounded bg-zinc-100 dark:bg-zinc-900 text-zinc-700 dark:text-zinc-300 truncate">
                  {configPath || (configLoading ? '读取中...' : '-')}
                </code>
                {isDirty && (
                  <span className="text-[10px] px-1.5 py-0.5 rounded bg-amber-100 dark:bg-amber-500/15 text-amber-700 dark:text-amber-300 font-medium shrink-0">
                    未保存
                  </span>
                )}
              </div>
              <button
                type="button"
                onClick={() => void loadConfig()}
                disabled={configLoading || savingConfig || !!restartingMsg}
                className="inline-flex items-center gap-1 px-2 py-1 rounded-md border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-100 dark:hover:bg-zinc-900 text-zinc-600 dark:text-zinc-300 cursor-pointer disabled:opacity-50"
              >
                <RefreshCw className={`w-3 h-3 ${configLoading ? 'animate-spin' : ''}`} />
                <span>重新读取</span>
              </button>
            </div>

            {configLoading && !configLoaded ? (
              <div className="h-72 rounded-xl border border-zinc-200 dark:border-zinc-800 flex items-center justify-center gap-2 text-zinc-500">
                <Loader2 className="w-4 h-4 animate-spin" />
                <span>正在读取节点配置文件...</span>
              </div>
            ) : (
              <textarea
                rows={15}
                spellCheck={false}
                value={yamlContent}
                readOnly={!canEditConfig}
                onChange={(e) => setYamlContent(e.target.value)}
                onKeyDown={handleYamlKeyDown}
                disabled={savingConfig || !!restartingMsg}
                placeholder="YAML 配置内容..."
                className="w-full rounded-xl border border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-900/90 px-3.5 py-3 font-mono text-xs leading-relaxed text-zinc-800 dark:text-zinc-100 focus:outline-none focus:ring-2 focus:ring-indigo-500/40 resize-y disabled:opacity-60"
              />
            )}

            <div className="rounded-lg bg-zinc-100/80 dark:bg-zinc-900 border border-zinc-200/80 dark:border-zinc-800 px-3 py-2 text-[11px] text-zinc-500 dark:text-zinc-400">
              {!canEditConfig ? '当前仅可查看。' : node.is_local ? '密钥和安全设置仅允许本机修改。' : '仅允许调整心跳和快照间隔。'}保存前会校验 YAML 并备份原文件为{' '}
              <code className="font-mono">.bak</code> 并原子替换；保存成功后将自动重启该节点的{' '}
              <code className="font-mono">hostlens</code> 进程使其生效（约 3 秒）。
            </div>

            {restartingMsg && (
              <div className="rounded-lg border border-indigo-200 dark:border-indigo-500/30 bg-indigo-50 dark:bg-indigo-500/10 px-3 py-2 text-indigo-700 dark:text-indigo-300 flex items-center gap-2">
                <Loader2 className="w-3.5 h-3.5 animate-spin shrink-0" />
                <span>{restartingMsg}</span>
              </div>
            )}

            {configError && (
              <div className="rounded-lg border border-rose-200 dark:border-rose-500/30 bg-rose-50 dark:bg-rose-500/10 px-3 py-2 text-rose-700 dark:text-rose-300 whitespace-pre-wrap break-all">
                {configError}
              </div>
            )}

            <div className="flex justify-end gap-2 pt-1">
              <button
                type="button"
                onClick={close}
                disabled={savingConfig || policyBusy}
                className="px-3.5 py-2 rounded-lg border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-100 dark:hover:bg-zinc-900 cursor-pointer disabled:opacity-50"
              >
                {restartingMsg ? '后台等待' : '取消'}
              </button>
              <button
                type="submit"
                disabled={!canEditConfig || !configLoaded || configLoading || savingConfig || !!restartingMsg || !isDirty}
                className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-700 text-white font-medium cursor-pointer disabled:opacity-50"
              >
                {savingConfig && <Loader2 className="w-3.5 h-3.5 animate-spin" />}
                <span>{savingConfig ? '校验并保存中...' : '保存并重启生效'}</span>
              </button>
            </div>
          </form>
        )}
      </div>
    </div>
  )
}

function InstallCommandModal({
  title,
  nodeName,
  token,
  command,
  onClose,
}: {
  title: string
  nodeName: string
  token: string
  command: string
  onClose: () => void
}) {
  const [copiedCmd, setCopiedCmd] = useState(false)
  const [copiedToken, setCopiedToken] = useState(false)

  const copy = (text: string, which: 'cmd' | 'token') => {
    navigator.clipboard.writeText(text)
    if (which === 'cmd') {
      setCopiedCmd(true)
      setTimeout(() => setCopiedCmd(false), 1800)
    } else {
      setCopiedToken(true)
      setTimeout(() => setCopiedToken(false), 1800)
    }
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center p-4">
      <div className="fixed inset-0 bg-black/50 backdrop-blur-[1px]" onClick={onClose} />
      <div className="relative w-full max-w-xl max-h-[90dvh] overflow-y-auto rounded-2xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-950 shadow-2xl p-4 sm:p-5 space-y-4">
        <div className="flex items-center justify-between">
          <div className="flex flex-wrap items-center gap-2">
            <Terminal className="w-4 h-4 text-indigo-500" />
            <h3 className="font-semibold text-sm">
              {title} — {nodeName}
            </h3>
          </div>
          <button
            onClick={onClose}
            className="p-1 rounded-lg hover:bg-zinc-100 dark:hover:bg-zinc-900 text-zinc-500 cursor-pointer"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        <p className="text-xs text-zinc-500 dark:text-zinc-400">
          请先通过可信渠道验签并安装 HostLens，然后在目标机执行以下命令，按提示输入注册码。
          <span className="text-amber-600 dark:text-amber-400">注册码仅可使用一次，5 分钟后过期。新节点默认仅监控和读取日志。</span>
        </p>

        <div className="space-y-2">
          <div className="flex items-center justify-between text-xs text-zinc-500">
            <span>节点注册命令</span>
            <button
              onClick={() => copy(command, 'cmd')}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-md border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800 text-zinc-700 dark:text-zinc-300 cursor-pointer"
            >
              {copiedCmd ? <Check className="w-3 h-3 text-emerald-500" /> : <Copy className="w-3 h-3" />}
              <span>{copiedCmd ? '已复制' : '复制命令'}</span>
            </button>
          </div>
          <pre className="p-3 rounded-xl bg-zinc-900 text-zinc-100 text-xs font-mono overflow-x-auto whitespace-pre-wrap break-all">
            {command}
          </pre>
        </div>

        <div className="space-y-1.5">
          <div className="flex items-center justify-between text-xs text-zinc-500">
            <span>一次性注册码</span>
            <button
              onClick={() => copy(token, 'token')}
              className="inline-flex items-center gap-1 text-indigo-600 dark:text-indigo-400 hover:underline cursor-pointer"
            >
              {copiedToken ? <Check className="w-3 h-3 text-emerald-500" /> : <Copy className="w-3 h-3" />}
              <span>{copiedToken ? '已复制' : '复制注册码'}</span>
            </button>
          </div>
          <div className="p-2.5 rounded-lg bg-zinc-100 dark:bg-zinc-900 font-mono text-xs break-all text-zinc-700 dark:text-zinc-300">
            {token}
          </div>
        </div>

        <div className="flex justify-end pt-1">
          <button
            onClick={onClose}
            className="px-4 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-700 text-white text-xs font-medium cursor-pointer"
          >
            我已保存，完成
          </button>
        </div>
      </div>
    </div>
  )
}

function LegacyUpgradeModal({
  node,
  hubVersion,
  publicUrl,
  onClose,
}: {
  node: NodeView
  hubVersion: string
  publicUrl: string
  onClose: () => void
}) {
  const [copied, setCopied] = useState(false)
  const base = publicUrl.replace(/\/+$/, '')
  const command = 'sudo ./scripts/install-agent.sh ./dist-bins ' + hubVersion
  const handleCopy = () => {
    navigator.clipboard.writeText(command)
    setCopied(true)
    setTimeout(() => setCopied(false), 1800)
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center p-4">
      <div className="fixed inset-0 bg-black/50 backdrop-blur-[1px]" onClick={onClose} />
      <div className="relative w-full max-w-xl max-h-[90dvh] overflow-y-auto rounded-2xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-950 shadow-2xl p-4 sm:p-5 space-y-4">
        <div className="flex items-center justify-between">
          <div className="flex flex-wrap items-center gap-2">
            <Terminal className="w-4 h-4 text-amber-500" />
            <h3 className="font-semibold text-sm">
              手动升级旧版 Agent — {node.name}
            </h3>
          </div>
          <button
            onClick={onClose}
            className="p-1 rounded-lg hover:bg-zinc-100 dark:hover:bg-zinc-900 text-zinc-500 cursor-pointer"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        <p className="text-xs text-zinc-500 dark:text-zinc-400 leading-relaxed">
          请从可信渠道获取安装工具、发布公钥和签名包，在目标机核对 {base} 和本地权限策略，然后执行原地升级。已禁用自升级时，可在「编辑节点 → 权限策略」查看授权状态。
        </p>

        <div className="space-y-2">
          <div className="flex items-center justify-between text-xs text-zinc-500">
            <span>一次性升级命令</span>
            <button
              onClick={handleCopy}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-md border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800 text-zinc-700 dark:text-zinc-300 cursor-pointer"
            >
              {copied ? <Check className="w-3 h-3 text-emerald-500" /> : <Copy className="w-3 h-3" />}
              <span>{copied ? '已复制' : '复制命令'}</span>
            </button>
          </div>
          <pre className="p-3 rounded-xl bg-zinc-900 text-zinc-100 text-xs font-mono overflow-x-auto whitespace-pre-wrap break-all">
            {command}
          </pre>
        </div>

        <div className="flex justify-end pt-1">
          <button
            onClick={onClose}
            className="px-4 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-700 text-white text-xs font-medium cursor-pointer"
          >
            知道了
          </button>
        </div>
      </div>
    </div>
  )
}
