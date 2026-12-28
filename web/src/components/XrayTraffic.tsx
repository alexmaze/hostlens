import { date, muted } from './subhubShared'
import { bytes } from './SourceDetails'
type Volume = { in: number; out: number }
export type Traffic = {
  at: number
  days: Record<string, Volume>
  today: string
  month: number
  previous: number
  rate: Volume
  connections?: number
}
const total = (v?: Volume) => (v ? v.in + v.out : 0)
export function XrayTraffic({ data, limit }: { data?: Traffic; limit?: number }) {
  if (!data)
    return <p className={muted}>等待首次采样（约 1 分钟）。持续无数据请确认系统支持 IPAccounting。</p>
  const days = Object.entries(data.days)
    .sort(([a], [b]) => a.localeCompare(b))
    .slice(-30)
  const max = Math.max(1, ...days.map(([, v]) => total(v)))
  const yesterday = new Date(data.today)
  yesterday.setUTCDate(yesterday.getUTCDate() - 1)
  const prev = data.days[yesterday.toISOString().slice(0, 10)]
  const stale = Date.now() / 1000 - data.at > 150
  return (
    <div className="space-y-2 rounded-lg border border-zinc-500/15 p-3 text-xs">
      <div className="flex flex-wrap justify-between gap-2">
        <strong>服务流量 · {data.today}</strong>
        <span className={stale ? 'text-amber-600' : muted}>
          {stale ? '采样已中断 · ' : ''}
          {date(data.at)}
        </span>
      </div>
      <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
        {Object.entries({
          今日: bytes(total(data.days[data.today])),
          昨日: prev ? bytes(total(prev)) : '—',
          本周期: bytes(data.month),
          上周期: bytes(data.previous),
        }).map(([k, v]) => (
          <div key={k}>
            <span className={muted}>{k}</span>
            <div className="font-medium tabular-nums">{v}</div>
          </div>
        ))}
      </div>
      {!stale && (
        <p className={muted}>
          最近采样均速　入站 {bytes(data.rate.in)}/s　出站 {bytes(data.rate.out)}/s{' '}
          {data.connections != null ? ' · 已建立 TCP 连接 ' + data.connections : ''}
        </p>
      )}
      {!!limit && data.month >= limit * 1024 ** 3 && (
        <p className="text-amber-600">本周期流量已达到 {limit} GiB 预警值</p>
      )}
      <details>
        <summary className="cursor-pointer text-indigo-500">每日趋势 · 最近 {days.length} 个采样日</summary>
        <p className={muted + ' my-2'}>
          按服务器本地时间统计 xray.service
          收发总量，含转发两端。跨日增量计入采样日，服务重启可能遗漏部分流量。
        </p>
        <div className="max-h-60 space-y-2 overflow-auto">
          {days.reverse().map(([k, v]) => (
            <div key={k} className="flex items-center gap-3 tabular-nums">
              <span>{k}</span>
              <div className="h-2 flex-1 rounded-full bg-zinc-500/10">
                <div
                  className="h-full rounded-full bg-indigo-500"
                  style={{ width: (100 * total(v)) / max + '%' }}
                />
              </div>
              <span>{bytes(total(v))}</span>
            </div>
          ))}
        </div>
      </details>
    </div>
  )
}
