import { useMemo, useState } from 'react'
import { parse, stringify } from 'yaml'
import ProfileMap, { categories, strategies, RuleMap } from './RuleMap'
import { Route, Files, Layers, Plus, ArrowUp, ArrowDown, Trash2 } from 'lucide-react'
import {
  api,
  card,
  button,
  danger,
  date,
  input,
  muted,
  message,
  primary,
  subtle,
  Modal,
  SecretPreview,
} from './subhubShared'
import { fetchJSON } from '../api'
import type { View } from './SubHubPage'

export type TemplateInfo = { id: string; name: string; revision: number; builtin?: boolean; updated: number }
type Version = TemplateInfo & { yaml: string }
type Template = Version & { history?: Version[] }
type Props = { view: View; search: string; reload: () => Promise<void> }
const descriptions: Record<string, string> = {
  basic: '局域网直连，其他流量自动测速或手动选择线路。',
  smart: '按服务分流，国内直连。客户端每日更新 MetaCubeX 规则集。',
  priority: '优先使用托管或已关联服务器的节点，故障时依次切换到备用节点。',
}
const panes = ['策略组', '分流规则', '远程规则集', 'DNS', 'YAML', '历史版本']
const code = input + ' min-h-80 font-mono text-xs leading-5'
function download(name: string, text: string) {
  const a = document.createElement('a')
  a.download = name + '.yaml'
  a.href = URL.createObjectURL(new Blob([text], { type: 'text/yaml' }))
  a.click()
  setTimeout(() => URL.revokeObjectURL(a.href), 1000)
}
export default function TemplatePanel({ view, search, reload }: Props) {
  const [diagram, setDiagram] = useState<Template>()
  const [item, setItem] = useState<Template>()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  async function run(fn: () => Promise<void>) {
    setBusy(true)
    setError('')
    try {
      await fn()
    } catch (e) {
      setError(message(e))
    } finally {
      setBusy(false)
    }
  }
  const open = (id: string, copy = false, blank = false) =>
    run(async () => {
      const t = await fetchJSON<Template>('/api/subhub/templates/' + id)
      setItem(
        copy || t.builtin
          ? { ...t, id: '', builtin: false, name: blank ? '' : t.name + ' 副本', history: [] }
          : t,
      )
    })
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className={muted}>内置模板可以复制修改。保存后，关联设备下次拉取时生效。</p>
        <button className={primary} disabled={busy} onClick={() => open('basic', true, true)}>
          <Plus size={14} />
          新建模板
        </button>
      </div>
      {error && (
        <p role="alert" className="text-rose-500">
          {error}
        </p>
      )}
      {(view.templates || [])
        .filter((t) => t.name.toLowerCase().includes(search))
        .map((t) => {
          const used = view.devices.filter(
            (d) => !d.original && !d.provider && !d.baseId && (d.templateId || 'basic') === t.id,
          )
          return (
            <section className={card + ' flex flex-wrap items-center justify-between gap-4 p-4'} key={t.id}>
              <div className="flex min-w-0 gap-3">
                <Layers size={19} className="mt-1 shrink-0 text-indigo-500" />
                <div className="min-w-0">
                  <h3 className="break-all font-semibold">
                    {t.name} <span className={muted}>{t.builtin ? '内置' : 'v' + t.revision}</span>
                  </h3>
                  <p className={muted}>{descriptions[t.id] || '更新于 ' + date(t.updated)}</p>
                  <p className={muted + ' break-all'}>
                    {used.length} 台设备使用 {used.map((d) => d.name).join('、')}
                  </p>
                </div>
              </div>
              <div className="flex flex-wrap gap-1">
                <button
                  className={subtle}
                  disabled={busy}
                  onClick={() =>
                    run(async () => {
                      setDiagram(await fetchJSON<Template>('/api/subhub/templates/' + t.id))
                    })
                  }
                >
                  <Route size={15} /> 分流图
                </button>
                <button className={button} disabled={busy} onClick={() => open(t.id)}>
                  {t.builtin ? '查看并复制' : '编辑'}
                </button>
                {!t.builtin && (
                  <>
                    <button className={subtle} disabled={busy} onClick={() => open(t.id, true)}>
                      <Files size={14} />
                      复制
                    </button>
                    <button
                      className={danger}
                      disabled={busy || !!used.length}
                      onClick={() =>
                        confirm('删除模板「' + t.name + '」和历史版本？') &&
                        run(async () => {
                          await api('templates/' + t.id, {}, 'DELETE')
                          await reload()
                        })
                      }
                    >
                      删除
                    </button>
                  </>
                )}
              </div>
            </section>
          )
        })}
      {diagram && (
        <Modal wide title={diagram.name + ' · 分流图'} busy={false} close={() => setDiagram(undefined)}>
          <ProfileMap text={diagram.yaml} template />
        </Modal>
      )}
      {item && (
        <Editor
          item={item}
          view={view}
          close={() => setItem(undefined)}
          saved={async () => {
            setItem(undefined)
            await reload()
          }}
        />
      )}
    </div>
  )
}

type Group = { name: string; type: string; proxies?: string[]; [key: string]: any }
type Doc = {
  'proxy-groups': Group[]
  rules: string[]
  'rule-providers'?: Record<string, Record<string, any>>
  dns?: Record<string, any>
}
function decode(text: string): Doc {
  const doc = parse(text, { maxAliasCount: 50 })
  if (
    !Array.isArray(doc?.['proxy-groups']) ||
    !doc['proxy-groups'].every(
      (g: Group) => typeof g?.name === 'string' && (!g.proxies || Array.isArray(g.proxies)),
    ) ||
    (doc.dns != null && (typeof doc.dns !== 'object' || Array.isArray(doc.dns))) ||
    !Array.isArray(doc.rules) ||
    !doc.rules.every((r: unknown) => typeof r === 'string') ||
    Object.values(doc['rule-providers'] || {}).some((p) => !p || typeof p !== 'object')
  )
    throw Error('请检查策略组、规则集和 rules 格式')
  return doc
}
function Editor({
  item,
  view,
  close,
  saved,
}: {
  item: Template
  view: View
  close: () => void
  saved: () => Promise<void>
}) {
  const [text, setText] = useState(item.yaml)
  const [name, setName] = useState(item.name)
  const [visual, setVisual] = useState(true)
  const [pane, setPane] = useState(panes[0])
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [preview, setPreview] = useState('')
  const [device, setDevice] = useState('')
  const [key, setKey] = useState('')
  const parsed = useMemo(() => {
    try {
      return { doc: decode(text) }
    } catch (e) {
      return { error: message(e) }
    }
  }, [text])
  const doc = parsed.doc
  const groups = doc?.['proxy-groups'] || [],
    rules = doc?.rules || [],
    sets = doc?.['rule-providers'] || {},
    dns = doc?.dns || {}
  const targets = ['DIRECT', 'REJECT', ...groups.map((g) => g.name)]
  const edit = (fn: (d: Doc) => void) => {
    if (!doc) return
    const draft = structuredClone(doc)
    fn(draft)
    setText(stringify(draft, { lineWidth: 0 }))
    setError('')
  }
  const updateGroup = (i: number, patch: Partial<Group>) =>
    edit((d) => {
      const g = d['proxy-groups'][i]
      if (patch.name !== undefined && patch.name !== g.name) {
        for (const other of d['proxy-groups'])
          if (other.proxies) other.proxies = other.proxies.map((p) => (p === g.name ? patch.name! : p))
        d.rules = d.rules.map((r) => {
          const parts = r.split(',')
          const j = parts.length - (parts.at(-1) === 'no-resolve' ? 2 : 1)
          if (parts[j] === g.name) parts[j] = patch.name!
          return parts.join(',')
        })
      }
      Object.assign(g, patch)
    })
  const updateDNS = (patch: Record<string, unknown>) =>
    edit((d) => {
      d.dns = { ...d.dns, ...patch }
    })
  const updateSet = (k: string, patch: Record<string, unknown>) =>
    edit((d) => {
      Object.assign(d['rule-providers']![k], patch)
    })
  const move = (i: number, j: number) =>
    edit((d) => {
      d.rules.splice(j, 0, ...d.rules.splice(i, 1))
    })
  const run = async (fn: () => Promise<void>) => {
    setError('')
    setBusy(true)
    try {
      await fn()
    } catch (e) {
      setError(message(e))
    } finally {
      setBusy(false)
    }
  }
  const save = async (yaml: string, title = name) => {
    decode(yaml)
    await api(
      'templates' + (item.id ? '/' + item.id : ''),
      { name: title, yaml, revision: item.revision },
      item.id ? 'PUT' : 'POST',
    )
    await saved()
  }
  return (
    <Modal
      wide
      title={item.id ? '编辑配置模板' : '新建配置模板'}
      busy={busy}
      close={() => {
        if ((text === item.yaml && name === item.name) || confirm('放弃模板修改？')) close()
      }}
    >
      <fieldset disabled={busy} className="min-w-0 space-y-4">
        <div className="flex flex-wrap items-center gap-2">
          <input
            className={input + ' mt-0 min-w-36 flex-1'}
            aria-label="模板名称"
            placeholder="模板名称"
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
          <label className={button}>
            导入 YAML
            <input
              className="hidden"
              type="file"
              accept=".yaml,.yml"
              onChange={(e) => {
                const f = e.target.files?.[0]
                if (f)
                  void run(async () => {
                    if (f.size > 262144) throw Error('模板不能超过 256 KiB')
                    setText(await f.text())
                    setPane('YAML')
                  })
                e.target.value = ''
              }}
            />
          </label>
          <button className={button} onClick={() => download(name || '模板', text)}>
            导出
          </button>
        </div>
        <div className="flex overflow-x-auto border-b border-zinc-500/20">
          {panes.map((p) => (
            <button
              key={p}
              className={
                'shrink-0 border-b-2 px-3 py-2 text-xs ' +
                (pane === p ? 'border-indigo-500 text-indigo-500' : 'border-transparent')
              }
              onClick={() => {
                setPane(p)
                setError('')
              }}
            >
              {p}
            </button>
          ))}
        </div>
        <div className="max-h-[48dvh] min-h-60 space-y-3 overflow-y-auto pr-1">
          {parsed.error && <p className="text-amber-600">{parsed.error}，请在 YAML 中修正。</p>}
          {doc && pane === '策略组' && (
            <>
              {groups.map((g, i) => (
                <div key={i} className="space-y-3 rounded-xl bg-zinc-500/5 p-3">
                  <div className="flex items-center gap-2">
                    <input
                      className={input}
                      aria-label="策略组名称"
                      value={g.name}
                      onChange={(e) => updateGroup(i, { name: e.target.value })}
                    />
                    <select
                      aria-label="策略组类型"
                      className={input}
                      value={g.type}
                      onChange={(e) =>
                        updateGroup(i, {
                          type: e.target.value,
                          ...(e.target.value === 'select'
                            ? {}
                            : {
                                url: g.url || 'https://www.gstatic.com/generate_204',
                                interval: g.interval || 300,
                              }),
                        })
                      }
                    >
                      {Object.entries(strategies).map(([v, t]) => (
                        <option key={v} value={v}>
                          {t}
                        </option>
                      ))}
                    </select>
                    <button
                      className={danger}
                      aria-label="移除策略组"
                      onClick={() => edit((d) => d['proxy-groups'].splice(i, 1))}
                    >
                      <Trash2 size={14} />
                    </button>
                  </div>
                  <div className="grid gap-2 sm:grid-cols-3">
                    <select
                      aria-label="节点范围"
                      className={input}
                      value={g['x-nodes'] || 'all'}
                      onChange={(e) => updateGroup(i, { 'x-nodes': e.target.value })}
                    >
                      {Object.entries({
                        all: '全部已选节点',
                        self: '仅自建',
                        remote: '仅远程订阅',
                        'self-first': '自建排在前面',
                        none: '仅下方成员',
                      }).map(([k, t]) => (
                        <option value={k} key={k}>
                          {t}
                        </option>
                      ))}
                      {view.sources.map((s) => (
                        <option key={s.id} value={'source:' + s.id}>
                          {s.name}
                        </option>
                      ))}
                    </select>
                    {['x-include', 'x-exclude'].map((k, j) => (
                      <input
                        className={input}
                        key={k}
                        placeholder={j ? '排除正则' : '包含正则，如 香港|HK'}
                        value={g[k] || ''}
                        onChange={(e) => updateGroup(i, { [k]: e.target.value })}
                      />
                    ))}
                  </div>
                  <div className="flex flex-wrap gap-3 text-xs">
                    优先成员{' '}
                    {targets
                      .filter((n) => n !== g.name)
                      .map((n, j) => (
                        <label key={j}>
                          <input
                            type="checkbox"
                            checked={g.proxies?.includes(n) || false}
                            onChange={(e) =>
                              updateGroup(i, {
                                proxies: e.target.checked
                                  ? [...(g.proxies || []), n]
                                  : g.proxies?.filter((p) => p !== n),
                              })
                            }
                          />{' '}
                          {n}
                        </label>
                      ))}
                  </div>
                  {g.type !== 'select' && (
                    <div className="grid gap-2 sm:grid-cols-[2fr_1fr_1fr]">
                      {['url', 'interval', ...(g.type === 'url-test' ? ['tolerance'] : [])].map((k, j) => (
                        <label key={k} className={muted}>
                          {['测速地址', '间隔（秒）', '容差（毫秒）'][j]}
                          <input
                            className={input}
                            type={j ? 'number' : 'text'}
                            value={g[k] ?? ''}
                            onChange={(e) =>
                              updateGroup(i, { [k]: j ? Number(e.target.value) : e.target.value })
                            }
                          />
                        </label>
                      ))}
                    </div>
                  )}
                </div>
              ))}
              <button
                className={button}
                onClick={() =>
                  edit((d) =>
                    d['proxy-groups'].push({
                      name: '策略组 ' + (groups.length + 1),
                      type: 'select',
                      'x-nodes': 'all',
                    }),
                  )
                }
              >
                添加策略组
              </button>
            </>
          )}
          {doc && pane === '分流规则' && (
            <div className="flex gap-1">
              <button
                className={visual ? primary : button}
                aria-pressed={visual}
                onClick={() => setVisual(true)}
              >
                <Route size={14} />
                分流图
              </button>
              <button
                className={!visual ? primary : button}
                aria-pressed={!visual}
                onClick={() => setVisual(false)}
              >
                编辑规则
              </button>
            </div>
          )}
          {doc && pane === '分流规则' && visual && <RuleMap doc={doc} template />}
          {doc && pane === '分流规则' && !visual && (
            <>
              <p className={muted}>
                从上到下首次匹配生效。保留最后一条 MATCH，规则集可在「远程规则集」中添加。
              </p>
              {rules.map((line, i) => {
                const parts = line.split(','),
                  flag = parts.at(-1) === 'no-resolve' ? ',no-resolve' : ''
                if (flag) parts.pop()
                const target = parts.pop(),
                  match = parts.join(',')
                const change = (m: string, t = target) =>
                  edit((d) => {
                    d.rules[i] = m + ',' + t + flag
                  })
                return (
                  <div
                    key={i}
                    className="flex items-center gap-1"
                    onDragOver={(e) => e.preventDefault()}
                    onDrop={(e) => {
                      const from = e.dataTransfer.getData('application/x-hostlens-rule')
                      if (from && Number(from) < rules.length) {
                        e.preventDefault()
                        move(Number(from), i)
                      }
                    }}
                  >
                    <span
                      draggable
                      onDragStart={(e) => e.dataTransfer.setData('application/x-hostlens-rule', String(i))}
                      title="拖动调整顺序"
                      className="hidden cursor-grab text-zinc-400 sm:block"
                    >
                      ⠿
                    </span>
                    <input
                      aria-label="匹配条件"
                      className={input + ' min-w-0 font-mono text-xs'}
                      value={match}
                      onChange={(e) => change(e.target.value)}
                    />
                    <select
                      className={input + ' max-w-[32%]'}
                      aria-label="规则目标"
                      value={target}
                      onChange={(e) => change(match, e.target.value)}
                    >
                      {targets.map((t, j) => (
                        <option key={j}>{t}</option>
                      ))}
                    </select>
                    <button className="p-1" aria-label="上移" disabled={!i} onClick={() => move(i, i - 1)}>
                      <ArrowUp size={14} />
                    </button>
                    <button
                      className="p-1"
                      aria-label="下移"
                      disabled={i === rules.length - 1}
                      onClick={() => move(i, i + 1)}
                    >
                      <ArrowDown size={14} />
                    </button>
                    <button
                      className="p-1 text-rose-500"
                      aria-label="删除规则"
                      onClick={() => edit((d) => d.rules.splice(i, 1))}
                    >
                      <Trash2 size={14} />
                    </button>
                  </div>
                )
              })}
              <button
                className={button}
                onClick={() => edit((d) => d.rules.unshift('DOMAIN-SUFFIX,example.com,DIRECT'))}
              >
                添加自定义规则
              </button>
            </>
          )}
          {doc && pane === '远程规则集' && (
            <>
              <p className={muted}>
                客户端从 HTTPS 地址下载更新。仅使用可信规则集。新规则默认在 MATCH 前生效。
              </p>
              <div className="flex flex-wrap gap-1">
                {Object.entries(categories).map(([id, label]) => (
                  <button
                    className={id in sets ? subtle : button}
                    key={id}
                    disabled={id in sets}
                    onClick={() =>
                      edit((d) => {
                        d['rule-providers'] = {
                          ...sets,
                          [id]: {
                            type: 'http',
                            behavior: 'domain',
                            format: 'mrs',
                            interval: 86400,
                            url:
                              'https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/' +
                              id +
                              '.mrs',
                          },
                        }
                        const action =
                          id === 'category-ads-all'
                            ? 'REJECT'
                            : id === 'cn'
                              ? 'DIRECT'
                              : groups[0]?.name || 'DIRECT'
                        const index = d.rules.findIndex((r) =>
                          /^(RULE-SET,(google|cn),|GEOIP,CN,|MATCH,)/.test(r),
                        )
                        d.rules.splice(index < 0 ? 0 : index, 0, 'RULE-SET,' + id + ',' + action)
                      })
                    }
                  >
                    {id in sets ? '✓ ' : '+ '}
                    {label}
                  </button>
                ))}
              </div>
              <p className={muted}>常用分类来自 MetaCubeX。添加后可在「分流规则」中选择策略和顺序。</p>
              {Object.entries(sets).map(([k, p]) => (
                <div key={k} className="rounded-lg bg-zinc-500/5 p-3">
                  <b>{k}</b>
                  <input
                    aria-label="规则集 URL"
                    className={input}
                    value={p.url || ''}
                    onChange={(e) => updateSet(k, { url: e.target.value })}
                  />
                  <div className="grid grid-cols-2 items-end gap-2 sm:grid-cols-[1fr_1fr_auto_auto]">
                    {Object.entries({
                      behavior: ['domain', 'ipcidr', 'classical'],
                      format: ['mrs', 'yaml', 'text'],
                    }).map(([field, opts]) => (
                      <select
                        aria-label={field}
                        className={input}
                        key={field}
                        value={p[field] || 'yaml'}
                        onChange={(e) => updateSet(k, { [field]: e.target.value })}
                      >
                        {opts.map((x) => (
                          <option key={x}>{x}</option>
                        ))}
                      </select>
                    ))}
                    <label className={muted + ' shrink-0'}>
                      周期（秒）
                      <input
                        className={input + ' max-w-24'}
                        type="number"
                        value={p.interval || 0}
                        onChange={(e) => updateSet(k, { interval: Number(e.target.value) })}
                      />
                    </label>
                    <button
                      aria-label="删除规则集"
                      className={danger}
                      onClick={() =>
                        edit((d) => {
                          delete d['rule-providers']![k]
                          d.rules = d.rules.filter((r) => !r.startsWith('RULE-SET,' + k + ','))
                        })
                      }
                    >
                      <Trash2 size={14} />
                    </button>
                  </div>
                </div>
              ))}
              <div className="flex gap-2">
                <input
                  className={input}
                  placeholder="新规则集名称"
                  value={key}
                  onChange={(e) => setKey(e.target.value.trim())}
                />
                <button
                  className={button + ' shrink-0'}
                  disabled={!key || key in sets || key.includes(',')}
                  onClick={() => {
                    edit((d) => {
                      d['rule-providers'] = {
                        ...sets,
                        [key]: {
                          type: 'http',
                          url: '',
                          format: 'yaml',
                          behavior: 'classical',
                          interval: 86400,
                        },
                      }
                      d.rules.splice(-1, 0, 'RULE-SET,' + key + ',' + (groups[0]?.name || 'DIRECT'))
                    })
                    setKey('')
                  }}
                >
                  添加规则集
                </button>
              </div>
            </>
          )}
          {doc && pane === 'DNS' && (
            <>
              <label>
                <input
                  type="checkbox"
                  checked={!!dns.enable}
                  onChange={(e) =>
                    updateDNS({
                      nameserver: ['https://dns.alidns.com/dns-query'],
                      ...dns,
                      enable: e.target.checked,
                    })
                  }
                />{' '}
                启用 DNS
              </label>
              <label className="ml-5">
                <input
                  type="checkbox"
                  checked={!!dns.ipv6}
                  onChange={(e) => updateDNS({ ipv6: e.target.checked })}
                />{' '}
                IPv6
              </label>
              <select
                aria-label="DNS 模式"
                className={input}
                value={dns['enhanced-mode'] || 'redir-host'}
                onChange={(e) => updateDNS({ 'enhanced-mode': e.target.value })}
              >
                <option>redir-host</option>
                <option>fake-ip</option>
              </select>
              {Object.entries({
                nameserver: '默认 DNS',
                fallback: '备用 DNS',
                'fake-ip-filter': 'Fake-IP 排除列表',
              }).map(([k, label]) => (
                <label key={k} className="block">
                  {label} · 每行一项
                  <textarea
                    rows={3}
                    className={input}
                    value={Array.isArray(dns[k]) ? dns[k].join('\n') : ''}
                    onChange={(e) => updateDNS({ [k]: e.target.value.split('\n') })}
                    onBlur={(e) =>
                      updateDNS({
                        [k]: e.target.value
                          .split('\n')
                          .map((v) => v.trim())
                          .filter(Boolean),
                      })
                    }
                  />
                </label>
              ))}
              <p className={muted}>
                可填写 DoH / DoT 地址。通过 YAML 的 nameserver-policy 配置特定域名分流。
              </p>
            </>
          )}
          {pane === 'YAML' && (
            <>
              <p className={muted}>
                仅导入可信的 Mihomo 模板，去掉固定 proxies 和 proxy-providers。HostLens 通过策略组的
                x-nodes、x-include、x-exclude 选择节点。可视化修改会重新排版并移除注释。
              </p>
              <textarea
                aria-label="模板 YAML"
                spellCheck={false}
                className={code}
                value={text}
                onChange={(e) => setText(e.target.value)}
              />
            </>
          )}
          {pane === '历史版本' &&
            (!item.history?.length ? (
              <p className={muted}>保存修改后保留最近 5 份历史版本。</p>
            ) : (
              item.history.map((v) => (
                <details key={v.revision}>
                  <summary className="cursor-pointer">
                    v{v.revision} · {v.name} · {date(v.updated)}
                  </summary>
                  <div className="grid gap-2 sm:grid-cols-2">
                    {[v.yaml, text].map((x, i) => (
                      <label key={i}>
                        {i ? '当前草稿' : '历史版本'}
                        <textarea className={code} readOnly value={x} />
                      </label>
                    ))}
                  </div>
                  <button
                    className={button}
                    onClick={() =>
                      confirm('将模板回滚到 v' + v.revision + '？关联设备下次拉取时生效。') &&
                      run(() => save(v.yaml, v.name))
                    }
                  >
                    回滚到此版本
                  </button>
                </details>
              ))
            ))}
        </div>
        {error && (
          <p role="alert" className="text-rose-500">
            {error}
          </p>
        )}
        <div className="flex flex-wrap items-center justify-end gap-2 border-t border-zinc-500/20 pt-3">
          <select
            aria-label="预览来源"
            value={device}
            className={button + ' mr-auto max-w-60 bg-transparent dark:bg-zinc-900'}
            onChange={(e) => setDevice(e.target.value)}
          >
            <option value="">全部启用来源</option>
            {view.devices
              .filter((d) => !d.original && !d.baseId)
              .map((d) => (
                <option key={d.id} value={d.id}>
                  {d.name} 的来源
                </option>
              ))}
          </select>
          <button
            className={button}
            disabled={!doc}
            onClick={() =>
              run(async () =>
                setPreview(
                  (
                    await api<{ body: string }>('preview', {
                      yaml: text,
                      device: { sources: view.devices.find((d) => d.id === device)?.sources || [] },
                    })
                  ).body,
                ),
              )
            }
          >
            预览配置
          </button>
          <button className={primary} disabled={!name.trim() || !doc} onClick={() => run(() => save(text))}>
            保存模板
          </button>
        </div>
      </fieldset>
      {preview && <SecretPreview title="模板预览" load={async () => preview} close={() => setPreview('')} />}
    </Modal>
  )
}
