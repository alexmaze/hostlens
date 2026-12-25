import { useEffect, useMemo, useState } from 'react'
import { Cloud, Code2, ExternalLink, Globe, Lock, Server, ShieldOff } from 'lucide-react'
import { domainURL } from '../api'
import { dnsApi, providerLabel } from '../dns/api'
import type { DnsDomainResolution } from '../dns/types'
import type { DomainRoute, ProjectSummary } from '../types'

interface DomainsPageProps {
  offlineIds: Set<string>
  domains: DomainRoute[]
  projects: ProjectSummary[]
  search: string
  showNodeBadge?: boolean
  onSelectProject: (p: ProjectSummary) => void
  onSelectNode?: (nodeId: string) => void
  onOpenDnsZone?: (zoneId: string) => void
}

export function DomainsPage({
  offlineIds,
  domains,
  projects,
  search,
  showNodeBadge = false,
  onSelectProject,
  onSelectNode,
  onOpenDnsZone,
}: DomainsPageProps) {
  const [expanded, setExpanded] = useState<string | null>(null)
  const [dnsMap, setDnsMap] = useState<Record<string, DnsDomainResolution>>({})

  useEffect(() => {
    const allNames = Array.from(new Set(domains.flatMap((d) => d.domains)))
    if (allNames.length === 0) {
      setDnsMap({})
      return
    }
    let current = true
    dnsApi
      .getDomainResolutions(allNames)
      .then(res => { if (current) setDnsMap(res || {}) })
      .catch(() => { if (current) setDnsMap({}) })
    return () => { current = false }
  }, [domains])

  const projectById = useMemo(() => {
    const m = new Map<string, ProjectSummary>()
    for (const p of projects) m.set(`${p.node_id || 'local'}::${p.id}`, p)
    return m
  }, [projects])

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase()
    if (!q) return domains
    return domains.filter((d) =>
      [
        ...d.domains,
        d.node_name || '',
        d.node_id || '',
        d.project_name || '',
        d.target_summary || '',
        ...d.upstreams.map((u) => u.target),
      ]
        .join(' ')
        .toLowerCase()
        .includes(q)
    )
  }, [domains, search])

  const dnsBadge = (dom: string) => {
    const dnsInfo = dnsMap[dom.trim().toLowerCase().replace(/\.$/, '')]
    if (!dnsInfo || !onOpenDnsZone) return null
    return (
      <button
        type="button"
        onClick={() => onOpenDnsZone(dnsInfo.zoneId)}
        title={`${providerLabel(dnsInfo.provider)} 云解析：${dnsInfo.records.join(' / ')}`}
        className={`inline-flex items-center gap-1 px-1.5 py-0.5 rounded text-[10px] font-medium cursor-pointer ${
          dnsInfo.hasDrift
            ? 'bg-amber-50 dark:bg-amber-500/15 text-amber-700 dark:text-amber-300'
            : 'bg-sky-50 dark:bg-sky-500/15 text-sky-700 dark:text-sky-300 hover:bg-sky-100 dark:hover:bg-sky-500/25'
        }`}
      >
        <Cloud className="w-2.5 h-2.5" />
        <span>{dnsInfo.records[0] || '查看 DNS'}{dnsInfo.hasDrift && ' · 漂移'}</span>
      </button>
    )
  }

  return (
    <div className="@container space-y-4">
      <div>
        <h1 className="text-lg font-semibold tracking-tight">域名与反代路由</h1>
        <p className="text-xs text-zinc-500 dark:text-zinc-400 mt-0.5">
          自动解析 Caddyfile，展示所有对外域名、鉴权状态、上游目标及关联项目
        </p>
      </div>

      {/* Mobile Card List */}
      <div className="@min-[52rem]:hidden space-y-2.5">
        {filtered.length === 0 ? (
          <div className="rounded-xl border border-dashed border-zinc-300 dark:border-zinc-800 p-8 text-center text-xs text-zinc-500">
            {search ? '没有匹配的域名记录' : '暂无反代记录'}
          </div>
        ) : (
          filtered.map((d) => {
            const rowKey = `${d.node_id || 'local'}::${d.primary}::${d.line_start}`
            const isOpen = expanded === rowKey
            const proj = d.project_id
              ? projectById.get(`${d.node_id || 'local'}::${d.project_id}`)
              : undefined
            return (
              <div
                key={rowKey}
                className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900/50 p-3.5 space-y-2.5 text-xs"
              >
                <div className="flex items-start justify-between gap-2">
                  <div className="min-w-0 space-y-1">
                    {d.domains.map((dom) => (
                      <div key={dom} className="flex flex-wrap items-center gap-1.5">
                        <a
                          href={domainURL(dom)}
                          target="_blank"
                          rel="noreferrer"
                          className="flex items-center gap-1.5 font-medium text-indigo-600 dark:text-indigo-400 hover:underline break-all"
                        >
                          <Globe className="w-3.5 h-3.5 shrink-0" />
                          <span>{dom}</span>
                          <ExternalLink className="w-3 h-3 shrink-0 opacity-60" />
                        </a>
                        {dnsBadge(dom)}
                      </div>
                    ))}
                  </div>
                  <DomainStatusBadge status={offlineIds.has(d.node_id || 'local') ? 'cached' : d.status} />
                </div>

                <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
                  {showNodeBadge && (
                    <button
                      type="button"
                      onClick={() => d.node_id && onSelectNode?.(d.node_id)}
                      className="inline-flex items-center gap-1 px-2 py-0.5 rounded bg-indigo-50 dark:bg-indigo-500/15 text-indigo-700 dark:text-indigo-300 font-medium cursor-pointer"
                    >
                      <Server className="w-3 h-3 shrink-0" />
                      <span>{d.node_name || d.node_id || 'local'}</span>
                    </button>
                  )}
                  {d.has_basic_auth ? (
                    <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded bg-emerald-50 dark:bg-emerald-500/10 text-emerald-700 dark:text-emerald-400">
                      <Lock className="w-3 h-3 shrink-0" />
                      <span>Basic Auth</span>
                    </span>
                  ) : (
                    <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded bg-zinc-100 dark:bg-zinc-800 text-zinc-500 dark:text-zinc-400">
                      <ShieldOff className="w-3 h-3 shrink-0" />
                      <span>无鉴权</span>
                    </span>
                  )}
                  {proj && (
                    <button
                      onClick={() => onSelectProject(proj)}
                      className="px-2 py-0.5 rounded bg-zinc-100 dark:bg-zinc-800 hover:bg-indigo-100 dark:hover:bg-indigo-500/20 text-zinc-800 dark:text-zinc-200 font-medium cursor-pointer max-w-[180px] truncate"
                    >
                      项目: {proj.name}
                    </button>
                  )}
                </div>

                <div className="pt-2 border-t border-zinc-100 dark:border-zinc-800/70 flex items-end justify-between gap-2">
                  <div className="min-w-0 font-mono text-[11px] text-zinc-600 dark:text-zinc-400 space-y-0.5">
                    {d.upstreams.length > 0 ? (
                      d.upstreams.map((u, idx) => {
                        const matcherLabel = u.matcher ? formatMatcher(u.matcher) : ''
                        return (
                          <div key={idx} className="flex flex-wrap items-center gap-1 break-all">
                            <span>→ {u.target}</span>
                            {matcherLabel && (
                              <span className="text-[10px] px-1.5 py-0.5 rounded bg-zinc-100 dark:bg-zinc-800 text-zinc-500 dark:text-zinc-400">
                                {matcherLabel}
                              </span>
                            )}
                          </div>
                        )
                      })
                    ) : (
                      <span className="text-zinc-400 break-all">{d.target_summary || '-'}</span>
                    )}
                  </div>
                  <button
                    onClick={() => setExpanded(isOpen ? null : rowKey)}
                    className="inline-flex items-center gap-1 px-2 py-1 rounded-md border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800 text-zinc-600 dark:text-zinc-300 cursor-pointer shrink-0 text-[11px]"
                  >
                    <Code2 className="w-3 h-3 shrink-0" />
                    <span>{isOpen ? '收起' : `L${d.line_start}-${d.line_end}`}</span>
                  </button>
                </div>

                {isOpen && (
                  <div className="pt-2 border-t border-zinc-100 dark:border-zinc-800/70">
                    <div className="text-[10px] font-mono text-zinc-500 mb-1.5 break-all">
                      {d.source_file}:{d.line_start}-{d.line_end}
                    </div>
                    <pre className="p-2.5 rounded-lg bg-zinc-900 text-zinc-100 text-[11px] font-mono overflow-x-auto leading-relaxed">
                      {d.raw_block}
                    </pre>
                  </div>
                )}
              </div>
            )
          })
        )}
      </div>

      {/* Desktop Table */}
      <div className="hidden @min-[52rem]:block rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900/50 overflow-hidden">
        <div className="overflow-x-auto">
          <table className="w-full text-left text-xs">
            <thead className="bg-zinc-50 dark:bg-zinc-900 border-b border-zinc-200 dark:border-zinc-800 text-zinc-500 dark:text-zinc-400">
              <tr>
                {showNodeBadge && <th className="py-2.5 px-3.5 font-medium whitespace-nowrap">服务器</th>}
                <th className="py-2.5 px-3.5 font-medium whitespace-nowrap">对外域名</th>
                <th className="py-2.5 px-3.5 font-medium whitespace-nowrap">状态</th>
                <th className="py-2.5 px-3.5 font-medium whitespace-nowrap">鉴权</th>
                <th className="py-2.5 px-3.5 font-medium whitespace-nowrap">反代上游</th>
                <th className="py-2.5 px-3.5 font-medium whitespace-nowrap">关联项目</th>
                <th className="py-2.5 px-3.5 font-medium whitespace-nowrap text-right">Caddy 配置</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/70">
              {!filtered.length && <tr><td colSpan={7} className="p-8 text-center text-zinc-500">{search ? '没有匹配的域名记录' : '暂无反代记录'}</td></tr>}
              {filtered.map((d) => {
                const rowKey = `${d.node_id || 'local'}::${d.primary}::${d.line_start}`
                const isOpen = expanded === rowKey
                const proj = d.project_id
                  ? projectById.get(`${d.node_id || 'local'}::${d.project_id}`)
                  : undefined
                return (
                  <FragmentRow key={rowKey}>
                    <tr className="hover:bg-zinc-50/70 dark:hover:bg-zinc-800/30 transition-colors">
                      {showNodeBadge && (
                        <td className="py-3 px-3.5 whitespace-nowrap">
                          <button
                            type="button"
                            onClick={() => d.node_id && onSelectNode?.(d.node_id)}
                            className="inline-flex items-center gap-1 text-[11px] px-2 py-0.5 rounded bg-indigo-50 dark:bg-indigo-500/15 text-indigo-700 dark:text-indigo-300 hover:bg-indigo-100 dark:hover:bg-indigo-500/25 font-medium cursor-pointer whitespace-nowrap"
                          >
                            <Server className="w-3 h-3 shrink-0" />
                            <span>{d.node_name || d.node_id || 'local'}</span>
                          </button>
                        </td>
                      )}
                      <td className="py-3 px-3.5 whitespace-nowrap">
                        <div className="flex flex-col items-start gap-1">
                          {d.domains.map((dom) => {
                            return (
                              <div key={dom} className="flex items-center gap-1.5 flex-wrap">
                                <a
                                  href={domainURL(dom)}
                                  target="_blank"
                                  rel="noreferrer"
                                  className="inline-flex items-center gap-1.5 font-medium text-indigo-600 dark:text-indigo-400 hover:underline whitespace-nowrap"
                                >
                                  <Globe className="w-3.5 h-3.5 shrink-0" />
                                  <span>{dom}</span>
                                  <ExternalLink className="w-3 h-3 shrink-0 opacity-60" />
                                </a>
                                {dnsBadge(dom)}
                              </div>
                            )
                          })}
                        </div>
                      </td>
                      <td className="py-3 px-3.5 whitespace-nowrap">
                        <DomainStatusBadge status={offlineIds.has(d.node_id || 'local') ? 'cached' : d.status} />
                      </td>
                      <td className="py-3 px-3.5 whitespace-nowrap">
                        {d.has_basic_auth ? (
                          <span className="inline-flex items-center gap-1 text-emerald-700 dark:text-emerald-400 whitespace-nowrap">
                            <Lock className="w-3 h-3 shrink-0" />
                            <span>Basic Auth</span>
                          </span>
                        ) : (
                          <span className="inline-flex items-center gap-1 text-zinc-400 whitespace-nowrap">
                            <ShieldOff className="w-3 h-3 shrink-0" />
                            <span>无</span>
                          </span>
                        )}
                      </td>
                      <td className="py-3 px-3.5 font-mono text-zinc-700 dark:text-zinc-300 max-w-[320px] xl:max-w-[420px]">
                        {d.upstreams.length > 0 ? (
                          <div className="space-y-1">
                            {d.upstreams.map((u, idx) => {
                              const matcherLabel = u.matcher ? formatMatcher(u.matcher) : ''
                              return (
                                <div key={idx} className="flex items-center gap-1.5 min-w-0">
                                  <span className="whitespace-nowrap shrink-0">{u.target}</span>
                                  {matcherLabel && (
                                    <span
                                      title={u.matcher}
                                      className="text-[10px] px-1.5 py-0.5 rounded bg-zinc-100 dark:bg-zinc-800 text-zinc-500 dark:text-zinc-400 truncate max-w-[180px] xl:max-w-[240px]"
                                    >
                                      {matcherLabel}
                                    </span>
                                  )}
                                </div>
                              )
                            })}
                          </div>
                        ) : (
                          <span
                            title={d.target_summary || undefined}
                            className="text-zinc-400 block truncate max-w-[260px]"
                          >
                            {d.target_summary || '-'}
                          </span>
                        )}
                      </td>
                      <td className="py-3 px-3.5 whitespace-nowrap">
                        {proj ? (
                          <button
                            onClick={() => onSelectProject(proj)}
                            title={proj.name}
                            className="px-2 py-0.5 rounded-md bg-zinc-100 dark:bg-zinc-800 hover:bg-indigo-100 dark:hover:bg-indigo-500/20 text-zinc-800 dark:text-zinc-200 font-medium transition-colors cursor-pointer max-w-[150px] truncate inline-block align-middle"
                          >
                            {proj.name}
                          </button>
                        ) : (
                          <span className="text-zinc-400">-</span>
                        )}
                      </td>
                      <td className="py-3 px-3.5 text-right whitespace-nowrap">
                        <button
                          onClick={() => setExpanded(isOpen ? null : rowKey)}
                          className="inline-flex items-center gap-1 px-2 py-1 rounded-md border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800 text-zinc-600 dark:text-zinc-300 cursor-pointer whitespace-nowrap"
                        >
                          <Code2 className="w-3 h-3 shrink-0" />
                          <span>{isOpen ? '收起' : `L${d.line_start}-${d.line_end}`}</span>
                        </button>
                      </td>
                    </tr>
                    {isOpen && (
                      <tr className="bg-zinc-50 dark:bg-zinc-950/70">
                        <td colSpan={showNodeBadge ? 7 : 6} className="p-4">
                          <div className="text-[11px] font-mono text-zinc-500 mb-1.5">
                            {d.source_file}:{d.line_start}-{d.line_end}
                          </div>
                          <pre className="p-3 rounded-lg bg-zinc-900 text-zinc-100 text-xs font-mono overflow-x-auto leading-relaxed">
                            {d.raw_block}
                          </pre>
                        </td>
                      </tr>
                    )}
                  </FragmentRow>
                )
              })}
            </tbody>
          </table>
        </div>
      </div>
    </div>
  )
}

function FragmentRow({ children }: { children: React.ReactNode }) {
  return <>{children}</>
}

function formatMatcher(matcher: string): string {
  const m = matcher.trim()
  const dup = m.match(/^(@\S+)\s+\(\1\)$/)
  return dup ? dup[1] : m
}

function DomainStatusBadge({ status }: { status: DomainRoute['status'] | 'cached' }) {
  const map = {
    cached: 'bg-zinc-100 text-zinc-600 dark:bg-zinc-800 dark:text-zinc-400 border-zinc-200 dark:border-zinc-700',
    up: 'bg-emerald-50 text-emerald-700 dark:bg-emerald-500/10 dark:text-emerald-400 border-emerald-200/70 dark:border-emerald-500/25',
    down: 'bg-rose-50 text-rose-700 dark:bg-rose-500/10 dark:text-rose-400 border-rose-200/70 dark:border-rose-500/25',
    static: 'bg-zinc-100 text-zinc-600 dark:bg-zinc-800 dark:text-zinc-400 border-zinc-200 dark:border-zinc-700',
    unknown: 'bg-amber-50 text-amber-700 dark:bg-amber-500/10 dark:text-amber-400 border-amber-200/70 dark:border-amber-500/25',
  }
  const labels = { cached: '离线缓存', up: '在线', down: '离线', static: '静态', unknown: '未知' }
  return (
    <span className={`inline-flex items-center px-2 py-0.5 rounded-full text-[11px] border whitespace-nowrap shrink-0 ${map[status]}`}>
      {labels[status]}
    </span>
  )
}
