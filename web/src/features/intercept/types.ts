import type { RequestRecord } from '@/features/requests/types'

export type StageId = 'device' | 'distill' | 'hard-regex' | 'refusal'
export type ViewKey = 'all' | StageId | 'pass'
export type InterceptRange = 'today' | '7d' | '30d'
export type RuleScope = 'all' | 'user' | 'system'
export type RuleAction = 'strike' | 'ban'
export type HardRegexCategory = 'jailbreak' | 'crack' | 'nsfw' | 'custom'

export const STAGES: StageId[] = ['device', 'distill', 'hard-regex', 'refusal']
export const VIEW_ORDER: ViewKey[] = ['all', 'device', 'distill', 'hard-regex', 'refusal', 'pass']

// InterceptOverview 对应 GET /api/intercept 的 overview
export interface InterceptOverview {
  enabled: boolean
  device_ban_enabled: boolean
  distill_enabled: boolean
  hard_regex_enabled: boolean
  refusal_enabled: boolean
  distill_rules_total: number
  distill_rules_enabled: number
  distill_hard_needles: number
  distill_needles: number
  distill_fingerprints: number
  hard_regex_total: number
  hard_regex_enabled_count: number
  refusal_count: number
  user_refusal_count: number
  system_refusal_count: number
  banned_device_count: number
  active_strike_devices: number
  total_refusal_hits: number
  total_ban_hits: number
}

// InterceptHitRow 对应 GET /api/intercept/stats 的 blocks 行
export interface InterceptHitRow {
  by: string
  keyword: string
  rule: string
  count: number
}

// InterceptPassRow 对应 GET /api/intercept/stats 的 passes 行
export interface InterceptPassRow {
  by: string
  count: number
}

// InterceptStats 对应 GET /api/intercept/stats
export interface InterceptStats {
  since: string
  total: number
  blocked: number
  passed: number
  upstream_refusals: number
  blocks: InterceptHitRow[]
  passes: InterceptPassRow[]
}

// InterceptFeedResponse 对应 GET /api/intercept/feed
export interface InterceptFeedResponse {
  rows: RequestRecord[]
  more: boolean
  since: string
}

// InterceptVerdict 对应 requests.intercept JSON
export interface InterceptVerdict {
  kind: 'block' | 'pass' | 'upstream_refusal'
  by: string
  keyword?: string
  rule?: string
}

// DistillRule 是蒸馏检测关单条结构化正则
export interface DistillRule {
  enabled: boolean
  scope: RuleScope
  pattern: string
}

export interface DistillStructureConfig {
  min_max_tokens: number
  require_no_tools: boolean
  require_single_turn: boolean
  contest_pattern: string
}

export interface DistillErrorConfig {
  status: number
  message: string
}

export interface DistillConfig {
  enabled: boolean
  high_action: RuleAction
  medium_action: RuleAction
  error: DistillErrorConfig
  structure: DistillStructureConfig
  hard_needles: string[]
  needles: string[]
  fingerprints: string[]
  rules?: DistillRule[] | null
}

export interface DistillView {
  enabled: boolean
  high_action: RuleAction
  medium_action: RuleAction
  error: DistillErrorConfig
  structure: DistillStructureConfig
  hard_needles: string[]
  needles: string[]
  fingerprints: string[]
  rules: DistillRule[]
  builtin_rules: DistillRule[]
  rules_customized: boolean
}

// HardRegexRule 是硬正则关单条结构化规则
export interface HardRegexRule {
  enabled: boolean
  category: HardRegexCategory
  scope: RuleScope
  action: RuleAction
  pattern: string
}

export interface HardRegexConfig {
  enabled: boolean
  strip_reminders: boolean
  expand_base64: boolean
  rules?: HardRegexRule[] | null
}

export interface HardRegexView {
  enabled: boolean
  strip_reminders: boolean
  expand_base64: boolean
  rules: HardRegexRule[]
  builtin_rules: HardRegexRule[]
  rules_customized: boolean
}

// TestInterceptInput 对应 POST /api/intercept/test
export interface TestInterceptInput {
  model: string
  system: string
  user: string
  history_users?: string[]
  max_output_tokens?: number | null
  thinking_budget?: number | null
  reasoning_effort?: string
  has_tools: boolean
  device_id?: string
}

export interface TestGateStep {
  gate: StageId
  status: 'passed' | 'blocked' | 'skipped'
  detail?: string
  category?: string
  layer?: string
  keyword?: string
  rule?: string
  action?: string
}

export interface TestInterceptResult {
  blocked: boolean
  gate?: StageId
  http_status?: number
  message?: string
  action?: string
  keyword?: string
  rule?: string
  steps: TestGateStep[]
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

export function parseVerdict(raw?: string): InterceptVerdict | null {
  if (!raw) return null
  try {
    const parsed = JSON.parse(raw) as Partial<InterceptVerdict>
    if (parsed.kind && parsed.by) {
      return {
        kind: parsed.kind,
        by: parsed.by,
        ...(parsed.keyword !== undefined ? { keyword: parsed.keyword } : {}),
        ...(parsed.rule !== undefined ? { rule: parsed.rule } : {}),
      }
    }
  } catch {
    return null
  }
  return null
}

export function formatShare(part: number, whole: number): string {
  if (!whole || !part) return '0%'
  const pct = (part / whole) * 100
  if (pct < 0.1) return '<0.1%'
  return pct < 10 ? `${pct.toFixed(1)}%` : `${Math.round(pct)}%`
}
