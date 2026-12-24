import { useEffect } from 'react'
import {
  Box,
  Clock,
  Cloud,
  FolderOpen,
  Globe,
  HardDrive,
  LayoutGrid,
  Radar,
  Network,
  Server,
  X,
} from 'lucide-react'
import type { NavTab, NodeView } from '../types'

interface SidebarProps {
  activeTab: NavTab
  onSelect: (tab: NavTab) => void
  nodes: NodeView[]
  selectedNodeId: string
  onSelectNode: (nodeId: string) => void
  hubVersion: string
  counts: {
    projects: number
    domains: number
    containers: number
    runningContainers: number
  }
  mobileOpen?: boolean
  onCloseMobile?: () => void
}

export function Sidebar({
  activeTab,
  onSelect,
  nodes,
  selectedNodeId,
  onSelectNode,
  hubVersion,
  counts,
  mobileOpen = false,
  onCloseMobile,
}: SidebarProps) {
  useEffect(() => {
    if (!mobileOpen || !onCloseMobile) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onCloseMobile()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [mobileOpen, onCloseMobile])
  const onlineCount = nodes.filter((n) => n.online).length
  const updatableCount = nodes.filter(
    (n) => !n.is_local && n.online && n.update_available
  ).length
  const selectedNode =
    selectedNodeId === 'all' ? null : nodes.find((n) => n.id === selectedNodeId) || null
  const host = selectedNode?.host || null

  const navItems: {
    id: NavTab
    label: string
    icon: typeof LayoutGrid
    badge?: string
    updateCount?: number
  }[] = [
    {
      id: 'nodes',
      label: '服务器总览',
      icon: HardDrive,
      badge: `${onlineCount}/${nodes.length}`,
      updateCount: updatableCount,
    },
    { id: 'overview', label: '服务全景', icon: LayoutGrid, badge: String(counts.projects) },
    { id: 'domains', label: '域名与反代', icon: Globe, badge: String(counts.domains) },
    { id: 'dns', label: '云解析 DNS', icon: Cloud },
    { id: 'subhub', label: '代理订阅', icon: Network },
    {
      id: 'containers',
      label: '全部容器',
      icon: Box,
      badge: `${counts.runningContainers}/${counts.containers}`,
    },
    { id: 'host', label: '宿主机服务与端口', icon: Server },
    { id: 'cron', label: '定时任务', icon: Clock },
    { id: 'files', label: '文件管理', icon: FolderOpen },
  ]

  const renderSidebarContent = (isMobile: boolean) => (
    <>
      <div className="flex-1 overflow-y-auto">
        <div className="h-14 px-4 flex items-center justify-between gap-2.5 border-b border-zinc-200 dark:border-zinc-800/80">
          <div className="flex items-center gap-2.5 min-w-0">
            <div className="w-7 h-7 rounded-lg bg-indigo-600 text-white flex items-center justify-center shadow-sm shrink-0">
              <Radar className="w-4 h-4" />
            </div>
            <div className="leading-tight min-w-0">
              <div className="font-semibold text-sm tracking-tight">HostLens</div>
              <div className="text-[11px] text-zinc-500 dark:text-zinc-400 truncate">
                {selectedNode ? selectedNode.name : `多服务器控制台 (${nodes.length})`}
              </div>
            </div>
          </div>
          {isMobile && onCloseMobile && (
            <button
              onClick={onCloseMobile}
              aria-label="关闭导航菜单"
              className="p-1.5 rounded-lg text-zinc-500 hover:bg-zinc-100 dark:hover:bg-zinc-900 hover:text-zinc-900 dark:hover:text-zinc-100 cursor-pointer shrink-0"
            >
              <X className="w-4 h-4" />
            </button>
          )}
        </div>

        {/* Node Switcher */}
        <div className="px-2.5 pt-2.5 pb-1">
          <label className="block px-1 mb-1 text-[10px] font-medium uppercase tracking-wider text-zinc-400 dark:text-zinc-500">
            当前视角
          </label>
          <select
            value={selectedNodeId}
            onChange={(e) => onSelectNode(e.target.value)}
            className="w-full rounded-lg border border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-900 px-2.5 py-2 lg:py-1.5 text-xs font-medium text-zinc-800 dark:text-zinc-200 focus:outline-none focus:ring-2 focus:ring-indigo-500/40 cursor-pointer"
          >
            <option value="all">
              全部服务器 ({onlineCount}/{nodes.length} 在线)
            </option>
            {nodes.map((n) => (
              <option key={n.id} value={n.id}>
                {n.online ? '● ' : '○ '}
                {n.name}
                {n.is_local ? ' (本机)' : ''}
              </option>
            ))}
          </select>
        </div>

        <nav className="p-2.5 space-y-1">
          {navItems.map((item) => {
            const Icon = item.icon
            const active = activeTab === item.id
            return (
              <button
                key={item.id}
                onClick={() => {
                  onSelect(item.id)
                  if (isMobile && onCloseMobile) onCloseMobile()
                }}
                className={`w-full flex items-center justify-between px-3 py-2.5 lg:py-2 rounded-lg text-sm transition-colors cursor-pointer ${
                  active
                    ? 'bg-zinc-900 text-white dark:bg-zinc-100 dark:text-zinc-950 font-medium shadow-xs'
                    : 'text-zinc-600 dark:text-zinc-400 hover:bg-zinc-100 dark:hover:bg-zinc-900 hover:text-zinc-900 dark:hover:text-zinc-100'
                }`}
              >
                <span className="flex items-center gap-2.5">
                  <Icon className="w-4 h-4 shrink-0" />
                  <span>{item.label}</span>
                </span>
                <span className="flex items-center gap-1.5">
                  {item.updateCount && item.updateCount > 0 ? (
                    <span
                      title={`${item.updateCount} 台在线节点有 Agent 更新可用`}
                      className={`text-[10px] px-1.5 py-0.5 rounded-md font-mono font-semibold ${
                        active
                          ? 'bg-amber-400 text-zinc-950'
                          : 'bg-amber-100 text-amber-700 dark:bg-amber-500/20 dark:text-amber-300'
                      }`}
                    >
                      ↑{item.updateCount}
                    </span>
                  ) : null}
                  {item.badge && (
                    <span
                      className={`text-[11px] px-1.5 py-0.5 rounded-md font-mono ${
                        active
                          ? 'bg-white/20 text-white dark:bg-zinc-900/15 dark:text-zinc-950'
                          : 'bg-zinc-100 dark:bg-zinc-800/80 text-zinc-500 dark:text-zinc-400'
                      }`}
                    >
                      {item.badge}
                    </span>
                  )}
                </span>
              </button>
            )
          })}
        </nav>
      </div>

      <div
        className={`p-3.5 border-t border-zinc-200 dark:border-zinc-800/80 text-[11px] text-zinc-500 dark:text-zinc-400 space-y-1 shrink-0 ${
          isMobile ? 'pb-[calc(0.875rem+env(safe-area-inset-bottom))]' : ''
        }`}
      >
        {selectedNode ? (
          <>
            <div className="flex items-center justify-between gap-2">
              <span className="truncate font-medium text-zinc-700 dark:text-zinc-300" title={host?.os || selectedNode.os}>
                {host?.os || selectedNode.os || selectedNode.name}
              </span>
              <span
                className={`w-2 h-2 rounded-full shrink-0 ${
                  selectedNode.online ? 'bg-emerald-500' : 'bg-zinc-400'
                }`}
              />
            </div>
            {host && (
              <>
                <div className="flex items-center justify-between font-mono">
                  <span>{host.arch}</span>
                  <span>{host.cpu_cores} vCPU</span>
                </div>
                {host.public_ip && (
                  <div className="font-mono text-zinc-600 dark:text-zinc-400">
                    公网: {host.public_ip}
                  </div>
                )}
              </>
            )}
          </>
        ) : (
          <>
            <div className="font-medium text-zinc-700 dark:text-zinc-300">
              集群聚合视图
            </div>
            <div className="flex items-center justify-between font-mono">
              <span>在线节点</span>
              <span>
                {onlineCount} / {nodes.length}
              </span>
            </div>
            <div className="font-mono text-[10px] text-zinc-400">
              HostLens Hub{hubVersion ? ` v${hubVersion}` : ''}
            </div>
          </>
        )}
      </div>
    </>
  )

  return (
    <>
      {/* Desktop persistent sidebar */}
      <aside className="hidden lg:flex w-60 shrink-0 border-r border-zinc-200 dark:border-zinc-800/80 bg-white/80 dark:bg-zinc-950/80 flex-col justify-between select-none">
        {renderSidebarContent(false)}
      </aside>

      {/* Mobile slide-over drawer */}
      {mobileOpen && (
        <div className="fixed inset-0 z-50 lg:hidden flex">
          <div
            className="fixed inset-0 bg-black/50 backdrop-blur-[1px]"
            onClick={onCloseMobile}
            aria-hidden="true"
          />
          <aside className="relative z-10 w-72 max-w-[85vw] h-full bg-white dark:bg-zinc-950 border-r border-zinc-200 dark:border-zinc-800 shadow-2xl flex flex-col justify-between select-none pt-[env(safe-area-inset-top)]">
            {renderSidebarContent(true)}
          </aside>
        </div>
      )}
    </>
  )
}
