import { Dialog } from '../Dialog'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  Activity,
  AlertTriangle,
  ArrowLeft,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  ChevronsDownUp,
  ChevronsUpDown,
  Copy,
  CornerDownRight,
  Edit3,
  ExternalLink,
  GitBranch,
  Globe,
  HardDrive,
  Lock,
  Plus,
  Power,
  RefreshCw,
  Server,
  Table2,
  Trash2,
  X,
  XCircle,
} from 'lucide-react'
import { dnsApi, providerLabel } from '../../dns/api'
import { buildZoneTree, type TreeNode } from '../../dns/tree'
import type {
  DnsCnameTarget,
  DnsHost,
  DnsHostLookupHit,
  DnsHttpsCheckResult,
  DnsLineOption,
  DnsRecord,
  DnsZone,
  DnsZoneRecordsResponse,
} from '../../dns/types'
import type { DomainRoute, ProjectSummary } from '../../types'
import { RecordValueCombobox, type ComboboxOption } from './RecordValueCombobox'

interface DnsZoneDetailProps {
  refreshTick: number
  zoneId: string
  allZones: DnsZone[]
  caddyDomains: DomainRoute[]
  projects: ProjectSummary[]
  search: string
  onBack: () => void
  onOpenZone: (zoneId: string) => void
  onSelectProject?: (p: ProjectSummary) => void
  onSelectNode?: (nodeId: string) => void
}

const DEFAULT_RECORD_TYPES = ['A', 'AAAA', 'CNAME', 'MX', 'TXT', 'NS', 'SRV', 'CAA']

export function DnsZoneDetail({
  zoneId, refreshTick,
  allZones,
  caddyDomains,
  projects,
  search,
  onBack,
  onOpenZone,
  onSelectProject,
  onSelectNode,
}: DnsZoneDetailProps) {
  const [data, setData] = useState<DnsZoneRecordsResponse | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [viewMode, setViewMode] = useState<'table' | 'tree'>('table')
  const [treeExpandSignal, setTreeExpandSignal] = useState<{ expanded: boolean; seq: number }>({
    expanded: true,
    seq: 0,
  })
  const [typeFilter, setTypeFilter] = useState<string>('ALL')
  const [statusFilter, setStatusFilter] = useState<'ALL' | 'ENABLE' | 'DISABLE' | 'DRIFT'>('ALL')
  const [localFilter, setLocalFilter] = useState('')

  // HTTPS reachability state
  const [httpsResults, setHttpsResults] = useState<Record<string, DnsHttpsCheckResult>>({})
  const [checkingHttps, setCheckingHttps] = useState(false)

  // Hosts, CNAME targets, lines & record types for editor
  const [hosts, setHosts] = useState<DnsHost[]>([])
  const [cnameTargets, setCnameTargets] = useState<DnsCnameTarget[]>([])
  const [lines, setLines] = useState<DnsLineOption[]>([])
  const [recordTypes, setRecordTypes] = useState<string[]>(DEFAULT_RECORD_TYPES)

  // Record Create/Edit Modal
  const [editorOpen, setEditorOpen] = useState(false)
  const [editingRec, setEditingRec] = useState<DnsRecord | null>(null)
  const [recName, setRecName] = useState('')
  const [recType, setRecType] = useState('A')
  const [recValue, setRecValue] = useState('')
  const [recTtl, setRecTtl] = useState(600)
  const [recLine, setRecLine] = useState('')
  const [recPriority, setRecPriority] = useState<string>('10')
  const [recRemark, setRecRemark] = useState('')
  const [selectedAddrId, setSelectedAddrId] = useState<string>('')
  const [ipLookupHits, setIpLookupHits] = useState<DnsHostLookupHit[]>([])
  const [saving, setSaving] = useState(false)
  const [editorErr, setEditorErr] = useState('')

  // Delete confirmation modal
  const [deletingRec, setDeletingRec] = useState<DnsRecord | null>(null)
  const [dependents, setDependents] = useState<DnsRecord[]>([])
  const [forceDelete, setForceDelete] = useState(false)

  const lastRequest = useRef(0)
  const load = useCallback(
    async (refresh = false) => {
      const request = ++lastRequest.current
      setLoading(true)
      setError('')
      try {
        const res = await dnsApi.getZoneRecords(zoneId, refresh)
        if (request !== lastRequest.current) return
        if (!res?.zone || !Array.isArray(res.records)) throw new Error('解析记录响应不完整，请重试')
        setData(res)
      } catch (err) {
        if (request === lastRequest.current) setError(err instanceof Error ? err.message : '加载解析记录失败')
      } finally {
        if (request === lastRequest.current) setLoading(false)
      }
    },
    [zoneId]
  )

  useEffect(() => {
    load(false)
    setHttpsResults({})
    dnsApi.listHosts().then(setHosts).catch(() => {})
    dnsApi.listCnameTargets().then(setCnameTargets).catch(() => {})
    dnsApi.getZoneLines(zoneId).then(setLines).catch(() => {})
    dnsApi
      .getZoneRecordTypes(zoneId)
      .then((t) => {
        if (t && t.length > 0) setRecordTypes(t)
      })
      .catch(() => {})
  }, [zoneId, load, refreshTick])

  // Caddy reverse proxy lookup by domain
  const caddyByDomain = useMemo(() => {
    const map = new Map<string, DomainRoute>()
    for (const d of caddyDomains) {
      for (const dom of d.domains) {
        map.set(dom.trim().toLowerCase().replace(/\.$/, ''), d)
      }
    }
    return map
  }, [caddyDomains])

  const projectByKey = useMemo(() => {
    const map = new Map<string, ProjectSummary>()
    for (const p of projects) {
      map.set(`${p.node_id || 'local'}::${p.id}`, p)
    }
    return map
  }, [projects])

  const filteredRecords = useMemo(() => {
    const list = data?.records || []
    const q = (localFilter || search).trim().toLowerCase()
    return list.filter((r) => {
      if (typeFilter !== 'ALL' && r.type !== typeFilter) return false
      if (statusFilter === 'ENABLE' && r.status !== 'ENABLE') return false
      if (statusFilter === 'DISABLE' && r.status !== 'DISABLE') return false
      if (statusFilter === 'DRIFT' && (!r.host || r.host.drift === 'NONE')) return false
      if (!q) return true
      return [r.name, r.fqdn, r.type, r.value, r.remark || '', r.host?.hostName || '']
        .join(' ')
        .toLowerCase()
        .includes(q)
    })
  }, [data?.records, localFilter, search, typeFilter, statusFilter])

  const zoneTree = useMemo(() => {
    if (!data) return null
    return buildZoneTree(
      data.zone.name,
      filteredRecords,
      allZones.map((z) => ({ name: z.name, zoneId: z.id }))
    )
  }, [data, filteredRecords, allZones])

  const availableTypes = useMemo(() => {
    const set = new Set<string>()
    for (const r of data?.records || []) set.add(r.type)
    return ['ALL', ...Array.from(set).sort()]
  }, [data?.records])

  const handleCheckAllHttps = async () => {
    const fqdns = Array.from(
      new Set(
        filteredRecords
          .filter((r) => ['A', 'AAAA', 'CNAME'].includes(r.type) && !r.fqdn.startsWith('*.'))
          .map((r) => r.fqdn)
      )
    )
    if (fqdns.length === 0) return
    setCheckingHttps(true)
    try {
      const queue = [...fqdns]
      const workers = Array.from({ length: Math.min(5, queue.length) }, async () => {
        while (queue.length > 0) {
          const dom = queue.shift()!
          try {
            const res = await dnsApi.checkHttps(dom)
            setHttpsResults((prev) => ({ ...prev, [dom]: res }))
          } catch {
            // ignore individual failures
          }
        }
      })
      await Promise.all(workers)
    } finally {
      setCheckingHttps(false)
    }
  }

  const openCreateModal = () => {
    setEditingRec(null)
    setRecName('')
    setRecType('A')
    setRecValue('')
    setRecTtl(data?.zone.defaultTtl || 600)
    setRecLine(lines[0]?.code || (data?.zone.provider === 'tencent' ? '默认' : 'default'))
    setRecPriority('10')
    setRecRemark('')
    setSelectedAddrId('')
    setIpLookupHits([])
    setEditorErr('')
    setEditorOpen(true)
  }

  const openEditModal = (rec: DnsRecord) => {
    setEditingRec(rec)
    setRecName(rec.name)
    setRecType(rec.type)
    setRecValue(rec.value)
    setRecTtl(rec.ttl || 600)
    setRecLine(rec.line.code)
    setRecPriority(rec.priority != null ? String(rec.priority) : '10')
    setRecRemark(rec.remark || '')
    setSelectedAddrId(rec.host?.addressId || '')
    setIpLookupHits([])
    setEditorErr('')
    setEditorOpen(true)
  }

  // Live IP lookup suggestion when manually editing A/AAAA value
  useEffect(() => {
    if (!editorOpen || selectedAddrId || (recType !== 'A' && recType !== 'AAAA')) {
      setIpLookupHits([])
      return
    }
    const v = recValue.trim()
    if (!v || v.length < 4) {
      setIpLookupHits([])
      return
    }
    const timer = setTimeout(() => {
      dnsApi
        .lookupHostByIp(v)
        .then(setIpLookupHits)
        .catch(() => setIpLookupHits([]))
    }, 300)
    return () => clearTimeout(timer)
  }, [editorOpen, selectedAddrId, recType, recValue])

  const hostOptions = useMemo(() => {
    const wantVer = recType === 'A' ? 4 : recType === 'AAAA' ? 6 : 0
    if (!wantVer) return []
    const opts: ComboboxOption[] = []
    for (const h of hosts) {
      for (const a of h.addresses) {
        if (a.version === wantVer) {
          opts.push({
            id: a.id,
            group: h.source === 'node' ? 'HostLens 节点' : '外部主机',
            label: h.name,
            value: a.ip,
            sublabel: `${a.ip} · ${a.scope === 'PUBLIC' ? '公网' : '内网'}`,
            icon: h.source === 'node' ? 'node' : 'custom',
            searchText: `${h.name} ${a.ip} ${h.remark || ''} ${(h.tags || []).join(' ')}`,
          })
        }
      }
    }
    return opts
  }, [hosts, recType])

  const selectedHostOption = useMemo(
    () => hostOptions.find((o) => o.id === selectedAddrId) || null,
    [hostOptions, selectedAddrId]
  )

  const cnameOptions = useMemo(() => {
    if (recType !== 'CNAME') return []
    const zoneName = (data?.zone.name || '').trim().toLowerCase().replace(/\.$/, '')
    const rr = recName.trim().toLowerCase().replace(/\.$/, '')
    const selfFqdn = !zoneName ? '' : !rr || rr === '@' ? zoneName : `${rr}.${zoneName}`

    // Merge current zone's live records with global cached targets so newly added records appear immediately
    const map = new Map<string, DnsCnameTarget>()
    for (const t of cnameTargets) {
      map.set(t.fqdn.toLowerCase(), t)
    }
    if (data) {
      const localAgg = new Map<string, { types: Set<string>; summaries: string[] }>()
      for (const r of data.records) {
        const typ = r.type.toUpperCase()
        if (typ !== 'A' && typ !== 'AAAA' && typ !== 'CNAME') continue
        const fqdn = r.fqdn.trim().toLowerCase().replace(/\.$/, '')
        if (!fqdn || fqdn.includes('*')) continue
        let entry = localAgg.get(fqdn)
        if (!entry) {
          entry = { types: new Set(), summaries: [] }
          localAgg.set(fqdn, entry)
        }
        entry.types.add(typ)
        if (entry.summaries.length < 2) {
          entry.summaries.push(
            r.host?.hostName ? `${typ} · ${r.host.hostName} ${r.value}` : `${typ} · ${r.value}`
          )
        }
      }
      for (const [fqdn, info] of localAgg.entries()) {
        map.set(fqdn, {
          fqdn,
          zoneId: data.zone.id,
          zoneName: data.zone.name,
          types: Array.from(info.types),
          summary: info.summaries.join(' / '),
        })
      }
    }

    const sameZone: ComboboxOption[] = []
    const otherZones: ComboboxOption[] = []
    for (const item of map.values()) {
      if (selfFqdn && item.fqdn.toLowerCase() === selfFqdn) continue
      const opt: ComboboxOption = {
        id: `${item.zoneId}:${item.fqdn}`,
        group: item.zoneId === zoneId ? '当前域名内' : '其他已接入域名',
        label: item.fqdn,
        value: item.fqdn,
        sublabel: item.summary,
        icon: 'domain',
        searchText: `${item.fqdn} ${item.zoneName} ${item.summary}`,
      }
      if (item.zoneId === zoneId) sameZone.push(opt)
      else otherZones.push(opt)
    }
    sameZone.sort((a, b) => a.label.localeCompare(b.label))
    otherZones.sort((a, b) => a.label.localeCompare(b.label))
    return [...sameZone, ...otherZones]
  }, [recType, recName, data, cnameTargets, zoneId])

  const handleSaveRecord = async (e: React.FormEvent) => {
    e.preventDefault()
    setSaving(true)
    setEditorErr('')
    try {
      const lineObj = lines.find((l) => l.code === recLine)
      const payload = {
        name: recName.trim() || '@',
        type: recType,
        value: recValue.trim(),
        ttl: Number(recTtl) || 600,
        line: recLine || undefined,
        lineId: lineObj?.id,
        priority: recType === 'MX' ? Number(recPriority) || 10 : undefined,
        remark: recRemark,
        hostAddressId: selectedAddrId || null,
        unbindHost: Boolean(editingRec?.host && !selectedAddrId),
      }
      if (editingRec) {
        await dnsApi.updateRecord(zoneId, editingRec.remoteId, payload)
      } else {
        await dnsApi.createRecord(zoneId, payload)
      }
      setEditorOpen(false)
      load(false)
    } catch (err) {
      setEditorErr(err instanceof Error ? err.message : '保存记录失败')
    } finally {
      setSaving(false)
    }
  }

  const handleToggleStatus = async (rec: DnsRecord) => {
    const next = rec.status === 'ENABLE' ? 'DISABLE' : 'ENABLE'
    try {
      await dnsApi.toggleRecordStatus(zoneId, rec.remoteId, next)
      load(false)
    } catch (err) {
      setError(err instanceof Error ? err.message : '切换状态失败')
    }
  }

  const openDeleteModal = async (rec: DnsRecord) => {
    setDeletingRec(rec)
    setForceDelete(false)
    try {
      const deps = await dnsApi.getRecordDependents(zoneId, rec.remoteId)
      setDependents(deps || [])
    } catch {
      setDependents([])
    }
  }

  const handleConfirmDelete = async () => {
    if (!deletingRec) return
    try {
      await dnsApi.deleteRecord(zoneId, deletingRec.remoteId, forceDelete)
      setDeletingRec(null)
      load(false)
    } catch (err) {
      setError(err instanceof Error ? err.message : '删除记录失败')
      setDeletingRec(null)
    }
  }

  const renderCaddyBadge = (fqdn: string) => {
    const route = caddyByDomain.get(fqdn.toLowerCase())
    if (!route) return null
    const proj = route.project_id
      ? projectByKey.get(`${route.node_id || 'local'}::${route.project_id}`)
      : undefined
    return (
      <button
        type="button"
        onClick={(e) => {
          e.stopPropagation()
          if (proj && onSelectProject) onSelectProject(proj)
          else if (route.node_id && onSelectNode) onSelectNode(route.node_id)
        }}
        title={`Caddy 反代托管于 ${route.node_name || route.node_id || 'local'}${proj ? ` · 项目 ${proj.name}` : ''}`}
        className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-emerald-50 dark:bg-emerald-500/15 text-emerald-700 dark:text-emerald-300 text-[10px] font-medium hover:bg-emerald-100 dark:hover:bg-emerald-500/25 cursor-pointer"
      >
        <Server className="w-2.5 h-2.5" />
        <span>Caddy · {proj ? proj.name : route.node_name || route.node_id}</span>
      </button>
    )
  }

  const renderHttpsBadge = (fqdn: string) => {
    const res = httpsResults[fqdn]
    if (!res) return null
    if (res.ok) {
      return (
        <span
          title={`HTTPS ${res.httpStatus} · ${res.elapsedMs}ms`}
          className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-emerald-50 dark:bg-emerald-500/15 text-emerald-700 dark:text-emerald-300 text-[10px] font-mono"
        >
          <CheckCircle2 className="w-2.5 h-2.5" />
          {res.httpStatus} · {res.elapsedMs}ms
        </span>
      )
    }
    return (
      <span
        title={res.error || res.state}
        className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-rose-50 dark:bg-rose-500/15 text-rose-700 dark:text-rose-300 text-[10px]"
      >
        <XCircle className="w-2.5 h-2.5" />
        {res.httpStatus ? `HTTP ${res.httpStatus}` : res.error || res.state}
      </span>
    )
  }

  return (
    <div className="space-y-4">
      {/* Header */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-2.5 min-w-0">
          <button
            type="button"
            onClick={onBack}
            className="p-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-100 dark:hover:bg-zinc-800 cursor-pointer"
          >
            <ArrowLeft className="w-4 h-4" />
          </button>
          <div className="min-w-0">
            <div className="flex items-center gap-2 flex-wrap">
              <h2 className="text-base font-semibold font-mono truncate">
                {data?.zone.name || '...'}
              </h2>
              {data && (
                <>
                  <span className="px-1.5 py-0.5 rounded text-[11px] bg-zinc-100 dark:bg-zinc-800 text-zinc-600 dark:text-zinc-300">
                    {providerLabel(data.zone.provider)} · {data.zone.accountName}
                  </span>
                  {data.readonly && (
                    <span className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded text-[11px] bg-amber-50 dark:bg-amber-500/15 text-amber-700 dark:text-amber-300">
                      <Lock className="w-3 h-3" />
                      只读
                    </span>
                  )}
                  {data.driftCount > 0 && (
                    <span className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded text-[11px] bg-amber-50 dark:bg-amber-500/15 text-amber-700 dark:text-amber-300">
                      <AlertTriangle className="w-3 h-3" />
                      {data.driftCount} 条漂移
                    </span>
                  )}
                </>
              )}
            </div>
            {data?.syncedAt && (
              <div className="text-[11px] text-zinc-500 mt-0.5">
                共 {data.records.length} 条记录（已绑定主机 {data.boundCount} 条） · 同步于{' '}
                {new Date(data.syncedAt).toLocaleString()}
              </div>
            )}
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            disabled={checkingHttps}
            onClick={handleCheckAllHttps}
            className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800 text-xs font-medium cursor-pointer disabled:opacity-50"
          >
            <Activity className={`w-3.5 h-3.5 ${checkingHttps ? 'animate-pulse text-indigo-500' : ''}`} />
            {checkingHttps ? '检测中...' : 'HTTPS 检测'}
          </button>
          <button
            type="button"
            disabled={loading}
            onClick={() => load(true)}
            className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800 text-xs font-medium cursor-pointer"
          >
            <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} />
            强制刷新
          </button>
          {!data?.readonly && (
            <button
              type="button"
              onClick={openCreateModal}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium cursor-pointer"
            >
              <Plus className="w-3.5 h-3.5" />
              新增记录
            </button>
          )}
        </div>
      </div>

      {/* Filter & View Bar */}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <input
            value={localFilter}
            onChange={(e) => setLocalFilter(e.target.value)}
            placeholder="筛选主机记录 / 值 / 主机名 / 备注..."
            className="w-56 rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 px-2.5 py-1.5 text-xs focus:outline-none focus:ring-2 focus:ring-indigo-500/40"
          />
          <select
            value={typeFilter}
            onChange={(e) => setTypeFilter(e.target.value)}
            className="rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 px-2 py-1.5 text-xs"
          >
            {availableTypes.map((t) => (
              <option key={t} value={t}>
                {t === 'ALL' ? '全部类型' : t}
              </option>
            ))}
          </select>
          <select
            value={statusFilter}
            onChange={(e) => setStatusFilter(e.target.value as typeof statusFilter)}
            className="rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 px-2 py-1.5 text-xs"
          >
            <option value="ALL">全部状态</option>
            <option value="ENABLE">仅启用</option>
            <option value="DISABLE">仅停用</option>
            <option value="DRIFT">仅漂移</option>
          </select>
        </div>

        <div className="inline-flex rounded-lg border border-zinc-200 dark:border-zinc-800 p-0.5 bg-zinc-100/70 dark:bg-zinc-900">
          <button
            type="button"
            onClick={() => setViewMode('table')}
            className={`inline-flex items-center gap-1 px-2.5 py-1 rounded-md text-xs font-medium cursor-pointer ${
              viewMode === 'table'
                ? 'bg-white dark:bg-zinc-800 text-zinc-900 dark:text-zinc-100 shadow-xs'
                : 'text-zinc-500'
            }`}
          >
            <Table2 className="w-3.5 h-3.5" />
            表格
          </button>
          <button
            type="button"
            onClick={() => setViewMode('tree')}
            className={`inline-flex items-center gap-1 px-2.5 py-1 rounded-md text-xs font-medium cursor-pointer ${
              viewMode === 'tree'
                ? 'bg-white dark:bg-zinc-800 text-zinc-900 dark:text-zinc-100 shadow-xs'
                : 'text-zinc-500'
            }`}
          >
            <GitBranch className="w-3.5 h-3.5" />
            CNAME 树
          </button>
        </div>
      </div>

      {error && (
        <div className="rounded-lg border border-rose-300 dark:border-rose-500/30 bg-rose-50 dark:bg-rose-500/10 px-3 py-2 text-xs text-rose-700 dark:text-rose-300">
          {error}
        </div>
      )}

      {/* Table View */}
      {viewMode === 'table' ? (
        <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900/50 overflow-x-auto">
          <table className="dns-records w-full text-left text-xs">
            <thead className="border-b border-zinc-200 dark:border-zinc-800 bg-zinc-50/70 dark:bg-zinc-900/80 text-zinc-500">
              <tr>
                <th className="py-2.5 px-3 font-medium">主机记录 / 域名</th>
                <th className="py-2.5 px-3 font-medium">类型</th>
                <th className="py-2.5 px-3 font-medium">记录值 / 绑定主机</th>
                <th className="py-2.5 px-3 font-medium">线路 / TTL</th>
                <th className="py-2.5 px-3 font-medium">状态</th>
                <th className="py-2.5 px-3 font-medium text-right">操作</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-zinc-200 dark:divide-zinc-800/80">
              {filteredRecords.length === 0 ? (
                <tr>
                  <td colSpan={6} className="py-10 text-center text-zinc-500">
                    {loading ? '正在同步云端解析记录...' : '没有匹配的解析记录'}
                  </td>
                </tr>
              ) : (
                filteredRecords.map((rec) => (
                  <tr
                    key={rec.remoteId}
                    className={`hover:bg-zinc-50 dark:hover:bg-zinc-800/30 ${
                      rec.status === 'DISABLE' ? 'opacity-60' : ''
                    }`}
                  >
                    <td className="py-2.5 px-3">
                      <div className="flex items-center gap-1.5 flex-wrap">
                        <span className="font-mono font-semibold text-zinc-900 dark:text-zinc-100">
                          {rec.name}
                        </span>
                        <button
                          type="button"
                          onClick={() => navigator.clipboard?.writeText(rec.fqdn)}
                          title={`复制 ${rec.fqdn}`}
                          className="text-zinc-400 hover:text-zinc-700 dark:hover:text-zinc-200 cursor-pointer"
                        >
                          <Copy className="w-3 h-3" />
                        </button>
                        {renderCaddyBadge(rec.fqdn)}
                        {renderHttpsBadge(rec.fqdn)}
                      </div>
                      <div className="text-[11px] text-zinc-400 font-mono">{rec.fqdn}</div>
                    </td>
                    <td className="py-2.5 px-3">
                      <span className="px-1.5 py-0.5 rounded bg-zinc-100 dark:bg-zinc-800 font-mono font-medium">
                        {rec.type}
                      </span>
                    </td>
                    <td className="py-2.5 px-3 max-w-xs">
                      <div className="flex items-start gap-2">
                        <span className="min-w-0 font-mono break-all text-zinc-800 dark:text-zinc-200">{rec.value}</span>
                        <button title="复制记录值" className="shrink-0 text-zinc-500"
                          onClick={() => navigator.clipboard?.writeText(rec.value)}>
                          <Copy className="size-3.5" />
                        </button>
                      </div>
                      <div className="flex items-center gap-1.5 flex-wrap mt-0.5">
                        {rec.host && (
                          <span
                            className={`inline-flex items-center gap-1 px-1.5 py-0.5 rounded text-[10px] font-medium ${
                              rec.host.drift !== 'NONE'
                                ? 'bg-amber-50 dark:bg-amber-500/15 text-amber-700 dark:text-amber-300'
                                : 'bg-indigo-50 dark:bg-indigo-500/15 text-indigo-700 dark:text-indigo-300'
                            }`}
                          >
                            {rec.host.hostSource === 'node' ? (
                              <HardDrive className="w-2.5 h-2.5" />
                            ) : (
                              <Server className="w-2.5 h-2.5" />
                            )}
                            {rec.host.hostName}
                            {rec.host.drift === 'VALUE_CHANGED' && ` · 漂移(主机=${rec.host.ip})`}
                          </span>
                        )}
                        {rec.remark && (
                          <span className="text-[11px] text-zinc-400 truncate">{rec.remark}</span>
                        )}
                      </div>
                    </td>
                    <td className="py-2.5 px-3 text-zinc-500 whitespace-nowrap">
                      {rec.line.label} · {rec.ttl}s
                    </td>
                    <td className="py-2.5 px-3 whitespace-nowrap">
                      <span
                        className={`px-1.5 py-0.5 rounded text-[10px] font-medium ${
                          rec.status === 'ENABLE'
                            ? 'bg-emerald-50 dark:bg-emerald-500/15 text-emerald-700 dark:text-emerald-300'
                            : 'bg-zinc-100 dark:bg-zinc-800 text-zinc-500'
                        }`}
                      >
                        {rec.status === 'ENABLE' ? '启用' : '停用'}
                      </span>
                    </td>
                    <td className="py-2.5 px-3 text-right whitespace-nowrap">
                      {!data?.readonly && (
                        <div className="inline-flex items-center gap-1">
                          <button
                            type="button"
                            onClick={() => handleToggleStatus(rec)}
                            title={rec.status === 'ENABLE' ? '停用' : '启用'}
                            className="p-1 rounded hover:bg-zinc-100 dark:hover:bg-zinc-800 text-zinc-500 cursor-pointer"
                          >
                            <Power className="w-3.5 h-3.5" />
                          </button>
                          <button
                            type="button"
                            onClick={() => openEditModal(rec)}
                            title="编辑"
                            className="p-1 rounded hover:bg-zinc-100 dark:hover:bg-zinc-800 text-zinc-500 cursor-pointer"
                          >
                            <Edit3 className="w-3.5 h-3.5" />
                          </button>
                          <button
                            type="button"
                            onClick={() => openDeleteModal(rec)}
                            title="删除"
                            className="p-1 rounded hover:bg-rose-50 dark:hover:bg-rose-500/15 text-zinc-500 hover:text-rose-500 cursor-pointer"
                          >
                            <Trash2 className="w-3.5 h-3.5" />
                          </button>
                        </div>
                      )}
                    </td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
      ) : (
        /* CNAME Tree View */
        <div className="space-y-2">
          {zoneTree && (
            <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-zinc-500 px-1">
              <div className="flex flex-wrap items-center gap-3">
                <span>节点：{zoneTree.stats.nodes}</span>
                <span>记录：{zoneTree.stats.records}</span>
                {zoneTree.stats.dangling > 0 && (
                  <span className="text-rose-600 dark:text-rose-400">
                    未挂载：{zoneTree.stats.dangling}
                  </span>
                )}
                {zoneTree.stats.external > 0 && <span>外部目标：{zoneTree.stats.external}</span>}
                {zoneTree.stats.cycles > 0 && (
                  <span className="text-amber-600 dark:text-amber-400">
                    循环引用：{zoneTree.stats.cycles}
                  </span>
                )}
              </div>
              <div className="inline-flex items-center gap-1">
                <button
                  type="button"
                  onClick={() => setTreeExpandSignal((s) => ({ expanded: true, seq: s.seq + 1 }))}
                  className="inline-flex items-center gap-1 px-2 py-1 rounded-md border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-100 dark:hover:bg-zinc-800 text-[11px] cursor-pointer"
                >
                  <ChevronsUpDown className="w-3 h-3" />
                  全部展开
                </button>
                <button
                  type="button"
                  onClick={() => setTreeExpandSignal((s) => ({ expanded: false, seq: s.seq + 1 }))}
                  className="inline-flex items-center gap-1 px-2 py-1 rounded-md border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-100 dark:hover:bg-zinc-800 text-[11px] cursor-pointer"
                >
                  <ChevronsDownUp className="w-3 h-3" />
                  全部收起
                </button>
              </div>
            </div>
          )}
          <div className="space-y-2">
            {!zoneTree || zoneTree.roots.length === 0 ? (
              <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900/50 py-8 text-center text-xs text-zinc-500">
                暂无树形解析节点
              </div>
            ) : (
              zoneTree.roots.map((root) => (
                <TreeNodeView
                  key={root.name}
                  node={root}
                  depth={0}
                  visited={new Set()}
                  expandSignal={treeExpandSignal}
                  readonly={Boolean(data?.readonly)}
                  onEdit={openEditModal}
                  onToggleStatus={handleToggleStatus}
                  onDelete={openDeleteModal}
                  onOpenZone={onOpenZone}
                  renderCaddyBadge={renderCaddyBadge}
                  renderHttpsBadge={renderHttpsBadge}
                />
              ))
            )}
          </div>
        </div>
      )}

      {/* Record Create/Edit Modal */}
      {editorOpen && (
        <Dialog aria-label="解析记录" onDismiss={() => !saving && setEditorOpen(false)} className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4">
          <div className="w-full max-w-lg rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 shadow-xl">
            <div className="flex items-center justify-between px-4 py-3 border-b border-zinc-200 dark:border-zinc-800">
              <h3 className="text-sm font-semibold">{editingRec ? '编辑解析记录' : '新增解析记录'}</h3>
              <button type="button" onClick={() => setEditorOpen(false)} className="cursor-pointer">
                <X className="w-4 h-4" />
              </button>
            </div>
            <form onSubmit={handleSaveRecord} className="p-4 space-y-3 text-xs">
              <div className="grid grid-cols-3 gap-2">
                <div className="col-span-2">
                  <label className="block text-zinc-500 mb-1">主机记录 (RR)</label>
                  <input
                    value={recName}
                    onChange={(e) => setRecName(e.target.value)}
                    placeholder="@ / www / api"
                    className="w-full rounded-lg border border-zinc-200 dark:border-zinc-700 bg-transparent px-3 py-1.5 font-mono"
                  />
                </div>
                <div>
                  <label className="block text-zinc-500 mb-1">类型</label>
                  <select
                    value={recType}
                    onChange={(e) => {
                      setRecType(e.target.value)
                      setSelectedAddrId('')
                    }}
                    className="w-full rounded-lg border border-zinc-200 dark:border-zinc-700 bg-white dark:bg-zinc-900 px-2 py-1.5 font-mono"
                  >
                    {recordTypes.map((t) => (
                      <option key={t} value={t}>
                        {t}
                      </option>
                    ))}
                  </select>
                </div>
              </div>

              <div>
                <label className="block text-zinc-500 mb-1">
                  {recType === 'CNAME'
                    ? '目标域名（下拉选择内部域名，或直接输入外部域名）'
                    : recType === 'A' || recType === 'AAAA'
                      ? '记录值 / 绑定主机（下拉选择主机自动绑定，或直接输入 IP）'
                      : '记录值'}
                </label>

                {recType === 'CNAME' ? (
                  <RecordValueCombobox
                    required
                    value={recValue}
                    onChangeValue={setRecValue}
                    options={cnameOptions}
                    onSelectOption={(opt) => setRecValue(opt.value)}
                    placeholder="点击选择内部域名，或直接输入如 cdn.example.com"
                    emptyText="没有匹配的内部域名，直接输入外部目标域名即可"
                    customHintPrefix="使用外部目标："
                  />
                ) : recType === 'A' || recType === 'AAAA' ? (
                  <>
                    <RecordValueCombobox
                      required
                      value={recValue}
                      onChangeValue={setRecValue}
                      options={hostOptions}
                      selectedId={selectedAddrId || undefined}
                      onSelectOption={(opt) => {
                        setSelectedAddrId(opt.id)
                        setRecValue(opt.value)
                      }}
                      boundLabel={selectedHostOption ? `已绑定: ${selectedHostOption.label}` : undefined}
                      onClearBound={() => setSelectedAddrId('')}
                      placeholder={
                        recType === 'AAAA'
                          ? '选择主机或直接输入 IPv6 地址'
                          : '选择主机或直接输入 IPv4 地址（如 1.2.3.4）'
                      }
                      emptyText="没有匹配的主机，可直接输入 IP 地址"
                      customHintPrefix="手动使用 IP："
                    />
                    {!selectedAddrId && ipLookupHits.length > 0 && (
                      <div className="mt-1.5 flex flex-wrap items-center gap-1.5 text-[11px] text-indigo-600 dark:text-indigo-400">
                        <span>检测到匹配主机：</span>
                        {ipLookupHits.map((h) => (
                          <button
                            key={h.addressId}
                            type="button"
                            onClick={() => {
                              setSelectedAddrId(h.addressId)
                              setRecValue(h.ip)
                            }}
                            className="px-1.5 py-0.5 rounded bg-indigo-50 dark:bg-indigo-500/15 hover:bg-indigo-100 cursor-pointer"
                          >
                            绑定 {h.hostName}
                          </button>
                        ))}
                      </div>
                    )}
                  </>
                ) : (
                  <input
                    required
                    value={recValue}
                    onChange={(e) => setRecValue(e.target.value)}
                    placeholder="输入记录值"
                    className="w-full rounded-lg border border-zinc-200 dark:border-zinc-700 bg-transparent px-3 py-1.5 font-mono"
                  />
                )}
              </div>

              <div className="grid grid-cols-3 gap-2">
                <div>
                  <label className="block text-zinc-500 mb-1">线路</label>
                  <select
                    value={recLine}
                    onChange={(e) => setRecLine(e.target.value)}
                    className="w-full rounded-lg border border-zinc-200 dark:border-zinc-700 bg-white dark:bg-zinc-900 px-2 py-1.5"
                  >
                    {lines.length === 0 ? (
                      <option value={recLine || 'default'}>{recLine || '默认'}</option>
                    ) : (
                      lines.map((l) => (
                        <option key={l.code} value={l.code}>
                          {l.label}
                        </option>
                      ))
                    )}
                  </select>
                </div>
                <div>
                  <label className="block text-zinc-500 mb-1">TTL (秒)</label>
                  <input
                    type="number"
                    min={1}
                    value={recTtl}
                    onChange={(e) => setRecTtl(Number(e.target.value))}
                    className="w-full rounded-lg border border-zinc-200 dark:border-zinc-700 bg-transparent px-3 py-1.5 font-mono"
                  />
                </div>
                {recType === 'MX' && (
                  <div>
                    <label className="block text-zinc-500 mb-1">MX 优先级</label>
                    <input
                      type="number"
                      min={1}
                      max={50}
                      value={recPriority}
                      onChange={(e) => setRecPriority(e.target.value)}
                      className="w-full rounded-lg border border-zinc-200 dark:border-zinc-700 bg-transparent px-3 py-1.5 font-mono"
                    />
                  </div>
                )}
              </div>

              <div>
                <label className="block text-zinc-500 mb-1">备注（可选）</label>
                <input
                  value={recRemark}
                  onChange={(e) => setRecRemark(e.target.value)}
                  className="w-full rounded-lg border border-zinc-200 dark:border-zinc-700 bg-transparent px-3 py-1.5"
                />
              </div>

              {editorErr && (
                <div className="rounded-lg bg-rose-50 dark:bg-rose-500/10 px-3 py-2 text-rose-600 dark:text-rose-400">
                  {editorErr}
                </div>
              )}

              <div className="flex justify-end gap-2 pt-2">
                <button
                  type="button"
                  onClick={() => setEditorOpen(false)}
                  className="px-3 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-700 cursor-pointer"
                >
                  取消
                </button>
                <button
                  type="submit"
                  disabled={saving}
                  className="px-3 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white font-medium disabled:opacity-50 cursor-pointer"
                >
                  {saving ? '提交云端...' : '保存'}
                </button>
              </div>
            </form>
          </div>
        </Dialog>
      )}

      {/* Delete Modal */}
      {deletingRec && (
        <Dialog aria-label="删除记录" onDismiss={() => setDeletingRec(null)} className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4">
          <div className="w-full max-w-md rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 shadow-xl p-4 space-y-3 text-xs">
            <h3 className="text-sm font-semibold text-rose-600 dark:text-rose-400">确认删除解析记录</h3>
            <p className="text-zinc-600 dark:text-zinc-300">
              即将从云端删除 <code className="font-mono font-semibold">{deletingRec.fqdn}</code> (
              {deletingRec.type} → {deletingRec.value})。
            </p>
            {dependents.length > 0 && (
              <div className="rounded-lg border border-amber-300 dark:border-amber-500/30 bg-amber-50 dark:bg-amber-500/10 p-2.5 space-y-1.5">
                <div className="font-medium text-amber-800 dark:text-amber-300">
                  警告：有 {dependents.length} 条 CNAME 记录指向此域名：
                </div>
                <ul className="list-disc list-inside font-mono text-[11px] text-amber-700 dark:text-amber-300">
                  {dependents.map((d) => (
                    <li key={d.remoteId}>{d.fqdn}</li>
                  ))}
                </ul>
                <label className="flex items-center gap-1.5 pt-1 cursor-pointer">
                  <input
                    type="checkbox"
                    checked={forceDelete}
                    onChange={(e) => setForceDelete(e.target.checked)}
                  />
                  <span>已知晓风险，强制删除</span>
                </label>
              </div>
            )}
            <div className="flex justify-end gap-2 pt-1">
              <button
                type="button"
                onClick={() => setDeletingRec(null)}
                className="px-3 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-700 cursor-pointer"
              >
                取消
              </button>
              <button
                type="button"
                disabled={dependents.length > 0 && !forceDelete}
                onClick={handleConfirmDelete}
                className="px-3 py-1.5 rounded-lg bg-rose-600 hover:bg-rose-500 text-white font-medium disabled:opacity-40 cursor-pointer"
              >
                确认删除
              </button>
            </div>
          </div>
        </Dialog>
      )}
    </div>
  )
}

function isDefaultLine(line: { code: string; label: string }): boolean {
  const c = (line.code || '').toLowerCase()
  const l = (line.label || '').toLowerCase()
  return c === 'default' || c === '默认' || l === '默认' || l === 'default'
}

function CopyFqdnButton({ fqdn }: { fqdn: string }) {
  const [copied, setCopied] = useState(false)
  return (
    <button
      type="button"
      onClick={(e) => {
        e.stopPropagation()
        navigator.clipboard?.writeText(fqdn)
        setCopied(true)
        setTimeout(() => setCopied(false), 1200)
      }}
      title={`复制 ${fqdn}`}
      className="p-1 rounded hover:bg-zinc-200/70 dark:hover:bg-zinc-800 text-zinc-400 hover:text-zinc-700 dark:hover:text-zinc-200 cursor-pointer shrink-0"
    >
      {copied ? <Check className="w-3 h-3 text-emerald-500" /> : <Copy className="w-3 h-3" />}
    </button>
  )
}

function TreeNodeView({
  node,
  viaRecord,
  depth,
  visited,
  expandSignal,
  readonly,
  onEdit,
  onToggleStatus,
  onDelete,
  onOpenZone,
  renderCaddyBadge,
  renderHttpsBadge,
}: {
  node: TreeNode
  viaRecord?: DnsRecord
  depth: number
  visited: Set<string>
  expandSignal: { expanded: boolean; seq: number }
  readonly: boolean
  onEdit: (r: DnsRecord) => void
  onToggleStatus: (r: DnsRecord) => void
  onDelete: (r: DnsRecord) => void
  onOpenZone: (zoneId: string) => void
  renderCaddyBadge: (fqdn: string) => React.ReactNode
  renderHttpsBadge: (fqdn: string) => React.ReactNode
}) {
  const [open, setOpen] = useState(expandSignal.expanded)
  useEffect(() => {
    setOpen(expandSignal.expanded)
  }, [expandSignal.seq, expandSignal.expanded])

  const hasChildren = node.children.length > 0
  const isCycleRepeat = visited.has(node.name)
  const nextVisited = new Set(visited)
  nextVisited.add(node.name)

  // For CNAME child nodes, hide the redundant CNAME record that already links this node to its parent
  const displayRecords = viaRecord
    ? node.records.filter((r) => r.remoteId !== viaRecord.remoteId)
    : node.records

  const renderRecordActions = (r: DnsRecord) =>
    !readonly && (
      <div className="inline-flex items-center gap-0.5 shrink-0">
        <button
          type="button"
          onClick={() => onToggleStatus(r)}
          title={r.status === 'ENABLE' ? '停用' : '启用'}
          className="p-1 rounded hover:bg-zinc-200/70 dark:hover:bg-zinc-800 text-zinc-400 hover:text-zinc-700 dark:hover:text-zinc-200 cursor-pointer"
        >
          <Power className="w-3 h-3" />
        </button>
        <button
          type="button"
          onClick={() => onEdit(r)}
          title="编辑"
          className="p-1 rounded hover:bg-zinc-200/70 dark:hover:bg-zinc-800 text-zinc-400 hover:text-indigo-500 cursor-pointer"
        >
          <Edit3 className="w-3 h-3" />
        </button>
        <button
          type="button"
          onClick={() => onDelete(r)}
          title="删除"
          className="p-1 rounded hover:bg-rose-50 dark:hover:bg-rose-500/15 text-zinc-400 hover:text-rose-500 cursor-pointer"
        >
          <Trash2 className="w-3 h-3" />
        </button>
      </div>
    )

  const renderStatusBadges = () => (
    <>
      {hasChildren && (
        <span className="px-1.5 py-0.2 rounded-full bg-zinc-100 dark:bg-zinc-800 text-zinc-500 dark:text-zinc-400 text-[10px] font-medium">
          {node.children.length} CNAME
        </span>
      )}
      {viaRecord && !isDefaultLine(viaRecord.line) && (
        <span className="px-1.5 py-0.2 rounded bg-zinc-100 dark:bg-zinc-800 text-zinc-500 text-[10px]">
          {viaRecord.line.label}
        </span>
      )}
      {viaRecord && viaRecord.status === 'DISABLE' && (
        <span className="px-1.5 py-0.2 rounded bg-zinc-200 dark:bg-zinc-800 text-zinc-500 text-[10px]">
          已停用
        </span>
      )}
      {node.dangling && (
        <span className="px-1.5 py-0.2 rounded bg-rose-50 dark:bg-rose-500/15 text-rose-600 dark:text-rose-400 text-[10px] font-medium">
          未挂载
        </span>
      )}
      {node.cycle && (
        <span className="px-1.5 py-0.2 rounded bg-amber-50 dark:bg-amber-500/15 text-amber-700 dark:text-amber-300 text-[10px] font-medium">
          循环引用
        </span>
      )}
      {node.multiTarget && (
        <span className="px-1.5 py-0.2 rounded bg-sky-50 dark:bg-sky-500/15 text-sky-700 dark:text-sky-300 text-[10px] font-medium">
          多目标
        </span>
      )}
      {node.disabledTarget && !viaRecord && (
        <span className="px-1.5 py-0.2 rounded bg-zinc-200 dark:bg-zinc-800 text-zinc-500 text-[10px]">
          目标已停用
        </span>
      )}
      {renderCaddyBadge(node.fqdn)}
      {renderHttpsBadge(node.fqdn)}
    </>
  )

  const renderRecordsAndExternals = () => (
    <>
      {displayRecords.length > 0 && (
        <div className="mt-1 space-y-0.5 pl-5">
          {displayRecords.map((r) => (
            <div
              key={r.remoteId}
              className={`flex items-center justify-between gap-2 text-[11px] py-0.5 ${
                r.status === 'DISABLE' ? 'opacity-50' : ''
              }`}
            >
              <div className="flex items-center gap-1.5 flex-wrap min-w-0">
                <span className="px-1 py-0.2 rounded bg-zinc-100 dark:bg-zinc-800 font-mono font-medium shrink-0">
                  {r.type}
                </span>
                <span className="font-mono text-zinc-700 dark:text-zinc-300 break-all">
                  {r.value}
                </span>
                {!isDefaultLine(r.line) && (
                  <span className="text-[10px] text-zinc-400">({r.line.label})</span>
                )}
                {r.host && (
                  <span
                    className={`px-1.5 py-0.2 rounded text-[10px] font-medium ${
                      r.host.drift !== 'NONE'
                        ? 'bg-amber-50 dark:bg-amber-500/15 text-amber-700 dark:text-amber-300'
                        : 'bg-indigo-50 dark:bg-indigo-500/15 text-indigo-700 dark:text-indigo-300'
                    }`}
                  >
                    {r.host.hostName}
                  </span>
                )}
              </div>
              {renderRecordActions(r)}
            </div>
          ))}
        </div>
      )}

      {node.externals.length > 0 && (
        <div className="mt-1 pl-5 flex flex-wrap gap-1.5">
          {node.externals.map((ext, i) => (
            <span
              key={`${ext.fqdn}-${i}`}
              className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-violet-50 dark:bg-violet-500/15 text-violet-700 dark:text-violet-300 text-[10px]"
            >
              外部目标: <span className="font-mono">{ext.fqdn}</span>
              {ext.inPlatform && ext.zoneId && (
                <button
                  type="button"
                  onClick={() => onOpenZone(ext.zoneId!)}
                  className="inline-flex items-center gap-0.5 underline cursor-pointer"
                >
                  跳转 <ExternalLink className="w-2.5 h-2.5" />
                </button>
              )}
            </span>
          ))}
        </div>
      )}
    </>
  )

  // Compact borderless row for child CNAME nodes (depth > 0)
  if (depth > 0) {
    return (
      <div className="border-l border-zinc-200 dark:border-zinc-800 ml-2.5 pl-2.5">
        <div
          className={`rounded-md px-2 py-1 hover:bg-zinc-100/70 dark:hover:bg-zinc-800/50 transition-colors text-xs ${
            viaRecord?.status === 'DISABLE' ? 'opacity-55' : ''
          }`}
        >
          <div className="flex items-center justify-between gap-2">
            <div className="flex items-center gap-1.5 flex-wrap min-w-0">
              {hasChildren ? (
                <button
                  type="button"
                  onClick={() => setOpen((o) => !o)}
                  className="p-0.5 rounded hover:bg-zinc-200 dark:hover:bg-zinc-700 cursor-pointer shrink-0"
                >
                  {open ? <ChevronDown className="w-3 h-3" /> : <ChevronRight className="w-3 h-3" />}
                </button>
              ) : (
                <CornerDownRight className="w-3 h-3 text-zinc-400 shrink-0" />
              )}
              <span
                title={node.fqdn}
                className="font-mono font-medium text-zinc-800 dark:text-zinc-200 truncate"
              >
                {node.name}
              </span>
              {renderStatusBadges()}
            </div>

            <div className="inline-flex items-center gap-0.5 shrink-0">
              <CopyFqdnButton fqdn={node.fqdn} />
              {viaRecord && renderRecordActions(viaRecord)}
            </div>
          </div>

          {renderRecordsAndExternals()}
        </div>

        {open && !isCycleRepeat && hasChildren && (
          <div className="mt-0.5 space-y-0.5">
            {node.children.map((edge, idx) => (
              <TreeNodeView
                key={`${edge.via.remoteId}-${idx}`}
                node={edge.node}
                viaRecord={edge.via}
                depth={depth + 1}
                visited={nextVisited}
                expandSignal={expandSignal}
                readonly={readonly}
                onEdit={onEdit}
                onToggleStatus={onToggleStatus}
                onDelete={onDelete}
                onOpenZone={onOpenZone}
                renderCaddyBadge={renderCaddyBadge}
                renderHttpsBadge={renderHttpsBadge}
              />
            ))}
          </div>
        )}
      </div>
    )
  }

  // Root node card (depth === 0)
  return (
    <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900/50 px-3 py-2.5 text-xs">
      <div className="flex items-center justify-between gap-2">
        <div className="flex items-center gap-1.5 flex-wrap min-w-0">
          {hasChildren ? (
            <button
              type="button"
              onClick={() => setOpen((o) => !o)}
              className="p-0.5 rounded hover:bg-zinc-100 dark:hover:bg-zinc-800 cursor-pointer shrink-0"
            >
              {open ? <ChevronDown className="w-3.5 h-3.5" /> : <ChevronRight className="w-3.5 h-3.5" />}
            </button>
          ) : (
            <Globe className="w-3.5 h-3.5 text-zinc-400 shrink-0" />
          )}
          <span title={node.fqdn} className="font-mono font-semibold text-zinc-900 dark:text-zinc-100">
            {node.name}
          </span>
          {renderStatusBadges()}
        </div>
        <CopyFqdnButton fqdn={node.fqdn} />
      </div>

      {renderRecordsAndExternals()}

      {open && !isCycleRepeat && hasChildren && (
        <div className="mt-2 pt-1.5 border-t border-zinc-100 dark:border-zinc-800/80 space-y-0.5">
          {node.children.map((edge, idx) => (
            <TreeNodeView
              key={`${edge.via.remoteId}-${idx}`}
              node={edge.node}
              viaRecord={edge.via}
              depth={depth + 1}
              visited={nextVisited}
              expandSignal={expandSignal}
              readonly={readonly}
              onEdit={onEdit}
              onToggleStatus={onToggleStatus}
              onDelete={onDelete}
              onOpenZone={onOpenZone}
              renderCaddyBadge={renderCaddyBadge}
              renderHttpsBadge={renderHttpsBadge}
            />
          ))}
        </div>
      )}
    </div>
  )
}
