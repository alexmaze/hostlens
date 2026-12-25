export interface DiskInfo {
  mount_point: string
  total_bytes: number
  used_bytes: number
  used_percent: number
}

export interface DiskIOStats {
  read_bytes_per_sec: number
  write_bytes_per_sec: number
}

export interface NetIOStats {
  rx_bytes_per_sec: number
  tx_bytes_per_sec: number
}

export interface HostInfo {
  hostname: string
  os: string
  kernel: string
  arch: string
  cpu_cores: number
  cpu_percent: number
  mem_total_bytes: number
  mem_used_bytes: number
  mem_percent: number
  swap_total_bytes: number
  swap_used_bytes: number
  load1: number
  load5: number
  load15: number
  uptime_seconds: number
  disks: DiskInfo[]
  disk_io?: DiskIOStats
  net_io?: NetIOStats
  local_ips: string[]
  public_ip: string
  timestamp: string
}

export interface PortMapping {
  ip?: string
  private_port: number
  public_port?: number
  type: string
}

export interface MountInfo {
  type: string
  source: string
  destination: string
  rw: boolean
}

export interface NetworkInfo {
  name: string
  ip_address: string
  aliases?: string[]
  gateway?: string
}

export interface ContainerInfo {
  id: string
  short_id: string
  name: string
  image: string
  state: string
  status: string
  health?: string
  created: number
  started_at?: string
  restart_count: number
  restart_policy?: string
  compose_project?: string
  compose_service?: string
  work_dir?: string
  config_files?: string[]
  ports: PortMapping[]
  mounts: MountInfo[]
  networks: NetworkInfo[]
  env: string[]
  labels: Record<string, string>
  command?: string
  tty: boolean
  mem_bytes?: number
  mem_limit?: number
  cpu_percent?: number
  node_id?: string
  node_name?: string
}

export interface CaddyUpstream {
  target: string
  host: string
  port?: string
  matcher?: string
}

export interface DomainRoute {
  domains: string[]
  primary: string
  upstreams: CaddyUpstream[]
  has_basic_auth: boolean
  has_respond: boolean
  raw_block: string
  source_file: string
  line_start: number
  line_end: number
  project_id?: string
  project_name?: string
  target_summary?: string
  status: 'up' | 'down' | 'static' | 'unknown'
  node_id?: string
  node_name?: string
}

export interface GitInfo {
  is_repo: boolean
  branch?: string
  commit_hash?: string
  commit_message?: string
  commit_date?: string
  remote_url?: string
  dirty_count: number
}

export interface ConfigFileRef {
  name: string
  path: string
  size: number
}

export interface MetaLink {
  label: string
  url: string
}

export interface ProjectMeta {
  note: string
  tags: string[]
  links: MetaLink[]
  updated_at?: string
}

export interface ListeningPort {
  proto: string
  address: string
  port: number
  process: string
  pid: number
  cmdline?: string
  cwd?: string
  systemd_service?: string
  mem_bytes?: number
  cpu_percent?: number
}

export interface ProjectSummary {
  id: string
  name: string
  kind: 'compose' | 'container' | 'host' | 'workspace'
  status: 'running' | 'partial' | 'stopped' | 'idle'
  work_dir?: string
  config_files: ConfigFileRef[]
  git?: GitInfo
  containers: ContainerInfo[]
  domains: DomainRoute[]
  host_ports: ListeningPort[]
  mem_bytes?: number
  cpu_percent?: number
  meta: ProjectMeta
  node_id?: string
  node_name?: string
}

export interface Snapshot {
  projects: ProjectSummary[]
  domains: DomainRoute[]
  containers: ContainerInfo[]
}

export interface SystemdService {
  name: string
  load_state: string
  active_state: string
  sub_state: string
  description: string
  mem_bytes?: number
  cpu_percent?: number
}

export interface PM2Process {
  name: string
  pm_id: number
  pid: number
  status: string
  cpu: number
  memory: number
  restarts: number
  cwd?: string
  script?: string
}

export interface HostServicesData {
  listening_ports: ListeningPort[]
  systemd: SystemdService[]
  pm2: PM2Process[]
}

export interface CronJob {
  source: string
  schedule: string
  user?: string
  command: string
}

export interface SystemdTimer {
  unit: string
  activates: string
  next: string
  last: string
}

export interface CronData {
  jobs: CronJob[]
  timers: SystemdTimer[]
}

export interface ConfigFileContent {
  path: string
  name: string
  content: string
  truncated: boolean
}

export interface NodeCounts {
  projects: number
  domains: number
  containers: number
  running_containers: number
}

export interface UpgradeStatus {
  state: 'downloading' | 'restarting' | 'success' | 'failed'
  target_version?: string
  target_sha256?: string
  message?: string
  started_at?: string
  updated_at?: string
}

export interface NodeView {
  enrolled: boolean
  rotated_at?: string
  id: string
  name: string
  group: string
  tags: string[]
  note: string
  is_local: boolean
  online: boolean
  agent_version?: string
  binary_sha256?: string
  capabilities?: string[]
  supports_self_upgrade: boolean
  supports_config_manage: boolean
  supports_file_manager: boolean
  update_available: boolean
  update_reason?: 'version' | 'build'
  update_unavailable_reason?: string
  upgrade?: UpgradeStatus
  os?: string
  arch?: string
  hostname?: string
  created_at: string
  last_seen_at?: string
  last_snapshot_at?: string
  host?: HostInfo
  counts: NodeCounts
}

export interface NodesResponse {
  nodes: NodeView[]
  hub_version: string
  hub_commit?: string
  hub_build_time?: string
  public_url: string
}

export interface HubReleaseInfo {
  current_version: string
  current_commit?: string
  current_build_time?: string
  repo: string
  latest_version?: string
  tag_name?: string
  release_name?: string
  release_notes?: string
  release_url?: string
  published_at?: string
  update_available: boolean
  checked_at?: string
  check_error?: string
  upgrade?: UpgradeStatus
}

export interface CreateNodeReq {
  id?: string
  name: string
  group?: string
  tags?: string[]
  note?: string
}

export interface CreateNodeRes {
  node: NodeView
  enrollment_code: string
  expires_at: string
  install_command: string
}

export interface UpdateNodeReq {
  name?: string
  group?: string
  tags?: string[]
  note?: string
}

export type RotateTokenRes = { node_id: string; reconnecting: true } | CreateNodeRes

export interface UpgradeNodeRes {
  node_id: string
  upgrade: UpgradeStatus
}

export interface UpgradeAllNodesRes {
  started: string[]
  skipped: { node_id: string; name: string; reason: string }[]
}

export interface HostLensConfigPayload {
  path: string
  content: string
}

export interface HostLensConfigUpdateRes {
  path: string
  restarting: boolean
}

export interface FileBookmark {
  label: string
  path: string
}

export interface FileEntry {
  name: string
  path: string
  is_dir: boolean
  is_symlink?: boolean
  link_target?: string
  size: number
  mode: string
  perm: string
  mod_time: string
  owner?: string
  group?: string
  ext?: string
}

export interface FileListResult {
  path: string
  parent?: string
  allowed_roots?: string[]
  bookmarks?: FileBookmark[]
  entries: FileEntry[]
}

export interface FileReadResult {
  path: string
  name: string
  size: number
  mode: string
  mod_time: string
  content: string
  is_binary: boolean
  truncated: boolean
  preview_mode?: 'full' | 'head' | 'tail'
  mime_type: string
}

export interface FileExtractResult {
  archive_path: string
  dest_dir: string
  files_count: number
  dirs_count: number
}

export interface AuthStatus {
  initialized: boolean
  authenticated: boolean
  pending_stage?: 'setup_totp' | 'verify_totp' | ''
  username?: string
  session_id?: string
  totp_enabled?: boolean
  remaining_recovery_codes?: number
}

export interface AuthSessionView {
  id: string
  username: string
  remember_me: boolean
  ip: string
  user_agent: string
  created_at: string
  last_seen_at: string
  expires_at: string
  current: boolean
}

export interface AuthAuditEvent {
  id: string
  timestamp: string
  event: string
  username?: string
  ip?: string
  user_agent?: string
  detail?: string
}

export type NavTab =
  | 'nodes'
  | 'overview'
  | 'domains'
  | 'dns'
  | 'subhub'
  | 'containers'
  | 'host'
  | 'cron'
  | 'files'

export type TerminalKind = 'host' | 'container'
export type TerminalStatus = 'connecting' | 'connected' | 'closed' | 'error'

export interface TerminalOpenRequest {
  nodeId: string
  nodeName?: string
  kind: TerminalKind
  containerId?: string
  containerName?: string
  cwd?: string
  shell?: string
}

export interface TerminalTab extends TerminalOpenRequest {
  id: string
  title: string
  reconnectSeq: number
}

export interface NodePolicy {
  permissions: Record<string, boolean>
  allowed_roots: string[] | null
}

export interface NodePolicyView {
  path: string
  exists: boolean
  editable: boolean
  terminal_enabled: boolean
  revision: string
  active_revision: string
  policy: NodePolicy
  active: NodePolicy
}

export interface NodePolicyUpdate {
  revision: string
  permissions: Record<string, boolean>
  allowed_roots?: string[]
}
