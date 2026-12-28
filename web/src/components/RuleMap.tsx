import { useMemo, useState } from 'react'
import { ArrowRight, Ban, ChevronDown, CornerDownRight, Globe2, Network, Route, Search } from 'lucide-react'
import { parse } from 'yaml'

export const categories: Record<string, string> = {
  openai: 'OpenAI',
  anthropic: 'Claude',
  'google-gemini': 'Gemini',
  github: 'GitHub',
  youtube: 'YouTube',
  google: 'Google',
  telegram: 'Telegram',
  netflix: 'Netflix',
  microsoft: 'Microsoft',
  apple: 'Apple',
  'category-ads-all': '广告拦截',
  cn: '国内域名',
}
export const strategies: Record<string, string> = {
  select: '手动选择',
  'url-test': '自动测速',
  fallback: '故障转移',
  'load-balance': '负载均衡',
}
const conditions: Record<string, string> = {
  DOMAIN: '完整域名',
  'DOMAIN-SUFFIX': '域名后缀',
  'DOMAIN-KEYWORD': '域名关键词',
  'DOMAIN-REGEX': '域名正则',
  'IP-CIDR': 'IP 网段',
  'IP-CIDR6': 'IPv6 网段',
  'SRC-IP-CIDR': '来源网段',
  'DST-PORT': '目标端口',
  'SRC-PORT': '来源端口',
  'PROCESS-NAME': '进程名',
  'PROCESS-PATH': '进程路径',
  NETWORK: '网络协议',
  'RULE-SET': '规则集',
  GEOIP: 'IP 地区',
  GEOSITE: '域名分类',
  MATCH: '其余流量',
}
const kinds = {
  direct: { title: '直连', icon: Globe2, color: 'bg-emerald-500/10 text-emerald-700 dark:text-emerald-400' },
  group: { title: '策略组', icon: Network, color: 'bg-indigo-500/10 text-indigo-700 dark:text-indigo-300' },
  block: { title: '拦截', icon: Ban, color: 'bg-rose-500/10 text-rose-700 dark:text-rose-400' },
  other: { title: '其他', icon: Route, color: 'bg-zinc-500/10 text-zinc-600 dark:text-zinc-300' },
}
const muted = 'text-xs text-zinc-500 dark:text-zinc-400'
type Kind = keyof typeof kinds
type Group = {
  name: string
  type: string
  proxies?: string[]
  'x-nodes'?: string
  'x-include'?: string
  'x-exclude'?: string
}
type Profile = { rules: string[]; 'proxy-groups'?: Group[]; mode?: string }
type Entry = { n: number; target: string; kind: Kind; title: string; raw: string; fallback: boolean }
type Block = { first: Entry; entries: Entry[] }
const label = (labels: Record<string, string>, key: string) =>
  Object.hasOwn(labels, key) ? labels[key] : key

const localMatches = new Set([
  'DOMAIN-SUFFIX,local',
  'DOMAIN,localhost',
  'IP-CIDR,10.0.0.0/8',
  'IP-CIDR,172.16.0.0/12',
  'IP-CIDR,192.168.0.0/16',
  'IP-CIDR,127.0.0.0/8',
  'IP-CIDR,169.254.0.0/16',
  'IP-CIDR6,::1/128',
  'IP-CIDR6,fc00::/7',
  'IP-CIDR6,fe80::/10',
])
const isLocal = (entry: Entry) => localMatches.has(entry.raw.split(',', 2).join(','))

function readRule(raw: string, i: number, groups: Map<string, Group>): Entry {
  const fields = raw.split(',').map((v) => v.trim())
  if (fields.at(-1) === 'no-resolve') fields.pop()
  const type = fields.shift()?.toUpperCase() || ''
  const target = fields.pop() || ''
  const value = fields.join(',')
  const fallback = type === 'MATCH' && !value && !!target
  const kind =
    target === 'DIRECT'
      ? 'direct'
      : ['REJECT', 'REJECT-DROP'].includes(target)
        ? 'block'
        : groups.has(target)
          ? 'group'
          : 'other'
  let title = value ? label(conditions, type) + ' · ' + value : raw
  if (fallback) title = '其余流量'
  if (type === 'RULE-SET' && value)
    title = value === 'category-ads-all' ? '广告域名' : label(categories, value)
  if (type === 'GEOIP' && value.toUpperCase() === 'CN') title = '中国 IP'
  return { n: i + 1, target, kind, title, raw, fallback }
}

// Only collapse adjacent rules. Filtering must never renumber a match or move MATCH into a group.
function blocks(entries: Entry[]) {
  const list: Block[] = []
  for (const rule of entries) {
    const last = list.at(-1)
    if (
      last &&
      !rule.fallback &&
      !last.first.fallback &&
      last.first.target === rule.target &&
      last.entries.at(-1)!.n + 1 === rule.n
    )
      last.entries.push(rule)
    else list.push({ first: rule, entries: [rule] })
  }
  return list
}

function GroupMembers({
  group,
  groups,
  template,
}: {
  group: Group
  groups: Map<string, Group>
  template: boolean
}) {
  const members = (group.proxies || []).filter(
    (p) => groups.has(p) || ['DIRECT', 'REJECT', 'REJECT-DROP', 'PASS'].includes(p),
  )
  const count = (group.proxies?.length || 0) - members.length
  const scope = group['x-nodes'] || 'all'
  const range = label(
    { all: '全部已选节点', self: '仅自建', remote: '仅远程订阅', 'self-first': '自建优先' },
    scope,
  )
  return (
    <div className="mt-2 flex flex-wrap items-center gap-2 border-t border-zinc-500/15 pt-3 text-xs">
      <span className="inline-flex items-center gap-1 font-medium">
        <CornerDownRight size={14} />
        候选成员
      </span>
      {members.slice(0, 64).map((name, i) => {
        const child = groups.get(name)
        return (
          <span className="break-all rounded bg-indigo-500/10 px-2 py-1" key={i}>
            {name}
            {child && ' · ' + label(strategies, child.type)}
          </span>
        )
      })}
      {members.length > 64 && <span>另有 {members.length - 64} 个成员</span>}
      {count > 0 && <span>{count} 个其他成员</span>}
      {!template && !group.proxies?.length && <span>未列出固定成员</span>}
      {template && scope !== 'none' && (
        <span className="break-all">
          {range}
          {(group['x-include'] || group['x-exclude']) && ' · 按名称筛选'}
        </span>
      )}
    </div>
  )
}

function RuleBlock({
  block,
  group,
  groups,
  template,
}: {
  block: Block
  group?: Group
  groups: Map<string, Group>
  template: boolean
}) {
  const [open, setOpen] = useState(false)
  const [limit, setLimit] = useState(40)
  const { first, entries } = block
  const { icon: Icon, color, title } = kinds[first.kind]
  const dest = first.kind === 'direct' || first.kind === 'block' ? title : first.target || '缺少目标'
  const desc = group ? label(strategies, group.type) : first.kind === 'other' ? '' : first.target
  const number = (n: number) => String(n).padStart(2, '0')
  const range = number(first.n) + (entries.length > 1 ? '–' + number(entries.at(-1)!.n) : '')
  const lan = entries.length > 1 && entries.every(isLocal)
  return (
    <li className="relative pl-5 before:absolute before:top-0 before:bottom-0 before:left-[5px] before:w-px before:bg-zinc-300 last:before:bottom-auto last:before:h-7 dark:before:bg-zinc-700">
      <span
        className={
          'absolute top-6 left-0 size-[11px] rounded-full border-2 border-white ring-1 dark:border-zinc-900 ' +
          (first.fallback ? 'bg-amber-500 ring-amber-500/50' : 'bg-indigo-500 ring-indigo-500/40')
        }
      />
      <div
        className={
          'overflow-hidden rounded-xl border ' +
          (first.fallback ? 'border-amber-500/40 bg-amber-500/5' : 'border-zinc-500/20')
        }
      >
        <button
          type="button"
          aria-expanded={open}
          className="grid w-full grid-cols-[1fr_auto_minmax(4rem,28%)_auto] items-center gap-1.5 p-2.5 text-left hover:bg-zinc-500/5 sm:grid-cols-[1fr_auto_11rem_auto] sm:gap-4 sm:p-3"
          onClick={() => setOpen(!open)}
        >
          <span className="min-w-0">
            <span className={muted + ' mb-1.5 block font-mono tabular-nums'}>
              {range} · {first.fallback ? '兜底 MATCH' : entries.length + ' 条规则'}
            </span>
            {lan ? (
              <span className="font-medium">本机与局域网</span>
            ) : (
              <span className="flex flex-wrap items-center gap-1">
                {entries.slice(0, 8).map((e) => (
                  <span
                    key={e.n}
                    className={
                      'break-all font-medium ' +
                      (entries.length > 1 ? 'rounded-md bg-zinc-500/10 px-1.5 py-1 text-xs' : '')
                    }
                  >
                    {e.title}
                  </span>
                ))}
                {entries.length > 8 && <span className={muted}>+{entries.length - 8}</span>}
              </span>
            )}
          </span>
          <ArrowRight className="text-zinc-400" size={16} />
          <span
            className={
              'flex min-w-0 flex-col items-center justify-center gap-0.5 rounded-lg px-1 py-2 text-center text-xs ' +
              color
            }
          >
            <span className="flex max-w-full items-center gap-1 break-all font-semibold sm:text-sm">
              <Icon className="hidden shrink-0 sm:block" size={15} />
              {dest}
            </span>
            {desc && <span className="break-all opacity-80">{desc}</span>}
          </span>
          <ChevronDown
            size={15}
            className={'text-zinc-400 transition-transform ' + (open ? 'rotate-180' : '')}
          />
        </button>
        {open && (
          <div className="border-t border-zinc-500/15 bg-zinc-500/5 p-3">
            {entries.slice(0, limit).map((e) => (
              <div key={e.n} className="grid grid-cols-[auto_1fr] items-baseline gap-2 py-1">
                <span className={muted + ' font-mono'}>{number(e.n)}</span>
                <div className="min-w-0 break-all text-xs">
                  {e.title}
                  <code className={muted + ' mt-1 block'}>{e.raw}</code>
                </div>
              </div>
            ))}
            {entries.length > limit && (
              <button
                type="button"
                className="py-2 text-xs text-indigo-500"
                onClick={() => setLimit(limit + 40)}
              >
                查看更多规则
              </button>
            )}
            {group && <GroupMembers group={group} groups={groups} template={template} />}
          </div>
        )}
      </div>
      <div className="h-3" />
    </li>
  )
}

export function RuleMap({ doc, template = false }: { doc: Profile; template?: boolean }) {
  const [query, setQuery] = useState('')
  const [filter, setFilter] = useState<Kind | 'all'>('all')
  const [limit, setLimit] = useState(50)
  const groups = useMemo(() => {
    const result = new Map<string, Group>()
    for (const group of doc['proxy-groups'] || []) {
      if (typeof group?.name !== 'string' || typeof group.type !== 'string') continue
      if (
        group.proxies != null &&
        (!Array.isArray(group.proxies) || !group.proxies.every((p) => typeof p === 'string'))
      )
        continue
      if (group['x-nodes'] != null && typeof group['x-nodes'] !== 'string') continue
      result.set(group.name, group)
    }
    return result
  }, [doc])
  const rules = useMemo(() => doc.rules.map((line, i) => readRule(line, i, groups)), [doc, groups])
  const q = query.trim().toLowerCase()
  const matches = rules.filter(
    (e) =>
      !q ||
      ('本机与局域网'.includes(q) && isLocal(e)) ||
      (e.title + ' ' + e.raw + ' ' + kinds[e.kind].title + (e.fallback ? ' 兜底' : ''))
        .toLowerCase()
        .includes(q),
  )
  const visible = blocks(matches.filter((e) => filter === 'all' || filter === e.kind))
  if (!rules.length) return <p className={muted}>这份配置没有分流规则。</p>
  return (
    <section aria-label="分流图" className="min-w-0 space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap gap-1 text-xs">
          {(['all', ...Object.keys(kinds)] as (Kind | 'all')[]).map((key) => {
            const count = key === 'all' ? matches.length : matches.filter((v) => v.kind === key).length
            if (!count && key !== 'all' && key !== filter) return null
            return (
              <button
                type="button"
                key={key}
                aria-pressed={filter === key}
                className={
                  'rounded-lg border px-2 py-1.5 ' +
                  (filter === key
                    ? 'border-indigo-500 bg-indigo-500/10 text-indigo-600 dark:text-indigo-300'
                    : 'border-zinc-500/20 hover:bg-zinc-500/10')
                }
                onClick={() => {
                  setFilter(key)
                  setLimit(50)
                }}
              >
                {key === 'all' ? '全部' : kinds[key].title} {count}
              </button>
            )
          })}
        </div>
        <label className="flex w-full min-w-0 items-center gap-2 rounded-lg border border-zinc-500/25 px-2 py-1.5 focus-within:border-indigo-500 sm:w-56">
          <Search size={15} className="shrink-0 text-zinc-400" />
          <input
            type="search"
            aria-label="搜索分流规则"
            value={query}
            onChange={(e) => {
              setQuery(e.target.value)
              setLimit(50)
            }}
            placeholder="搜索服务、域名或策略组"
            className="min-w-0 flex-1 bg-transparent text-sm outline-none"
          />
        </label>
      </div>
      <p className={muted}>按编号从上到下匹配，展开查看规则和策略组成员。实际线路由客户端选择。</p>
      {typeof doc.mode === 'string' && doc.mode.toLowerCase() !== 'rule' && (
        <p className="notice">当前配置未启用规则模式，以下仅展示规则列表。</p>
      )}
      {rules.findIndex((e) => e.fallback) !== rules.length - 1 && (
        <p className="notice">未在末尾找到唯一的 MATCH 兜底规则，请检查匹配顺序。</p>
      )}
      {!visible.length && <p className={muted}>没有匹配的规则</p>}
      <ol>
        {visible.slice(0, limit).map((b) => (
          <RuleBlock
            key={b.first.n + '-' + b.entries.length}
            block={b}
            group={groups.get(b.first.target)}
            groups={groups}
            template={template}
          />
        ))}
      </ol>
      {visible.length > limit && (
        <button type="button" className="text-indigo-500" onClick={() => setLimit(limit + 50)}>
          加载更多
        </button>
      )}
    </section>
  )
}

// The original subscription can also be a list of links. Never echo parser errors or node credentials here.
export default function ProfileMap({ text, template = false }: { text: string; template?: boolean }) {
  const doc = useMemo(() => {
    if (text.length > 4 * 1024 * 1024) return null
    try {
      const value: Profile = parse(text, { maxAliasCount: 50, logLevel: 'silent' })
      if (
        !Array.isArray(value?.rules) ||
        !value.rules.every((r) => typeof r === 'string') ||
        (value['proxy-groups'] != null && !Array.isArray(value['proxy-groups']))
      )
        return null
      return value
    } catch {
      return null
    }
  }, [text])
  if (text.length > 4 * 1024 * 1024)
    return <p className={muted}>配置过大，无法绘制分流图。可切换到完整内容。</p>
  if (!doc) return <p className={muted}>未找到可展示的分流规则。仅节点订阅和分享链接不包含规则。</p>
  return <RuleMap doc={doc} template={template} />
}
