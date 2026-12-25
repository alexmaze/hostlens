import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { api, setUnauthorizedHandler } from './api'
import { useDraftGuard } from './components/DraftGuard'
import { useConsoleRoute } from './useConsoleRoute'
import { actionUnavailable } from './nodeActions'
import { navigation, singleNodeTab } from './navigation'
import { AuthGate } from './components/AuthGate'
import { ContainersPage } from './components/ContainersPage'
import { CronPage } from './components/CronPage'
import { SubHubPage } from './components/SubHubPage'
import { DnsPage } from './components/dns/DnsPage'
import { DomainsPage } from './components/DomainsPage'
import { FilesPage } from './components/FilesPage'
import { HostServicesPage } from './components/HostServicesPage'
import { NodesPage } from './components/NodesPage'
import { OverviewPage } from './components/OverviewPage'
import { SecurityModal } from './components/SecurityModal'
import { ServiceDrawer, type DrawerTab } from './components/ServiceDrawer'
import { Sidebar } from './components/Sidebar'
import { TerminalDrawer } from './components/TerminalDrawer'
import { TopBar } from './components/TopBar'
import type {
  AuthStatus,
  NodeView,
  ProjectMeta,
  ProjectSummary,
  Snapshot,
  TerminalOpenRequest,
  TerminalTab,
} from './types'

const emptySnapshot: Snapshot = { projects: [], domains: [], containers: [] }

export default function App() {
  const [authStatus, setAuthStatus] = useState<AuthStatus | null>(null)
  const [securityOpen, setSecurityOpen] = useState(false)

  const authRequest = useRef(0)
  const [authError, setAuthError] = useState(false)
  const [nodeError, setNodeError] = useState(false)
  const [nodesReady, setNodesReady] = useState(false)
  const nodeRequest = useRef(0)
  const { guard, draft, prompt } = useDraftGuard()
  const [nodes, setNodes] = useState<NodeView[]>([])
  const [hubVersion, setHubVersion] = useState('')
  const [hubCommit, setHubCommit] = useState('')
  const [hubBuildTime, setHubBuildTime] = useState('')
  const [publicUrl, setPublicUrl] = useState('')
  const { activeTab, selectedNodeId, zone, navigate, search, setSearch, main } = useConsoleRoute(nodes, guard, () => {
    setDrawerTarget(null)
    setMobileMenuOpen(false)
    setSecurityOpen(false)
  })
  const isGlobal = navigation[activeTab].scope === 'global'
  const snapshotNodeId = isGlobal ? 'all' : selectedNodeId
  const [snapshot, setSnapshot] = useState({ ...emptySnapshot, nodeId: 'all' })
  const snapshotRequest = useRef(0)
  const [snapshotError, setSnapshotError] = useState('')
  const [updatedAt, setUpdatedAt] = useState('')
  const [refreshing, setRefreshing] = useState(false)
  const [refreshTick, setRefreshTick] = useState(0)

  const [drawerTarget, setDrawerTarget] = useState<ProjectSummary | null>(null)
  const [drawerTab, setDrawerTab] = useState<DrawerTab>('overview')
  const [drawerContainerId, setDrawerContainerId] = useState<string | undefined>(undefined)
  const [filesInitialPath, setFilesInitialPath] = useState<string | undefined>(undefined)
  const [policyTarget, setPolicyTarget] = useState<NodeView | null>(null)
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false)

  // Global bottom terminal drawer state
  const [terminalTabs, setTerminalTabs] = useState<TerminalTab[]>([])
  const [activeTerminalTabId, setActiveTerminalTabId] = useState<string | null>(null)
  const [terminalOpen, setTerminalOpen] = useState(false)
  const [terminalMinimized, setTerminalMinimized] = useState(false)

  const [dark, setDark] = useState(() => {
    const saved = localStorage.getItem('hostlens-theme')
    if (saved) return saved === 'dark'
    return window.matchMedia('(prefers-color-scheme: dark)').matches
  })
  const [pageVisible, setPageVisible] = useState(() =>
    typeof document === 'undefined' ? true : !document.hidden
  )

  useEffect(() => {
    const onVisChange = () => setPageVisible(!document.hidden)
    document.addEventListener('visibilitychange', onVisChange)
    return () => document.removeEventListener('visibilitychange', onVisChange)
  }, [])

  useEffect(() => {
    document.documentElement.classList.toggle('dark', dark)
    localStorage.setItem('hostlens-theme', dark ? 'dark' : 'light')
  }, [dark])

  const loadAuthStatus = useCallback(async () => {
    const request = ++authRequest.current
    setAuthError(false)
    try {
      const st = await api.authStatus()
      if (request === authRequest.current) setAuthStatus(st)
    } catch {
      if (request !== authRequest.current) return
      setAuthStatus(null)
      setAuthError(true)
    }
  }, [])

  useEffect(() => {
    loadAuthStatus()
    setUnauthorizedHandler(() => {
      setSecurityOpen(false)
      setDrawerTarget(null)
      setTerminalTabs([])
      setActiveTerminalTabId(null)
      setTerminalOpen(false)
      setTerminalMinimized(false)
      setAuthStatus((prev) =>
        prev ? { ...prev, authenticated: false, pending_stage: '' } : { initialized: true, authenticated: false }
      )
    })
    return () => setUnauthorizedHandler(null)
  }, [loadAuthStatus])

  const isAuthenticated = Boolean(authStatus?.authenticated)

  const loadNodes = useCallback(async () => {
    const request = ++nodeRequest.current
    try {
      const res = await api.getNodes()
      if (request !== nodeRequest.current) return
      setNodesReady(true)
      setNodeError(false)
      setNodes(res.nodes || [])
      setHubVersion(res.hub_version || '')
      setHubCommit(res.hub_commit || '')
      setHubBuildTime(res.hub_build_time || '')
      setPublicUrl(res.public_url || '')
    } catch {
      if (request === nodeRequest.current) setNodeError(true)
    }
  }, [])

  const loadSnapshot = useCallback(
    async (force = false) => {
      const request = ++snapshotRequest.current
      setRefreshing(true)
      try {
        const data = await api.getSnapshot(snapshotNodeId, force)
        if (request !== snapshotRequest.current) return
        setSnapshot({ ...data, nodeId: snapshotNodeId })
        setSnapshotError('')
        setUpdatedAt(new Date().toLocaleTimeString())
      } catch {
        if (request === snapshotRequest.current) setSnapshotError(snapshotNodeId)
      } finally {
        if (request === snapshotRequest.current) setRefreshing(false)
      }
    },
    [snapshotNodeId]
  )

  const hasActiveUpgrade = useMemo(
    () =>
      nodes.some(
        (n) => n.upgrade?.state === 'downloading' || n.upgrade?.state === 'restarting'
      ),
    [nodes]
  )

  // Poll nodes every 2s during active upgrades, otherwise every 5s (paused when tab is hidden)
  useEffect(() => {
    if (!pageVisible || !isAuthenticated) return
    loadNodes()
    const timer = setInterval(loadNodes, hasActiveUpgrade ? 2000 : 5000)
    return () => clearInterval(timer)
  }, [loadNodes, hasActiveUpgrade, pageVisible, isAuthenticated])

  // Load snapshot when the page scope changes + 30s refresh (paused when tab is hidden)
  useEffect(() => {
    if (!pageVisible || !isAuthenticated) return
    loadSnapshot(false)
    const timer = setInterval(() => loadSnapshot(false), 30000)
    return () => clearInterval(timer)
  }, [loadSnapshot, pageVisible, isAuthenticated])

  const handleRefresh = () => {
    loadNodes()
    loadSnapshot(true)
    setRefreshTick((t) => t + 1)
  }

  const handleSelectNode = (nodeId: string, jumpToOverview = false) => {
    navigate(jumpToOverview && nodeId !== 'all' ? 'overview' : activeTab, nodeId, zone)
  }

  const handleOpenFiles = (nodeId: string, path?: string) => {
    setFilesInitialPath(path)
    navigate('files', nodeId)
  }

  const handleSelectProject = (p: ProjectSummary) => {
    setDrawerTarget(p)
    setDrawerTab('overview')
    setDrawerContainerId(undefined)
  }

  const handleOpenContainer = (p: ProjectSummary, containerId: string, tab: 'logs' | 'env') => {
    setDrawerTarget(p)
    setDrawerTab(tab)
    setDrawerContainerId(containerId)
  }

  const handleMetaSaved = (nodeId: string, projectId: string, meta: ProjectMeta) => {
    setSnapshot((prev) => ({
      ...prev,
      projects: prev.projects.map((p) =>
        (p.node_id || 'local') === nodeId && p.id === projectId ? { ...p, meta } : p
      ),
    }))
  }

  const selectedNode = useMemo(
    () => (selectedNodeId === 'all' ? null : nodes.find((n) => n.id === selectedNodeId) || null),
    [nodes, selectedNodeId]
  )

  const selectedProject = useMemo(() => {
    if (!drawerTarget) return null
    return (
      snapshot.projects.find(
        (p) => (p.node_id || 'local') === (drawerTarget.node_id || 'local') && p.id === drawerTarget.id
      ) || drawerTarget
    )
  }, [snapshot.projects, drawerTarget])

  // Global pages use all routes, while node menus retain the selected server and its counts.
  const globalSnapshot = snapshot.nodeId === 'all' ? snapshot : emptySnapshot
  const nodeSnapshot = useMemo(() => {
    if (snapshot.nodeId === selectedNodeId) return snapshot
    if (snapshot.nodeId !== 'all') return emptySnapshot
    const matches = (item: { node_id?: string }) => (item.node_id || 'local') === selectedNodeId
    return {
      projects: snapshot.projects.filter(matches),
      domains: snapshot.domains.filter(matches),
      containers: snapshot.containers.filter(matches),
    }
  }, [snapshot, selectedNodeId])

  const counts = useMemo(
    () => ({
      projects: nodeSnapshot.projects.length,
      domains: nodeSnapshot.domains.length,
      containers: nodeSnapshot.containers.length,
      runningContainers: nodeSnapshot.containers.filter((c) => c.state === 'running').length,
    }),
    [nodeSnapshot]
  )

  const nodeMemTotals = useMemo(() => {
    const m: Record<string, number> = {}
    for (const n of nodes) {
      if (n.host?.mem_total_bytes) {
        m[n.id] = n.host.mem_total_bytes
        if (n.is_local) m['local'] = n.host.mem_total_bytes
      }
    }
    return m
  }, [nodes])

  const showNodeBadge = selectedNodeId === 'all' && nodes.length > 1

  const handleOpenTerminal = useCallback(
    (req: TerminalOpenRequest) => {
      const node = nodes.find((n) => n.id === req.nodeId)
      const reason = actionUnavailable(node, req.kind)
      if (reason) {
        window.alert(reason)
        return
      }
      const resolvedNodeName = req.nodeName || node?.name || req.nodeId
      let title = resolvedNodeName
      if (req.kind === 'container') {
        const cname = req.containerName || (req.containerId ? req.containerId.slice(0, 12) : 'container')
        title = nodes.length > 1 ? `${resolvedNodeName}/${cname}` : cname
      } else if (req.cwd) {
        const parts = req.cwd.replace(/\/+$/, '').split('/').filter(Boolean)
        const base = parts[parts.length - 1] || '/'
        title = `${resolvedNodeName}:${base}`
      }

      const id = `term-${Date.now()}-${Math.random().toString(36).slice(2, 7)}`
      const newTab: TerminalTab = {
        ...req,
        nodeName: resolvedNodeName,
        id,
        title,
        reconnectSeq: 0,
      }
      setTerminalTabs((prev) => [...prev, newTab])
      setActiveTerminalTabId(id)
      setTerminalOpen(true)
      setTerminalMinimized(false)
    },
    [nodes]
  )

  const handleCloseTerminalTab = useCallback((id: string) => {
    setTerminalTabs((prev) => {
      const idx = prev.findIndex((t) => t.id === id)
      const next = prev.filter((t) => t.id !== id)
      setActiveTerminalTabId((cur) => {
        if (cur !== id) return cur
        if (next.length === 0) return null
        return next[Math.max(0, idx - 1)]?.id || next[0].id
      })
      if (next.length === 0) {
        setTerminalOpen(false)
        setTerminalMinimized(false)
      }
      return next
    })
  }, [])

  const handleReconnectTerminalTab = useCallback((id: string, customShell?: string) => {
    setTerminalTabs((prev) =>
      prev.map((t) =>
        t.id === id
          ? {
              ...t,
              ...(customShell !== undefined ? { shell: customShell } : {}),
              reconnectSeq: t.reconnectSeq + 1,
            }
          : t
      )
    )
  }, [])

  const handleToggleTopBarTerminal = useCallback(() => {
    if (terminalTabs.length > 0) {
      if (!terminalOpen) {
        setTerminalOpen(true)
        setTerminalMinimized(false)
      } else {
        setTerminalMinimized((m) => !m)
      }
      return
    }
    if (!isGlobal && selectedNode && !actionUnavailable(selectedNode, 'host')) {
      handleOpenTerminal({ nodeId: selectedNode.id, nodeName: selectedNode.name, kind: 'host' })
    } else {
      setTerminalOpen(true)
      setTerminalMinimized(false)
    }
  }, [terminalTabs.length, terminalOpen, selectedNode, isGlobal, handleOpenTerminal])

  if (authError) {
    return (
      <div className="grid min-h-dvh place-content-center gap-4 bg-zinc-50 p-5 text-center dark:bg-zinc-950 dark:text-zinc-100">
        <h1 className="font-semibold">无法连接 HostLens</h1>
        <p role="alert" className="text-sm">无法校验登录状态，请检查网络或 Hub 服务后重试。</p>
        <button className="mx-auto rounded-lg bg-indigo-600 px-5 py-2 text-sm text-white" onClick={loadAuthStatus}>重新连接</button>
      </div>
    )
  }

  if (authStatus === null) {
    return (
      <div className="h-[100dvh] flex items-center justify-center bg-zinc-50 dark:bg-zinc-950 text-zinc-500 text-xs">
        正在校验安全会话...
      </div>
    )
  }

  if (!authStatus.authenticated) {
    return (
      <AuthGate
        status={authStatus}
        dark={dark}
        onToggleDark={() => setDark((d) => !d)}
        onRefreshStatus={loadAuthStatus}
        onAuthenticated={loadAuthStatus}
      />
    )
  }

  const missingNode = nodesReady && selectedNodeId !== 'all' && !selectedNode
  const usesSnapshot = !isGlobal && !singleNodeTab(activeTab)
  const hasData = !!updatedAt && (snapshot.nodeId === 'all' || snapshot.nodeId === snapshotNodeId)
  const failed = snapshotError === snapshotNodeId
  const offline = nodes.filter(n => !n.online && (selectedNodeId === 'all' || n.id === selectedNodeId))
  const projectNode = nodes.find(n => n.id === (drawerTarget?.node_id || 'local'))
  const offlineIds = new Set(offline.map(n => n.id))
  const pending = (!nodesReady && !nodeError) || (usesSnapshot && !hasData && !failed && !missingNode)
  const unavailable = (!nodesReady && (activeTab === 'nodes' || !isGlobal)) ||
    (missingNode && !isGlobal && activeTab !== 'files') || (usesSnapshot && !hasData)
  const needsNode = singleNodeTab(activeTab) && selectedNodeId === 'all'

  return (
    <div className="h-[100dvh] flex overflow-hidden bg-zinc-50 dark:bg-zinc-950 text-zinc-900 dark:text-zinc-100">
      <Sidebar
        activeTab={activeTab}
        onSelect={tab => navigate(tab)}
        nodes={nodes}
        selectedNodeId={selectedNodeId}
        onSelectNode={(id) => {
          handleSelectNode(id, activeTab === 'nodes')
          setMobileMenuOpen(false)
        }}
        hubVersion={hubVersion}
        counts={counts}
        mobileOpen={mobileMenuOpen}
        onCloseMobile={() => setMobileMenuOpen(false)}
      />

      <div className="flex-1 flex flex-col min-w-0">
        <TopBar
          activeTab={activeTab}
          selectedNode={isGlobal ? null : selectedNode}
          nodes={nodes}
          search={search}
          onSearchChange={setSearch}
          onRefresh={handleRefresh}
          refreshing={refreshing}
          dark={dark}
          onToggleDark={() => setDark((d) => !d)}
          onOpenMobileMenu={() => setMobileMenuOpen(true)}
          onOpenSecurity={() => setSecurityOpen(true)}
          onToggleTerminal={handleToggleTopBarTerminal}
          terminalTabCount={terminalTabs.length}
          terminalActive={terminalOpen && !terminalMinimized}
          authUsername={authStatus.username}
        />

        <main ref={main} className="flex-1 overflow-y-auto p-3 sm:p-4 lg:p-6 pb-[calc(0.75rem+env(safe-area-inset-bottom))] lg:pb-6">
          <div className="max-w-7xl mx-auto">
            {(nodeError || (failed && (usesSnapshot || activeTab === 'dns'))) && (
              <div role="alert" className="notice mb-4">
                {nodeError ? '服务器列表获取失败' : '资源快照获取失败'}
                {hasData && !nodeError && `，正在显示上次数据（${updatedAt}）`}
                <button className="ml-3 underline" onClick={handleRefresh}>重试</button>
              </div>
            )}
            {missingNode && (
              <div className="notice mb-4">所选服务器已移除，请重新选择。
                <button className="ml-2 underline" onClick={() => navigate('overview', 'all')}>查看全部服务器</button>
              </div>
            )}
            {usesSnapshot && !!offline.length && (
              <div className="notice mb-4">离线节点仅显示缓存 · {offline.slice(0, 3).map(n => n.name).join('、')}
                {offline.length > 3 && ` 等 ${offline.length} 台`}
                {offline.length === 1 && offline[0].last_snapshot_at && ` · 上次快照 ${new Date(offline[0].last_snapshot_at).toLocaleString()}`}</div>
            )}
            {search && (
              <div className="mb-3 flex items-center gap-2 text-xs text-zinc-500 dark:text-zinc-400">
                <span className="truncate">{navigation[activeTab].label}中搜索「{search}」</span>
                <button className="shrink-0 text-indigo-600 dark:text-indigo-400" onClick={() => setSearch('')}>清空筛选</button>
              </div>
            )}
            {pending ? (
              <p role="status" className="p-10 text-center text-sm text-zinc-500">正在加载数据…</p>
            ) : unavailable ? null : needsNode ? (
              <p className="p-10 text-center text-sm text-zinc-500">{nodes.length ? '正在选择服务器…' : '暂无服务器，请先在服务器总览中添加。'}</p>
            ) : (
              <>
                {activeTab === 'nodes' && (
                  <NodesPage
                    initialPolicyNode={policyTarget}
                    onPolicyOpened={() => setPolicyTarget(null)}
                    nodes={nodes}
                    search={search}
                    hubVersion={hubVersion}
                    hubCommit={hubCommit}
                    hubBuildTime={hubBuildTime}
                    publicUrl={publicUrl}
                    onSelectNode={(id) => handleSelectNode(id, true)}
                    onOpenFiles={(id) => handleOpenFiles(id)}
                    onOpenTerminal={(n) =>
                      handleOpenTerminal({ nodeId: n.id, nodeName: n.name, kind: 'host' })
                    }
                    onNodesChanged={() => {
                      loadNodes()
                      loadSnapshot(false)
                    }}
                  />
                )}
                {activeTab === 'overview' && (
                  <OverviewPage
                    offlineIds={offlineIds}
                    projects={nodeSnapshot.projects}
                    nodeMemTotals={nodeMemTotals}
                    search={search}
                    showNodeBadge={showNodeBadge}
                    onSelectProject={handleSelectProject}
                    onSelectNode={(id) => handleSelectNode(id, false)}
                  />
                )}
                {activeTab === 'domains' && (
                  <DomainsPage
                    offlineIds={offlineIds}
                    domains={nodeSnapshot.domains}
                    projects={nodeSnapshot.projects}
                    search={search}
                    showNodeBadge={showNodeBadge}
                    onSelectProject={handleSelectProject}
                    onSelectNode={(id) => handleSelectNode(id, false)}
                    onOpenDnsZone={id => navigate('dns', undefined, id)}
                  />
                )}
                {activeTab === 'subhub' && (
                  <SubHubPage nodes={nodes} search={search} refreshTick={refreshTick}
                    onFiles={handleOpenFiles} onPolicy={(node) => { setPolicyTarget(node); navigate('nodes') }}
                    onTerminal={(n) => handleOpenTerminal({ nodeId: n.id, nodeName: n.name, kind: 'host' })} />
                )}
                {activeTab === 'dns' && (
                  <DnsPage
                    search={search}
                    caddyDomains={globalSnapshot.domains}
                    projects={globalSnapshot.projects}
                    refreshTick={refreshTick}
                    activeZoneId={zone || null}
                    onChangeZone={id => navigate('dns', undefined, id || undefined)}
                    onSelectProject={handleSelectProject}
                    onSelectNode={(id) => handleSelectNode(id, true)}
                  />
                )}
                {activeTab === 'containers' && (
                  <ContainersPage
                    nodes={nodes}
                    containers={nodeSnapshot.containers}
                    projects={nodeSnapshot.projects}
                    nodeMemTotals={nodeMemTotals}
                    search={search}
                    showNodeBadge={showNodeBadge}
                    onOpenContainer={handleOpenContainer}
                    onOpenTerminal={(c) =>
                      handleOpenTerminal({
                        nodeId: c.node_id || 'local',
                        nodeName: c.node_name,
                        kind: 'container',
                        containerId: c.id,
                        containerName: c.name,
                      })
                    }
                    onSelectNode={(id) => handleSelectNode(id, false)}
                  />
                )}
                {activeTab === 'host' && (
                  <HostServicesPage
                    key={selectedNodeId}
                    nodeId={selectedNodeId}
                    nodes={nodes}
                    search={search}
                    refreshTick={refreshTick}
                  />
                )}
                {activeTab === 'cron' && (
                  <CronPage
                    key={selectedNodeId}
                    nodeId={selectedNodeId}
                    nodes={nodes}
                    search={search}
                    refreshTick={refreshTick}
                  />
                )}
                {activeTab === 'files' && (
                  <FilesPage
                    key={selectedNodeId}
                    nodeId={selectedNodeId}
                    nodes={nodes}
                    draft={draft}
                    initialPath={filesInitialPath}
                    onConsumedInitialPath={() => setFilesInitialPath(undefined)}
                    onJumpToNodes={() => navigate('nodes')}
                    onOpenTerminal={(nId, nName, cwd) =>
                      handleOpenTerminal({ nodeId: nId, nodeName: nName, kind: 'host', cwd })
                    }
                    search={search}
                    refreshTick={refreshTick}
                    dark={dark}
                  />
                )}
              </>
            )}
          </div>
        </main>
      </div>

      {prompt}
      {selectedProject && <ServiceDrawer
        key={JSON.stringify([selectedProject.node_id, selectedProject.id])}
        draft={draft}
        guard={guard}
        node={projectNode}
        project={selectedProject}
        hostMemTotal={selectedProject ? nodeMemTotals[selectedProject.node_id || 'local'] : undefined}
        initialTab={drawerTab}
        initialContainerId={drawerContainerId}
        onClose={() => setDrawerTarget(null)}
        onMetaSaved={handleMetaSaved}
        onOpenFiles={(nId, path) => handleOpenFiles(nId, path)}
        onOpenTerminal={handleOpenTerminal}
      />}

      <SecurityModal
        open={securityOpen}
        authStatus={authStatus}
        onClose={() => setSecurityOpen(false)}
        guard={guard}
        onLoggedOut={() => {
          setSecurityOpen(false)
          setDrawerTarget(null)
          setTerminalTabs([])
          setActiveTerminalTabId(null)
          setTerminalOpen(false)
          setTerminalMinimized(false)
          setAuthStatus({ initialized: true, authenticated: false, pending_stage: '' })
        }}
        onAuthStatusChanged={loadAuthStatus}
      />

      <TerminalDrawer
        tabs={terminalTabs}
        activeTabId={activeTerminalTabId}
        open={terminalOpen}
        minimized={terminalMinimized}
        nodes={nodes}
        unavailable={!isGlobal && selectedNodeId !== 'all' ? actionUnavailable(selectedNode, 'host') : ''}
        onSelectTab={(id) => {
          setActiveTerminalTabId(id)
          setTerminalMinimized(false)
        }}
        onCloseTab={handleCloseTerminalTab}
        onOpenNew={handleOpenTerminal}
        onReconnectTab={handleReconnectTerminalTab}
        onToggleMinimize={() => setTerminalMinimized((m) => !m)}
        onCloseDrawer={() => {
          setTerminalTabs([])
          setActiveTerminalTabId(null)
          setTerminalOpen(false)
          setTerminalMinimized(false)
        }}
      />
    </div>
  )
}
