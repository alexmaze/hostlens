import { Dialog } from './Dialog'
import { useEffect, useState, type FormEvent } from 'react'
import QRCode from 'qrcode'
import {
  Check,
  Copy,
  History,
  KeyRound,
  Laptop,
  LogOut,
  RefreshCw,
  Shield,
  ShieldAlert,
  ShieldCheck,
  Trash2,
  X,
} from 'lucide-react'
import { api, formatRelativeTime } from '../api'
import type { AuthAuditEvent, AuthSessionView, AuthStatus } from '../types'

interface SecurityModalProps {
  open: boolean
  authStatus: AuthStatus
  onClose: () => void
  guard: (leave: () => void) => void
  onLoggedOut: () => void
  onAuthStatusChanged: () => Promise<void>
}

type SecurityTab = 'sessions' | 'password' | 'totp' | 'audit'

const EVENT_LABELS: Record<string, { label: string; tone: 'ok' | 'warn' | 'err' | 'info' }> = {
  login_success: { label: '登录成功', tone: 'ok' },
  totp_bound: { label: '绑定 2FA', tone: 'ok' },
  login_failed: { label: '密码错误', tone: 'err' },
  totp_failed: { label: '2FA 失败', tone: 'err' },
  password_change_failed: { label: '改密失败', tone: 'err' },
  recovery_code_used: { label: '使用恢复码', tone: 'warn' },
  recovery_codes_regenerated: { label: '重置恢复码', tone: 'warn' },
  totp_reset: { label: '更换 2FA', tone: 'warn' },
  password_changed: { label: '修改密码', tone: 'warn' },
  session_revoked: { label: '注销会话', tone: 'info' },
  logout: { label: '退出登录', tone: 'info' },
  cli_init: { label: 'CLI 初始化', tone: 'info' },
  cli_reset_password: { label: 'CLI 改密', tone: 'warn' },
  cli_reset_2fa: { label: 'CLI 重置 2FA', tone: 'warn' },
  cli_revoke_sessions: { label: 'CLI 踢出全部', tone: 'warn' },
  terminal_open: { label: '打开终端', tone: 'info' },
  terminal_close: { label: '关闭终端', tone: 'info' },
}

export function SecurityModal({
  open,
  authStatus,
  onClose,
  onLoggedOut, guard,
  onAuthStatusChanged,
}: SecurityModalProps) {
  const [tab, setTab] = useState<SecurityTab>('sessions')

  // Sessions
  const [sessions, setSessions] = useState<AuthSessionView[]>([])
  const [loadingSessions, setLoadingSessions] = useState(false)

  // Audit
  const [events, setEvents] = useState<AuthAuditEvent[]>([])
  const [loadingAudit, setLoadingAudit] = useState(false)

  // Change password
  const [curPass, setCurPass] = useState('')
  const [curTotp, setCurTotp] = useState('')
  const [newPass, setNewPass] = useState('')
  const [confirmPass, setConfirmPass] = useState('')
  const [passMsg, setPassMsg] = useState<{ type: 'ok' | 'err'; text: string } | null>(null)
  const [submittingPass, setSubmittingPass] = useState(false)

  // 2FA & Recovery codes
  const [totpPass, setTotpPass] = useState('')
  const [totpCode, setTotpCode] = useState('')
  const [newRecoveryCodes, setNewRecoveryCodes] = useState<string[] | null>(null)
  const [rebindSecret, setRebindSecret] = useState('')
  const [rebindQR, setRebindQR] = useState('')
  const [rebindNewCode, setRebindNewCode] = useState('')
  const [totpMsg, setTotpMsg] = useState<{ type: 'ok' | 'err'; text: string } | null>(null)
  const [submittingTotp, setSubmittingTotp] = useState(false)
  const [copiedCodes, setCopiedCodes] = useState(false)

  const [loadError, setLoadError] = useState('')
  const loadSessions = async () => {
    setLoadError('')
    setLoadingSessions(true)
    try {
      const res = await api.authListSessions()
      setSessions(res.sessions || [])
    } catch {
      setLoadError('操作失败，请重试')
    } finally {
      setLoadingSessions(false)
    }
  }

  const loadAudit = async () => {
    setLoadError('')
    setLoadingAudit(true)
    try {
      const res = await api.authAudit(100)
      setEvents(res.events || [])
    } catch {
      setLoadError('操作失败，请重试')
    } finally {
      setLoadingAudit(false)
    }
  }

  useEffect(() => {
    if (!open) return
    setLoadError('')
    if (tab === 'sessions') loadSessions()
    if (tab === 'audit') loadAudit()
  }, [open, tab])

  if (!open) return null

  const handleRevokeSession = async (s: AuthSessionView) => {
    try {
      await api.authRevokeSession(s.id)
      if (s.current) {
        onLoggedOut()
      } else {
        await loadSessions()
      }
    } catch {
      setLoadError('操作失败，请重试')
    }
  }

  const handleRevokeOthers = async () => {
    try {
      await api.authRevokeOtherSessions()
      await loadSessions()
    } catch {
      setLoadError('操作失败，请重试')
    }
  }

  const handleChangePassword = async (e: FormEvent) => {
    e.preventDefault()
    setPassMsg(null)
    if (newPass.length < 8) {
      setPassMsg({ type: 'err', text: '新密码长度至少需要 8 位' })
      return
    }
    if (newPass !== confirmPass) {
      setPassMsg({ type: 'err', text: '两次输入的新密码不一致' })
      return
    }
    setSubmittingPass(true)
    try {
      await api.authChangePassword(curPass, curTotp.trim(), newPass)
      setCurPass('')
      setCurTotp('')
      setNewPass('')
      setConfirmPass('')
      setPassMsg({ type: 'ok', text: '密码已更新，其他设备会话已自动注销。' })
      await loadSessions()
    } catch (err) {
      setPassMsg({ type: 'err', text: err instanceof Error ? err.message : '修改密码失败' })
    } finally {
      setSubmittingPass(false)
    }
  }

  const handleRegenerateCodes = async () => {
    setTotpMsg(null)
    if (!totpPass || !totpCode.trim()) {
      setTotpMsg({ type: 'err', text: '请输入当前密码和 6 位动态验证码' })
      return
    }
    setSubmittingTotp(true)
    try {
      const res = await api.authRegenerateRecoveryCodes(totpPass, totpCode.trim())
      setNewRecoveryCodes(res.recovery_codes)
      setTotpPass('')
      setTotpCode('')
      setTotpMsg({ type: 'ok', text: '已生成新的 10 组恢复码，旧恢复码已全部作废。' })
      await onAuthStatusChanged()
    } catch (err) {
      setTotpMsg({ type: 'err', text: err instanceof Error ? err.message : '操作失败' })
    } finally {
      setSubmittingTotp(false)
    }
  }

  const handleStartRebind = async () => {
    setTotpMsg(null)
    if (!totpPass || !totpCode.trim()) {
      setTotpMsg({ type: 'err', text: '请输入当前密码和当前认证器 6 位动态码' })
      return
    }
    setSubmittingTotp(true)
    try {
      const res = await api.authRebindTOTPStart(totpPass, totpCode.trim())
      setRebindSecret(res.secret)
      const qr = await QRCode.toDataURL(res.otpauth_uri, {
        width: 200,
        margin: 2,
        color: { dark: '#09090b', light: '#ffffff' },
      })
      setRebindQR(qr)
      setTotpPass('')
      setTotpCode('')
      setRebindNewCode('')
    } catch (err) {
      setTotpMsg({ type: 'err', text: err instanceof Error ? err.message : '验证失败' })
    } finally {
      setSubmittingTotp(false)
    }
  }

  const handleConfirmRebind = async (e: FormEvent) => {
    e.preventDefault()
    setTotpMsg(null)
    setSubmittingTotp(true)
    try {
      const res = await api.authRebindTOTPConfirm(rebindNewCode.trim())
      setNewRecoveryCodes(res.recovery_codes)
      setRebindSecret('')
      setRebindQR('')
      setRebindNewCode('')
      setTotpMsg({ type: 'ok', text: '2FA 密钥已更换，新恢复码已生成，其他设备会话已注销。' })
      await onAuthStatusChanged()
    } catch (err) {
      setTotpMsg({ type: 'err', text: err instanceof Error ? err.message : '确认更换失败' })
    } finally {
      setSubmittingTotp(false)
    }
  }

  const tabs: { id: SecurityTab; label: string; icon: typeof Shield }[] = [
    { id: 'sessions', label: '活跃设备', icon: Laptop },
    { id: 'password', label: '修改密码', icon: KeyRound },
    { id: 'totp', label: '2FA 与恢复码', icon: ShieldCheck },
    { id: 'audit', label: '安全审计', icon: History },
  ]

  return (
    <Dialog aria-label="账号与安全设置" onDismiss={() => onClose()} className="fixed inset-0 z-50 flex items-center justify-center p-3 sm:p-4 bg-black/50 backdrop-blur-[2px]">
      <div className="w-full max-w-2xl max-h-[88dvh] flex flex-col rounded-2xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 shadow-2xl overflow-hidden">
        {/* Header */}
        <div className="px-4 py-3 border-b border-zinc-200 dark:border-zinc-800 flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2.5">
            <div className="w-8 h-8 rounded-lg bg-indigo-600/10 dark:bg-indigo-500/15 text-indigo-600 dark:text-indigo-400 flex items-center justify-center">
              <Shield className="w-4 h-4" />
            </div>
            <div>
              <h2 className="text-sm font-semibold">账号与安全设置</h2>
              <p className="text-[11px] text-zinc-500 dark:text-zinc-400">
                当前管理员: <span className="font-mono">{authStatus.username}</span> · 2FA 已启用 ·
                剩余恢复码 {authStatus.remaining_recovery_codes ?? 0} 个
              </p>
            </div>
          </div>
          <div className="flex shrink-0 items-center whitespace-nowrap ml-auto gap-2">
            <button
              onClick={() => guard(async () => {
                try {
                  await api.authLogout()
                  onLoggedOut()
                } catch {
                  setLoadError('退出登录失败，请重试')
                }
              })}
              className="px-2.5 py-1.5 rounded-lg border border-rose-200 dark:border-rose-500/30 text-rose-600 dark:text-rose-400 hover:bg-rose-50 dark:hover:bg-rose-500/10 text-xs font-medium flex items-center gap-1.5 cursor-pointer"
            >
              <LogOut className="w-3.5 h-3.5" />
              <span>退出登录</span>
            </button>
            <button
              onClick={onClose}
              aria-label="关闭"
              className="p-1.5 rounded-lg text-zinc-500 hover:bg-zinc-100 dark:hover:bg-zinc-800 cursor-pointer"
            >
              <X className="w-4 h-4" />
            </button>
          </div>
        </div>

        {loadError && <p role="alert" className="notice">{loadError}</p>}
        {/* Tabs */}
        <div className="px-3 pt-2 border-b border-zinc-200 dark:border-zinc-800 grid grid-cols-2 sm:flex items-center gap-1">
          {tabs.map((t) => {
            const Icon = t.icon
            const active = tab === t.id
            return (
              <button
                key={t.id}
                onClick={() => setTab(t.id)}
                className={`px-3 py-2 text-xs font-medium border-b-2 flex items-center gap-1.5 transition-colors whitespace-nowrap cursor-pointer ${
                  active
                    ? 'border-indigo-600 text-indigo-600 dark:text-indigo-400'
                    : 'border-transparent text-zinc-500 hover:text-zinc-800 dark:hover:text-zinc-200'
                }`}
              >
                <Icon className="w-3.5 h-3.5" />
                <span>{t.label}</span>
              </button>
            )
          })}
        </div>

        {/* Body */}
        <div className="flex-1 overflow-y-auto p-5 space-y-4">
          {tab === 'sessions' && (
            <div className="space-y-3">
              <div className="flex items-center justify-between gap-2">
                <p className="text-xs text-zinc-500 dark:text-zinc-400">
                  共 {sessions.length} 个活跃会话（Hub 重启后保持有效）
                </p>
                <div className="flex items-center gap-2">
                  <button
                    onClick={loadSessions}
                    className="shrink-0 whitespace-nowrap px-2.5 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800 text-xs flex items-center gap-1 cursor-pointer"
                  >
                    <RefreshCw className={`w-3 h-3 ${loadingSessions ? 'animate-spin' : ''}`} />
                    <span>刷新</span>
                  </button>
                  {sessions.length > 1 && (
                    <button
                      onClick={handleRevokeOthers}
                      className="px-2.5 py-1.5 rounded-lg bg-rose-50 dark:bg-rose-500/10 border border-rose-200 dark:border-rose-500/25 text-rose-600 dark:text-rose-400 hover:bg-rose-100 dark:hover:bg-rose-500/20 text-xs font-medium cursor-pointer"
                    >
                      注销其他所有设备
                    </button>
                  )}
                </div>
              </div>

              <div className="space-y-2">
                {sessions.map((s) => (
                  <div
                    key={s.id}
                    className="p-3.5 rounded-xl border border-zinc-200 dark:border-zinc-800 bg-zinc-50/70 dark:bg-zinc-950/60 flex items-start justify-between gap-3"
                  >
                    <div className="min-w-0 space-y-1 text-xs">
                      <div className="flex items-center gap-2 flex-wrap">
                        <span className="font-mono font-medium text-zinc-900 dark:text-zinc-100">
                          {s.ip || '未知 IP'}
                        </span>
                        {s.current && (
                          <span className="px-1.5 py-0.5 rounded-md bg-emerald-100 dark:bg-emerald-500/20 text-emerald-700 dark:text-emerald-300 text-[10px] font-medium">
                            当前设备
                          </span>
                        )}
                        <span className="px-1.5 py-0.5 rounded-md bg-zinc-200/70 dark:bg-zinc-800 text-zinc-600 dark:text-zinc-400 text-[10px]">
                          {s.remember_me ? '记住设备 (30天)' : '标准会话 (24小时)'}
                        </span>
                      </div>
                      <div className="text-[11px] text-zinc-500 dark:text-zinc-400 truncate max-w-md" title={s.user_agent}>
                        {s.user_agent || 'Unknown User-Agent'}
                      </div>
                      <div className="text-[11px] text-zinc-400 flex items-center gap-3 flex-wrap">
                        <span>登录于 {formatRelativeTime(s.created_at)}</span>
                        <span>最近活跃 {formatRelativeTime(s.last_seen_at)}</span>
                      </div>
                    </div>
                    <button
                      onClick={() => handleRevokeSession(s)}
                      className="p-2 rounded-lg text-zinc-400 hover:text-rose-600 hover:bg-rose-50 dark:hover:bg-rose-500/10 shrink-0 cursor-pointer"
                      title={s.current ? '退出当前会话' : '踢出该设备'}
                    >
                      <Trash2 className="w-4 h-4" />
                    </button>
                  </div>
                ))}
              </div>
            </div>
          )}

          {tab === 'password' && (
            <form onSubmit={handleChangePassword} className="space-y-3.5 max-w-md">
              <div className="space-y-1">
                <label className="block text-xs font-medium text-zinc-700 dark:text-zinc-300">
                  当前密码
                </label>
                <input
                  type="password"
                  required
                  value={curPass}
                  onChange={(e) => setCurPass(e.target.value)}
                  className="w-full px-3 py-2 text-sm rounded-lg border border-zinc-200 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-950"
                />
              </div>

              <div className="space-y-1">
                <label className="block text-xs font-medium text-zinc-700 dark:text-zinc-300">
                  当前 2FA 6 位动态码
                </label>
                <input
                  type="text"
                  inputMode="numeric"
                  required
                  value={curTotp}
                  onChange={(e) => setCurTotp(e.target.value)}
                  placeholder="123456"
                  className="w-full px-3 py-2 text-sm font-mono rounded-lg border border-zinc-200 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-950"
                />
              </div>

              <div className="space-y-1">
                <label className="block text-xs font-medium text-zinc-700 dark:text-zinc-300">
                  新密码（至少 8 位）
                </label>
                <input
                  type="password"
                  required
                  value={newPass}
                  onChange={(e) => setNewPass(e.target.value)}
                  className="w-full px-3 py-2 text-sm rounded-lg border border-zinc-200 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-950"
                />
              </div>

              <div className="space-y-1">
                <label className="block text-xs font-medium text-zinc-700 dark:text-zinc-300">
                  确认新密码
                </label>
                <input
                  type="password"
                  required
                  value={confirmPass}
                  onChange={(e) => setConfirmPass(e.target.value)}
                  className="w-full px-3 py-2 text-sm rounded-lg border border-zinc-200 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-950"
                />
              </div>

              {passMsg && (
                <div
                  className={`p-3 rounded-lg text-xs border ${
                    passMsg.type === 'ok'
                      ? 'bg-emerald-50 dark:bg-emerald-500/10 border-emerald-200 dark:border-emerald-500/25 text-emerald-700 dark:text-emerald-300'
                      : 'bg-rose-50 dark:bg-rose-500/10 border-rose-200 dark:border-rose-500/25 text-rose-700 dark:text-rose-300'
                  }`}
                >
                  {passMsg.text}
                </div>
              )}

              <button
                type="submit"
                disabled={submittingPass}
                className="px-4 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-700 disabled:opacity-50 text-white text-xs font-medium cursor-pointer"
              >
                {submittingPass ? '保存中...' : '确认修改密码'}
              </button>
            </form>
          )}

          {tab === 'totp' && (
            <div className="space-y-4">
              {newRecoveryCodes && (
                <div className="p-4 rounded-xl bg-amber-50 dark:bg-amber-500/10 border border-amber-200 dark:border-amber-500/25 space-y-3">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-xs font-semibold text-amber-800 dark:text-amber-300 flex items-center gap-1.5">
                      <ShieldAlert className="w-4 h-4" />
                      新的一次性恢复码（仅展示一次，请立即保存）
                    </span>
                    <button
                      onClick={async () => {
                        await navigator.clipboard.writeText(newRecoveryCodes.join('\n'))
                        setCopiedCodes(true)
                        setTimeout(() => setCopiedCodes(false), 1800)
                      }}
                      className="px-2 py-1 rounded-md bg-white dark:bg-zinc-900 border border-zinc-200 dark:border-zinc-700 text-[11px] flex items-center gap-1 cursor-pointer"
                    >
                      {copiedCodes ? (
                        <>
                          <Check className="w-3 h-3 text-emerald-500" />
                          <span>已复制</span>
                        </>
                      ) : (
                        <>
                          <Copy className="w-3 h-3" />
                          <span>复制全部</span>
                        </>
                      )}
                    </button>
                  </div>
                  <div className="grid grid-cols-2 sm:grid-cols-5 gap-1.5 font-mono text-xs text-center">
                    {newRecoveryCodes.map((c) => (
                      <div
                        key={c}
                        className="py-1 px-1.5 rounded bg-white dark:bg-zinc-900 border border-zinc-200/70 dark:border-zinc-800 select-all"
                      >
                        {c}
                      </div>
                    ))}
                  </div>
                </div>
              )}

              {rebindSecret ? (
                <form onSubmit={handleConfirmRebind} className="space-y-4 max-w-md">
                  <div className="text-xs text-zinc-600 dark:text-zinc-400">
                    请使用新设备扫描下方二维码，然后输入新认证器生成的 6 位动态码完成更换：
                  </div>
                  <div className="flex items-center gap-4">
                    {rebindQR && (
                      <div className="p-2 bg-white rounded-xl border border-zinc-200 shrink-0">
                        <img src={rebindQR} alt="New TOTP QR" className="w-36 h-36" />
                      </div>
                    )}
                    <div className="space-y-1 text-xs min-w-0">
                      <div className="text-zinc-500">手动输入密钥：</div>
                      <div className="font-mono break-all bg-zinc-100 dark:bg-zinc-950 p-2 rounded-lg border border-zinc-200 dark:border-zinc-800 select-all">
                        {rebindSecret}
                      </div>
                    </div>
                  </div>
                  <div className="space-y-1">
                    <label className="block text-xs font-medium">新认证器 6 位动态码</label>
                    <input
                      type="text"
                      inputMode="numeric"
                      required
                      value={rebindNewCode}
                      onChange={(e) => setRebindNewCode(e.target.value)}
                      placeholder="000000"
                      className="w-full px-3 py-2 text-sm font-mono rounded-lg border border-zinc-200 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-950"
                    />
                  </div>
                  <div className="flex items-center gap-2">
                    <button
                      type="submit"
                      disabled={submittingTotp}
                      className="px-4 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-700 text-white text-xs font-medium cursor-pointer"
                    >
                      {submittingTotp ? '确认中...' : '确认更换 2FA'}
                    </button>
                    <button
                      type="button"
                      onClick={() => {
                        setRebindSecret('')
                        setRebindQR('')
                      }}
                      className="px-3 py-2 rounded-lg border border-zinc-200 dark:border-zinc-700 text-xs cursor-pointer"
                    >
                      取消
                    </button>
                  </div>
                </form>
              ) : (
                <div className="space-y-3.5 max-w-md">
                  <p className="text-xs text-zinc-500 dark:text-zinc-400">
                    执行以下敏感操作前需二次验证当前密码与 2FA 动态码：
                  </p>
                  <div className="space-y-1">
                    <label className="block text-xs font-medium">当前密码</label>
                    <input
                      type="password"
                      value={totpPass}
                      onChange={(e) => setTotpPass(e.target.value)}
                      className="w-full px-3 py-2 text-sm rounded-lg border border-zinc-200 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-950"
                    />
                  </div>
                  <div className="space-y-1">
                    <label className="block text-xs font-medium">当前 2FA 6 位动态码</label>
                    <input
                      type="text"
                      inputMode="numeric"
                      value={totpCode}
                      onChange={(e) => setTotpCode(e.target.value)}
                      placeholder="123456"
                      className="w-full px-3 py-2 text-sm font-mono rounded-lg border border-zinc-200 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-950"
                    />
                  </div>
                  <div className="flex items-center gap-2 flex-wrap pt-1">
                    <button
                      type="button"
                      disabled={submittingTotp}
                      onClick={handleRegenerateCodes}
                      className="px-3.5 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-700 disabled:opacity-50 text-white text-xs font-medium cursor-pointer"
                    >
                      重新生成恢复码
                    </button>
                    <button
                      type="button"
                      disabled={submittingTotp}
                      onClick={handleStartRebind}
                      className="px-3.5 py-2 rounded-lg border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800 text-xs font-medium cursor-pointer"
                    >
                      更换 2FA 认证器
                    </button>
                  </div>
                </div>
              )}

              {totpMsg && (
                <div
                  className={`p-3 rounded-lg text-xs border ${
                    totpMsg.type === 'ok'
                      ? 'bg-emerald-50 dark:bg-emerald-500/10 border-emerald-200 dark:border-emerald-500/25 text-emerald-700 dark:text-emerald-300'
                      : 'bg-rose-50 dark:bg-rose-500/10 border-rose-200 dark:border-rose-500/25 text-rose-700 dark:text-rose-300'
                  }`}
                >
                  {totpMsg.text}
                </div>
              )}
            </div>
          )}

          {tab === 'audit' && (
            <div className="space-y-3">
              <div className="flex items-center justify-between">
                <p className="text-xs text-zinc-500 dark:text-zinc-400">
                  最近 {events.length} 条登录与安全变更记录
                </p>
                <button
                  onClick={loadAudit}
                  className="shrink-0 whitespace-nowrap px-2.5 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800 text-xs flex items-center gap-1 cursor-pointer"
                >
                  <RefreshCw className={`w-3 h-3 ${loadingAudit ? 'animate-spin' : ''}`} />
                  <span>刷新</span>
                </button>
              </div>
              <div className="divide-y divide-zinc-200/70 dark:divide-zinc-800 border border-zinc-200 dark:border-zinc-800 rounded-xl overflow-hidden">
                {events.length === 0 ? (
                  <div className="p-6 text-center text-xs text-zinc-400">暂无安全审计记录</div>
                ) : (
                  events.map((ev) => {
                    const meta = EVENT_LABELS[ev.event] || { label: ev.event, tone: 'info' }
                    const badgeCls =
                      meta.tone === 'ok'
                        ? 'bg-emerald-100 dark:bg-emerald-500/20 text-emerald-700 dark:text-emerald-300'
                        : meta.tone === 'err'
                          ? 'bg-rose-100 dark:bg-rose-500/20 text-rose-700 dark:text-rose-300'
                          : meta.tone === 'warn'
                            ? 'bg-amber-100 dark:bg-amber-500/20 text-amber-700 dark:text-amber-300'
                            : 'bg-zinc-100 dark:bg-zinc-800 text-zinc-600 dark:text-zinc-300'
                    return (
                      <div key={ev.id} className="p-3 bg-white dark:bg-zinc-950/40 text-xs space-y-1">
                        <div className="flex items-center justify-between gap-2 flex-wrap">
                          <div className="flex items-center gap-2">
                            <span className={`px-1.5 py-0.5 rounded text-[10px] font-medium ${badgeCls}`}>
                              {meta.label}
                            </span>
                            <span className="font-mono text-zinc-700 dark:text-zinc-300">
                              {ev.ip || '-'}
                            </span>
                          </div>
                          <span className="text-[11px] text-zinc-400 font-mono">
                            {new Date(ev.timestamp).toLocaleString()}
                          </span>
                        </div>
                        {ev.detail && (
                          <div className="text-zinc-600 dark:text-zinc-400">{ev.detail}</div>
                        )}
                      </div>
                    )
                  })
                )}
              </div>
            </div>
          )}
        </div>
      </div>
    </Dialog>
  )
}
