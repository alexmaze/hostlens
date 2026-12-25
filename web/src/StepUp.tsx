import { createRoot } from 'react-dom/client'
import { useEffect, useRef, useState } from 'react'
import { ShieldCheck } from 'lucide-react'

const labels: Record<string, string> = {
  credential: '轮换凭据', delete: '删除节点', enrollment: '重发注册码', revoke: '撤销凭据',
  files: '修改文件', config: '修改配置', policy: '修改节点权限策略', create: '创建节点', terminal: '打开终端',
  xray: '管理 Xray', upgrade: '升级程序', batch: '批量升级',
}

async function verify(action: string, target: string, code = '') {
  const response = await fetch('/api/auth/step-up', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ action, target, code }),
  })
  if (response.status === 428) return false
  if (!response.ok) throw new Error((await response.json()).error || '验证失败，请重新登录')
  return true
}

function Challenge({action, target, done}: {action: string; target: string; done: (ok: boolean) => void}) {
  const ref = useRef<HTMLDialogElement>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  useEffect(() => { ref.current?.showModal() }, [])
  return <dialog ref={ref} onCancel={() => done(false)}
    className="m-auto w-96 max-w-[90vw] rounded-2xl bg-white p-6 text-zinc-900 shadow-xl backdrop:bg-black/50 dark:bg-zinc-900 dark:text-zinc-100">
    <form className="space-y-4" onSubmit={async e => {
      e.preventDefault()
      const input = e.currentTarget.elements.namedItem('code') as HTMLInputElement
      setBusy(true)
      try {
        if (await verify(action, target, input.value)) done(true)
      } catch (err) {
        setError((err as Error).message)
        input.value = ''
        input.focus()
      } finally { setBusy(false) }
    }}>
      <h2 className="flex items-center gap-2 font-semibold"><ShieldCheck className="size-5 text-indigo-500"/>安全验证</h2>
      <p className="break-all text-sm">{labels[action] || action} · {target}</p>
      <label className="block text-sm">输入验证器中未使用的 6 位动态码
        <input required autoFocus name="code" inputMode="numeric" autoComplete="one-time-code" maxLength={6}
          pattern="[0-9]{6}" className="mt-2 w-full rounded-lg border border-zinc-400 p-3 text-center font-mono text-xl tracking-[0.4em]"/>
      </label>
      {error && <p role="alert" className="text-sm text-red-500">{error}</p>}
      <div className="flex justify-end gap-3 text-sm">
        <button type="button" onClick={() => done(false)}>取消</button>
        <button disabled={busy} className="rounded-lg bg-indigo-600 px-4 py-2 text-white disabled:opacity-50">确认</button>
      </div>
    </form>
  </dialog>
}

const pending = new Map<string, Promise<void>>()
export function ensureGrant(action: string, target: string): Promise<void> {
  const key = JSON.stringify([action, target])
  const previous = pending.get(key)
  if (previous) return previous
  const promise = verify(action, target).then(ok => {
    if (ok) return
    return new Promise<void>((resolve, reject) => {
      const node = document.body.appendChild(document.createElement('div'))
      const root = createRoot(node)
      root.render(<Challenge action={action} target={target} done={success => {
        root.unmount()
        node.remove()
        if (success) resolve()
        else reject(new Error('已取消安全验证'))
      }} />)
    })
  }).finally(() => pending.delete(key))
  pending.set(key, promise)
  return promise
}
