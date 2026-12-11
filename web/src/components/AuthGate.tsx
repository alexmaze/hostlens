import { useEffect, useState, type FormEvent } from 'react'
import QRCode from 'qrcode'
import {
  AlertTriangle,
  ArrowLeft,
  Check,
  Copy,
  Download,
  KeyRound,
  Lock,
  Moon,
  Radar,
  RefreshCw,
  ShieldCheck,
  Sun,
  Terminal,
} from 'lucide-react'
import { APIError, api } from '../api'
import type { AuthStatus } from '../types'

interface AuthGateProps {
  status: AuthStatus
  dark: boolean
  onToggleDark: () => void
  onRefreshStatus: () => Promise<void>
  onAuthenticated: () => Promise<void>
}

export function AuthGate({
  status,
  dark,
  onToggleDark,
  onRefreshStatus,
  onAuthenticated,
}: AuthGateProps) {
  const [step, setStep] = useState<'login' | 'verify_totp' | 'setup_totp' | 'recovery_codes'>(() => {
    if (status.pending_stage === 'setup_totp') return 'setup_totp'
    if (status.pending_stage === 'verify_totp') return 'verify_totp'
    return 'login'
  })

  const [username, setUsername] = useState(status.username || '')
  const [password, setPassword] = useState('')
  const [rememberMe, setRememberMe] = useState(false)

  const [totpCode, setTotpCode] = useState('')
  const [setupSecret, setSetupSecret] = useState('')
  const [setupQR, setSetupQR] = useState('')
  const [recoveryCodes, setRecoveryCodes] = useState<string[]>([])
  const [copiedSecret, setCopiedSecret] = useState(false)
  const [copiedCodes, setCopiedCodes] = useState(false)
  const [savedConfirmed, setSavedConfirmed] = useState(false)

  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    if (step === 'recovery_codes') return
    if (status.pending_stage === 'setup_totp') {
      setStep('setup_totp')
    } else if (status.pending_stage === 'verify_totp') {
      setStep('verify_totp')
    }
    if (status.username && !username) {
      setUsername(status.username)
    }
  }, [status.pending_stage, status.username])

  useEffect(() => {
    if (!status.initialized || step !== 'setup_totp') return
    let cancelled = false
    setError('')
    api
      .authTOTPSetup()
      .then(async (res) => {
        if (cancelled) return
        setSetupSecret(res.secret)
        setUsername(res.username || username)
        const dataUrl = await QRCode.toDataURL(res.otpauth_uri, {
          width: 220,
          margin: 2,
          color: { dark: '#09090b', light: '#ffffff' },
        })
        if (!cancelled) setSetupQR(dataUrl)
      })
      .catch((err) => {
        if (cancelled) return
        if (err instanceof APIError && err.code === 'PENDING_EXPIRED') {
          setStep('login')
        }
        setError(err instanceof Error ? err.message : '加载 2FA 绑定信息失败')
      })
    return () => {
      cancelled = true
    }
  }, [status.initialized, step])

  const handlePasswordSubmit = async (e: FormEvent) => {
    e.preventDefault()
    if (!username.trim() || !password) return
    setLoading(true)
    setError('')
    try {
      const res = await api.authLogin(username.trim(), password, rememberMe)
      setPassword('')
      setTotpCode('')
      setStep(res.next)
    } catch (err) {
      setError(err instanceof Error ? err.message : '登录失败')
    } finally {
      setLoading(false)
    }
  }

  const handleVerifyTOTP = async (e: FormEvent) => {
    e.preventDefault()
    if (!totpCode.trim()) return
    setLoading(true)
    setError('')
    try {
      await api.authVerifyTOTP(totpCode.trim())
      setTotpCode('')
      await onAuthenticated()
    } catch (err) {
      if (err instanceof APIError && err.code === 'PENDING_EXPIRED') {
        setStep('login')
      }
      setError(err instanceof Error ? err.message : '验证失败')
    } finally {
      setLoading(false)
    }
  }

  const handleConfirmSetup = async (e: FormEvent) => {
    e.preventDefault()
    if (!totpCode.trim()) return
    setLoading(true)
    setError('')
    try {
      const res = await api.authTOTPConfirm(totpCode.trim())
      setRecoveryCodes(res.recovery_codes || [])
      setTotpCode('')
      setSavedConfirmed(false)
      setStep('recovery_codes')
    } catch (err) {
      if (err instanceof APIError && err.code === 'PENDING_EXPIRED') {
        setStep('login')
      }
      setError(err instanceof Error ? err.message : '绑定校验失败')
    } finally {
      setLoading(false)
    }
  }

  const handleBackToLogin = async () => {
    setError('')
    setTotpCode('')
    try {
      await api.authLogout()
    } catch {
      // ignore
    }
    setStep('login')
  }

  const copyText = async (text: string, which: 'secret' | 'codes') => {
    try {
      await navigator.clipboard.writeText(text)
      if (which === 'secret') {
        setCopiedSecret(true)
        setTimeout(() => setCopiedSecret(false), 1800)
      } else {
        setCopiedCodes(true)
        setTimeout(() => setCopiedCodes(false), 1800)
      }
    } catch {
      // ignore
    }
  }

  const downloadRecoveryCodes = () => {
    const content = [
      'HostLens 一次性 2FA 恢复码',
      `管理员账号: ${username}`,
      `生成时间: ${new Date().toISOString()}`,
      '',
      '每个恢复码仅可使用一次，请妥善离线保管：',
      ...recoveryCodes,
      '',
    ].join('\n')
    const blob = new Blob([content], { type: 'text/plain;charset=utf-8' })
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = `hostlens-recovery-codes-${username || 'admin'}.txt`
    a.click()
    URL.revokeObjectURL(url)
  }

  return (
    <div className="min-h-[100dvh] flex flex-col items-center justify-center p-4 bg-zinc-50 dark:bg-zinc-950 text-zinc-900 dark:text-zinc-100 relative">
      <button
        onClick={onToggleDark}
        title={dark ? '切换到浅色模式' : '切换到深色模式'}
        className="fixed top-4 right-4 p-2 rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 text-zinc-600 dark:text-zinc-400 hover:bg-zinc-100 dark:hover:bg-zinc-800 cursor-pointer"
      >
        {dark ? <Sun className="w-4 h-4" /> : <Moon className="w-4 h-4" />}
      </button>

      <div className="w-full max-w-md rounded-2xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900/90 shadow-xl p-6 sm:p-8 space-y-6">
        {/* Brand header */}
        <div className="flex items-center gap-3">
          <div className="w-10 h-10 rounded-xl bg-indigo-600 text-white flex items-center justify-center shadow-sm shrink-0">
            <Radar className="w-5 h-5" />
          </div>
          <div>
            <h1 className="text-lg font-semibold tracking-tight">HostLens</h1>
            <p className="text-xs text-zinc-500 dark:text-zinc-400">多服务器安全控制台</p>
          </div>
        </div>

        {/* Uninitialized (Fail-Closed) */}
        {!status.initialized ? (
          <div className="space-y-4">
            <div className="p-3.5 rounded-xl bg-amber-50 dark:bg-amber-500/10 border border-amber-200 dark:border-amber-500/25 text-amber-800 dark:text-amber-300 text-xs flex items-start gap-2.5">
              <AlertTriangle className="w-4 h-4 shrink-0 mt-0.5" />
              <div>
                <div className="font-semibold mb-1">管理员账号尚未初始化</div>
                <p className="leading-relaxed">
                  为防止公网首启被抢注，HostLens 默认拒绝未初始化状态下的 Web 访问。请在 Hub
                  宿主机终端执行以下命令完成初始化：
                </p>
              </div>
            </div>

            <div className="rounded-xl bg-zinc-950 text-zinc-100 p-3.5 font-mono text-xs space-y-2 border border-zinc-800">
              <div className="flex items-center gap-1.5 text-zinc-400 text-[11px]">
                <Terminal className="w-3.5 h-3.5" />
                <span>在 Hub 服务器终端执行</span>
              </div>
              <pre className="overflow-x-auto text-emerald-400 select-all">
                ./bin/hostlens -config config.yaml auth init
              </pre>
            </div>

            <button
              onClick={() => onRefreshStatus()}
              className="w-full py-2.5 px-4 rounded-xl bg-indigo-600 hover:bg-indigo-700 text-white text-sm font-medium flex items-center justify-center gap-2 transition-colors cursor-pointer"
            >
              <RefreshCw className="w-4 h-4" />
              <span>已完成初始化，刷新状态</span>
            </button>
          </div>
        ) : step === 'login' ? (
          /* Step 1: Username & Password */
          <form onSubmit={handlePasswordSubmit} className="space-y-4">
            <div className="space-y-1.5">
              <label className="block text-xs font-medium text-zinc-700 dark:text-zinc-300">
                管理员用户名
              </label>
              <input
                type="text"
                autoComplete="username"
                autoFocus
                required
                value={username}
                onChange={(e) => setUsername(e.target.value)}
                placeholder="输入管理员用户名"
                className="w-full px-3.5 py-2.5 text-sm rounded-xl border border-zinc-200 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-950 focus:outline-none focus:ring-2 focus:ring-indigo-500/40 focus:border-indigo-500"
              />
            </div>

            <div className="space-y-1.5">
              <label className="block text-xs font-medium text-zinc-700 dark:text-zinc-300">
                密码
              </label>
              <input
                type="password"
                autoComplete="current-password"
                required
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                placeholder="输入管理员密码"
                className="w-full px-3.5 py-2.5 text-sm rounded-xl border border-zinc-200 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-950 focus:outline-none focus:ring-2 focus:ring-indigo-500/40 focus:border-indigo-500"
              />
            </div>

            <label className="flex items-center gap-2 text-xs text-zinc-600 dark:text-zinc-400 cursor-pointer select-none">
              <input
                type="checkbox"
                checked={rememberMe}
                onChange={(e) => setRememberMe(e.target.checked)}
                className="rounded border-zinc-300 dark:border-zinc-700 text-indigo-600 focus:ring-indigo-500"
              />
              <span>记住此设备（30 天有效，不勾选则 24 小时后过期）</span>
            </label>

            {error && (
              <div className="p-3 rounded-xl bg-rose-50 dark:bg-rose-500/10 border border-rose-200 dark:border-rose-500/25 text-rose-700 dark:text-rose-300 text-xs">
                {error}
              </div>
            )}

            <button
              type="submit"
              disabled={loading}
              className="w-full py-2.5 px-4 rounded-xl bg-indigo-600 hover:bg-indigo-700 disabled:opacity-50 text-white text-sm font-medium flex items-center justify-center gap-2 transition-colors cursor-pointer"
            >
              <Lock className="w-4 h-4" />
              <span>{loading ? '校验中...' : '下一步：两步验证'}</span>
            </button>
          </form>
        ) : step === 'verify_totp' ? (
          /* Step 2b: TOTP / Recovery Code Verification */
          <form onSubmit={handleVerifyTOTP} className="space-y-4">
            <div className="p-3 rounded-xl bg-indigo-50 dark:bg-indigo-500/10 border border-indigo-200/70 dark:border-indigo-500/25 text-xs text-indigo-800 dark:text-indigo-300 flex items-center gap-2.5">
              <ShieldCheck className="w-4 h-4 shrink-0" />
              <span>
                密码校验通过（<strong>{username}</strong>），请输入认证器 6 位动态码或 8 位一次性恢复码。
              </span>
            </div>

            <div className="space-y-1.5">
              <label className="block text-xs font-medium text-zinc-700 dark:text-zinc-300">
                动态验证码 / 恢复码
              </label>
              <input
                type="text"
                inputMode="text"
                autoComplete="one-time-code"
                autoFocus
                required
                value={totpCode}
                onChange={(e) => setTotpCode(e.target.value)}
                placeholder="123456 或 XXXX-XXXX"
                className="w-full px-3.5 py-2.5 text-center font-mono text-base tracking-widest rounded-xl border border-zinc-200 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-950 focus:outline-none focus:ring-2 focus:ring-indigo-500/40 focus:border-indigo-500"
              />
            </div>

            {error && (
              <div className="p-3 rounded-xl bg-rose-50 dark:bg-rose-500/10 border border-rose-200 dark:border-rose-500/25 text-rose-700 dark:text-rose-300 text-xs">
                {error}
              </div>
            )}

            <button
              type="submit"
              disabled={loading}
              className="w-full py-2.5 px-4 rounded-xl bg-indigo-600 hover:bg-indigo-700 disabled:opacity-50 text-white text-sm font-medium flex items-center justify-center gap-2 transition-colors cursor-pointer"
            >
              <KeyRound className="w-4 h-4" />
              <span>{loading ? '验证中...' : '验证并登录'}</span>
            </button>

            <button
              type="button"
              onClick={handleBackToLogin}
              className="w-full py-2 text-xs text-zinc-500 hover:text-zinc-800 dark:hover:text-zinc-200 flex items-center justify-center gap-1.5 cursor-pointer"
            >
              <ArrowLeft className="w-3.5 h-3.5" />
              <span>返回重新输入密码</span>
            </button>
          </form>
        ) : step === 'setup_totp' ? (
          /* Step 2a: Mandatory First-Time TOTP Binding */
          <form onSubmit={handleConfirmSetup} className="space-y-4">
            <div className="p-3 rounded-xl bg-indigo-50 dark:bg-indigo-500/10 border border-indigo-200/70 dark:border-indigo-500/25 text-xs text-indigo-800 dark:text-indigo-300 space-y-1">
              <div className="font-semibold flex items-center gap-1.5">
                <ShieldCheck className="w-4 h-4" />
                <span>首次登录必须绑定 TOTP 两步验证</span>
              </div>
              <p className="leading-relaxed">
                请使用 Google Authenticator、1Password、Bitwarden 等认证器扫描下方二维码，然后输入 6
                位动态码完成绑定。
              </p>
            </div>

            <div className="flex flex-col items-center gap-3 py-2">
              {setupQR ? (
                <div className="p-2.5 bg-white rounded-xl border border-zinc-200 shadow-xs">
                  <img src={setupQR} alt="TOTP QR Code" className="w-44 h-44" />
                </div>
              ) : (
                <div className="w-48 h-48 rounded-xl bg-zinc-100 dark:bg-zinc-800 animate-pulse" />
              )}

              {setupSecret && (
                <div className="w-full flex items-center justify-between gap-2 px-3 py-2 rounded-lg bg-zinc-100 dark:bg-zinc-950 border border-zinc-200 dark:border-zinc-800 text-xs">
                  <div className="min-w-0">
                    <div className="text-[10px] text-zinc-500">手动输入密钥（Base32）</div>
                    <div className="font-mono text-zinc-800 dark:text-zinc-200 break-all">
                      {setupSecret}
                    </div>
                  </div>
                  <button
                    type="button"
                    onClick={() => copyText(setupSecret, 'secret')}
                    className="p-1.5 rounded-md hover:bg-zinc-200 dark:hover:bg-zinc-800 text-zinc-600 dark:text-zinc-400 shrink-0 cursor-pointer"
                    title="复制密钥"
                  >
                    {copiedSecret ? (
                      <Check className="w-4 h-4 text-emerald-500" />
                    ) : (
                      <Copy className="w-4 h-4" />
                    )}
                  </button>
                </div>
              )}
            </div>

            <div className="space-y-1.5">
              <label className="block text-xs font-medium text-zinc-700 dark:text-zinc-300">
                输入认证器生成的 6 位验证码
              </label>
              <input
                type="text"
                inputMode="numeric"
                autoComplete="one-time-code"
                required
                value={totpCode}
                onChange={(e) => setTotpCode(e.target.value)}
                placeholder="000000"
                className="w-full px-3.5 py-2.5 text-center font-mono text-base tracking-[0.35em] rounded-xl border border-zinc-200 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-950 focus:outline-none focus:ring-2 focus:ring-indigo-500/40 focus:border-indigo-500"
              />
            </div>

            {error && (
              <div className="p-3 rounded-xl bg-rose-50 dark:bg-rose-500/10 border border-rose-200 dark:border-rose-500/25 text-rose-700 dark:text-rose-300 text-xs">
                {error}
              </div>
            )}

            <button
              type="submit"
              disabled={loading}
              className="w-full py-2.5 px-4 rounded-xl bg-indigo-600 hover:bg-indigo-700 disabled:opacity-50 text-white text-sm font-medium flex items-center justify-center gap-2 transition-colors cursor-pointer"
            >
              <ShieldCheck className="w-4 h-4" />
              <span>{loading ? '校验中...' : '确认绑定并生成恢复码'}</span>
            </button>

            <button
              type="button"
              onClick={handleBackToLogin}
              className="w-full py-2 text-xs text-zinc-500 hover:text-zinc-800 dark:hover:text-zinc-200 flex items-center justify-center gap-1.5 cursor-pointer"
            >
              <ArrowLeft className="w-3.5 h-3.5" />
              <span>取消并返回登录</span>
            </button>
          </form>
        ) : (
          /* Step 3: Show One-Time Recovery Codes Once */
          <div className="space-y-4">
            <div className="p-3 rounded-xl bg-emerald-50 dark:bg-emerald-500/10 border border-emerald-200 dark:border-emerald-500/25 text-xs text-emerald-800 dark:text-emerald-300 space-y-1">
              <div className="font-semibold flex items-center gap-1.5">
                <ShieldCheck className="w-4 h-4" />
                <span>2FA 绑定成功！请立即保存一次性恢复码</span>
              </div>
              <p className="leading-relaxed">
                以下恢复码<strong>仅显示这一次</strong>
                。当手机丢失无法获取动态口令时，可用任意一个恢复码登录（每个仅限使用一次）。
              </p>
            </div>

            <div className="grid grid-cols-2 gap-2 p-3 rounded-xl bg-zinc-100 dark:bg-zinc-950 border border-zinc-200 dark:border-zinc-800 font-mono text-xs text-center">
              {recoveryCodes.map((c) => (
                <div
                  key={c}
                  className="py-1.5 px-2 rounded-md bg-white dark:bg-zinc-900 border border-zinc-200/70 dark:border-zinc-800 select-all"
                >
                  {c}
                </div>
              ))}
            </div>

            <div className="flex gap-2">
              <button
                type="button"
                onClick={() => copyText(recoveryCodes.join('\n'), 'codes')}
                className="flex-1 py-2 px-3 rounded-xl border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800 text-xs font-medium flex items-center justify-center gap-1.5 cursor-pointer"
              >
                {copiedCodes ? (
                  <>
                    <Check className="w-3.5 h-3.5 text-emerald-500" />
                    <span>已复制</span>
                  </>
                ) : (
                  <>
                    <Copy className="w-3.5 h-3.5" />
                    <span>复制全部</span>
                  </>
                )}
              </button>
              <button
                type="button"
                onClick={downloadRecoveryCodes}
                className="flex-1 py-2 px-3 rounded-xl border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800 text-xs font-medium flex items-center justify-center gap-1.5 cursor-pointer"
              >
                <Download className="w-3.5 h-3.5" />
                <span>下载 .txt</span>
              </button>
            </div>

            <label className="flex items-center gap-2 text-xs text-zinc-600 dark:text-zinc-400 cursor-pointer select-none">
              <input
                type="checkbox"
                checked={savedConfirmed}
                onChange={(e) => setSavedConfirmed(e.target.checked)}
                className="rounded border-zinc-300 dark:border-zinc-700 text-indigo-600 focus:ring-indigo-500"
              />
              <span>我已妥善保存以上恢复码</span>
            </label>

            <button
              type="button"
              disabled={!savedConfirmed}
              onClick={() => onAuthenticated()}
              className="w-full py-2.5 px-4 rounded-xl bg-indigo-600 hover:bg-indigo-700 disabled:opacity-40 text-white text-sm font-medium transition-colors cursor-pointer"
            >
              进入 HostLens 控制台
            </button>
          </div>
        )}
      </div>
    </div>
  )
}
