import { useState } from 'react'
import { Check, Link2, Rss, Server } from 'lucide-react'
import type { Device, Source, View } from './SubHubPage'
import { api, base, input, muted, primary, subtle, SecretPreview } from './subhubShared'

const isAirport = (source: Source) => source.airport ?? source.remote
export function legacySelection(d: Device, sources: Source[]) {
  return (
    !!d.baseId ||
    !d.sources.length ||
    (d.sources.length > 1 && sources.some((s) => d.sources.includes(s.id) && isAirport(s)))
  )
}

function suggestName(selected: Source[], devices: Device[]) {
  if (!selected.length) return ''
  const name = selected.length === 1 ? selected[0].name : '个人节点'
  const names = new Set(devices.map((d) => d.name))
  if (!names.has(name)) return name
  let i = 2
  const prefix = Array.from(name).slice(0, 26).join('')
  while (names.has(prefix + ' ' + i)) i++
  return prefix + ' ' + i
}

type Props = {
  view: View
  item?: Device
  source?: Source
  busy: boolean
  error: string
  onChange: () => void
  onSave: (payload: {
    name: string
    sources: string[]
    provider: boolean
    original: boolean
    templateId: string
    paused: boolean
  }) => void
}

export function DeviceForm({ item, source, view, busy, error, onChange, onSave }: Props) {
  const legacy = item && legacySelection(item, view.sources)
  const initial = source
    ? [source]
    : item && !legacy
      ? view.sources.filter((s) => item.sources.includes(s.id))
      : []
  const available = view.sources.filter(
    (s) => (s.enabled && !s.removed) || initial.some((v) => v.id === s.id),
  )
  const airports = available.filter(isAirport)
  const personal = available.filter((s) => !isAirport(s))
  const [airport, setAirport] = useState(initial.length ? !!isAirport(initial[0]) : !!airports.length)
  const candidates = airport ? airports : personal
  const [ids, setIds] = useState(() =>
    initial.length ? initial.map((s) => s.id) : !legacy && candidates.length === 1 ? [candidates[0].id] : [],
  )
  const selected = candidates.filter((s) => ids.includes(s.id))
  const single = selected.length === 1 ? selected[0] : undefined
  const [name, setName] = useState(item?.name || '')
  const [choice, setChoice] = useState(
    item && !legacy && (item.id || item.templateId !== 'priority')
      ? item.original
        ? 'original'
        : item.provider
          ? 'provider'
          : item.templateId || 'basic'
      : '',
  )
  const [preview, setPreview] = useState(false)
  const canOriginal = !!single?.hasOriginal && !single.managed
  const templates = (
    view.templates?.length
      ? view.templates
      : [
          { id: 'basic', name: '基础配置' },
          { id: 'smart', name: '智能分流' },
        ]
  ).filter((t) => t.id !== 'priority' || (item?.id && !legacy && item.templateId === 'priority'))
  const format =
    choice && !(choice === 'original' && !canOriginal)
      ? choice
      : airport && canOriginal
        ? 'original'
        : 'smart'
  const suggestion = suggestName(selected, view.devices)
  const payload = {
    name: name.trim() || suggestion,
    sources: selected.map((s) => s.id),
    templateId: format === 'original' || format === 'provider' ? '' : format,
    original: format === 'original',
    provider: format === 'provider',
    paused: !!item?.paused,
  }
  const ready = selected.length > 0 && selected.length === ids.length && !!payload.name
  function switchMode(next: boolean) {
    if (next === airport) return
    const list = next ? airports : personal
    setAirport(next)
    setIds(list.length === 1 ? [list[0].id] : [])
    setChoice('')
    onChange()
  }
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault()
        if (ready && !busy) onSave(payload)
      }}
      onChange={onChange}
    >
      <fieldset disabled={busy} className="min-w-0 space-y-4">
        {legacy && (
          <p className="rounded-lg bg-amber-500/10 p-3 text-xs leading-5 text-amber-700 dark:text-amber-400">
            {item?.id
              ? '这是旧版订阅。重新选择并保存后会替换原有来源和配置，链接保持不变。'
              : '请选择新订阅的来源，原订阅不受影响。'}
          </p>
        )}
        {airports.length > 0 && personal.length > 0 && (
          <div className="grid grid-cols-2 gap-1 rounded-xl bg-zinc-500/10 p-1">
            {[true, false].map((a) => {
              const Icon = a ? Rss : Server
              return (
                <button
                  type="button"
                  key={String(a)}
                  aria-pressed={a === airport}
                  className={
                    base +
                    ' py-2.5 text-sm ' +
                    (a === airport
                      ? 'bg-white text-indigo-600 shadow-sm dark:bg-zinc-800 dark:text-indigo-400'
                      : 'text-zinc-500')
                  }
                  onClick={() => switchMode(a)}
                >
                  <Icon size={15} />
                  {a ? '机场订阅' : '个人节点'}
                </button>
              )
            })}
          </div>
        )}
        {!candidates.length ? (
          <p className={muted}>暂无可用来源，请先添加或恢复分发。</p>
        ) : (
          <div>
            <div className="mb-2 flex items-center justify-between">
              <span>{airport ? '选择机场' : '选择个人节点'}</span>
              <span className={muted}>{airport ? '单选' : '可多选 · 已选 ' + selected.length + ' 个'}</span>
            </div>
            <div className="max-h-[32dvh] space-y-2 overflow-y-auto">
              {candidates.map((s) => {
                const checked = ids.includes(s.id)
                return (
                  <label
                    key={s.id}
                    className={
                      'flex cursor-pointer items-center gap-3 rounded-lg border px-3 py-3 ' +
                      (checked
                        ? 'border-indigo-500 bg-indigo-500/5'
                        : 'border-zinc-200 hover:border-indigo-400 dark:border-zinc-700')
                    }
                  >
                    <input
                      type={airport ? 'radio' : 'checkbox'}
                      name="source"
                      value={s.id}
                      checked={checked}
                      className="size-4 shrink-0 accent-indigo-600"
                      onChange={(e) => {
                        const next = airport
                          ? [s.id]
                          : e.target.checked
                            ? [...ids, s.id]
                            : ids.filter((id) => id !== s.id)
                        if (choice === 'original' && (next.length !== 1 || !s.hasOriginal)) setChoice('')
                        setIds(next)
                      }}
                    />
                    <span className="min-w-0 flex-1 break-all font-medium">{s.name}</span>
                    <span className={muted + ' shrink-0'}>
                      {s.removed ? '已卸载' : !s.enabled ? '已暂停' : s.nodes.length + ' 个节点'}
                    </span>
                  </label>
                )
              })}
            </div>
          </div>
        )}
        <label className="block">
          订阅名称 <span className={muted}>可选</span>
          <input
            className={input}
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder={suggestion || '选择来源后自动命名'}
          />
        </label>
        {selected.length > 0 && (
          <div>
            <label className="block">
              订阅配置
              <select className={input} value={format} onChange={(e) => setChoice(e.target.value)}>
                {canOriginal && <option value="original">原样分发 · 保留来源配置</option>}
                {templates.map((t) => (
                  <option key={t.id} value={t.id}>
                    {t.name}
                  </option>
                ))}
                <option value="provider">仅节点 · proxy-providers</option>
              </select>
            </label>
            {format === 'original' && (
              <p className={muted + ' mt-1'}>包含上游的设置和凭据，仅用于可信来源和设备。</p>
            )}
          </div>
        )}
        {error && (
          <p role="alert" className="rounded-lg bg-rose-500/10 p-3 text-xs text-rose-600 dark:text-rose-400">
            {error}
          </p>
        )}
        <div className="flex items-center justify-between gap-2 pt-1">
          <button type="button" className={subtle} disabled={!ready} onClick={() => setPreview(true)}>
            预览配置
          </button>
          <button className={primary} disabled={!ready}>
            {item?.id ? (
              <>
                <Check size={14} />
                保存
              </>
            ) : (
              <>
                <Link2 size={14} />
                生成订阅链接
              </>
            )}
          </button>
        </div>
      </fieldset>
      {preview && (
        <SecretPreview
          title="设备配置预览"
          close={() => setPreview(false)}
          load={async () => (await api<{ body: string }>('preview', { device: payload })).body}
        />
      )}
    </form>
  )
}
