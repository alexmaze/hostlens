import { useLayoutEffect, useRef, useState, type RefObject } from 'react'
import { Dialog } from './Dialog'

type Draft = { label: string; save: () => Promise<void>; busy?: boolean }
export type DraftRef = RefObject<Draft | null>

export function useDraft(ref: DraftRef, draft: Draft | null) {
  useLayoutEffect(() => {
    ref.current = draft
    if (!draft) return
    const beforeUnload = (e: BeforeUnloadEvent) => {
      e.preventDefault()
      e.returnValue = true
    }
    window.addEventListener('beforeunload', beforeUnload)
    return () => {
      window.removeEventListener('beforeunload', beforeUnload)
      ref.current = null
    }
  }, [ref, draft])
}

export function useDraftGuard() {
  const draft = useRef<Draft | null>(null)
  const [pending, setPending] = useState<{ label: string; leave: () => void; cancel?: () => void }>()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const guard = (leave: () => void, cancel?: () => void) => {
    if (!draft.current) return leave()
    if (pending || draft.current.busy) return cancel?.()
    setError('')
    setPending({ label: draft.current.label, leave, cancel })
  }
  const close = (leave: boolean) => {
    setPending(undefined)
    if (leave) {
      draft.current = null
      pending?.leave()
    } else pending?.cancel?.()
  }
  const save = async () => {
    setBusy(true)
    setError('')
    try {
      await draft.current?.save()
      close(true)
    } catch (e) {
      setError(e instanceof Error ? e.message : '保存失败，请重试')
    } finally {
      setBusy(false)
    }
  }
  const prompt = pending && (
    <Dialog
      aria-label="有未保存的修改"
      onDismiss={() => !busy && close(false)}
      className="m-auto w-96 max-w-[92vw] space-y-4 rounded-xl bg-white p-5 text-zinc-900 shadow-xl backdrop:bg-black/40 dark:bg-zinc-900 dark:text-zinc-100"
    >
      <h2 className="font-semibold">有未保存的修改</h2>
      <p className="text-sm break-all">{pending.label}。离开前要保存吗？</p>
      {error && (
        <p role="alert" className="text-sm text-rose-500">
          {error}
        </p>
      )}
      <fieldset disabled={busy} className="flex flex-wrap justify-end gap-3 text-sm">
        <button className="p-1" onClick={() => close(false)}>
          取消
        </button>
        <button className="p-1 text-rose-500" onClick={() => close(true)}>
          放弃修改
        </button>
        <button className="rounded-lg bg-indigo-600 px-3 py-2 text-white" onClick={save}>
          {busy ? '保存中…' : '保存并继续'}
        </button>
      </fieldset>
    </Dialog>
  )
  return { draft, guard, prompt }
}
