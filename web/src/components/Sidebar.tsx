import { Dialog } from './Dialog'
import { useEffect } from 'react'
import { ChevronDown, Layers, Radar, X } from 'lucide-react'
import { globalTabs, navigation, nodeTabs, singleNodeTab } from '../navigation'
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
    if (!mobileOpen) return
    const desktop = window.matchMedia('(min-width: 1024px)')
    const close = () => { if (desktop.matches) onCloseMobile?.() }
    desktop.addEventListener('change', close)
    return () => desktop.removeEventListener('change', close)
  }, [mobileOpen, onCloseMobile])
  const onlineCount = nodes.filter((n) => n.online).length
  const updatableCount = nodes.filter(
    (n) => !n.is_local && n.online && n.update_available
  ).length
  const selectedNode =
    selectedNodeId === 'all' ? null : nodes.find((n) => n.id === selectedNodeId) || null
  const currentNode = navigation[activeTab].scope === 'node' ? selectedNode : null
  const host = currentNode?.host
  const badges: Partial<Record<NavTab, string>> = {
    nodes: `${onlineCount}/${nodes.length}`,
    overview: String(counts.projects),
    domains: String(counts.domains),
    containers: `${counts.runningContainers}/${counts.containers}`,
  }

  const renderTabs = (tabs: NavTab[], isMobile: boolean) => (
    <div className="space-y-1">
      {tabs.map((tab) => {
        const { label, icon: Icon } = navigation[tab]
        const badge = badges[tab]
        const active = activeTab === tab
        return (
          <button
            key={tab}
            aria-current={active ? 'page' : undefined}
            onClick={() => {
              onSelect(tab)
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
              <span>{label}</span>
            </span>
            <span className="flex items-center gap-1.5">
              {tab === 'nodes' && updatableCount > 0 ? (
                <span
                  title={`${updatableCount} 台在线节点有 Agent 更新可用`}
                  className={`text-[10px] px-1.5 py-0.5 rounded-md font-mono font-semibold ${
                    active
                      ? 'bg-amber-400 text-zinc-950'
                      : 'bg-amber-100 text-amber-700 dark:bg-amber-500/20 dark:text-amber-300'
                  }`}
                >
                  ↑{updatableCount}
                </span>
              ) : null}
              {badge && (
                <span
                  className={`text-[11px] px-1.5 py-0.5 rounded-md font-mono ${
                    active
                      ? 'bg-white/20 text-white dark:bg-zinc-900/15 dark:text-zinc-950'
                      : 'bg-zinc-100 dark:bg-zinc-800/80 text-zinc-500 dark:text-zinc-400'
                  }`}
                >
                  {badge}
                </span>
              )}
            </span>
          </button>
        )
      })}
    </div>
  )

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
                多服务器控制台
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

        <nav aria-label="全局管理" className="px-2.5 py-4 border-b border-zinc-200 dark:border-zinc-800">
          <h2 className="px-3 mb-2 text-xs font-semibold tracking-wider text-zinc-500 dark:text-zinc-400">
            全局管理
          </h2>
          {renderTabs(globalTabs, isMobile)}
        </nav>

        <nav aria-label="节点资源" className="px-2.5 py-4">
          <h2 className="px-3 mb-2 text-xs font-semibold tracking-wider text-zinc-500 dark:text-zinc-400">
            节点资源
            {singleNodeTab(activeTab) && <span className="float-right text-[11px] font-normal tracking-normal">单台服务器</span>}
          </h2>
          <div className="relative mb-2">
            <div className="absolute inset-y-0 left-3 flex items-center justify-center w-4 pointer-events-none">
              {selectedNode ? (
                <span className={`w-2 h-2 rounded-full ${selectedNode.online ? 'bg-emerald-500' : 'bg-zinc-400'}`} />
              ) : (
                <Layers className="w-4 h-4 text-indigo-500 dark:text-indigo-400" />
              )}
            </div>
            <select
              aria-label="选择节点"
              title={selectedNode?.name || '全部服务器'}
              value={selectedNodeId}
              onChange={(e) => onSelectNode(e.target.value)}
              className="w-full appearance-none dark:scheme-dark truncate rounded-lg border border-indigo-200 dark:border-indigo-500/30 bg-indigo-50 dark:bg-indigo-500/10 pl-9 pr-8 py-2.5 lg:py-2 text-xs font-medium text-indigo-800 dark:text-indigo-200 focus:outline-none focus:ring-2 focus:ring-indigo-500/40 cursor-pointer"
            >
              {!singleNodeTab(activeTab) && <option value="all">全部服务器 ({onlineCount}/{nodes.length} 在线)</option>}
              {selectedNodeId !== 'all' && !selectedNode && <option value={selectedNodeId} disabled>节点不可用</option>}
              {nodes.map((n) => (
                <option key={n.id} value={n.id}>
                  {n.name}
                  {n.is_local ? ' (本机)' : ''}
                  {n.online ? '' : ' (离线)'}
                </option>
              ))}
            </select>
            <ChevronDown className="absolute top-1/2 -translate-y-1/2 right-3 w-4 h-4 text-indigo-500 dark:text-indigo-400 pointer-events-none" />
          </div>
          {renderTabs(nodeTabs, isMobile)}
        </nav>
      </div>

      <div
        className={`p-3.5 border-t border-zinc-200 dark:border-zinc-800/80 text-[11px] text-zinc-500 dark:text-zinc-400 space-y-1 shrink-0 ${
          isMobile ? 'pb-[calc(0.875rem+env(safe-area-inset-bottom))]' : ''
        }`}
      >
        {currentNode ? (
          <>
            <div className="flex items-center justify-between gap-2">
              <span className="truncate font-medium text-zinc-700 dark:text-zinc-300" title={host?.os || currentNode.os}>
                {host?.os || currentNode.os || currentNode.name}
              </span>
              <span
                className={`w-2 h-2 rounded-full shrink-0 ${
                  currentNode.online ? 'bg-emerald-500' : 'bg-zinc-400'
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
        <Dialog aria-label="导航菜单" onDismiss={() => onCloseMobile?.()} className="fixed inset-0 z-50 lg:hidden flex">
          <div
            className="fixed inset-0 bg-black/50 backdrop-blur-[1px]"
            onClick={onCloseMobile}
            aria-hidden="true"
          />
          <aside className="relative z-10 w-72 max-w-[85vw] h-full bg-white dark:bg-zinc-950 border-r border-zinc-200 dark:border-zinc-800 shadow-2xl flex flex-col justify-between select-none pt-[env(safe-area-inset-top)]">
            {renderSidebarContent(true)}
          </aside>
        </Dialog>
      )}
    </>
  )
}
