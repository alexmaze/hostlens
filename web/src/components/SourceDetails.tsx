import { useState } from 'react'
import { date, input, muted } from './subhubShared'
import type { Source } from './SubHubPage'
export function bytes(v: number) {
  const i = Math.min(4, Math.floor(Math.log2(Math.max(1, v)) / 10))
  return Number((v / 1024 ** i).toFixed(2)) + ' ' + ['B', 'KiB', 'MiB', 'GiB', 'TiB'][i]
}
export const expiry = (s: Source) =>
  s.quota?.expire ? Math.ceil((s.quota.expire * 1000 - Date.now()) / 86400000) : Infinity
export function SourceUsage({ source: s }: { source: Source }) {
  const { total = 0, used, expire } = s.quota || {}
  const percent = total && used != null ? (used / total) * 100 : 0,
    days = expiry(s)
  if (!expire && used == null && !total) return null
  return (
    <div className="mt-3 space-y-2 rounded-lg bg-zinc-500/5 p-3 text-xs">
      <div className="flex flex-wrap justify-between gap-2">
        <span>
          {used != null ? '已用 ' + bytes(used) : ''}
          {total ? ' / ' + bytes(total) : ''}
          {total > 0 && used != null && (
            <span className={percent >= 90 ? 'text-amber-600' : ''}>
              　剩余 {bytes(Math.max(0, total - used))} · {percent.toFixed(1)}% 已用
            </span>
          )}
        </span>
        {!!expire && (
          <span className={days <= 7 ? 'text-amber-600' : ''}>
            {date(expire)} 到期 · {days <= 0 ? '已过期' : '剩余 ' + days + ' 天'}
          </span>
        )}
      </div>
      {total > 0 && used != null && (
        <div className="h-1.5 overflow-hidden rounded-full bg-zinc-500/10">
          <div
            className={'h-full rounded-full ' + (percent >= 90 ? 'bg-amber-500' : 'bg-indigo-500')}
            style={{ width: Math.min(100, percent) + '%' }}
          />
        </div>
      )}
    </div>
  )
}
export function SourceDetails({ source: s }: { source: Source }) {
  const [q, search] = useState(''),
    [protocol, setProtocol] = useState('')
  const nodes = s.nodes.filter(
    (n) => (!protocol || protocol === n.type) && n.name.toLowerCase().includes(q.trim().toLowerCase()),
  )
  return (
    <div className="mt-3 flex flex-wrap gap-x-6 gap-y-2 border-t border-zinc-500/15 pt-3 text-xs">
      <details className="min-w-0 open:w-full">
        <summary className="cursor-pointer">
          节点池收录 {s.nodes.length} 个节点{' '}
          {s.skipped > 0 && <span className="text-amber-600">· 跳过 {s.skipped} 条无效或不支持的记录</span>}
        </summary>
        <div className="flex gap-2">
          <input
            className={input}
            value={q}
            onChange={(e) => search(e.target.value)}
            placeholder="搜索节点名称"
          />
          <select
            className={input + ' max-w-36'}
            aria-label="协议"
            value={protocol}
            onChange={(e) => setProtocol(e.target.value)}
          >
            <option value="">全部协议</option>
            {Array.from(new Set(s.nodes.map((n) => n.type))).map((t) => (
              <option key={t}>{t}</option>
            ))}
          </select>
        </div>
        <div className="mt-3 grid max-h-64 gap-2 overflow-auto sm:grid-cols-2 lg:grid-cols-3">
          {!nodes.length && <span className={muted}>没有匹配节点</span>}
          {nodes.map((n, i) => (
            <div key={i} className="flex justify-between gap-2 rounded-lg bg-zinc-500/5 p-2">
              <span className="truncate" title={n.name}>
                {n.name}
              </span>
              <span className="text-zinc-500 uppercase">{n.type}</span>
            </div>
          ))}
        </div>
      </details>
      {!!s.history?.length && (
        <details className="min-w-0 open:w-full">
          <summary className="cursor-pointer">更新记录 · {s.history.length}</summary>
          {s.history.map((u, i) => (
            <div className="mt-2 break-all rounded-lg bg-zinc-500/5 p-2" key={i}>
              {date(u.at)} · {u.duration} ms ·{' '}
              {u.error || '新增 ' + (u.added?.length || 0) + ' / 移除 ' + (u.removed?.length || 0)}
              {u.added && <p className="mt-1 text-emerald-600">+ {u.added.join('、')}</p>}
              {u.removed && <p className="mt-1 text-rose-500">− {u.removed.join('、')}</p>}
            </div>
          ))}
        </details>
      )}
    </div>
  )
}
