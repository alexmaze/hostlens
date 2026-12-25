import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  Cloud,
  Globe,
  History,
  KeyRound,
  RefreshCw,
  Server,
} from 'lucide-react'
import { dnsApi, providerLabel } from '../../dns/api'
import type { DnsAccount, DnsZone } from '../../dns/types'
import type { DomainRoute, ProjectSummary } from '../../types'
import { DnsAccountsTab, DnsAuditTab } from './DnsAccountsTab'
import { DnsHostsTab } from './DnsHostsTab'
import { DnsZoneDetail } from './DnsZoneDetail'

export type DnsSubTab = 'zones' | 'hosts' | 'accounts' | 'audit'

interface DnsPageProps {
  search: string
  caddyDomains: DomainRoute[]
  projects: ProjectSummary[]
  activeZoneId: string | null
  onChangeZone: (id: string | null) => void
  refreshTick: number
  onSelectProject?: (p: ProjectSummary) => void
  onSelectNode?: (nodeId: string) => void
}

export function DnsPage({
  search,
  caddyDomains,
  projects,
  activeZoneId, onChangeZone, refreshTick,
  onSelectProject,
  onSelectNode,
}: DnsPageProps) {
  const [subTab, setSubTab] = useState<DnsSubTab>('zones')
  const [accounts, setAccounts] = useState<DnsAccount[]>([])
  const [globalReadonly, setGlobalReadonly] = useState(false)
  const [zones, setZones] = useState<DnsZone[]>([])
  const [accountFilter, setAccountFilter] = useState<string>('all')
  const [syncing, setSyncing] = useState(false)
  const [syncMsg, setSyncMsg] = useState('')

  const request = useRef(0)
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState('')
  const [lastSync, setLastSync] = useState('')
  useEffect(() => {
    if (activeZoneId) setSubTab('zones')
  }, [activeZoneId])

  const loadAll = useCallback(async () => {
    const id = ++request.current
    setLoading(true)
    const [acc, list] = await Promise.allSettled([dnsApi.listAccounts(), dnsApi.listZones()])
    if (id !== request.current) return
    const errors = []
    if (acc.status === 'fulfilled') {
      setAccounts(acc.value.data || [])
      setGlobalReadonly(Boolean(acc.value.globalReadonly))
    } else errors.push('云账号')
    if (list.status === 'fulfilled') setZones(list.value || [])
    else errors.push('域名列表')
    setLoadError(errors.length ? errors.join('、') + '加载失败，已有数据可能过期' : '')
    setLoading(false)
  }, [])

  useEffect(() => {
    loadAll()
  }, [loadAll, refreshTick])

  const handleSyncZones = async () => {
    setSyncing(true)
    setSyncMsg('')
    try {
      const res = await dnsApi.syncZones()
      setLastSync(new Date().toLocaleTimeString())
      await loadAll()
      const errCount = res.errors ? Object.keys(res.errors).length : 0
      setSyncMsg(
        `已同步 ${res.syncedAccounts} 个账号，共 ${res.totalZones} 个域名${errCount > 0 ? `（${errCount} 个账号失败）` : ''}`
      )
    } catch (err) {
      setSyncMsg(err instanceof Error ? err.message : '同步失败')
    } finally {
      setSyncing(false)
    }
  }

  const filteredZones = useMemo(() => {
    const q = search.trim().toLowerCase()
    return zones.filter((z) => {
      if (accountFilter !== 'all' && z.accountId !== accountFilter) return false
      if (!q) return true
      return `${z.name} ${z.accountName} ${z.provider}`.toLowerCase().includes(q)
    })
  }, [zones, accountFilter, search])

  // Count how many Caddy routes belong to each zone
  const caddyCountByZone = useMemo(() => {
    const map = new Map<string, number>()
    for (const z of zones) {
      const zName = z.name.toLowerCase()
      let count = 0
      for (const r of caddyDomains) {
        if (
          r.domains.some((d) => {
            const norm = d.trim().toLowerCase().replace(/\.$/, '')
            return norm === zName || norm.endsWith(`.${zName}`)
          })
        ) {
          count++
        }
      }
      if (count > 0) map.set(z.id, count)
    }
    return map
  }, [zones, caddyDomains])

  const subTabs: Array<{ id: DnsSubTab; label: string; icon: typeof Globe; count?: number }> = [
    { id: 'zones', label: '域名总览', icon: Globe, count: zones.length },
    { id: 'hosts', label: '主机库', icon: Server },
    { id: 'accounts', label: '云账号', icon: KeyRound, count: accounts.length },
    { id: 'audit', label: '变更记录', icon: History },
  ]

  return (
    <div className="space-y-4">
      {/* Top Header & Sub-tab Bar */}
      <div className="flex flex-wrap items-center justify-between gap-3 border-b border-zinc-200 dark:border-zinc-800 pb-3">
        <div>
          <h1 className="text-lg font-semibold tracking-tight flex items-center gap-2">
            <Cloud className="w-5 h-5 text-indigo-500" />
            云解析 DNS
          </h1>
          <p className="text-xs text-zinc-500 dark:text-zinc-400 mt-0.5">
            统一管理阿里云 / 腾讯云多账号域名解析、CNAME 树、主机 IP 绑定与 Caddy 反代联动
          </p>
        </div>

        <div className="grid w-full grid-cols-2 gap-1 rounded-lg sm:flex sm:w-auto bg-zinc-100 dark:bg-zinc-900 p-1 border border-zinc-200 dark:border-zinc-800">
          {subTabs.map((t) => {
            const Icon = t.icon
            const active = subTab === t.id
            return (
              <button
                key={t.id}
                type="button"
                onClick={() => {
                  setSubTab(t.id)
                  if (activeZoneId && t.id !== 'zones') onChangeZone(null)
                }}
                className={`inline-flex items-center justify-center gap-1.5 whitespace-nowrap px-2.5 py-1.5 rounded-md text-xs font-medium transition-colors cursor-pointer ${
                  active
                    ? 'bg-white dark:bg-zinc-800 text-zinc-900 dark:text-zinc-100 shadow-xs'
                    : 'text-zinc-500 hover:text-zinc-800 dark:hover:text-zinc-200'
                }`}
              >
                <Icon className="w-3.5 h-3.5" />
                <span>{t.label}</span>
                {t.count !== undefined && (
                  <span className="text-[10px] px-1.5 py-0.2 rounded-full bg-zinc-200/80 dark:bg-zinc-700/80">
                    {t.count}
                  </span>
                )}
              </button>
            )
          })}
        </div>
      </div>

      {loadError && <div role="alert" className="notice">
        {loadError}<button className="ml-3 underline" disabled={loading} onClick={loadAll}>重试</button>
      </div>}
      {loading && <p role="status" className="text-xs text-zinc-500">正在刷新云账号和域名列表…</p>}
      {/* Zones Sub-tab */}
      {subTab === 'zones' &&
        (activeZoneId ? (
          <DnsZoneDetail
            key={activeZoneId}
            zoneId={activeZoneId}
            refreshTick={refreshTick}
            allZones={zones}
            caddyDomains={caddyDomains}
            projects={projects}
            search={search}
            onBack={() => onChangeZone(null)}
            onOpenZone={(id) => onChangeZone(id)}
            onSelectProject={onSelectProject}
            onSelectNode={onSelectNode}
          />
        ) : (
          <div className="space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-2">
                <select
                  value={accountFilter}
                  onChange={(e) => setAccountFilter(e.target.value)}
                  className="rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 px-2.5 py-1.5 text-xs"
                >
                  <option value="all">全部云账号（{accounts.length}）</option>
                  {accounts.map((a) => (
                    <option key={a.id} value={a.id}>
                      {a.name} ({providerLabel(a.provider)})
                    </option>
                  ))}
                </select>
                {lastSync && <span className="text-xs text-zinc-500">最近同步 {lastSync}</span>}
                {syncMsg && <span className="text-xs text-zinc-500">{syncMsg}</span>}
              </div>

              <button
                type="button"
                disabled={syncing || accounts.length === 0}
                onClick={handleSyncZones}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium disabled:opacity-40 cursor-pointer"
              >
                <RefreshCw className={`w-3.5 h-3.5 ${syncing ? 'animate-spin' : ''}`} />
                同步全部域名
              </button>
            </div>

            {!zones.length && (loading || loadError) ? null : !zones.length && !accounts.length ? (
              <div className="rounded-xl border border-dashed border-zinc-300 dark:border-zinc-800 p-10 text-center space-y-2">
                <Cloud className="w-8 h-8 mx-auto text-zinc-400" />
                <div className="text-sm font-medium">还没有接入云解析账号</div>
                <div className="text-xs text-zinc-500">
                  先到「云账号」添加阿里云或腾讯云的子账号 AK/SK，即可自动同步全部域名
                </div>
                <button
                  type="button"
                  onClick={() => setSubTab('accounts')}
                  className="mt-2 px-3 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium cursor-pointer"
                >
                  去添加云账号
                </button>
              </div>
            ) : filteredZones.length === 0 ? (
              <div className="rounded-xl border border-dashed border-zinc-300 dark:border-zinc-800 p-8 text-center text-xs text-zinc-500">
                {search || accountFilter !== 'all' ? '没有匹配的域名，请调整筛选条件' : '暂无域名，点击「同步全部域名」从云端获取'}
              </div>
            ) : (
              <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-3">
                {filteredZones.map((z) => {
                  const caddyCount = caddyCountByZone.get(z.id) || 0
                  return (
                    <div
                      key={z.id}
                      onClick={() => onChangeZone(z.id)}
                      className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900/50 hover:border-indigo-400 dark:hover:border-indigo-500/60 p-4 cursor-pointer transition-colors space-y-2.5"
                    >
                      <div className="flex items-start justify-between gap-2">
                        <div className="min-w-0">
                          <button className="block max-w-full truncate font-mono font-semibold text-sm text-indigo-600 dark:text-indigo-400">
                            {z.name}
                          </button>
                          <div className="text-[11px] text-zinc-500 mt-0.5 truncate">
                            {z.accountName}
                          </div>
                        </div>
                        <span
                          className={`px-1.5 py-0.5 rounded text-[10px] font-medium shrink-0 ${
                            z.provider === 'aliyun'
                              ? 'bg-orange-50 dark:bg-orange-500/15 text-orange-700 dark:text-orange-300'
                              : 'bg-sky-50 dark:bg-sky-500/15 text-sky-700 dark:text-sky-300'
                          }`}
                        >
                          {providerLabel(z.provider)}
                        </span>
                      </div>

                      <div className="flex flex-wrap items-center justify-between gap-2 pt-2 border-t border-zinc-100 dark:border-zinc-800/80 text-[11px] text-zinc-500">
                        <div className="flex items-center gap-2">
                          <span>{z.recordCount} 条记录</span>
                          {caddyCount > 0 && (
                            <span className="px-1.5 py-0.2 rounded bg-emerald-50 dark:bg-emerald-500/15 text-emerald-700 dark:text-emerald-300">
                              Caddy {caddyCount}
                            </span>
                          )}
                        </div>
                        {z.gradeTitle && <span className="truncate max-w-[110px]">{z.gradeTitle}</span>}
                      </div>
                    </div>
                  )
                })}
              </div>
            )}
          </div>
        ))}

      {subTab === 'hosts' && (
        <DnsHostsTab
          refreshTick={refreshTick}
          search={search}
          onOpenZone={(zoneId) => {
            setSubTab('zones')
            onChangeZone(zoneId)
          }}
          onSelectNode={onSelectNode}
        />
      )}

      {subTab === 'accounts' && (!loadError.includes('云账号') || !!accounts.length) && (
        <DnsAccountsTab
          accounts={accounts}
          globalReadonly={globalReadonly}
          onChanged={loadAll}
        />
      )}

      {subTab === 'audit' && <DnsAuditTab refreshTick={refreshTick} />}
    </div>
  )
}
