// InterceptOverview 对应 GET /api/intercept 的 overview
export interface InterceptOverview {
  enabled: boolean
  refusal_count: number
  user_refusal_count: number
  system_refusal_count: number
  banned_device_count: number
  active_strike_devices: number
  total_refusal_hits: number
  total_ban_hits: number
  builtin_hard_rules: number
  custom_hard_rules: number
}

// RefusalTrack 是拒答缓存轨道
export type RefusalTrack = 'user' | 'combined' | 'system'

// RefusalEntry 对应 internal/intercept 的 RefusalEntry
export interface RefusalEntry {
  fingerprint: string
  track: RefusalTrack
  model: string
  origin: string
  reason: string
  preview: string
  has_signature: boolean
  hit_count: number
  created_at: string
  last_seen_at: string
}

// RefusalPage 对应 GET /api/intercept/refusals
export interface RefusalPage {
  items: RefusalEntry[]
  total: number
}

// DeviceBan 对应 internal/intercept 的 DeviceBan
export interface DeviceBan {
  device_id: string
  source: string
  label: string
  reason: string
  preview: string
  strike_count: number
  hit_count: number
  manual: boolean
  banned_at: string
  last_seen_at: string
}

// DeviceActivity 对应 internal/intercept 的 DeviceActivity
export interface DeviceActivity {
  device_id: string
  source: string
  label: string
  strikes: number
  last_reason: string
  preview: string
  last_seen_at: string
}

// DevicesResponse 对应 GET /api/intercept/devices
export interface DevicesResponse {
  bans: DeviceBan[]
  total: number
  active: DeviceActivity[]
}
