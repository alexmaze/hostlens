import { useEffect, useMemo, useRef, useState } from 'react'
import { Check, ChevronDown, Globe, HardDrive, Server, X } from 'lucide-react'

export interface ComboboxOption {
  id: string
  group: string
  label: string
  value: string
  sublabel?: string
  icon?: 'domain' | 'node' | 'custom'
  searchText?: string
}

interface RecordValueComboboxProps {
  value: string
  onChangeValue: (val: string) => void
  options: ComboboxOption[]
  selectedId?: string
  onSelectOption: (opt: ComboboxOption) => void
  boundLabel?: string
  onClearBound?: () => void
  placeholder?: string
  emptyText?: string
  customHintPrefix?: string
  required?: boolean
}

export function RecordValueCombobox({
  value,
  onChangeValue,
  options,
  selectedId,
  onSelectOption,
  boundLabel,
  onClearBound,
  placeholder,
  emptyText = '无匹配候选项，可直接输入自定义值',
  customHintPrefix,
  required = false,
}: RecordValueComboboxProps) {
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState('')
  const [highlightIdx, setHighlightIdx] = useState(0)
  const containerRef = useRef<HTMLDivElement>(null)
  const inputRef = useRef<HTMLInputElement>(null)

  // Close on outside click
  useEffect(() => {
    if (!open) return
    const onDocClick = (e: MouseEvent) => {
      if (containerRef.current && !containerRef.current.contains(e.target as Node)) {
        setOpen(false)
      }
    }
    document.addEventListener('mousedown', onDocClick)
    return () => document.removeEventListener('mousedown', onDocClick)
  }, [open])

  const filterText = open ? query : ''

  const filtered = useMemo(() => {
    const q = filterText.trim().toLowerCase()
    if (!q) return options
    return options.filter((o) => {
      const hay = `${o.label} ${o.value} ${o.sublabel || ''} ${o.searchText || ''}`.toLowerCase()
      return hay.includes(q)
    })
  }, [options, filterText])

  // Preserve group order while grouping filtered items
  const grouped = useMemo(() => {
    const groups: Array<{ name: string; items: Array<{ opt: ComboboxOption; flatIdx: number }> }> = []
    const byName = new Map<string, Array<{ opt: ComboboxOption; flatIdx: number }>>()
    filtered.forEach((opt, idx) => {
      let arr = byName.get(opt.group)
      if (!arr) {
        arr = []
        byName.set(opt.group, arr)
        groups.push({ name: opt.group, items: arr })
      }
      arr.push({ opt, flatIdx: idx })
    })
    return groups
  }, [filtered])

  useEffect(() => {
    setHighlightIdx(0)
  }, [filterText, open])

  const trimmedVal = value.trim()
  const exactMatch = useMemo(
    () => options.some((o) => o.value.toLowerCase() === trimmedVal.toLowerCase()),
    [options, trimmedVal]
  )

  const handleSelect = (opt: ComboboxOption) => {
    onSelectOption(opt)
    setQuery('')
    setOpen(false)
  }

  const handleKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (!open && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
      setOpen(true)
      return
    }
    if (!open) return
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      if (filtered.length > 0) {
        setHighlightIdx((i) => (i + 1) % filtered.length)
      }
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      if (filtered.length > 0) {
        setHighlightIdx((i) => (i - 1 + filtered.length) % filtered.length)
      }
    } else if (e.key === 'Enter') {
      if (filtered.length > 0 && highlightIdx >= 0 && highlightIdx < filtered.length) {
        e.preventDefault()
        handleSelect(filtered[highlightIdx])
      } else {
        setOpen(false)
      }
    } else if (e.key === 'Escape') {
      e.preventDefault()
      setOpen(false)
    }
  }

  const renderIcon = (kind?: ComboboxOption['icon']) => {
    if (kind === 'node') return <HardDrive className="w-3.5 h-3.5 text-indigo-500 shrink-0" />
    if (kind === 'custom') return <Server className="w-3.5 h-3.5 text-zinc-400 shrink-0" />
    return <Globe className="w-3.5 h-3.5 text-zinc-400 shrink-0" />
  }

  return (
    <div ref={containerRef} className="relative">
      <div
        className={`flex items-center gap-1.5 w-full rounded-lg border border-zinc-200 dark:border-zinc-700 bg-transparent px-2.5 py-1 focus-within:ring-2 focus-within:ring-indigo-500/40 ${
          boundLabel ? 'bg-indigo-50/30 dark:bg-indigo-500/5' : ''
        }`}
      >
        {boundLabel && (
          <span className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-indigo-100 dark:bg-indigo-500/20 text-indigo-700 dark:text-indigo-300 text-[11px] font-medium shrink-0">
            <span className="max-w-[110px] truncate">{boundLabel}</span>
            {onClearBound && (
              <button
                type="button"
                onClick={(e) => {
                  e.stopPropagation()
                  onClearBound()
                  inputRef.current?.focus()
                }}
                title="解除主机绑定，改为手动输入"
                className="hover:text-indigo-900 dark:hover:text-white cursor-pointer"
              >
                <X className="w-3 h-3" />
              </button>
            )}
          </span>
        )}

        <input
          ref={inputRef}
          required={required}
          value={value}
          onFocus={() => {
            setQuery('')
            setOpen(true)
          }}
          onChange={(e) => {
            const v = e.target.value
            if (boundLabel && onClearBound) onClearBound()
            onChangeValue(v)
            setQuery(v)
            setOpen(true)
          }}
          onKeyDown={handleKeyDown}
          placeholder={placeholder}
          autoComplete="off"
          className="flex-1 min-w-0 bg-transparent py-0.5 text-xs font-mono focus:outline-none"
        />

        <button
          type="button"
          tabIndex={-1}
          onClick={() => {
            setOpen((prev) => {
              const next = !prev
              if (next) {
                setQuery('')
                inputRef.current?.focus()
              }
              return next
            })
          }}
          aria-label="展开候选项"
          className="p-0.5 text-zinc-400 hover:text-zinc-700 dark:hover:text-zinc-200 cursor-pointer shrink-0"
        >
          <ChevronDown className={`w-3.5 h-3.5 transition-transform ${open ? 'rotate-180' : ''}`} />
        </button>
      </div>

      {open && (
        <div className="absolute left-0 right-0 mt-1 z-50 rounded-xl border border-zinc-200 dark:border-zinc-700 bg-white dark:bg-zinc-900 shadow-lg overflow-hidden">
          <div className="max-h-60 overflow-y-auto py-1">
            {grouped.length === 0 ? (
              <div className="px-3 py-3 text-[11px] text-zinc-500 text-center">{emptyText}</div>
            ) : (
              grouped.map((g) => (
                <div key={g.name}>
                  <div className="px-2.5 py-1 text-[10px] font-medium uppercase tracking-wider text-zinc-400 bg-zinc-50/80 dark:bg-zinc-950/60 sticky top-0">
                    {g.name}
                  </div>
                  {g.items.map(({ opt, flatIdx }) => {
                    const isHighlighted = flatIdx === highlightIdx
                    const isSelected =
                      (selectedId && opt.id === selectedId) ||
                      (!selectedId && opt.value.toLowerCase() === trimmedVal.toLowerCase())
                    return (
                      <button
                        key={opt.id}
                        type="button"
                        onMouseEnter={() => setHighlightIdx(flatIdx)}
                        onMouseDown={(e) => {
                          // Prevent input blur before click registers
                          e.preventDefault()
                          handleSelect(opt)
                        }}
                        className={`w-full px-2.5 py-1.5 text-left flex items-center justify-between gap-2 text-xs cursor-pointer ${
                          isHighlighted
                            ? 'bg-indigo-50 dark:bg-indigo-500/15 text-indigo-900 dark:text-indigo-100'
                            : 'hover:bg-zinc-50 dark:hover:bg-zinc-800/50'
                        }`}
                      >
                        <div className="flex items-center gap-1.5 min-w-0">
                          {renderIcon(opt.icon)}
                          <span className="font-mono font-medium truncate">{opt.label}</span>
                        </div>
                        <div className="flex items-center gap-1.5 shrink-0 max-w-[52%]">
                          {opt.sublabel && (
                            <span className="text-[11px] text-zinc-400 truncate font-mono">
                              {opt.sublabel}
                            </span>
                          )}
                          {isSelected && <Check className="w-3.5 h-3.5 text-indigo-500 shrink-0" />}
                        </div>
                      </button>
                    )
                  })}
                </div>
              ))
            )}
          </div>

          {customHintPrefix && trimmedVal && !exactMatch && (
            <button
              type="button"
              onMouseDown={(e) => {
                e.preventDefault()
                onChangeValue(trimmedVal)
                setOpen(false)
              }}
              className="w-full px-3 py-2 border-t border-zinc-100 dark:border-zinc-800 bg-zinc-50/70 dark:bg-zinc-950/50 text-left text-[11px] text-indigo-600 dark:text-indigo-400 hover:bg-indigo-50/50 dark:hover:bg-indigo-500/10 cursor-pointer flex items-center justify-between gap-2"
            >
              <span className="truncate">
                {customHintPrefix} <strong className="font-mono">{trimmedVal}</strong>
              </span>
              <span className="text-[10px] text-zinc-400 shrink-0">Enter</span>
            </button>
          )}
        </div>
      )}
    </div>
  )
}
