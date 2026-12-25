import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { api, setUnauthorizedHandler } from './api'
import { navigation } from './navigation'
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
  NavTab,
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

  const [activeTab, setActiveTab] = useState<NavTab>('nodes')
  const [nodes, setNodes] = useState<NodeView[]>([])
  const [hubVersion, setHubVersion] = useState('')
  const [hubCommit, setHubCommit] = useState('')
  const [hubBuildTime, setHubBuildTime] = useState('')
  const [publicUrl, setPublicUrl] = useState('')
  const [selectedNodeId, setSelectedNodeId] = useState<string>('all')
  const isGlobal = navigation[activeTab].scope === 'global'
  const snapshotNodeId = isGlobal ? 'all' : selectedNodeId
  const [snapshot, setSnapshot] = useState({ ...emptySnapshot, nodeId: 'all' })
  const snapshotRequest = useRef(0)
  const [search, setSearch] = useState('')
  const [refreshing, setRefreshing] = useState(false)
  const [refreshTick, setRefreshTick] = useState(0)

  const [drawerTarget, setDrawerTarget] = useState<{ nodeId: string; projectId: string } | null>(
    null
  )
  const [drawerTab, setDrawerTab] = useState<DrawerTab>('overview')
  const [drawerContainerId, setDrawerContainerId] = useState<string | undefined>(undefined)
  const [filesInitialPath, setFilesInitialPath] = useState<string | undefined>(undefined)
  const [policyTarget, setPolicyTarget] = useState<NodeView | null>(null)
  const [dnsInitialZoneId, setDnsInitialZoneId] = useState<string | null>(null)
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
    try {
      const st = await api.authStatus()
      setAuthStatus(st)
    } catch {
      setAuthStatus({ initialized: false, authenticated: false })
    }
  }, [])

  useEffect(() => {
    loadAuthStatus()
    setUnauthorizedHandler(() => {
      setSecurityOpen(false)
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
    try {
      const res = await api.getNodes()
      setNodes(res.nodes || [])
      setHubVersion(res.hub_version || '')
      setHubCommit(res.hub_commit || '')
      setHubBuildTime(res.hub_build_time || '')
      setPublicUrl(res.public_url || '')
      setSelectedNodeId((prev) => {
        if (prev === 'all') return prev
        if ((res.nodes || []).some((n) => n.id === prev)) return prev
        return 'all'
      })
    } catch {
      // keep previous nodes
    }
  }, [])

  const loadSnapshot = useCallback(
    async (force = false) => {
      const request = ++snapshotRequest.current
      setRefreshing(true)
      try {
        const data = await api.getSnapshot(snapshotNodeId, force)
        if (request === snapshotRequest.current) setSnapshot({ ...data, nodeId: snapshotNodeId })
      } catch {
        // keep previous snapshot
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
    setSelectedNodeId(nodeId)
    if (jumpToOverview && nodeId !== 'all') {
      setActiveTab('overview')
    }
  }

  const handleOpenFiles = (nodeId: string, path?: string) => {
    setSelectedNodeId(nodeId)
    setFilesInitialPath(path)
    setActiveTab('files')
  }

  const handleSelectProject = (p: ProjectSummary) => {
    setDrawerTarget({ nodeId: p.node_id || 'local', projectId: p.id })
    setDrawerTab('overview')
    setDrawerContainerId(undefined)
  }

  const handleOpenContainer = (p: ProjectSummary, containerId: string, tab: 'logs' | 'env') => {
    setDrawerTarget({ nodeId: p.node_id || 'local', projectId: p.id })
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
        (p) => (p.node_id || 'local') === drawerTarget.nodeId && p.id === drawerTarget.projectId
      ) || null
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
    const preferred =
      (selectedNode && selectedNode.online ? selectedNode : null) ||
      nodes.find((n) => n.online && (n.is_local || n.capabilities?.includes('terminal'))) ||
      nodes.find((n) => n.online)
    if (preferred) {
      handleOpenTerminal({
        nodeId: preferred.id,
        nodeName: preferred.name,
        kind: 'host',
      })
    } else {
      setTerminalOpen(true)
      setTerminalMinimized(false)
    }
  }, [terminalTabs.length, terminalOpen, selectedNode, nodes, handleOpenTerminal])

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

  return (
    <div className="h-[100dvh] flex overflow-hidden bg-zinc-50 dark:bg-zinc-950 text-zinc-900 dark:text-zinc-100">
      <Sidebar
        activeTab={activeTab}
        onSelect={setActiveTab}
        nodes={nodes}
        selectedNodeId={selectedNodeId}
        onSelectNode={(id) => handleSelectNode(id, activeTab === 'nodes')}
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

        <main className="flex-1 overflow-y-auto p-3 sm:p-4 lg:p-6 pb-[calc(0.75rem+env(safe-area-inset-bottom))] lg:pb-6">
          <div className="max-w-7xl mx-auto">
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
                domains={nodeSnapshot.domains}
                projects={nodeSnapshot.projects}
                search={search}
                showNodeBadge={showNodeBadge}
                onSelectProject={handleSelectProject}
                onSelectNode={(id) => handleSelectNode(id, false)}
                onOpenDnsZone={(zoneId) => {
                  setDnsInitialZoneId(zoneId)
                  setActiveTab('dns')
                }}
              />
            )}
            {activeTab === 'subhub' && (
              <SubHubPage nodes={nodes} search={search} refreshTick={refreshTick}
                onFiles={handleOpenFiles} onPolicy={(node) => { setPolicyTarget(node); setActiveTab('nodes') }}
                onTerminal={(n) => handleOpenTerminal({ nodeId: n.id, nodeName: n.name, kind: 'host' })} />
            )}
            {activeTab === 'dns' && (
              <DnsPage
                search={search}
                caddyDomains={globalSnapshot.domains}
                projects={globalSnapshot.projects}
                initialZoneId={dnsInitialZoneId}
                onClearInitialZone={() => setDnsInitialZoneId(null)}
                onSelectProject={handleSelectProject}
                onSelectNode={(id) => handleSelectNode(id, true)}
              />
            )}
            {activeTab === 'containers' && (
              <ContainersPage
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
                nodeId={selectedNodeId}
                nodes={nodes}
                onSelectNode={(id) => handleSelectNode(id, false)}
                search={search}
                refreshTick={refreshTick}
              />
            )}
            {activeTab === 'cron' && (
              <CronPage
                nodeId={selectedNodeId}
                nodes={nodes}
                onSelectNode={(id) => handleSelectNode(id, false)}
                search={search}
                refreshTick={refreshTick}
              />
            )}
            {activeTab === 'files' && (
              <FilesPage
                nodeId={selectedNodeId}
                nodes={nodes}
                initialPath={filesInitialPath}
                onConsumedInitialPath={() => setFilesInitialPath(undefined)}
                onSelectNode={(id) => handleSelectNode(id, false)}
                onJumpToNodes={() => setActiveTab('nodes')}
                onOpenTerminal={(nId, nName, cwd) =>
                  handleOpenTerminal({ nodeId: nId, nodeName: nName, kind: 'host', cwd })
                }
                search={search}
                refreshTick={refreshTick}
                dark={dark}
              />
            )}
          </div>
        </main>
      </div>

      <ServiceDrawer
        project={selectedProject}
        hostMemTotal={selectedProject ? nodeMemTotals[selectedProject.node_id || 'local'] : undefined}
        initialTab={drawerTab}
        initialContainerId={drawerContainerId}
        onClose={() => setDrawerTarget(null)}
        onMetaSaved={handleMetaSaved}
        onOpenFiles={(nId, path) => handleOpenFiles(nId, path)}
        onOpenTerminal={handleOpenTerminal}
      />

      <SecurityModal
        open={securityOpen}
        authStatus={authStatus}
        onClose={() => setSecurityOpen(false)}
        onLoggedOut={() => {
          setSecurityOpen(false)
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
