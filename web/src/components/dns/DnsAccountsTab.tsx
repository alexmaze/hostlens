import { Dialog } from '../Dialog'
import { useCallback, useEffect, useState } from 'react'
import {
  CheckCircle2,
  Cloud,
  Edit3,
  KeyRound,
  Lock,
  Plus,
  RefreshCw,
  ShieldAlert,
  Trash2,
  X,
  XCircle,
} from 'lucide-react'
import { dnsApi, providerLabel } from '../../dns/api'
import type { DnsAccount, DnsAuditEntry, ProviderKind } from '../../dns/types'

interface DnsAccountsTabProps {
  accounts: DnsAccount[]
  globalReadonly: boolean
  onChanged: () => void
}

export function DnsAccountsTab({ accounts, globalReadonly, onChanged }: DnsAccountsTabProps) {
  const [modalOpen, setModalOpen] = useState(false)
  const [editing, setEditing] = useState<DnsAccount | null>(null)
  const [provider, setProvider] = useState<ProviderKind>('aliyun')
  const [name, setName] = useState('')
  const [ak, setAk] = useState('')
  const [sk, setSk] = useState('')
  const [readonly, setReadonly] = useState(false)
  const [saving, setSaving] = useState(false)
  const [verifyingId, setVerifyingId] = useState<string | null>(null)
  const [error, setError] = useState('')

  const openCreate = () => {
    setEditing(null)
    setProvider('aliyun')
    setName('')
    setAk('')
    setSk('')
    setReadonly(false)
    setError('')
    setModalOpen(true)
  }

  const openEdit = (acc: DnsAccount) => {
    setEditing(acc)
    setProvider(acc.provider)
    setName(acc.name)
    setAk('')
    setSk('')
    setReadonly(acc.readonly)
    setError('')
    setModalOpen(true)
  }

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault()
    setSaving(true)
    setError('')
    try {
      if (editing) {
        const body: {
          name?: string
          readonly?: boolean
          accessKeyId?: string
          accessKeySecret?: string
        } = {
          name: name.trim(),
          readonly,
        }
        if (ak.trim()) body.accessKeyId = ak.trim()
        if (sk.trim()) body.accessKeySecret = sk.trim()
        await dnsApi.patchAccount(editing.id, body)
      } else {
        await dnsApi.createAccount({
          provider,
          name: name.trim(),
          accessKeyId: ak.trim(),
          accessKeySecret: sk.trim(),
          readonly,
        })
      }
      setModalOpen(false)
      onChanged()
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存失败')
    } finally {
      setSaving(false)
    }
  }

  const handleVerify = async (id: string) => {
    setVerifyingId(id)
    setError('')
    try {
      await dnsApi.verifyAccount(id)
      onChanged()
    } catch (err) {
      setError(err instanceof Error ? err.message : '校验失败')
      onChanged()
    } finally {
      setVerifyingId(null)
    }
  }

  const handleDelete = async (acc: DnsAccount) => {
    if (!confirm(`确定移除云账号「${acc.name}」？\n仅清除本地缓存与密钥，不会改动云端解析记录。`)) {
      return
    }
    try {
      await dnsApi.deleteAccount(acc.id)
      onChanged()
    } catch (err) {
      setError(err instanceof Error ? err.message : '删除失败')
    }
  }

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h2 className="text-sm font-semibold">云厂商账号</h2>
          <p className="text-xs text-zinc-500 dark:text-zinc-400">
            AK/SK 使用 AES-256-GCM 加密存储于本地 data/dns/，建议使用仅授予 DNS 权限的子账号
          </p>
        </div>
        <button
          type="button"
          onClick={openCreate}
          className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium cursor-pointer"
        >
          <Plus className="w-3.5 h-3.5" />
          添加云账号
        </button>
      </div>

      {globalReadonly && (
        <div className="rounded-lg border border-amber-300 dark:border-amber-500/30 bg-amber-50 dark:bg-amber-500/10 px-3 py-2 text-xs text-amber-800 dark:text-amber-300 flex items-center gap-2">
          <Lock className="w-3.5 h-3.5 shrink-0" />
          当前配置文件已启用全局 DNS 只读模式（dns.readonly: true），所有云端写操作已禁用。
        </div>
      )}

      {error && (
        <div className="rounded-lg border border-rose-300 dark:border-rose-500/30 bg-rose-50 dark:bg-rose-500/10 px-3 py-2 text-xs text-rose-700 dark:text-rose-300">
          {error}
        </div>
      )}

      {accounts.length === 0 ? (
        <div className="rounded-xl border border-dashed border-zinc-300 dark:border-zinc-800 p-10 text-center space-y-2">
          <Cloud className="w-8 h-8 mx-auto text-zinc-400" />
          <div className="text-sm font-medium text-zinc-700 dark:text-zinc-300">尚未接入云账号</div>
          <div className="text-xs text-zinc-500">支持阿里云（云解析 DNS）与腾讯云（DNSPod），同厂商可接入多个账号</div>
          <button
            type="button"
            onClick={openCreate}
            className="mt-2 inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium cursor-pointer"
          >
            <Plus className="w-3.5 h-3.5" />
            立即添加
          </button>
        </div>
      ) : (
        <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
          {accounts.map((acc) => (
            <div
              key={acc.id}
              className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900/50 p-4 space-y-3"
            >
              <div className="flex items-start justify-between gap-2">
                <div className="min-w-0">
                  <div className="flex items-center gap-2 flex-wrap">
                    <span className="font-semibold text-sm truncate">{acc.name}</span>
                    <span
                      className={`px-1.5 py-0.5 rounded text-[11px] font-medium ${
                        acc.provider === 'aliyun'
                          ? 'bg-orange-50 dark:bg-orange-500/15 text-orange-700 dark:text-orange-300'
                          : 'bg-sky-50 dark:bg-sky-500/15 text-sky-700 dark:text-sky-300'
                      }`}
                    >
                      {providerLabel(acc.provider)}
                    </span>
                    {acc.readonly && (
                      <span className="inline-flex items-center gap-0.5 px-1.5 py-0.5 rounded text-[11px] bg-amber-50 dark:bg-amber-500/15 text-amber-700 dark:text-amber-300">
                        <Lock className="w-2.5 h-2.5" />
                        只读
                      </span>
                    )}
                  </div>
                  <div className="mt-1 flex items-center gap-2 text-xs text-zinc-500 font-mono">
                    <KeyRound className="w-3 h-3 shrink-0" />
                    <span>{acc.accessKeyMasked}</span>
                  </div>
                </div>
                <div className="flex items-center gap-1 shrink-0">
                  {acc.status === 'ok' ? (
                    <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] bg-emerald-50 dark:bg-emerald-500/15 text-emerald-700 dark:text-emerald-300">
                      <CheckCircle2 className="w-3 h-3" />
                      正常
                    </span>
                  ) : acc.status === 'invalid' ? (
                    <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] bg-rose-50 dark:bg-rose-500/15 text-rose-700 dark:text-rose-300">
                      <XCircle className="w-3 h-3" />
                      异常
                    </span>
                  ) : (
                    <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] bg-zinc-100 dark:bg-zinc-800 text-zinc-600 dark:text-zinc-400">
                      未校验
                    </span>
                  )}
                </div>
              </div>

              {acc.lastError && (
                <div className="rounded-lg bg-rose-50 dark:bg-rose-500/10 px-2.5 py-1.5 text-[11px] text-rose-600 dark:text-rose-400 flex items-start gap-1.5">
                  <ShieldAlert className="w-3.5 h-3.5 shrink-0 mt-0.5" />
                  <span className="break-all">{acc.lastError}</span>
                </div>
              )}

              <div className="flex items-center justify-between pt-2 border-t border-zinc-100 dark:border-zinc-800/80 text-xs">
                <span className="text-zinc-500">
                  托管域名：<strong className="text-zinc-800 dark:text-zinc-200">{acc.zoneCount}</strong>
                </span>
                <div className="flex items-center gap-1.5">
                  <button
                    type="button"
                    disabled={verifyingId === acc.id}
                    onClick={() => handleVerify(acc.id)}
                    className="inline-flex items-center gap-1 px-2 py-1 rounded-md border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800 text-zinc-700 dark:text-zinc-300 cursor-pointer disabled:opacity-50"
                  >
                    <RefreshCw className={`w-3 h-3 ${verifyingId === acc.id ? 'animate-spin' : ''}`} />
                    校验
                  </button>
                  <button
                    type="button"
                    onClick={() => openEdit(acc)}
                    className="inline-flex items-center gap-1 px-2 py-1 rounded-md border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800 text-zinc-700 dark:text-zinc-300 cursor-pointer"
                  >
                    <Edit3 className="w-3 h-3" />
                    编辑
                  </button>
                  <button
                    type="button"
                    onClick={() => handleDelete(acc)}
                    className="inline-flex items-center gap-1 px-2 py-1 rounded-md border border-rose-200 dark:border-rose-500/30 hover:bg-rose-50 dark:hover:bg-rose-500/15 text-rose-600 dark:text-rose-400 cursor-pointer"
                  >
                    <Trash2 className="w-3 h-3" />
                    移除
                  </button>
                </div>
              </div>
            </div>
          ))}
        </div>
      )}

      {modalOpen && (
        <Dialog aria-label="云账号" onDismiss={() => !saving && setModalOpen(false)} className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4">
          <div className="w-full max-w-md rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 shadow-xl">
            <div className="flex items-center justify-between px-4 py-3 border-b border-zinc-200 dark:border-zinc-800">
              <h3 className="text-sm font-semibold">{editing ? '编辑云账号' : '添加云账号'}</h3>
              <button
                type="button"
                onClick={() => setModalOpen(false)}
                className="p-1 rounded-lg hover:bg-zinc-100 dark:hover:bg-zinc-800 cursor-pointer"
              >
                <X className="w-4 h-4" />
              </button>
            </div>
            <form onSubmit={handleSave} className="p-4 space-y-3 text-xs">
              {!editing && (
                <div>
                  <label className="block text-zinc-500 mb-1">云厂商</label>
                  <div className="grid grid-cols-2 gap-2">
                    {(['aliyun', 'tencent'] as ProviderKind[]).map((p) => (
                      <button
                        key={p}
                        type="button"
                        onClick={() => setProvider(p)}
                        className={`py-2 rounded-lg border font-medium cursor-pointer ${
                          provider === p
                            ? 'border-indigo-500 bg-indigo-50 dark:bg-indigo-500/15 text-indigo-700 dark:text-indigo-300'
                            : 'border-zinc-200 dark:border-zinc-800 hover:bg-zinc-50 dark:hover:bg-zinc-800/50'
                        }`}
                      >
                        {providerLabel(p)}
                      </button>
                    ))}
                  </div>
                </div>
              )}

              <div>
                <label className="block text-zinc-500 mb-1">账号别名</label>
                <input
                  required
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  placeholder="例如：个人阿里云 / 业务腾讯云"
                  className="w-full rounded-lg border border-zinc-200 dark:border-zinc-700 bg-transparent px-3 py-1.5 focus:outline-none focus:ring-2 focus:ring-indigo-500/40"
                />
              </div>

              <div>
                <label className="block text-zinc-500 mb-1">
                  {provider === 'aliyun' ? 'AccessKey ID' : 'SecretId'}
                  {editing && <span className="text-zinc-400 ml-1">（留空保持不变）</span>}
                </label>
                <input
                  required={!editing}
                  value={ak}
                  onChange={(e) => setAk(e.target.value)}
                  placeholder={editing ? editing.accessKeyMasked : '输入 AccessKey ID / SecretId'}
                  className="w-full rounded-lg border border-zinc-200 dark:border-zinc-700 bg-transparent px-3 py-1.5 font-mono focus:outline-none focus:ring-2 focus:ring-indigo-500/40"
                />
              </div>

              <div>
                <label className="block text-zinc-500 mb-1">
                  {provider === 'aliyun' ? 'AccessKey Secret' : 'SecretKey'}
                  {editing && <span className="text-zinc-400 ml-1">（留空保持不变）</span>}
                </label>
                <input
                  type="password"
                  required={!editing}
                  value={sk}
                  onChange={(e) => setSk(e.target.value)}
                  placeholder={editing ? '••••••••' : '输入密钥 Secret（不会回显）'}
                  className="w-full rounded-lg border border-zinc-200 dark:border-zinc-700 bg-transparent px-3 py-1.5 font-mono focus:outline-none focus:ring-2 focus:ring-indigo-500/40"
                />
              </div>

              <label className="flex items-center gap-2 pt-1 cursor-pointer select-none">
                <input
                  type="checkbox"
                  checked={readonly}
                  onChange={(e) => setReadonly(e.target.checked)}
                  className="rounded border-zinc-300 text-indigo-600"
                />
                <span>只读模式（仅同步查看，禁止通过控制台修改云端解析）</span>
              </label>

              {error && (
                <div className="rounded-lg bg-rose-50 dark:bg-rose-500/10 px-3 py-2 text-rose-600 dark:text-rose-400">
                  {error}
                </div>
              )}

              <div className="flex justify-end gap-2 pt-2">
                <button
                  type="button"
                  onClick={() => setModalOpen(false)}
                  className="px-3 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800 cursor-pointer"
                >
                  取消
                </button>
                <button
                  type="submit"
                  disabled={saving}
                  className="px-3 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white font-medium cursor-pointer disabled:opacity-50"
                >
                  {saving ? '校验并保存...' : '保存'}
                </button>
              </div>
            </form>
          </div>
        </Dialog>
      )}
    </div>
  )
}

export function DnsAuditTab({ refreshTick }: { refreshTick: number }) {
  const [failed, setFailed] = useState(false)
  const [items, setItems] = useState<DnsAuditEntry[]>([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(1)
  const [loading, setLoading] = useState(false)
  const [expandedId, setExpandedId] = useState<string | null>(null)

  const load = useCallback(async (p: number) => {
    setLoading(true)
    try {
      const res = await dnsApi.listAudit({ page: p, pageSize: 30 })
      setFailed(false)
      setItems(res.items || [])
      setTotal(res.total || 0)
    } catch {
      setFailed(true)
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    load(page)
  }, [load, page, refreshTick])

  const actionLabel = (action: string) => {
    switch (action) {
      case 'record.create':
        return '新增记录'
      case 'record.update':
        return '修改记录'
      case 'record.delete':
        return '删除记录'
      case 'record.status':
        return '切换状态'
      default:
        return action
    }
  }

  return (
    <div className="space-y-3">
      <div className="flex items-center justify-between">
        <div>
          <h2 className="text-sm font-semibold">DNS 变更记录</h2>
          <p className="text-xs text-zinc-500 dark:text-zinc-400">
            记录所有云端解析写操作、变更前后快照及云厂商 RequestId（共 {total} 条）
          </p>
        </div>
        <button
          type="button"
          onClick={() => load(page)}
          className="shrink-0 inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-100 dark:hover:bg-zinc-800 text-xs cursor-pointer"
        >
          <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} />
          刷新
        </button>
      </div>

      {failed ? <p className="notice">变更记录加载失败，请刷新重试</p> : items.length === 0 ? (
        <div className="rounded-xl border border-dashed border-zinc-300 dark:border-zinc-800 p-8 text-center text-xs text-zinc-500">
          暂无变更记录
        </div>
      ) : (
        <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 overflow-hidden bg-white dark:bg-zinc-900/50">
          <div className="divide-y divide-zinc-200 dark:divide-zinc-800 text-xs">
            {items.map((item) => {
              const isOpen = expandedId === item.id
              return (
                <div key={item.id} className="p-3 hover:bg-zinc-50 dark:hover:bg-zinc-800/30">
                  <div
                    className="flex flex-wrap items-center justify-between gap-2 cursor-pointer"
                    onClick={() => setExpandedId(isOpen ? null : item.id)}
                  >
                    <div className="flex items-center gap-2 min-w-0">
                      <span
                        className={`px-1.5 py-0.5 rounded font-medium ${
                          item.result === 'ok'
                            ? 'bg-emerald-50 dark:bg-emerald-500/15 text-emerald-700 dark:text-emerald-300'
                            : 'bg-rose-50 dark:bg-rose-500/15 text-rose-700 dark:text-rose-300'
                        }`}
                      >
                        {item.result === 'ok' ? '成功' : '失败'}
                      </span>
                      <span className="font-medium text-zinc-800 dark:text-zinc-200">
                        {actionLabel(item.action)}
                      </span>
                      <span className="font-mono text-indigo-600 dark:text-indigo-400">
                        {item.zoneName}
                      </span>
                      {item.requestId && (
                        <span className="text-[11px] text-zinc-400 font-mono hidden sm:inline">
                          req: {item.requestId}
                        </span>
                      )}
                    </div>
                    <span className="text-[11px] text-zinc-500 font-mono">
                      {new Date(item.createdAt).toLocaleString()}
                    </span>
                  </div>
                  {item.errorMessage && (
                    <div className="mt-1 text-rose-600 dark:text-rose-400">{item.errorMessage}</div>
                  )}
                  {isOpen && (
                    <div className="mt-2 grid grid-cols-1 md:grid-cols-2 gap-2 pt-2 border-t border-zinc-100 dark:border-zinc-800">
                      <div>
                        <div className="text-[11px] text-zinc-400 mb-1">变更前 (Before)</div>
                        <pre className="p-2 rounded bg-zinc-50 dark:bg-zinc-950 overflow-x-auto text-[11px]">
                          {item.before ? JSON.stringify(item.before, null, 2) : '—'}
                        </pre>
                      </div>
                      <div>
                        <div className="text-[11px] text-zinc-400 mb-1">变更后 (After)</div>
                        <pre className="p-2 rounded bg-zinc-50 dark:bg-zinc-950 overflow-x-auto text-[11px]">
                          {item.after ? JSON.stringify(item.after, null, 2) : '—'}
                        </pre>
                      </div>
                    </div>
                  )}
                </div>
              )
            })}
          </div>
        </div>
      )}

      {total > 30 && (
        <div className="flex items-center justify-end gap-2 text-xs">
          <button
            type="button"
            disabled={page <= 1}
            onClick={() => setPage((p) => p - 1)}
            className="px-2.5 py-1 rounded border border-zinc-200 dark:border-zinc-800 disabled:opacity-40 cursor-pointer"
          >
            上一页
          </button>
          <span className="text-zinc-500">
            第 {page} / {Math.ceil(total / 30)} 页
          </span>
          <button
            type="button"
            disabled={page * 30 >= total}
            onClick={() => setPage((p) => p + 1)}
            className="px-2.5 py-1 rounded border border-zinc-200 dark:border-zinc-800 disabled:opacity-40 cursor-pointer"
          >
            下一页
          </button>
        </div>
      )}
    </div>
  )
}
