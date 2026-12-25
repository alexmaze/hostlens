import { ensureGrant } from './StepUp'
import type {
  AuthAuditEvent,
  AuthSessionView,
  AuthStatus,
  ConfigFileContent,
  CreateNodeReq,
  CreateNodeRes,
  CronData,
  FileEntry,
  FileExtractResult,
  FileListResult,
  FileReadResult,
  HostInfo,
  HostLensConfigPayload,
  HostLensConfigUpdateRes,
  HostServicesData,
  HubReleaseInfo,
  NodesResponse,
  NodeView,
  NodePolicyView,
  NodePolicyUpdate,
  ProjectMeta,
  RotateTokenRes,
  Snapshot,
  UpdateNodeReq,
  UpgradeAllNodesRes,
  UpgradeNodeRes,
} from './types'

let unauthorizedHandler: (() => void) | null = null

export function setUnauthorizedHandler(fn: (() => void) | null) {
  unauthorizedHandler = fn
}

export class APIError extends Error {
  status: number
  code?: string
  constructor(message: string, status: number, code?: string) {
    super(message)
    this.status = status
    this.code = code
  }
}

export async function fetchJSON<T>(url: string, init?: RequestInit, retry = true): Promise<T> {
  const res = await fetch(url, init)
  if (res.status === 428 && retry) {
    const { action, target } = await res.json()
    await ensureGrant(action, target)
    return fetchJSON<T>(url, init, false)
  }
  if (!res.ok) {
    let msg = `HTTP ${res.status}`
    let code: string | undefined
    try {
      const data = (await res.json()) as { error?: string; code?: string }
      if (data?.error) msg = data.error
      if (data?.code) code = data.code
    } catch {
      const text = await res.text()
      if (text) msg = text
    }
    if (res.status === 401 && !url.startsWith('/api/auth/') && unauthorizedHandler) {
      unauthorizedHandler()
    }
    throw new APIError(msg, res.status, code)
  }
  return res.json() as Promise<T>
}

export const api = {
  getHealth: () =>
    fetchJSON<{
      status: string
      version: string
      commit?: string
      build_time?: string
      mode: string
    }>('/api/health'),
  getHubRelease: (force = false) =>
    fetchJSON<HubReleaseInfo>(force ? '/api/hub/release?force=1' : '/api/hub/release'),
  upgradeHub: (tag?: string) =>
    fetchJSON<{ upgrade: import('./types').UpgradeStatus }>('/api/hub/upgrade', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(tag ? { tag } : {}),
    }),

  // Auth & Security APIs
  authStatus: () => fetchJSON<AuthStatus>('/api/auth/status'),
  authLogin: (username: string, password: string, rememberMe: boolean) =>
    fetchJSON<{ next: 'setup_totp' | 'verify_totp'; username: string }>('/api/auth/login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username, password, remember_me: rememberMe }),
    }),
  authTOTPSetup: () =>
    fetchJSON<{ secret: string; otpauth_uri: string; username: string }>('/api/auth/totp/setup'),
  authTOTPConfirm: (code: string) =>
    fetchJSON<{
      ok: boolean
      session: AuthSessionView
      recovery_codes: string[]
      remaining_recovery_codes: number
    }>('/api/auth/totp/confirm', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ code }),
    }),
  authVerifyTOTP: (code: string) =>
    fetchJSON<{
      ok: boolean
      session: AuthSessionView
      used_recovery_code: boolean
      remaining_recovery_codes: number
    }>('/api/auth/verify-totp', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ code }),
    }),
  authLogout: () => fetchJSON<{ ok: boolean }>('/api/auth/logout', { method: 'POST' }),
  authListSessions: () => fetchJSON<{ sessions: AuthSessionView[] }>('/api/auth/sessions'),
  authRevokeSession: (id: string) =>
    fetchJSON<{ ok: boolean }>(`/api/auth/sessions/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  authRevokeOtherSessions: () =>
    fetchJSON<{ ok: boolean; revoked: number }>('/api/auth/sessions/revoke-others', {
      method: 'POST',
    }),
  authChangePassword: (currentPassword: string, totpCode: string, newPassword: string) =>
    fetchJSON<{ ok: boolean }>('/api/auth/password', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        current_password: currentPassword,
        totp_code: totpCode,
        new_password: newPassword,
      }),
    }),
  authRegenerateRecoveryCodes: (currentPassword: string, totpCode: string) =>
    fetchJSON<{ recovery_codes: string[]; remaining_recovery_codes: number }>(
      '/api/auth/recovery-codes/regenerate',
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ current_password: currentPassword, totp_code: totpCode }),
      }
    ),
  authRebindTOTPStart: (currentPassword: string, totpCode: string) =>
    fetchJSON<{ secret: string; otpauth_uri: string }>('/api/auth/totp/rebind/start', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ current_password: currentPassword, totp_code: totpCode }),
    }),
  authRebindTOTPConfirm: (code: string) =>
    fetchJSON<{ ok: boolean; recovery_codes: string[]; remaining_recovery_codes: number }>(
      '/api/auth/totp/rebind/confirm',
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ code }),
      }
    ),
  authAudit: (limit = 100) =>
    fetchJSON<{ events: AuthAuditEvent[] }>(`/api/auth/audit?limit=${limit}`),
  getNodes: () => fetchJSON<NodesResponse>('/api/nodes'),
  createNode: (req: CreateNodeReq) =>
    fetchJSON<CreateNodeRes>('/api/nodes', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(req),
    }),
  updateNode: (id: string, req: UpdateNodeReq) =>
    fetchJSON<NodeView>(`/api/nodes/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(req),
    }),
  deleteNode: (id: string) =>
    fetchJSON<{ deleted: string }>(`/api/nodes/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  reissueEnrollment: (id: string) =>
    fetchJSON<CreateNodeRes>(`/api/nodes/${encodeURIComponent(id)}/enrollment`, {method: 'POST'}),
  rotateNodeToken: (id: string, revoke = false) =>
    fetchJSON<RotateTokenRes>(`/api/nodes/${encodeURIComponent(id)}/rotate-token${revoke ? "?revoke=true" : ""}`, {
      method: 'POST',
    }),
  upgradeNode: (id: string) =>
    fetchJSON<UpgradeNodeRes>(`/api/nodes/${encodeURIComponent(id)}/upgrade`, {
      method: 'POST',
    }),
  upgradeAllNodes: (ids: string[]) =>
    fetchJSON<UpgradeAllNodesRes>('/api/nodes/upgrade-all?' + new URLSearchParams(ids.map(id => ['id', id])), {
      method: 'POST',
    }),

  getSnapshot: (nodeId = 'all', refresh = false) => {
    const params = new URLSearchParams({ node: nodeId })
    if (refresh) params.set('refresh', '1')
    return fetchJSON<Snapshot>(`/api/snapshot?${params.toString()}`)
  },
  getNodeHost: (nodeId: string) =>
    fetchJSON<HostInfo>(`/api/nodes/${encodeURIComponent(nodeId)}/host`),
  getNodeHostServices: (nodeId: string) =>
    fetchJSON<HostServicesData>(`/api/nodes/${encodeURIComponent(nodeId)}/host-services`),
  getNodeCron: (nodeId: string) =>
    fetchJSON<CronData>(`/api/nodes/${encodeURIComponent(nodeId)}/cron`),
  getNodeConfigFile: (nodeId: string, path: string) =>
    fetchJSON<ConfigFileContent>(
      `/api/nodes/${encodeURIComponent(nodeId)}/config-file?path=${encodeURIComponent(path)}`
    ),
  getNodePolicy: (nodeId: string, signal?: AbortSignal) =>
    fetchJSON<NodePolicyView>(`/api/nodes/${encodeURIComponent(nodeId)}/policy`, { signal }),
  updateNodePolicy: (nodeId: string, changes: NodePolicyUpdate) =>
    fetchJSON<{ revision: string }>(`/api/nodes/${encodeURIComponent(nodeId)}/policy`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(changes),
    }),
  getNodeHostLensConfig: (nodeId: string) =>
    fetchJSON<HostLensConfigPayload>(
      `/api/nodes/${encodeURIComponent(nodeId)}/hostlens-config`
    ),
  updateNodeHostLensConfig: (nodeId: string, content: string) =>
    fetchJSON<HostLensConfigUpdateRes>(
      `/api/nodes/${encodeURIComponent(nodeId)}/hostlens-config`,
      {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ content }),
      }
    ),
  updateNodeMeta: (nodeId: string, projectId: string, meta: ProjectMeta) =>
    fetchJSON<ProjectMeta>(
      `/api/nodes/${encodeURIComponent(nodeId)}/meta?id=${encodeURIComponent(projectId)}`,
      {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(meta),
      }
    ),
  nodeContainerLogsURL: (nodeId: string, containerId: string, tail = '200') =>
    `/api/nodes/${encodeURIComponent(nodeId)}/containers/${encodeURIComponent(containerId)}/logs?tail=${encodeURIComponent(tail)}&follow=1`,

  // File Manager APIs
  filesList: (nodeId: string, path = '') => {
    const qs = path ? `?path=${encodeURIComponent(path)}` : ''
    return fetchJSON<FileListResult>(`/api/nodes/${encodeURIComponent(nodeId)}/files/list${qs}`)
  },
  filesRead: (nodeId: string, path: string, mode?: 'full' | 'head' | 'tail') => {
    const params = new URLSearchParams({ path })
    if (mode) params.set('mode', mode)
    return fetchJSON<FileReadResult>(
      `/api/nodes/${encodeURIComponent(nodeId)}/files/read?${params.toString()}`
    )
  },
  filesWrite: (nodeId: string, path: string, content: string) =>
    fetchJSON<FileEntry>(`/api/nodes/${encodeURIComponent(nodeId)}/files/write`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path, content }),
    }),
  filesMkdir: (nodeId: string, path: string) =>
    fetchJSON<FileEntry>(`/api/nodes/${encodeURIComponent(nodeId)}/files/mkdir`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path }),
    }),
  filesTouch: (nodeId: string, path: string) =>
    fetchJSON<FileEntry>(`/api/nodes/${encodeURIComponent(nodeId)}/files/touch`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path }),
    }),
  filesRename: (nodeId: string, oldPath: string, newPath: string) =>
    fetchJSON<FileEntry>(`/api/nodes/${encodeURIComponent(nodeId)}/files/rename`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ old_path: oldPath, new_path: newPath }),
    }),
  filesMove: (nodeId: string, paths: string[], destDir: string) =>
    fetchJSON<{ ok: boolean }>(`/api/nodes/${encodeURIComponent(nodeId)}/files/move`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ paths, dest_dir: destDir }),
    }),
  filesCopy: (nodeId: string, paths: string[], destDir: string) =>
    fetchJSON<{ ok: boolean }>(`/api/nodes/${encodeURIComponent(nodeId)}/files/copy`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ paths, dest_dir: destDir }),
    }),
  filesDelete: (nodeId: string, paths: string[]) =>
    fetchJSON<{ ok: boolean }>(`/api/nodes/${encodeURIComponent(nodeId)}/files/delete`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ paths }),
    }),
  filesChmod: (nodeId: string, paths: string[], mode: string, recursive: boolean) =>
    fetchJSON<{ ok: boolean }>(`/api/nodes/${encodeURIComponent(nodeId)}/files/chmod`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ paths, mode, recursive }),
    }),
  filesExtract: (nodeId: string, archivePath: string, destDir: string) =>
    fetchJSON<FileExtractResult>(`/api/nodes/${encodeURIComponent(nodeId)}/files/extract`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ archive_path: archivePath, dest_dir: destDir }),
    }),
  filesDownloadURL: (
    nodeId: string,
    paths: string[],
    format?: 'raw' | 'zip' | 'tar.gz',
    inline = false
  ) => {
    const params = new URLSearchParams()
    for (const p of paths) params.append('path', p)
    if (format) params.set('format', format)
    if (inline) params.set('inline', '1')
    return `/api/nodes/${encodeURIComponent(nodeId)}/files/download?${params.toString()}`
  },
  filesUpload: (
    nodeId: string,
    dir: string,
    relPath: string,
    file: Blob,
    onProgress?: (loaded: number, total: number) => void
  ): { promise: Promise<FileEntry>; abort: () => void } => {
    const xhr = new XMLHttpRequest()
    let cancelled = false
    const url = `/api/nodes/${encodeURIComponent(nodeId)}/files/upload?dir=${encodeURIComponent(
      dir
    )}&rel_path=${encodeURIComponent(relPath)}`

    const promise = new Promise<FileEntry>((resolve, reject) => {
      xhr.open('POST', url, true)
      xhr.upload.onprogress = (e) => {
        if (onProgress && e.lengthComputable) {
          onProgress(e.loaded, e.total)
        }
      }
      xhr.onload = () => {
        if (xhr.status >= 200 && xhr.status < 300) {
          try {
            resolve(JSON.parse(xhr.responseText) as FileEntry)
          } catch {
            reject(new Error('解析上传响应失败'))
          }
        } else {
          let msg = `HTTP ${xhr.status}`
          try {
            const parsed = JSON.parse(xhr.responseText) as { error?: string }
            if (parsed?.error) msg = parsed.error
          } catch {
            if (xhr.responseText) msg = xhr.responseText
          }
          reject(new Error(msg))
        }
      }
      xhr.onerror = () => reject(new Error('网络错误，上传中断'))
      xhr.onabort = () => reject(new Error('上传已取消'))
      ensureGrant('files', nodeId).then(() => {
        if (cancelled) reject(new Error('上传已取消'))
        else xhr.send(file)
      }).catch(reject)
    })

    return { promise, abort: () => { cancelled = true; xhr.abort() } }
  },

  terminalWSUrl: (params: {
    nodeId: string
    kind: 'host' | 'container'
    containerId?: string
    cwd?: string
    shell?: string
    cols: number
    rows: number
  }) => {
    const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
    const q = new URLSearchParams({
      kind: params.kind,
      cols: String(Math.max(10, Math.min(500, Math.floor(params.cols || 80)))),
      rows: String(Math.max(4, Math.min(200, Math.floor(params.rows || 24)))),
    })
    if (params.containerId) q.set('container_id', params.containerId)
    if (params.cwd) q.set('cwd', params.cwd)
    if (params.shell) q.set('shell', params.shell)
    return `${proto}//${window.location.host}/api/nodes/${encodeURIComponent(params.nodeId)}/terminal/ws?${q.toString()}`
  },
}

export function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  const i = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1)
  const val = bytes / Math.pow(1024, i)
  return `${val >= 100 ? val.toFixed(0) : val >= 10 ? val.toFixed(1) : val.toFixed(2)} ${units[i]}`
}

export function formatBytesPerSec(bytesPerSec: number): string {
  if (!bytesPerSec || bytesPerSec <= 0) return '0 B/s'
  const units = ['B/s', 'KB/s', 'MB/s', 'GB/s', 'TB/s']
  const i = Math.min(Math.floor(Math.log(bytesPerSec) / Math.log(1024)), units.length - 1)
  const val = bytesPerSec / Math.pow(1024, i)
  if (i === 0) return `${Math.round(val)} B/s`
  return `${val >= 100 ? val.toFixed(0) : val >= 10 ? val.toFixed(1) : val.toFixed(2)} ${units[i]}`
}

export function formatCPU(pct?: number): string {
  if (pct === undefined || pct === null || Number.isNaN(pct)) return '-'
  return `${pct >= 100 ? pct.toFixed(0) : pct.toFixed(1)}%`
}

export function formatMemTooltip(
  memBytes?: number,
  memLimit?: number,
  hostMemTotal?: number
): string {
  if (!memBytes || memBytes <= 0) return ''
  const parts = [`内存: ${formatBytes(memBytes)}`]
  if (memLimit && memLimit > 0) {
    const limitPct = (memBytes / memLimit) * 100
    parts[0] += ` / ${formatBytes(memLimit)} (${limitPct.toFixed(1)}%)`
  }
  if (hostMemTotal && hostMemTotal > 0) {
    const hostPct = (memBytes / hostMemTotal) * 100
    parts.push(`占宿主机 ${hostPct.toFixed(1)}%`)
  }
  return parts.join(' · ')
}

export function formatUptime(seconds: number): string {
  if (!seconds || seconds <= 0) return '-'
  const d = Math.floor(seconds / 86400)
  const h = Math.floor((seconds % 86400) / 3600)
  const m = Math.floor((seconds % 3600) / 60)
  if (d > 0) return `${d}d ${h}h`
  if (h > 0) return `${h}h ${m}m`
  return `${m}m`
}

export function formatRelativeTime(iso?: string): string {
  if (!iso) return '从未连接'
  const t = new Date(iso).getTime()
  if (Number.isNaN(t)) return iso
  const diffSec = Math.max(0, Math.floor((Date.now() - t) / 1000))
  if (diffSec < 60) return `${diffSec} 秒前`
  const diffMin = Math.floor(diffSec / 60)
  if (diffMin < 60) return `${diffMin} 分钟前`
  const diffHour = Math.floor(diffMin / 60)
  if (diffHour < 24) return `${diffHour} 小时前`
  return `${Math.floor(diffHour / 24)} 天前`
}

export function domainURL(domain: string): string {
  if (domain.startsWith('http://') || domain.startsWith('https://')) return domain
  return `https://${domain}`
}
