import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Ellipsis } from 'lucide-react'

export function ActionMenu({
  label,
  children,
  dark,
  above,
}: {
  label: string
  children: ReactNode
  dark?: boolean
  above?: boolean
}) {
  const [open, setOpen] = useState(false)
  const root = useRef<HTMLDivElement>(null)
  const toggle = useRef<HTMLButtonElement>(null)
  useEffect(() => {
    if (!open) return
    const outside = (e: Event) => {
      if (!root.current?.contains(e.target as Node)) setOpen(false)
    }
    document.addEventListener('pointerdown', outside)
    document.addEventListener('focusin', outside)
    return () => {
      document.removeEventListener('pointerdown', outside)
      document.removeEventListener('focusin', outside)
    }
  }, [open])
  return (
    <div
      className="relative shrink-0"
      ref={root}
      onKeyDown={(e) => {
        if (e.key === 'Escape' && open) {
          e.stopPropagation()
          setOpen(false)
          toggle.current?.focus()
        }
      }}
    >
      <button
        ref={toggle}
        type="button"
        title={label}
        aria-label={label}
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className="grid size-8 place-items-center rounded-lg hover:bg-zinc-400/15"
      >
        <Ellipsis className="size-4" />
      </button>
      {open && (
        <div
          onClick={(e) => {
            if ((e.target as HTMLElement).closest('button')) {
              setOpen(false)
              toggle.current?.focus()
            }
          }}
          className={`absolute right-0 z-30 min-w-36 w-max rounded-xl border p-1.5 shadow-lg text-xs [&>button]:flex [&>button]:w-full [&>button]:items-center [&>button]:gap-2 [&>button]:p-2.5 [&>button]:rounded-lg [&>button:hover]:bg-zinc-400/10 ${above ? 'bottom-full mb-2' : 'top-full mt-1'} ${dark ? 'border-slate-700 bg-slate-900 text-white' : 'border-zinc-200 bg-white dark:border-zinc-700 dark:bg-zinc-900'}`}
        >
          {children}
        </div>
      )}
    </div>
  )
}
