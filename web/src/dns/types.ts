export type ProviderKind = 'aliyun' | 'tencent'
export type RecordStatus = 'ENABLE' | 'DISABLE'
export type DriftState = 'NONE' | 'VALUE_CHANGED' | 'RECORD_GONE'
export type HostSource = 'node' | 'custom'

export interface DnsAccount {
  id: string
  provider: ProviderKind
  name: string
  accessKeyMasked: string
  readonly: boolean
  status: 'unverified' | 'ok' | 'invalid'
  lastVerifiedAt?: string
  lastError?: string
  zoneCount: number
}

export interface DnsZone {
  id: string
  accountId: string
  accountName: string
  provider: ProviderKind
  name: string
  recordCount: number
  gradeTitle?: string
  vipEndAt?: string
  status?: string
  defaultTtl?: number
  lastSyncedAt?: string
}

export interface DnsHostLink {
  addressId: string
  hostId: string
  hostName: string
  hostSource: HostSource
  ip: string
  drift: DriftState
}

export interface DnsRecord {
  id: string
  zoneId: string
  remoteId: string
  name: string
  fqdn: string
  type: string
  value: string
  ttl: number
  line: { code: string; label: string }
  lineId?: string
  priority?: number
  weight?: number
  status: RecordStatus
  remark?: string
  remoteUpdatedAt?: string
  host?: DnsHostLink
}

export interface DnsZoneRecordsResponse {
  zone: DnsZone
  readonly: boolean
  globalReadonly: boolean
  cached: boolean
  syncedAt?: string
  records: DnsRecord[]
  driftCount: number
  boundCount: number
  capabilities: {
    batch: boolean
    remark: boolean
    weight: boolean
    recordTypeList: boolean
    lineList: boolean
  }
}

export interface DnsLineOption {
  code: string
  label: string
  id?: string
}

export interface DnsRecordInput {
  name: string
  type: string
  value: string
  ttl: number
  line?: string
  lineId?: string
  priority?: number
  weight?: number
  status?: RecordStatus
  remark?: string
  hostAddressId?: string | null
  unbindHost?: boolean
}

export interface DnsHostAddress {
  id: string
  ip: string
  version: number
  scope: 'PUBLIC' | 'PRIVATE'
  isPrimary: boolean
  autoCollected: boolean
}

export interface DnsHost {
  id: string
  source: HostSource
  nodeId?: string
  name: string
  group?: string
  online?: boolean
  remark?: string
  tags: string[]
  status: 'ACTIVE' | 'INACTIVE'
  addresses: DnsHostAddress[]
  recordCount: number
  driftCount: number
  createdAt?: string
  updatedAt?: string
}

export interface DnsHostUsageRow {
  zoneId: string
  zoneName: string
  accountId: string
  accountName: string
  provider: ProviderKind
  recordId: string
  remoteId: string
  name: string
  fqdn: string
  type: string
  value: string
  line: string
  status: RecordStatus
  drift: DriftState
  addressId: string
  syncedAt?: string
}

export interface DnsHostLookupHit {
  hostId: string
  hostName: string
  hostSource: HostSource
  addressId: string
  ip: string
  scope: string
}

export interface DnsHostMatchItem {
  zoneId: string
  zoneName: string
  accountName: string
  provider: ProviderKind
  remoteId: string
  name: string
  fqdn: string
  type: string
  value: string
  line: string
  candidates: DnsHostLookupHit[]
  ambiguous: boolean
}

export interface DnsHostImportRow {
  line: number
  name: string
  ips: string[]
  tags: string[]
  remark?: string
  action: 'create' | 'update' | 'error'
  error?: string
}

export interface DnsRolloutPlanItem {
  zoneId: string
  zoneName: string
  accountId: string
  accountName: string
  provider: ProviderKind
  remoteId: string
  fqdn: string
  type: string
  line: string
  currentIp: string
  newIp: string
  readonly: boolean
  drift: DriftState
}

export interface DnsRolloutPlan {
  hostId: string
  hostName: string
  hostSource: HostSource
  addressId: string
  oldIp: string
  newIp: string
  version: number
  affectedCount: number
  hasReadonly: boolean
  items: DnsRolloutPlanItem[]
}

export interface DnsRolloutItemResult {
  zoneId: string
  zoneName: string
  remoteId: string
  fqdn: string
  ok: boolean
  errorCode?: string
  providerCode?: string
  errorMessage?: string
  requestId?: string
}

export interface DnsRolloutResult {
  hostUpdated: boolean
  oldIp: string
  newIp: string
  succeeded: number
  failed: number
  results: DnsRolloutItemResult[]
}

export interface DnsAuditEntry {
  id: string
  accountId?: string
  zoneId?: string
  zoneName: string
  action: string
  before?: unknown
  after?: unknown
  result: 'ok' | 'failed'
  errorCode?: string
  errorMessage?: string
  requestId?: string
  createdAt: string
}

export type DnsHttpsState =
  | 'OK'
  | 'HTTP_ERROR'
  | 'DNS_ERROR'
  | 'TLS_ERROR'
  | 'TIMEOUT'
  | 'NETWORK_ERROR'
  | 'INVALID'

export interface DnsHttpsCheckResult {
  domain: string
  state: DnsHttpsState
  ok: boolean
  httpStatus?: number
  finalUrl?: string
  error?: string
  elapsedMs: number
  checkedAt: string
}

export interface DnsDomainResolution {
  domain: string
  zoneId: string
  zoneName: string
  provider: ProviderKind
  records: string[]
  hasDrift: boolean
  allActive: boolean
}

export interface DnsCnameTarget {
  fqdn: string
  zoneId: string
  zoneName: string
  types: string[]
  summary: string
}
