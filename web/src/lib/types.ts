export type DeviceStatus =
  | 'online'
  | 'offline'
  | 'degraded'
  | 'auth_failed'
  | 'host_key_changed'
  | 'updating'
  | 'rebooting'
  | 'unknown'
  | 'monitoring_disabled'

export interface Tag {
  id: number
  name: string
  color: string
}

export interface Group {
  id: number
  name: string
  description: string
  color: string
  device_count: number
}

export interface Device {
  id: string
  name: string
  host: string
  port: number
  username: string
  group_id?: number | null
  group_name?: string
  description: string
  monitoring_enabled: boolean
  poll_interval: number
  check_interval: number
  info_interval: number
  interface_interval: number
  log_interval: number
  update_check_interval: number
  update_check_time: string
  channel: string
  auto_update: boolean
  update_delay_days: number
  maintenance_start: string
  maintenance_end: string
  allowed_weekdays: string
  priority: number
  critical: boolean
  allow_critical_auto: boolean
  routerboot_auto: boolean
  backup_enabled: boolean
  backup_schedule: string
  backup_frequency: string
  backup_weekday: number
  backup_monthday: number
  backup_retention_days: number
  notifications_enabled: boolean
  monitor_interfaces: string[]
  check_targets: string[]
  host_key_fingerprint?: string
  host_key_approved_at: number
  host_key_changed_at: number
  status: DeviceStatus
  status_since: number
  status_detail: string
  last_seen_at: number
  last_poll_at: number
  last_poll_ok_at: number
  last_update_check_at: number
  last_error: string
  consecutive_failures: number
  created_at: number
  updated_at: number
  tag_ids: number[]
  tags: Tag[]
  has_password: boolean
}

export interface DeviceInfo {
  identity: string
  board_name: string
  model: string
  serial: string
  architecture: string
  cpu_model: string
  cpu_count: number
  cpu_frequency: number
  ram_total: number
  disk_total: number
  ros_version: string
  ros_channel: string
  routerboot_current: string
  routerboot_upgrade: string
  routerboard: boolean
  packages: { name: string; version: string; build_time: string; disabled: boolean; scheduled: string }[]
  health: Record<string, string>
  features: {
    routerboard: boolean
    health: boolean
    wireguard: boolean
    ipsec: boolean
    dhcp: boolean
    ppp: boolean
    chr: boolean
    routeros7: boolean
  }
  uptime_seconds: number
  temperature?: number
  voltage?: number
  collected_at: number
}

export interface Snapshot {
  source?: string
  device_id?: string
  ts: number
  cpu_load?: number | null
  ram_used?: number | null
  ram_total?: number | null
  disk_used?: number | null
  disk_total?: number | null
  temperature?: number | null
  uptime?: number | null
  ping_rtt?: number | null
  ping_loss?: number | null
  rx_bps?: number | null
  tx_bps?: number | null
  rx_pps?: number | null
  tx_pps?: number | null
}

export interface Candidate {
  device_id: string
  channel: string
  version: string
  installed_version: string
  first_seen_at: number
  last_seen_at: number
  notified_at: number
}

export interface DeviceRow extends Device {
  info: DeviceInfo
  metrics?: Snapshot
  candidate?: Candidate
}

export interface Interface {
  name: string
  type: string
  comment: string
  mac: string
  mtu: number
  running: boolean
  disabled: boolean
  link_speed_mbps: number
  rx_bytes?: number | null
  tx_bytes?: number | null
  rx_packets?: number | null
  tx_packets?: number | null
  rx_errors?: number | null
  tx_errors?: number | null
  rx_drops?: number | null
  tx_drops?: number | null
  first_seen: number
  last_seen: number
}

export interface MetricPoint {
  offline?: boolean
  empty_bucket?: boolean
  ts: number
  cpu_load?: number | null
  ram_used?: number | null
  ram_total?: number | null
  disk_used?: number | null
  disk_total?: number | null
  temperature?: number | null
  uptime?: number | null
  ping_rtt?: number | null
  ping_loss?: number | null
  rx_bps?: number | null
  tx_bps?: number | null
  rx_pps?: number | null
  tx_pps?: number | null
}

export interface InterfacePoint {
  ts: number
  rx_bps?: number | null
  tx_bps?: number | null
  rx_pps?: number | null
  tx_pps?: number | null
  rx_errors?: number | null
  tx_errors?: number | null
  rx_drops?: number | null
  tx_drops?: number | null
}

export interface MetricSeries {
  from: number
  to: number
  step: number
  points: MetricPoint[]
  interfaces?: Record<string, InterfacePoint[]>
}

export interface UpdateInfo {
  device_id: string
  device_name: string
  host: string
  installed_version: string
  policy_channel: string
  actual_channel: string
  candidate?: Candidate
  auto_update: boolean
  critical: boolean
  ready_at: number
  in_window: boolean
  next_window: number
  status: DeviceStatus
}

export interface Job {
  id: string
  type: string
  device_id?: string
  device_name?: string
  initiator: string
  status: string
  stage: string
  progress: number
  priority: number
  message: string
  error: string
  payload?: Record<string, unknown>
  result?: Record<string, unknown>
  scheduled_at: number
  created_at: number
  started_at: number
  finished_at: number
  updated_at: number
  cancel_requested: boolean
}

export interface JobEvent {
  id: number
  ts: number
  stage: string
  level: string
  message: string
}

export interface QueueState {
  paused: boolean
  reason: string
  paused_at: number
}

export interface Notification {
  id: number
  created_at: number
  level: 'info' | 'success' | 'warning' | 'critical'
  type: string
  title: string
  body: string
  params?: Record<string, unknown>
  device_id?: string
  job_id?: string
  read_at: number
}

export interface Backup {
  id: string
  device_id: string
  device_name: string
  kind: string
  reason: string
  job_id: string
  path: string
  size: number
  sha256: string
  ros_version: string
  routerboot_version: string
  model: string
  serial: string
  identity: string
  result: string
  error: string
  created_at: number
  snapshot_id?: string
  snapshot_size: number
  files: string[]
  has_binary: boolean
  has_export: boolean
}

export interface ConfigSnapshot {
  id: string
  device_id: string
  backup_id: string
  size: number
  sha256: string
  reason: string
  created_at: number
  content?: string
}

export interface DiffLine {
  kind: 'context' | 'add' | 'delete' | 'hunk' | 'file'
  text: string
  old_no?: number
  new_no?: number
}

export interface Channel {
  id: string
  kind: 'smtp' | 'telegram' | 'webhook'
  name: string
  enabled: boolean
  min_level: string
  events: string[]
  config: Record<string, any>
  created_at: number
  updated_at: number
}

export interface AuditEntry {
  id: number
  ts: number
  actor: string
  action: string
  target: string
  result: string
  client_ip: string
  details?: string
}

export interface UpdateHistoryRow {
  id: number
  device_id: string
  device_name: string
  job_id: string
  kind: string
  from_version: string
  to_version: string
  channel: string
  started_at: number
  finished_at: number
  result: string
  message: string
}

export type Dependency = Device

export interface Preview {
  fingerprint: string
  host_key: string
  identity: string
  model: string
  board_name: string
  serial: string
  version: string
  routeros7: boolean
  compatible: boolean
  message: string
  system?: unknown
}

export interface CSVRow {
  line: number
  name: string
  host: string
  port: number
  username: string
  group: string
  tags: string[]
  description: string
  errors: string[]
  valid: boolean
  duplicate: boolean
}

export interface SessionInfo {
  authenticated: boolean
  setup_required: boolean
  user?: { id: number; username: string }
  csrf_token?: string
  instance_name: string
  version: string
  locale: string
  theme: string
  timezone: string
}

export interface DashboardCounts {
  devices: number
  online?: number
  offline?: number
  degraded?: number
  auth_failed?: number
  host_key_changed?: number
  monitoring_disabled?: number
  updates_available?: number
  routerboot_available?: number
  errors?: number
  active_jobs?: number
}

export interface UpcomingUpdate {
  device_id: string
  device_name: string
  version: string
  at: number
  job_id?: string
}

export interface DashboardData {
  counts: DashboardCounts
  devices: DeviceRow[]
  recent_events: Notification[]
  queue: { items: Job[]; state: QueueState }
  backups: { total_bytes: number; count: number; last_created_at: number }
  upcoming: UpcomingUpdate[]
  icmp_available: boolean
  timezone: string
  server_time: number
}

export interface IPAddressRow {
  address: string
  network: string
  interface: string
  disabled: boolean
  dynamic: boolean
  comment: string
}

export interface RouteRow {
  dst_address: string
  gateway: string
  distance: number
  active: boolean
  dynamic: boolean
  disabled: boolean
  table: string
  comment: string
}

export interface DHCPLease {
  address: string
  mac: string
  hostname: string
  status: string
  server: string
  expires_in: string
  comment: string
  dynamic: boolean
}

export interface DHCPServer {
  name: string
  interface: string
  pool: string
  lease_time: string
  disabled: boolean
  comment: string
}

export interface VPNPeer {
  kind: string
  name: string
  interface: string
  remote_address: string
  local_address: string
  state: string
  uptime: string
  comment: string
}

export interface LogEntry {
  time: string
  topics: string
  message: string
  received: number
}

export interface DeviceDetail {
  device: Device
  info: DeviceInfo
  interfaces: Interface[]
  update: UpdateInfo
  metrics?: Snapshot
}

export interface SystemInfoResponse {
  version: { version: string; commit?: string; build_time?: string; go_version?: string }
  hostname: string
  started_at: number
  uptime_seconds: number
  timezone: string
  database: Record<string, unknown>
  backups: { total_bytes: number; count: number }
  icmp_available: boolean
  queue: QueueState
  active_jobs: number
  sessions: { ttl_hours: string; secure_cookies: boolean }
  session_cookies_http_only: boolean
  setup_completed: boolean
  listen_addr: string
  paths: { data: string; backups: string }
}
