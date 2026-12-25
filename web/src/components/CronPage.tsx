import { useEffect, useMemo, useState } from 'react'
import { api } from '../api'
import type { CronData, NodeView } from '../types'

interface CronPageProps {
  nodeId: string
  nodes: NodeView[]
  search: string
  refreshTick: number
}

export function CronPage({ nodeId, nodes, search, refreshTick }: CronPageProps) {
  const effectiveNode = useMemo(
    () => nodes.find((n) => n.id === nodeId) || null,
    [nodes, nodeId]
  )

  const [data, setData] = useState<CronData | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')

  useEffect(() => {
    let current = true
    if (!effectiveNode?.online) {
      setData(null)
      setLoading(false)
      return
    }
    setLoading(true)
    setError('')
    api
      .getNodeCron(nodeId)
      .then((res) => {
        if (!current) return
        setData(res)
        setError('')
      })
      .catch((err) => {
        if (!current) return
        setData(null)
        setError(String(err))
      })
      .finally(() => { if (current) setLoading(false) })
    return () => { current = false }
  }, [nodeId, effectiveNode?.online, refreshTick])

  const q = search.trim().toLowerCase()

  const jobs = useMemo(() => {
    const list = data?.jobs || []
    if (!q) return list
    return list.filter((j) =>
      `${j.source} ${j.schedule} ${j.command} ${j.user || ''}`.toLowerCase().includes(q)
    )
  }, [data, q])

  const timers = useMemo(() => {
    const list = data?.timers || []
    if (!q) return list
    return list.filter((t) => `${t.unit} ${t.activates} ${t.next}`.toLowerCase().includes(q))
  }, [data, q])

  if (!effectiveNode?.online) return <p className="notice">「{effectiveNode?.name}」已离线，请在节点资源中切换服务器。</p>
  if (error) return <p className="notice" role="alert">{error}，请点击顶部刷新重试。</p>
  if (loading && !data) return <p className="p-8 text-center text-xs">正在加载…</p>

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <div className="flex items-center gap-2">
            <h1 className="text-lg font-semibold tracking-tight">定时任务</h1>
            {effectiveNode && (
              <span className="text-xs px-2 py-0.5 rounded-md bg-indigo-50 dark:bg-indigo-500/15 text-indigo-700 dark:text-indigo-300 font-medium">
                {effectiveNode.name}
              </span>
            )}
          </div>
          <p className="text-xs text-zinc-500 dark:text-zinc-400 mt-0.5">
            汇总所有用户与系统 crontab 以及 systemd timers
          </p>
        </div>

      </div>

      {/* Crontab */}
      <section className="space-y-2.5">
        <h2 className="text-xs font-semibold uppercase tracking-wider text-zinc-500">
          Crontab ({jobs.length})
        </h2>
        {jobs.length === 0 ? (
          <div className="rounded-xl border border-dashed border-zinc-300 dark:border-zinc-800 p-6 text-center text-xs text-zinc-500">
            没有匹配的 crontab 任务
          </div>
        ) : (
          <>
            {/* Mobile Crontab Cards */}
            <div className="md:hidden space-y-2.5">
              {jobs.map((j, i) => (
                <div
                  key={i}
                  className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900/50 p-3.5 space-y-2 text-xs"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span className="font-mono font-semibold text-indigo-600 dark:text-indigo-400">
                      {j.schedule}
                    </span>
                    <div className="flex items-center gap-1.5 font-mono text-[11px] text-zinc-500">
                      <span className="px-1.5 py-0.5 rounded bg-zinc-100 dark:bg-zinc-800">
                        {j.user || 'current'}
                      </span>
                      <span className="truncate max-w-[160px]">{j.source}</span>
                    </div>
                  </div>
                  <div className="font-mono text-[11px] text-zinc-800 dark:text-zinc-200 break-all bg-zinc-50 dark:bg-zinc-950/60 rounded-lg p-2">
                    {j.command}
                  </div>
                </div>
              ))}
            </div>

            {/* Desktop Crontab Table */}
            <div className="hidden md:block rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900/50 overflow-hidden">
              <div className="overflow-x-auto">
                <table className="w-full text-left text-xs">
                  <thead className="bg-zinc-50 dark:bg-zinc-900 border-b border-zinc-200 dark:border-zinc-800 text-zinc-500 dark:text-zinc-400">
                    <tr>
                      <th className="py-2.5 px-4 font-medium whitespace-nowrap">调度表达式</th>
                      <th className="py-2.5 px-4 font-medium whitespace-nowrap">来源</th>
                      <th className="py-2.5 px-4 font-medium whitespace-nowrap">用户</th>
                      <th className="py-2.5 px-4 font-medium whitespace-nowrap">执行命令</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/70">
                    {jobs.map((j, i) => (
                      <tr key={i} className="hover:bg-zinc-50/70 dark:hover:bg-zinc-800/30">
                        <td className="py-2.5 px-4 font-mono font-medium text-indigo-600 dark:text-indigo-400 whitespace-nowrap">
                          {j.schedule}
                        </td>
                        <td className="py-2.5 px-4 font-mono text-zinc-500 whitespace-nowrap">
                          {j.source}
                        </td>
                        <td className="py-2.5 px-4 font-mono text-zinc-500 whitespace-nowrap">{j.user || 'current'}</td>
                        <td className="py-2.5 px-4 font-mono text-zinc-800 dark:text-zinc-200 break-all">
                          {j.command}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </div>
          </>
        )}
      </section>

      {/* Systemd Timers */}
      <section className="space-y-2.5">
        <h2 className="text-xs font-semibold uppercase tracking-wider text-zinc-500">
          Systemd Timers ({timers.length})
        </h2>

        {/* Mobile Timers Cards */}
        <div className="md:hidden space-y-2.5">
          {timers.length === 0 ? (
            <div className="rounded-xl border border-dashed border-zinc-300 dark:border-zinc-800 p-6 text-center text-xs text-zinc-500">
              没有匹配的 systemd timer
            </div>
          ) : (
            timers.map((t) => (
              <div
                key={t.unit}
                className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900/50 p-3.5 space-y-1.5 text-xs font-mono"
              >
                <div className="font-medium text-zinc-900 dark:text-zinc-100 break-all">{t.unit}</div>
                <div className="text-[11px] text-zinc-600 dark:text-zinc-300 break-all">
                  触发: {t.activates}
                </div>
                <div className="pt-1.5 border-t border-zinc-100 dark:border-zinc-800/70 text-[11px] text-zinc-500 space-y-0.5">
                  <div>下次: {t.next || '-'}</div>
                  <div>上次: {t.last || '-'}</div>
                </div>
              </div>
            ))
          )}
        </div>

        {/* Desktop Timers Table */}
        <div className="hidden md:block rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900/50 overflow-hidden">
          <div className="overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead className="bg-zinc-50 dark:bg-zinc-900 border-b border-zinc-200 dark:border-zinc-800 text-zinc-500 dark:text-zinc-400">
                <tr>
                  <th className="py-2.5 px-4 font-medium whitespace-nowrap">Timer 单元</th>
                  <th className="py-2.5 px-4 font-medium whitespace-nowrap">触发服务</th>
                  <th className="py-2.5 px-4 font-medium whitespace-nowrap">下次触发</th>
                  <th className="py-2.5 px-4 font-medium whitespace-nowrap">上次触发</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/70">
                {!timers.length && <tr><td colSpan={4} className="p-8 text-center text-zinc-500">没有匹配的systemd timer</td></tr>}
                {timers.map((t) => (
                  <tr key={t.unit} className="hover:bg-zinc-50/70 dark:hover:bg-zinc-800/30">
                    <td className="py-2.5 px-4 font-mono font-medium text-zinc-900 dark:text-zinc-100 whitespace-nowrap">
                      {t.unit}
                    </td>
                    <td className="py-2.5 px-4 font-mono text-zinc-600 dark:text-zinc-300 whitespace-nowrap">
                      {t.activates}
                    </td>
                    <td className="py-2.5 px-4 font-mono text-zinc-500 whitespace-nowrap">{t.next || '-'}</td>
                    <td className="py-2.5 px-4 font-mono text-zinc-500 whitespace-nowrap">{t.last || '-'}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      </section>
    </div>
  )
}
