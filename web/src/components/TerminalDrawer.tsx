import { actionUnavailable } from '../nodeActions'
import { ActionMenu } from './ActionMenu'
import {
  Box,
  ChevronDown,
  ChevronUp,
  Keyboard,
  Maximize2,
  Minimize2,
  Minus,
  Plus,
  RefreshCw,
  Terminal as TerminalIcon,
  X,
} from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import type { NodeView, TerminalOpenRequest, TerminalStatus, TerminalTab } from '../types'
import { TerminalView, type TerminalViewHandle } from './TerminalView'

interface Props {
  unavailable: string
  tabs: TerminalTab[]
  activeTabId: string | null
  open: boolean
  minimized: boolean
  nodes: NodeView[]
  onSelectTab: (id: string) => void
  onCloseTab: (id: string) => void
  onOpenNew: (req: TerminalOpenRequest) => void
  onReconnectTab: (id: string, customShell?: string) => void
  onToggleMinimize: () => void
  onCloseDrawer: () => void
}

interface TabRuntimeState {
  status: TerminalStatus
  detail?: string
}

const MIN_HEIGHT = 200
const DEFAULT_HEIGHT = 360

export function TerminalDrawer({
  tabs, unavailable,
  activeTabId,
  open,
  minimized,
  nodes,
  onSelectTab,
  onCloseTab,
  onOpenNew,
  onReconnectTab,
  onToggleMinimize,
  onCloseDrawer,
}: Props) {
  const [height, setHeight] = useState<number>(() => {
    const saved = Number(localStorage.getItem('hostlens-term-height') || DEFAULT_HEIGHT)
    return Number.isFinite(saved) && saved >= MIN_HEIGHT ? saved : DEFAULT_HEIGHT
  })
  const [maximized, setMaximized] = useState(false)
  const [fontSize, setFontSize] = useState<number>(() => {
    const saved = Number(localStorage.getItem('hostlens-term-fontsize') || 13)
    return Number.isFinite(saved) && saved >= 10 && saved <= 22 ? saved : 13
  })
  const [nodeMenuOpen, setNodeMenuOpen] = useState(false)
  const [shellInputOpen, setShellInputOpen] = useState(false)
  const [customShell, setCustomShell] = useState('')
  const [showMobileBar, setShowMobileBar] = useState(false)
  const [ctrlModifier, setCtrlModifier] = useState(false)
  const [runtimeMap, setRuntimeMap] = useState<Record<string, TabRuntimeState>>({})

  const termHandlesRef = useRef<Record<string, TerminalViewHandle | null>>({})
  const nodeMenuRef = useRef<HTMLDivElement | null>(null)
  const draggingRef = useRef<{ startY: number; startHeight: number } | null>(null)

  const activeTab = tabs.find((t) => t.id === activeTabId) || tabs[0] || null
  const selectedTab = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!open || minimized) setNodeMenuOpen(false)
    if (open && !minimized) selectedTab.current?.scrollIntoView({ inline: 'nearest', block: 'nearest' })
  }, [activeTabId, open, minimized])
  const reconnectReason = activeTab && actionUnavailable(nodes.find(n => n.id === activeTab.nodeId), activeTab.kind)
  const activeRuntime = activeTab ? runtimeMap[activeTab.id] : undefined

  useEffect(() => {
    localStorage.setItem('hostlens-term-fontsize', String(fontSize))
  }, [fontSize])

  // Close node picker dropdown on outside click
  useEffect(() => {
    if (!nodeMenuOpen) return
    const onDocClick = (e: MouseEvent) => {
      if (nodeMenuRef.current && !nodeMenuRef.current.contains(e.target as Node)) {
        setNodeMenuOpen(false)
      }
    }
    document.addEventListener('mousedown', onDocClick)
    return () => document.removeEventListener('mousedown', onDocClick)
  }, [nodeMenuOpen])

  // Drag resize handle
  useEffect(() => {
    const onMouseMove = (e: MouseEvent) => {
      if (!draggingRef.current) return
      const delta = draggingRef.current.startY - e.clientY
      const maxH = Math.max(MIN_HEIGHT, Math.floor(window.innerHeight * 0.85))
      const next = Math.max(MIN_HEIGHT, Math.min(maxH, draggingRef.current.startHeight + delta))
      setHeight(next)
    }
    const onMouseUp = () => {
      if (!draggingRef.current) return
      draggingRef.current = null
      document.body.style.cursor = ''
      document.body.style.userSelect = ''
      setHeight((h) => {
        localStorage.setItem('hostlens-term-height', String(h))
        return h
      })
    }
    window.addEventListener('mousemove', onMouseMove)
    window.addEventListener('mouseup', onMouseUp)
    return () => {
      window.removeEventListener('mousemove', onMouseMove)
      window.removeEventListener('mouseup', onMouseUp)
    }
  }, [])

  const handleStatusChange = useCallback(
    (tabId: string, status: TerminalStatus, detail?: string) => {
      setRuntimeMap((prev) => ({ ...prev, [tabId]: { status, detail } }))
    },
    []
  )

  const sendActiveInput = (data: string) => {
    if (!activeTab) return
    termHandlesRef.current[activeTab.id]?.sendInput(data)
    if (ctrlModifier) setCtrlModifier(false)
  }

  if (!open && tabs.length === 0) {
    return null
  }

  const isExpanded = open && !minimized
  const connectedCount = tabs.filter((t) => runtimeMap[t.id]?.status === 'connected').length

  return (
    <div
      className={
        maximized && isExpanded
          ? 'fixed inset-0 z-50 flex flex-col bg-[#0d1117] text-slate-200 shadow-2xl'
          : 'fixed inset-x-0 bottom-0 z-40 flex flex-col border-t border-[#30363d] bg-[#0d1117] text-slate-200 shadow-[0_-8px_30px_rgba(0,0,0,0.45)]'
      }
      style={
        !isExpanded
          ? undefined
          : maximized
            ? undefined
            : { height: `min(${height}px, 85dvh)` }
      }
    >
      {/* VS Code-style Top Sash Resize Handle (overlaps top border, highlights blue on hover) */}
      {isExpanded && !maximized && (
        <div
          onMouseDown={(e) => {
            e.preventDefault()
            draggingRef.current = { startY: e.clientY, startHeight: height }
            document.body.style.cursor = 'row-resize'
            document.body.style.userSelect = 'none'
          }}
          title="上下拖拽调整终端高度"
          className="absolute inset-x-0 -top-[2px] z-10 h-[5px] cursor-row-resize transition-colors hover:bg-[#58a6ff]/70"
        />
      )}

      {/* VS Code-style Panel Header & Flush Tab Bar */}
      <div className="flex h-9 shrink-0 items-stretch justify-between bg-[#161b22] select-none">
        {/* Left: Flush Full-Height Tabs + New Tab button */}
        <div className="flex min-w-0 flex-1 items-stretch">
          {!isExpanded ? (
            <button
              onClick={onToggleMinimize}
              className="flex items-center gap-2 px-3 text-xs font-medium text-slate-300 transition-colors hover:bg-white/[0.06] hover:text-white cursor-pointer"
            >
              <TerminalIcon className="h-3.5 w-3.5 text-[#58a6ff]" />
              <span className="uppercase tracking-wider text-[11px]">Terminal</span>
              <span className="rounded bg-white/10 px-1.5 py-0.5 text-[10px] tabular-nums text-slate-300">
                {tabs.length}
              </span>
              {connectedCount > 0 && (
                <span className="inline-flex items-center gap-1 text-[10px] text-emerald-400">
                  <span className="h-1.5 w-1.5 rounded-full bg-emerald-400" />
                  {connectedCount}
                </span>
              )}
              <ChevronUp className="h-3.5 w-3.5 text-slate-400" />
            </button>
          ) : (
            <>
              <div className="no-scrollbar flex min-w-0 items-stretch overflow-x-auto">
                {tabs.map((tab) => {
                  const rt = runtimeMap[tab.id]
                  const isAct = activeTab?.id === tab.id
                  const dotColor =
                    rt?.status === 'connected'
                      ? 'bg-emerald-400'
                      : rt?.status === 'connecting'
                        ? 'bg-amber-400 animate-pulse'
                        : rt?.status === 'error'
                          ? 'bg-rose-400'
                          : 'bg-slate-500'
                  return (
                    <div
                      key={tab.id}
                      ref={isAct ? selectedTab : null}
                      onClick={() => onSelectTab(tab.id)}
                      className={`group relative flex h-full max-w-[calc(100vw-12rem)] sm:max-w-[210px] shrink-0 cursor-pointer items-center gap-2 border-r border-[#21262d] px-3 text-xs transition-colors ${
                        isAct
                          ? 'bg-[#0d1117] text-slate-100'
                          : 'border-b border-b-[#21262d] bg-[#161b22] text-slate-400 hover:bg-[#1c2128] hover:text-slate-200'
                      }`}
                      title={`${tab.title}${tab.cwd ? ` (${tab.cwd})` : ''}${rt?.detail ? ` - ${rt.detail}` : ''}`}
                    >
                      {/* VS Code top accent line on active tab */}
                      {isAct && (
                        <span className="pointer-events-none absolute inset-x-0 top-0 h-[2px] bg-[#58a6ff]" />
                      )}
                      {tab.kind === 'container' ? (
                        <Box className="h-3.5 w-3.5 shrink-0 text-sky-400" />
                      ) : (
                        <TerminalIcon className="h-3.5 w-3.5 shrink-0 text-slate-400 group-hover:text-slate-200" />
                      )}
                      <button className="truncate font-normal" type="button" aria-pressed={isAct}>{tab.title}</button>
                      <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${dotColor}`} />
                      <button
                        onClick={(e) => {
                          e.stopPropagation()
                          onCloseTab(tab.id)
                        }}
                        title="关闭此终端"
                        className={`ml-0.5 flex h-6 w-6 shrink-0 items-center justify-center rounded transition-opacity hover:bg-white/15 hover:text-white cursor-pointer ${
                          isAct ? 'opacity-70 hover:opacity-100' : 'opacity-60 sm:opacity-0 group-hover:opacity-70 hover:!opacity-100'
                        }`}
                      >
                        <X className="h-3 w-3" />
                      </button>
                    </div>
                  )
                })}
              </div>

              {/* New Host Terminal Dropdown (VS Code '+' button on empty tab bar space) */}
              <div
                className="flex sm:relative flex-1 items-center border-b border-[#21262d] px-1.5"
                ref={nodeMenuRef}
              >
                <button
                  onClick={() => setNodeMenuOpen((v) => !v)}
                  title="新建宿主机终端"
                  className="flex h-6 w-6 items-center justify-center rounded text-slate-400 transition-colors hover:bg-white/10 hover:text-slate-100 cursor-pointer"
                >
                  <Plus className="h-3.5 w-3.5" />
                </button>
                {nodeMenuOpen && (
                  <div className="absolute left-2 sm:left-1.5 top-9 z-50 mt-1 w-48 sm:w-56 rounded-md border border-[#30363d] bg-[#1c2128] py-1 shadow-2xl">
                    <div className="border-b border-[#30363d] px-3 py-1.5 text-[11px] font-medium text-slate-400">
                      选择节点新建终端
                    </div>
                    <div className="max-h-60 overflow-y-auto py-1">
                      {nodes.map((n) => {
                        const online = n.online
                        const supported = !actionUnavailable(n, 'host')
                        const disabled = !online || !supported
                        return (
                          <button
                            key={n.id}
                            disabled={disabled}
                            onClick={() => {
                              setNodeMenuOpen(false)
                              onOpenNew({
                                nodeId: n.id,
                                nodeName: n.name,
                                kind: 'host',
                              })
                            }}
                            className="flex w-full items-center justify-between gap-2 px-3 py-1.5 text-left text-xs text-slate-200 hover:bg-[#58a6ff]/20 hover:text-white disabled:cursor-not-allowed disabled:opacity-45 cursor-pointer"
                          >
                            <span className="flex min-w-0 items-center gap-2">
                              <span
                                className={`h-1.5 w-1.5 shrink-0 rounded-full ${
                                  online ? 'bg-emerald-400' : 'bg-slate-500'
                                }`}
                              />
                              <span className="truncate">{n.name}</span>
                            </span>
                            {!online ? (
                              <span className="shrink-0 text-[10px] text-slate-500">离线</span>
                            ) : !supported ? (
                              <span className="shrink-0 text-[10px] text-amber-400">未授权</span>
                            ) : n.is_local ? (
                              <span className="shrink-0 text-[10px] text-slate-500">本机</span>
                            ) : null}
                          </button>
                        )
                      })}
                    </div>
                  </div>
                )}
              </div>
            </>
          )}
        </div>

        {/* Right: VS Code-style compact icon toolbar */}
        <div
          className={`flex shrink-0 items-center gap-0.5 px-2 ${
            isExpanded ? 'border-b border-[#21262d]' : ''
          }`}
        >
          {isExpanded && activeTab && (
            <>
              {/* Custom shell switch for container tabs */}
              {activeTab.kind === 'container' && (
                <div className="relative mr-1 hidden items-center sm:flex">
                  {shellInputOpen ? (
                    <form
                      onSubmit={(e) => {
                        e.preventDefault()
                        setShellInputOpen(false)
                        onReconnectTab(activeTab.id, customShell.trim() || undefined)
                      }}
                      className="flex items-center gap-1"
                    >
                      <input
                        type="text"
                        value={customShell}
                        onChange={(e) => setCustomShell(e.target.value)}
                        placeholder="/bin/sh"
                        autoFocus
                        className="w-24 rounded border border-[#30363d] bg-[#0d1117] px-1.5 py-0.5 text-[11px] text-slate-200 outline-none focus:border-[#58a6ff]"
                      />
                      <button
                        type="submit"
                        className="rounded bg-[#238636] px-1.5 py-0.5 text-[11px] text-white hover:bg-[#2ea043] cursor-pointer"
                      >
                        切换
                      </button>
                      <button
                        type="button"
                        onClick={() => setShellInputOpen(false)}
                        className="p-0.5 text-slate-400 hover:text-white cursor-pointer"
                      >
                        <X className="h-3 w-3" />
                      </button>
                    </form>
                  ) : (
                    <button
                      onClick={() => {
                        setCustomShell(activeTab.shell || '')
                        setShellInputOpen(true)
                      }}
                      title="指定容器 Shell（默认自动探测 bash / sh）"
                      className="rounded px-1.5 py-0.5 text-[11px] text-slate-400 hover:bg-white/10 hover:text-slate-100 cursor-pointer"
                    >
                      {activeTab.shell || 'auto shell'}
                    </button>
                  )}
                </div>
              )}

              {/* Compact font size controls */}
              <div className="mr-1 hidden items-center sm:flex">
                <button
                  onClick={() => setFontSize((s) => Math.max(10, s - 1))}
                  title="缩小字号"
                  className="flex h-6 w-6 items-center justify-center rounded text-slate-400 hover:bg-white/10 hover:text-slate-100 cursor-pointer"
                >
                  <Minus className="h-3 w-3" />
                </button>
                <span className="w-5 text-center text-[11px] tabular-nums text-slate-400">
                  {fontSize}
                </span>
                <button
                  onClick={() => setFontSize((s) => Math.min(22, s + 1))}
                  title="增大字号"
                  className="flex h-6 w-6 items-center justify-center rounded text-slate-400 hover:bg-white/10 hover:text-slate-100 cursor-pointer"
                >
                  <Plus className="h-3 w-3" />
                </button>
              </div>

              <div className="mx-1 hidden h-3.5 w-px bg-[#30363d] sm:block" />

              {/* Mobile helper bar toggle */}
              <button
                onClick={() => setShowMobileBar((v) => !v)}
                title="显示/隐藏辅助按键栏"
                className={`flex h-6 w-6 items-center justify-center rounded transition-colors hover:bg-white/10 cursor-pointer ${
                  showMobileBar ? 'bg-white/10 text-[#58a6ff]' : 'text-slate-400 hover:text-slate-100'
                }`}
              >
                <Keyboard className="h-3.5 w-3.5" />
              </button>

              {/* Reconnect */}
              <button
                disabled={!!reconnectReason} onClick={() => onReconnectTab(activeTab.id)}
                title={reconnectReason || '重新连接当前终端'}
                className="flex h-6 w-6 items-center justify-center rounded text-slate-400 transition-colors hover:bg-white/10 hover:text-slate-100 cursor-pointer"
              >
                <RefreshCw className="h-3.5 w-3.5" />
              </button>

              {/* Maximize / Restore */}
              <button
                onClick={() => setMaximized((v) => !v)}
                title={maximized ? '还原高度' : '全屏最大化'}
                className="flex h-6 w-6 items-center justify-center rounded text-slate-400 transition-colors hover:bg-white/10 hover:text-slate-100 cursor-pointer"
              >
                {maximized ? (
                  <Minimize2 className="h-3.5 w-3.5" />
                ) : (
                  <Maximize2 className="h-3.5 w-3.5" />
                )}
              </button>
            </>
          )}

          {/* Collapse / Expand */}
          <button
            onClick={onToggleMinimize}
            title={isExpanded ? '最小化（后台保持连接）' : '展开终端'}
            className="flex h-6 w-6 items-center justify-center rounded text-slate-400 transition-colors hover:bg-white/10 hover:text-slate-100 cursor-pointer"
          >
            {isExpanded ? <ChevronDown className="h-4 w-4" /> : <ChevronUp className="h-4 w-4" />}
          </button>

          {/* Close all */}
          {tabs.length > 1 ? (
            <ActionMenu label="终端管理" dark above={!isExpanded}>
              <button onClick={() => {
                if (window.confirm(`关闭全部 ${tabs.length} 个终端？所有会话都将断开。`)) onCloseDrawer()
              }}>关闭全部终端（{tabs.length}）</button>
            </ActionMenu>
          ) : <button
            onClick={onCloseDrawer}
            title="关闭终端"
            className="flex h-6 w-6 items-center justify-center rounded text-slate-400 transition-colors hover:bg-white/10 hover:text-slate-100 cursor-pointer"
          >
            <X className="h-4 w-4" />
          </button>}
        </div>
      </div>

      {/* Terminal Body (kept mounted even when minimized so sessions stay alive!) */}
      <div className={isExpanded ? 'relative flex min-h-0 flex-1 flex-col' : 'hidden'}>
        {tabs.length === 0 ? (
          <div className="flex flex-1 flex-col items-center justify-center gap-3 p-6 text-center text-sm text-slate-400">
            <TerminalIcon className="h-8 w-8 text-slate-600" />
            <div>{unavailable ? `${unavailable}，请选择其他服务器` : '选择服务器以打开终端'}</div>
            <div className="w-full max-w-sm space-y-1 overflow-y-auto">
              {nodes.map(node => {
                const reason = actionUnavailable(node, 'host')
                return <button key={node.id} disabled={!!reason}
                  className="flex w-full items-center justify-between rounded-lg bg-white/5 px-4 py-2 text-slate-100 hover:bg-white/10"
                  onClick={() => onOpenNew({ nodeId: node.id, nodeName: node.name, kind: 'host' })}>
                  <span className="truncate">{node.name}</span>
                  <span className="shrink-0 text-xs text-slate-400">{reason || '打开终端'}</span>
                </button>
              })}
              {!nodes.length && <p>暂无可用服务器</p>}
            </div>
          </div>
        ) : (
          <div className="relative min-h-0 flex-1">
            {tabs.map((tab) => {
              const isAct = activeTab?.id === tab.id
              return (
                <div key={tab.id} className={isAct ? 'h-full w-full' : 'hidden'}>
                  <TerminalView
                    ref={(h) => {
                      termHandlesRef.current[tab.id] = h
                    }}
                    tab={tab}
                    active={isExpanded && isAct}
                    fontSize={fontSize}
                    ctrlModifier={ctrlModifier}
                    onConsumeCtrl={() => setCtrlModifier(false)}
                    onStatusChange={handleStatusChange}
                  />
                </div>
              )
            })}

            {/* Reconnect quick pill when active tab is closed or errored */}
            {activeTab &&
              (activeRuntime?.status === 'closed' || activeRuntime?.status === 'error') && (
                <div className="pointer-events-auto absolute right-4 bottom-3 flex items-center gap-2 rounded-lg border border-slate-700 bg-[#161b22]/95 px-3 py-1.5 text-xs shadow-lg backdrop-blur">
                  <span
                    className={
                      activeRuntime.status === 'error' ? 'text-rose-400' : 'text-amber-300'
                    }
                  >
                    {activeRuntime.detail || '会话已断开'}
                  </span>
                  <button
                    disabled={!!reconnectReason} onClick={() => onReconnectTab(activeTab.id)}
                    className="inline-flex items-center gap-1 rounded bg-blue-600 px-2 py-0.5 font-medium text-white hover:bg-blue-500"
                  >
                    <RefreshCw className="h-3 w-3" />
                    重连
                  </button>
                </div>
              )}
          </div>
        )}

        {/* Mobile / Touch Helper Keybar (auto-shown on mobile <md, or manually toggled) */}
        {tabs.length > 0 && (
          <div
            className={`${
              showMobileBar ? 'flex' : 'flex md:hidden'
            } shrink-0 items-center gap-1 overflow-x-auto border-t border-slate-800 bg-[#161b22] px-2 py-1.5`}
          >
            <button
              type="button"
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => sendActiveInput('\x1b')}
              className="shrink-0 rounded border border-slate-700 bg-[#0d1117] px-2.5 py-1 text-xs font-medium text-slate-200 active:bg-slate-700"
            >
              Esc
            </button>
            <button
              type="button"
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => sendActiveInput('\t')}
              className="shrink-0 rounded border border-slate-700 bg-[#0d1117] px-2.5 py-1 text-xs font-medium text-slate-200 active:bg-slate-700"
            >
              Tab
            </button>
            <button
              type="button"
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => setCtrlModifier((v) => !v)}
              className={`shrink-0 rounded border px-2.5 py-1 text-xs font-medium ${
                ctrlModifier
                  ? 'border-blue-500 bg-blue-600 text-white'
                  : 'border-slate-700 bg-[#0d1117] text-slate-200 active:bg-slate-700'
              }`}
            >
              Ctrl
            </button>
            <button
              type="button"
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => sendActiveInput('\x03')}
              className="shrink-0 rounded border border-slate-700 bg-[#0d1117] px-2 py-1 text-xs font-medium text-rose-300 active:bg-slate-700"
            >
              ^C
            </button>
            <button
              type="button"
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => sendActiveInput('\x04')}
              className="shrink-0 rounded border border-slate-700 bg-[#0d1117] px-2 py-1 text-xs font-medium text-amber-300 active:bg-slate-700"
            >
              ^D
            </button>
            <button
              type="button"
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => sendActiveInput('\x0c')}
              className="shrink-0 rounded border border-slate-700 bg-[#0d1117] px-2 py-1 text-xs font-medium text-slate-200 active:bg-slate-700"
            >
              ^L
            </button>
            <div className="mx-0.5 h-4 w-px shrink-0 bg-slate-700" />
            <button
              type="button"
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => sendActiveInput('\x1b[A')}
              className="shrink-0 rounded border border-slate-700 bg-[#0d1117] px-2.5 py-1 text-xs font-medium text-slate-200 active:bg-slate-700"
            >
              ↑
            </button>
            <button
              type="button"
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => sendActiveInput('\x1b[B')}
              className="shrink-0 rounded border border-slate-700 bg-[#0d1117] px-2.5 py-1 text-xs font-medium text-slate-200 active:bg-slate-700"
            >
              ↓
            </button>
            <button
              type="button"
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => sendActiveInput('\x1b[D')}
              className="shrink-0 rounded border border-slate-700 bg-[#0d1117] px-2.5 py-1 text-xs font-medium text-slate-200 active:bg-slate-700"
            >
              ←
            </button>
            <button
              type="button"
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => sendActiveInput('\x1b[C')}
              className="shrink-0 rounded border border-slate-700 bg-[#0d1117] px-2.5 py-1 text-xs font-medium text-slate-200 active:bg-slate-700"
            >
              →
            </button>
            <div className="mx-0.5 h-4 w-px shrink-0 bg-slate-700" />
            {['/', '-', '|', '~'].map((ch) => (
              <button
                key={ch}
                type="button"
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => sendActiveInput(ch)}
                className="shrink-0 rounded border border-slate-700 bg-[#0d1117] px-2.5 py-1 text-xs font-mono text-slate-200 active:bg-slate-700"
              >
                {ch}
              </button>
            ))}
          </div>
        )}
      </div>
    </div>
  )
}
