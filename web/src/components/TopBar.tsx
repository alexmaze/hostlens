import { ActionMenu } from './ActionMenu'
import { useEffect, useRef, useState } from 'react'
import {
  Activity,
  ArrowDownUp,
  Cpu,
  HardDrive,
  MemoryStick,
  Menu,
  Moon,
  Network,
  RefreshCw,
  Search,
  Server,
  Shield,
  Sun,
  Terminal,
  WifiOff,
  X,
} from 'lucide-react'
import { formatBytes, formatBytesPerSec, formatRelativeTime, formatUptime } from '../api'
import { navigation, searchHints } from '../navigation'
import type { NavTab, NodeView } from '../types'

interface TopBarProps {
  activeTab: NavTab
  selectedNode: NodeView | null
  nodes: NodeView[]
  search: string
  onSearchChange: (v: string) => void
  onRefresh: () => void
  refreshing: boolean
  dark: boolean
  onToggleDark: () => void
  onOpenMobileMenu: () => void
  onOpenSecurity?: () => void
  onToggleTerminal?: () => void
  terminalTabCount?: number
  terminalActive?: boolean
  authUsername?: string
}

export function TopBar({
  activeTab,
  selectedNode,
  nodes,
  search,
  onSearchChange,
  onRefresh,
  refreshing,
  dark,
  onToggleDark,
  onOpenMobileMenu,
  onOpenSecurity,
  onToggleTerminal,
  terminalTabCount = 0,
  terminalActive = false,
  authUsername,
}: TopBarProps) {
  const inputRef = useRef<HTMLInputElement>(null)
  const mobileInputRef = useRef<HTMLInputElement>(null)
  const [mobileSearchOpen, setMobileSearchOpen] = useState(false)

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const activeEl = document.activeElement as HTMLElement | null
      if (e.defaultPrevented || document.querySelector('dialog[open]') ||
        activeEl?.closest('.xterm, .monaco-editor, textarea, [contenteditable=true]')) return
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        if (window.innerWidth < 1024) {
          setMobileSearchOpen(true)
          setTimeout(() => mobileInputRef.current?.focus(), 0)
        } else {
          inputRef.current?.focus()
        }
      } else if (
        e.key === '/' &&
        document.activeElement?.tagName !== 'INPUT' &&
        document.activeElement?.tagName !== 'TEXTAREA'
      ) {
        e.preventDefault()
        if (window.innerWidth < 1024) {
          setMobileSearchOpen(true)
          setTimeout(() => mobileInputRef.current?.focus(), 0)
        } else {
          inputRef.current?.focus()
        }
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])

  const host = selectedNode?.host || null
  const rootDisk = host?.disks?.[0]

  const onlineNodes = nodes.filter((n) => n.online)
  const totalCores = nodes.reduce((acc, n) => acc + (n.host?.cpu_cores || 0), 0)
  const totalMem = nodes.reduce((acc, n) => acc + (n.host?.mem_total_bytes || 0), 0)
  const usedMem = nodes.reduce((acc, n) => acc + (n.host?.mem_used_bytes || 0), 0)
  const hasClusterDiskIO = onlineNodes.some((n) => Boolean(n.host?.disk_io))
  const clusterDiskRead = onlineNodes.reduce(
    (acc, n) => acc + (n.host?.disk_io?.read_bytes_per_sec || 0),
    0
  )
  const clusterDiskWrite = onlineNodes.reduce(
    (acc, n) => acc + (n.host?.disk_io?.write_bytes_per_sec || 0),
    0
  )
  const hasClusterNetIO = onlineNodes.some((n) => Boolean(n.host?.net_io))
  const clusterNetRx = onlineNodes.reduce(
    (acc, n) => acc + (n.host?.net_io?.rx_bytes_per_sec || 0),
    0
  )
  const clusterNetTx = onlineNodes.reduce(
    (acc, n) => acc + (n.host?.net_io?.tx_bytes_per_sec || 0),
    0
  )

  const renderMetrics = (compact: boolean) =>
    selectedNode ? (
      <>
        {!selectedNode.online && (
          <>
            <div className="inline-flex items-center gap-1.5 px-2 py-0.5 rounded-md bg-amber-50 dark:bg-amber-500/10 text-amber-700 dark:text-amber-300 border border-amber-200/70 dark:border-amber-500/25 shrink-0">
              <WifiOff className="w-3 h-3" />
              <span>离线 · {formatRelativeTime(selectedNode.last_seen_at)}</span>
            </div>
            <div className="w-px h-3.5 bg-zinc-200 dark:bg-zinc-800 shrink-0" />
          </>
        )}

        <div className="flex items-center gap-1.5 shrink-0" title="CPU 使用率">
          <Cpu className="w-3.5 h-3.5 text-indigo-500" />
          <span className="text-zinc-400 dark:text-zinc-500">CPU</span>
          <span className="font-mono font-medium text-zinc-900 dark:text-zinc-100">
            {host ? `${host.cpu_percent.toFixed(1)}%` : '--'}
          </span>
        </div>

        <div className="w-px h-3.5 bg-zinc-200 dark:bg-zinc-800 shrink-0" />

        <div
          className="flex items-center gap-1.5 shrink-0"
          title={
            host ? `${formatBytes(host.mem_used_bytes)} / ${formatBytes(host.mem_total_bytes)}` : ''
          }
        >
          <MemoryStick className="w-3.5 h-3.5 text-emerald-500" />
          <span className="text-zinc-400 dark:text-zinc-500">内存</span>
          <span className="font-mono font-medium text-zinc-900 dark:text-zinc-100">
            {host
              ? compact
                ? `${host.mem_percent.toFixed(0)}% (${formatBytes(host.mem_used_bytes)})`
                : `${formatBytes(host.mem_used_bytes)} / ${formatBytes(host.mem_total_bytes)} (${host.mem_percent.toFixed(0)}%)`
              : '--'}
          </span>
        </div>

        {rootDisk && (
          <>
            <div className="w-px h-3.5 bg-zinc-200 dark:bg-zinc-800 shrink-0" />
            <div className="flex items-center gap-1.5 shrink-0" title="根分区磁盘使用率">
              <HardDrive className="w-3.5 h-3.5 text-amber-500" />
              <span className="text-zinc-400 dark:text-zinc-500">磁盘</span>
              <span className="font-mono font-medium text-zinc-900 dark:text-zinc-100">
                {compact
                  ? `${rootDisk.used_percent.toFixed(0)}%`
                  : `${formatBytes(rootDisk.used_bytes)} / ${formatBytes(rootDisk.total_bytes)} (${rootDisk.used_percent.toFixed(0)}%)`}
              </span>
            </div>
          </>
        )}

        {host?.disk_io && (
          <>
            <div className="w-px h-3.5 bg-zinc-200 dark:bg-zinc-800 shrink-0" />
            <div
              className="flex items-center gap-1.5 shrink-0"
              title={`磁盘实时 IO · 读 ${formatBytesPerSec(host.disk_io.read_bytes_per_sec)} / 写 ${formatBytesPerSec(host.disk_io.write_bytes_per_sec)}`}
            >
              <ArrowDownUp className="w-3.5 h-3.5 text-violet-500" />
              <span className="text-zinc-400 dark:text-zinc-500">IO</span>
              <span className="font-mono font-medium text-zinc-900 dark:text-zinc-100">
                读 {formatBytesPerSec(host.disk_io.read_bytes_per_sec)} · 写{' '}
                {formatBytesPerSec(host.disk_io.write_bytes_per_sec)}
              </span>
            </div>
          </>
        )}

        {host?.net_io && (
          <>
            <div className="w-px h-3.5 bg-zinc-200 dark:bg-zinc-800 shrink-0" />
            <div
              className="flex items-center gap-1.5 shrink-0"
              title={`网络实时流量 · 下行 ${formatBytesPerSec(host.net_io.rx_bytes_per_sec)} / 上行 ${formatBytesPerSec(host.net_io.tx_bytes_per_sec)}`}
            >
              <Network className="w-3.5 h-3.5 text-cyan-500" />
              <span className="text-zinc-400 dark:text-zinc-500">网络</span>
              <span className="font-mono font-medium text-zinc-900 dark:text-zinc-100">
                ↓{formatBytesPerSec(host.net_io.rx_bytes_per_sec)} ↑
                {formatBytesPerSec(host.net_io.tx_bytes_per_sec)}
              </span>
            </div>
          </>
        )}

        {host && (
          <>
            <div
              className={`w-px h-3.5 bg-zinc-200 dark:bg-zinc-800 shrink-0 ${
                compact ? '' : 'hidden xl:block'
              }`}
            />
            <div
              className={`items-center gap-1.5 shrink-0 ${
                compact ? 'flex' : 'hidden xl:flex'
              }`}
            >
              <Activity className="w-3.5 h-3.5 text-sky-500" />
              <span className="text-zinc-400 dark:text-zinc-500">Load</span>
              <span className="font-mono text-zinc-800 dark:text-zinc-200">
                {host.load1.toFixed(2)} {host.load5.toFixed(2)} {host.load15.toFixed(2)}
              </span>
              {!compact && (
                <span className="text-zinc-400 dark:text-zinc-500 ml-1">
                  Up {formatUptime(host.uptime_seconds)}
                </span>
              )}
            </div>
          </>
        )}
      </>
    ) : (
      <>
        <div className="flex items-center gap-1.5 shrink-0">
          <Server className="w-3.5 h-3.5 text-indigo-500" />
          <span className="text-zinc-400 dark:text-zinc-500">节点在线</span>
          <span className="font-mono font-medium text-zinc-900 dark:text-zinc-100">
            {onlineNodes.length} / {nodes.length}
          </span>
        </div>

        <div className="w-px h-3.5 bg-zinc-200 dark:bg-zinc-800 shrink-0" />

        <div className="flex items-center gap-1.5 shrink-0">
          <Cpu className="w-3.5 h-3.5 text-sky-500" />
          <span className="text-zinc-400 dark:text-zinc-500">总算力</span>
          <span className="font-mono font-medium text-zinc-900 dark:text-zinc-100">
            {totalCores} vCPU
          </span>
        </div>

        {totalMem > 0 && (
          <>
            <div className="w-px h-3.5 bg-zinc-200 dark:bg-zinc-800 shrink-0" />
            <div className="flex items-center gap-1.5 shrink-0">
              <MemoryStick className="w-3.5 h-3.5 text-emerald-500" />
              <span className="text-zinc-400 dark:text-zinc-500">总内存</span>
              <span className="font-mono font-medium text-zinc-900 dark:text-zinc-100">
                {formatBytes(usedMem)} / {formatBytes(totalMem)}
              </span>
            </div>
          </>
        )}

        {hasClusterDiskIO && (
          <>
            <div className="w-px h-3.5 bg-zinc-200 dark:bg-zinc-800 shrink-0" />
            <div
              className="flex items-center gap-1.5 shrink-0"
              title={`在线节点总磁盘 IO · 读 ${formatBytesPerSec(clusterDiskRead)} / 写 ${formatBytesPerSec(clusterDiskWrite)}`}
            >
              <ArrowDownUp className="w-3.5 h-3.5 text-violet-500" />
              <span className="text-zinc-400 dark:text-zinc-500">总 IO</span>
              <span className="font-mono font-medium text-zinc-900 dark:text-zinc-100">
                读 {formatBytesPerSec(clusterDiskRead)} · 写 {formatBytesPerSec(clusterDiskWrite)}
              </span>
            </div>
          </>
        )}

        {hasClusterNetIO && (
          <>
            <div className="w-px h-3.5 bg-zinc-200 dark:bg-zinc-800 shrink-0" />
            <div
              className="flex items-center gap-1.5 shrink-0"
              title={`在线节点总网络流量 · 下行 ${formatBytesPerSec(clusterNetRx)} / 上行 ${formatBytesPerSec(clusterNetTx)}`}
            >
              <Network className="w-3.5 h-3.5 text-cyan-500" />
              <span className="text-zinc-400 dark:text-zinc-500">总网络</span>
              <span className="font-mono font-medium text-zinc-900 dark:text-zinc-100">
                ↓{formatBytesPerSec(clusterNetRx)} ↑{formatBytesPerSec(clusterNetTx)}
              </span>
            </div>
          </>
        )}
      </>
    )

  useEffect(() => { setMobileSearchOpen(false) }, [activeTab])

  const searchExpanded = mobileSearchOpen || search.length > 0

  return (
    <header className="relative z-20 shrink-0 border-b border-zinc-200 dark:border-zinc-800/80 bg-white/85 dark:bg-zinc-950/85 backdrop-blur pt-[env(safe-area-inset-top)]">
      {/* Main header row */}
      <div className="h-14 px-3 sm:px-4 lg:px-5 flex items-center justify-between gap-2 lg:gap-4">
        {/* Mobile: Hamburger + Page / Node title */}
        <div className="flex lg:hidden items-center gap-2 min-w-0">
          <button
            onClick={onOpenMobileMenu}
            aria-label="打开导航菜单"
            className="p-2 -ml-1 rounded-lg text-zinc-600 dark:text-zinc-300 hover:bg-zinc-100 dark:hover:bg-zinc-900 transition-colors cursor-pointer shrink-0"
          >
            <Menu className="w-5 h-5" />
          </button>
          <div className="min-w-0 leading-tight">
            <div className="text-[13px] sm:text-sm font-semibold text-zinc-900 dark:text-zinc-100 truncate">
              {navigation[activeTab].label}
            </div>
            <div className="text-[11px] text-zinc-500 dark:text-zinc-400 truncate flex items-center gap-1">
              {navigation[activeTab].scope === 'global' ? (
                <span>全局管理</span>
              ) : selectedNode ? (
                <>
                  <span
                    className={`w-1.5 h-1.5 rounded-full shrink-0 ${
                      selectedNode.online ? 'bg-emerald-500' : 'bg-zinc-400'
                    }`}
                  />
                  <span className="truncate">{selectedNode.name}</span>
                </>
              ) : (
                <span>全部服务器 ({onlineNodes.length}/{nodes.length})</span>
              )}
            </div>
          </div>
        </div>

        {/* Desktop: Live Host Metrics or Cluster Summary */}
        <div className="hidden lg:flex items-center gap-4 text-xs text-zinc-600 dark:text-zinc-400 overflow-x-auto no-scrollbar">
          {renderMetrics(false)}
        </div>

        {/* Search + Actions */}
        <div className="flex items-center gap-1.5 sm:gap-2 shrink-0">
          {/* Desktop Search */}
          <div className="relative hidden lg:block">
            <Search className="w-3.5 h-3.5 text-zinc-400 absolute left-2.5 top-1/2 -translate-y-1/2 pointer-events-none" />
            <input
              ref={inputRef}
              type="text"
              value={search}
              onChange={(e) => onSearchChange(e.target.value)}
              placeholder={searchHints[activeTab]}
              aria-label={searchHints[activeTab]}
              className="w-56 xl:w-64 pl-8 pr-3 py-1.5 text-xs rounded-lg border border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-900 focus:outline-none focus:ring-2 focus:ring-indigo-500/40 focus:border-indigo-500 transition-all"
            />
          </div>

          {/* Mobile Search Toggle */}
          <button
            onClick={() => {
              if (mobileSearchOpen && !search) {
                setMobileSearchOpen(false)
              } else {
                setMobileSearchOpen(true)
                setTimeout(() => mobileInputRef.current?.focus(), 0)
              }
            }}
            aria-label="搜索"
            title="搜索"
            className={`lg:hidden p-2 rounded-lg border transition-colors cursor-pointer ${
              searchExpanded
                ? 'border-indigo-300 dark:border-indigo-500/50 bg-indigo-50 dark:bg-indigo-500/10 text-indigo-600 dark:text-indigo-400'
                : 'border-zinc-200 dark:border-zinc-800 hover:bg-zinc-100 dark:hover:bg-zinc-900 text-zinc-600 dark:text-zinc-400'
            }`}
          >
            <Search className="w-4 h-4" />
          </button>

          <button
            onClick={onRefresh}
            disabled={refreshing}
            title="立即刷新"
            aria-label="立即刷新"
            className="hidden lg:block p-2 rounded-lg border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-100 dark:hover:bg-zinc-900 text-zinc-600 dark:text-zinc-400 transition-colors cursor-pointer disabled:opacity-50"
          >
            <RefreshCw className={`w-4 h-4 lg:w-3.5 lg:h-3.5 ${refreshing ? 'animate-spin' : ''}`} />
          </button>

          <button
            onClick={onToggleDark}
            title={dark ? '切换到浅色模式' : '切换到深色模式'}
            aria-label={dark ? '切换到浅色模式' : '切换到深色模式'}
            className="hidden lg:block p-2 rounded-lg border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-100 dark:hover:bg-zinc-900 text-zinc-600 dark:text-zinc-400 transition-colors cursor-pointer"
          >
            {dark ? (
              <Sun className="w-4 h-4 lg:w-3.5 lg:h-3.5" />
            ) : (
              <Moon className="w-4 h-4 lg:w-3.5 lg:h-3.5" />
            )}
          </button>

          {onToggleTerminal && (
            <button
              onClick={onToggleTerminal}
              title={terminalTabCount > 0 ? `终端 (${terminalTabCount} 个标签)` : '打开终端'}
              aria-label="打开终端"
              className={`relative p-2 rounded-lg border transition-colors cursor-pointer ${
                terminalActive
                  ? 'border-emerald-300 dark:border-emerald-500/50 bg-emerald-50 dark:bg-emerald-500/15 text-emerald-600 dark:text-emerald-400'
                  : 'border-zinc-200 dark:border-zinc-800 hover:bg-zinc-100 dark:hover:bg-zinc-900 text-zinc-600 dark:text-zinc-400'
              }`}
            >
              <Terminal className="w-4 h-4 lg:w-3.5 lg:h-3.5" />
              {terminalTabCount > 0 && (
                <span className="absolute -top-1 -right-1 flex h-4 min-w-4 items-center justify-center rounded-full bg-emerald-500 px-1 text-[10px] font-semibold text-white">
                  {terminalTabCount}
                </span>
              )}
            </button>
          )}

          <div className="lg:hidden">
            <ActionMenu label="更多操作">
              <button onClick={onRefresh} disabled={refreshing}><RefreshCw className="size-4" />立即刷新</button>
              <button onClick={onToggleDark}>
                {dark ? <Sun className="size-4" /> : <Moon className="size-4" />}
                {dark ? '切换到浅色模式' : '切换到深色模式'}
              </button>
              {onOpenSecurity && <button onClick={onOpenSecurity}><Shield className="size-4" />账号与安全设置</button>}
            </ActionMenu>
          </div>
          {onOpenSecurity && (
            <button
              onClick={onOpenSecurity}
              title={authUsername ? `安全设置 (${authUsername})` : '账号与安全设置'}
              aria-label="账号与安全设置"
              className="hidden lg:block p-2 rounded-lg border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-100 dark:hover:bg-zinc-900 text-indigo-600 dark:text-indigo-400 transition-colors cursor-pointer"
            >
              <Shield className="w-4 h-4 lg:w-3.5 lg:h-3.5" />
            </button>
          )}
        </div>
      </div>

      {/* Mobile expandable search bar */}
      {searchExpanded && (
        <div className="lg:hidden px-3 pb-2.5 flex items-center gap-2">
          <div className="relative flex-1">
            <Search className="w-3.5 h-3.5 text-zinc-400 absolute left-2.5 top-1/2 -translate-y-1/2 pointer-events-none" />
            <input
              ref={mobileInputRef}
              type="text"
              value={search}
              onChange={(e) => onSearchChange(e.target.value)}
              placeholder={searchHints[activeTab]}
              aria-label={searchHints[activeTab]}
              className="w-full pl-8 pr-8 py-1.5 text-xs rounded-lg border border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-900 focus:outline-none focus:ring-2 focus:ring-indigo-500/40 focus:border-indigo-500"
            />
            {search && (
              <button
                onClick={() => onSearchChange('')}
                aria-label="清空搜索"
                className="absolute right-2 top-1/2 -translate-y-1/2 p-0.5 text-zinc-400 hover:text-zinc-600 dark:hover:text-zinc-200 cursor-pointer"
              >
                <X className="w-3.5 h-3.5" />
              </button>
            )}
          </div>
          <button
            onClick={() => {
              onSearchChange('')
              setMobileSearchOpen(false)
            }}
            className="px-2.5 py-1.5 text-xs text-zinc-500 hover:text-zinc-800 dark:hover:text-zinc-200 cursor-pointer shrink-0"
          >
            取消
          </button>
        </div>
      )}

      {/* Mobile compact horizontally scrollable metrics strip */}
      <div className="lg:hidden px-3 py-1.5 border-t border-zinc-100 dark:border-zinc-800/60 bg-zinc-50/70 dark:bg-zinc-900/40 flex items-center gap-3 text-[11px] text-zinc-600 dark:text-zinc-400 overflow-x-auto no-scrollbar">
        {renderMetrics(true)}
      </div>
    </header>
  )
}
