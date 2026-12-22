import { APIError } from '../api'
import type {
  DnsAccount,
  DnsAuditEntry,
  DnsCnameTarget,
  DnsDomainResolution,
  DnsHost,
  DnsHostImportRow,
  DnsHostLookupHit,
  DnsHostMatchItem,
  DnsHostUsageRow,
  DnsHttpsCheckResult,
  DnsLineOption,
  DnsRecord,
  DnsRecordInput,
  DnsRolloutPlan,
  DnsRolloutResult,
  DnsZone,
  DnsZoneRecordsResponse,
  ProviderKind,
  RecordStatus,
} from './types'

async function dnsFetch<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, init)
  if (!res.ok) {
    let msg = `HTTP ${res.status}`
    let code: string | undefined
    try {
      const body = (await res.json()) as {
        error?: string
        message?: string
        code?: string
        providerCode?: string
      }
      msg = body.message || body.error || msg
      if (body.providerCode) msg = `${msg} (${body.providerCode})`
      code = body.code
    } catch {
      const txt = await res.text()
      if (txt) msg = txt
    }
    throw new APIError(msg, res.status, code)
  }
  const json = (await res.json()) as { data: T } & Record<string, unknown>
  return json.data
}

async function dnsFetchRaw<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, init)
  if (!res.ok) {
    let msg = `HTTP ${res.status}`
    let code: string | undefined
    try {
      const body = (await res.json()) as { error?: string; message?: string; code?: string }
      msg = body.message || body.error || msg
      code = body.code
    } catch {
      // ignore
    }
    throw new APIError(msg, res.status, code)
  }
  return res.json() as Promise<T>
}

export const dnsApi = {
  // Accounts
  listAccounts: () =>
    dnsFetchRaw<{ data: DnsAccount[]; globalReadonly: boolean }>('/api/dns/accounts'),
  createAccount: (body: {
    provider: ProviderKind
    name: string
    accessKeyId: string
    accessKeySecret: string
    readonly?: boolean
  }) =>
    dnsFetch<DnsAccount>('/api/dns/accounts', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    }),
  patchAccount: (
    id: string,
    body: { name?: string; readonly?: boolean; accessKeyId?: string; accessKeySecret?: string }
  ) =>
    dnsFetch<DnsAccount>(`/api/dns/accounts/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    }),
  deleteAccount: (id: string) =>
    dnsFetch<{ deleted: boolean; removedZones: number }>(
      `/api/dns/accounts/${encodeURIComponent(id)}`,
      { method: 'DELETE' }
    ),
  verifyAccount: (id: string) =>
    dnsFetch<DnsAccount>(`/api/dns/accounts/${encodeURIComponent(id)}/verify`, {
      method: 'POST',
    }),

  // Zones & Records
  listZones: (accountId?: string, refresh = false) => {
    const params = new URLSearchParams()
    if (accountId) params.set('accountId', accountId)
    if (refresh) params.set('refresh', '1')
    const qs = params.toString()
    return dnsFetch<DnsZone[]>(`/api/dns/zones${qs ? `?${qs}` : ''}`)
  },
  syncZones: () =>
    dnsFetch<{ syncedAccounts: number; totalZones: number; errors?: Record<string, string> }>(
      '/api/dns/zones/sync',
      { method: 'POST' }
    ),
  getZoneRecords: (zoneId: string, refresh = false) =>
    dnsFetch<DnsZoneRecordsResponse>(
      `/api/dns/zones/${encodeURIComponent(zoneId)}/records${refresh ? '?refresh=1' : ''}`
    ),
  createRecord: (zoneId: string, body: DnsRecordInput) =>
    dnsFetch<DnsRecord>(`/api/dns/zones/${encodeURIComponent(zoneId)}/records`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    }),
  updateRecord: (zoneId: string, remoteId: string, body: DnsRecordInput) =>
    dnsFetch<DnsRecord>(
      `/api/dns/zones/${encodeURIComponent(zoneId)}/records/${encodeURIComponent(remoteId)}`,
      {
        method: 'PATCH',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
      }
    ),
  deleteRecord: (zoneId: string, remoteId: string, force = false) =>
    dnsFetch<{ deleted: boolean }>(
      `/api/dns/zones/${encodeURIComponent(zoneId)}/records/${encodeURIComponent(remoteId)}${force ? '?force=1' : ''}`,
      { method: 'DELETE' }
    ),
  toggleRecordStatus: (zoneId: string, remoteId: string, status: RecordStatus) =>
    dnsFetch<DnsRecord>(
      `/api/dns/zones/${encodeURIComponent(zoneId)}/records/${encodeURIComponent(remoteId)}/status`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ status }),
      }
    ),
  getRecordDependents: (zoneId: string, remoteId: string) =>
    dnsFetch<DnsRecord[]>(
      `/api/dns/zones/${encodeURIComponent(zoneId)}/records/${encodeURIComponent(remoteId)}/dependents`
    ),
  getZoneLines: (zoneId: string) =>
    dnsFetch<DnsLineOption[]>(`/api/dns/zones/${encodeURIComponent(zoneId)}/lines`),
  getZoneRecordTypes: (zoneId: string) =>
    dnsFetch<string[]>(`/api/dns/zones/${encodeURIComponent(zoneId)}/record-types`),
  checkHttps: (domain: string) =>
    dnsFetch<DnsHttpsCheckResult>('/api/dns/https-check', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ domain }),
    }),

  // Hosts
  listHosts: (params?: { q?: string; tag?: string; source?: string; status?: string }) => {
    const p = new URLSearchParams()
    if (params?.q) p.set('q', params.q)
    if (params?.tag) p.set('tag', params.tag)
    if (params?.source) p.set('source', params.source)
    if (params?.status) p.set('status', params.status)
    const qs = p.toString()
    return dnsFetch<DnsHost[]>(`/api/dns/hosts${qs ? `?${qs}` : ''}`)
  },
  getHost: (id: string) => dnsFetch<DnsHost>(`/api/dns/hosts/${encodeURIComponent(id)}`),
  createHost: (body: {
    name: string
    remark?: string
    tags?: string[]
    addresses: Array<{ ip: string; scope?: string; isPrimary?: boolean }>
  }) =>
    dnsFetch<DnsHost>('/api/dns/hosts', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    }),
  patchHost: (
    id: string,
    body: { name?: string; remark?: string; tags?: string[]; status?: string }
  ) =>
    dnsFetch<DnsHost>(`/api/dns/hosts/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    }),
  deleteHost: (id: string, force = false) =>
    dnsFetch<{ deleted: boolean }>(
      `/api/dns/hosts/${encodeURIComponent(id)}${force ? '?force=1' : ''}`,
      { method: 'DELETE' }
    ),
  lookupHostByIp: (ip: string) =>
    dnsFetch<DnsHostLookupHit[]>(`/api/dns/hosts/lookup?ip=${encodeURIComponent(ip)}`),
  getHostUsage: (id: string) =>
    dnsFetch<DnsHostUsageRow[]>(`/api/dns/hosts/${encodeURIComponent(id)}/records`),
  addHostAddress: (
    hostId: string,
    body: { ip: string; scope?: string; isPrimary?: boolean }
  ) =>
    dnsFetch<DnsHost>(`/api/dns/hosts/${encodeURIComponent(hostId)}/addresses`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    }),
  removeHostAddress: (hostId: string, addressId: string) =>
    dnsFetch<DnsHost>(
      `/api/dns/hosts/${encodeURIComponent(hostId)}/addresses/${encodeURIComponent(addressId)}`,
      { method: 'DELETE' }
    ),
  previewHostImport: (text: string) =>
    dnsFetch<DnsHostImportRow[]>('/api/dns/hosts/import', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ text }),
    }),
  confirmHostImport: (text: string) =>
    dnsFetch<{ created: number; updated: number; skipped: number }>('/api/dns/hosts/import/confirm', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ text }),
    }),
  planRollout: (hostId: string, addressId: string, newIp: string) =>
    dnsFetch<DnsRolloutPlan>(
      `/api/dns/hosts/${encodeURIComponent(hostId)}/addresses/${encodeURIComponent(addressId)}/plan`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ newIp }),
      }
    ),
  applyRollout: (hostId: string, addressId: string, newIp: string, expectedCount: number) =>
    dnsFetch<DnsRolloutResult>(
      `/api/dns/hosts/${encodeURIComponent(hostId)}/addresses/${encodeURIComponent(addressId)}/apply`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ newIp, expectedCount }),
      }
    ),

  // Host matching
  getHostMatchSuggestions: () => dnsFetch<DnsHostMatchItem[]>('/api/dns/host-links/suggestions'),
  bindHostMatches: (items: Array<{ zoneId: string; remoteId: string; addressId: string }>) =>
    dnsFetch<{ bound: number }>('/api/dns/host-links/bind', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ items }),
    }),

  // Search, Audit, Resolutions
  listAudit: (params?: { zoneId?: string; accountId?: string; page?: number; pageSize?: number }) => {
    const p = new URLSearchParams()
    if (params?.zoneId) p.set('zoneId', params.zoneId)
    if (params?.accountId) p.set('accountId', params.accountId)
    if (params?.page) p.set('page', String(params.page))
    if (params?.pageSize) p.set('pageSize', String(params.pageSize))
    const qs = p.toString()
    return dnsFetch<{ items: DnsAuditEntry[]; total: number; page: number; pageSize: number }>(
      `/api/dns/audit${qs ? `?${qs}` : ''}`
    )
  },
  getDomainResolutions: (domains: string[]) =>
    dnsFetch<Record<string, DnsDomainResolution>>('/api/dns/resolutions', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ domains }),
    }),
  listCnameTargets: () => dnsFetch<DnsCnameTarget[]>('/api/dns/targets'),
}

export function providerLabel(p: ProviderKind): string {
  return p === 'aliyun' ? '阿里云' : p === 'tencent' ? '腾讯云' : p
}
