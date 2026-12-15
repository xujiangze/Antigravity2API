import type { RequestRecord } from '@/features/requests/types'

export type StageId = 'device' | 'distill' | 'nsfw' | 'hard-regex' | 'refusal' | 'client-prompt'
export type ViewKey = 'all' | StageId | 'pass'
export type InterceptRange = 'today' | '7d' | '30d'
export type RuleScope = 'all' | 'user' | 'system'
export type RuleAction = 'strike' | 'ban'
export type HardRegexCategory = 'jailbreak' | 'crack' | 'custom'

export const STAGES: StageId[] = [
  'device',
  'distill',
  'nsfw',
  'hard-regex',
  'refusal',
  'client-prompt',
]
export const VIEW_ORDER: ViewKey[] = [
  'all',
  'device',
  'distill',
  'nsfw',
  'hard-regex',
  'refusal',
  'client-prompt',
  'pass',
]

// InterceptOverview 对应 GET /api/intercept 的 overview
export interface InterceptOverview {
  enabled: boolean
  device_ban_enabled: boolean
  distill_enabled: boolean
  nsfw_enabled: boolean
  nsfw_shadow: boolean
  hard_regex_enabled: boolean
  refusal_enabled: boolean
  // client_prompt_mode 是第 6 关客户端识别的模式，prompt_miss_count 是待审清单的条数
  client_prompt_mode: ClientPromptMode
  prompt_miss_count: number
  distill_rules_total: number
  distill_rules_enabled: number
  distill_hard_needles: number
  distill_needles: number
  distill_fingerprints: number
  nsfw_redlines_total: number
  nsfw_redlines_enabled: number
  nsfw_keywords_enabled: number
  nsfw_templates_enabled: number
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

// ClientPromptMode 是第 6 关客户端识别的模式：off 关闭、observe 仅记录、enforce 拦截
export type ClientPromptMode = 'off' | 'observe' | 'enforce'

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
  shadow_hits: number
  upstream_refusals: number
  blocks: InterceptHitRow[]
  shadows: InterceptHitRow[]
  passes: InterceptPassRow[]
}

// CheckStageKey 是出站前本地检查的一个阶段，顺序即执行顺序：删拒绝句、文本预处理、等待风控引擎锁与第 2 至 6 关
export type CheckStageKey =
  'scan' | 'prepare' | 'wait' | 'distill' | 'nsfw' | 'hard' | 'refusal' | 'client'

export const CHECK_STAGES: CheckStageKey[] = [
  'scan',
  'prepare',
  'wait',
  'distill',
  'nsfw',
  'hard',
  'refusal',
  'client',
]

// checkStageOf 把关卡标识对应到检查阶段，设备封禁只查内存表不计时
export function checkStageOf(stage: StageId): CheckStageKey | null {
  if (stage === 'device') return null
  if (stage === 'hard-regex') return 'hard'
  return stage === 'client-prompt' ? 'client' : stage
}

// CheckStageLatency 是本地检查一个阶段在一段时间内的平均与最大耗时（毫秒）
export interface CheckStageLatency {
  stage: CheckStageKey
  avg_ms: number
  max_ms: number
}

// CheckLatencyBucket 是一个时间段内各请求检查总耗时的分布（毫秒）与各阶段耗时
export interface CheckLatencyBucket {
  at: string
  requests: number
  avg_ms: number
  p50_ms: number
  p95_ms: number
  max_ms: number
  stages: CheckStageLatency[]
}

// CheckLatency 对应 GET /api/intercept/latency：一段时间内本地检查耗时的汇总，Buckets 首尾是有记录的时段
export interface CheckLatency {
  since: string
  until: string
  bucket_seconds: number
  requests: number
  avg_ms: number
  p50_ms: number
  p95_ms: number
  max_ms: number
  stages: CheckStageLatency[]
  buckets: CheckLatencyBucket[]
}

// InterceptFeedResponse 对应 GET /api/intercept/feed
export interface InterceptFeedResponse {
  rows: RequestRecord[]
  more: boolean
  since: string
}

// InterceptVerdict 对应 requests.intercept JSON
export interface InterceptVerdict {
  kind: 'block' | 'shadow' | 'pass' | 'upstream_refusal'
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

// NSFWRedlineRule 是成人内容检测关多特征复合红线正则
export interface NSFWRedlineRule {
  enabled: boolean
  scope: RuleScope
  action: RuleAction
  label?: string
  pattern: string
}

// NSFWKeyword 是成人内容检测关加权词条
export interface NSFWKeyword {
  enabled: boolean
  term: string
  weight: number
  scope: RuleScope
  word_bound?: boolean
}

// NSFWTemplate 是成人内容检测关静态破限样本库条目
export interface NSFWTemplate {
  enabled: boolean
  action: RuleAction
  label?: string
  content: string
}

export interface NSFWConfig {
  enabled: boolean
  shadow: boolean
  medium_threshold: number
  high_threshold: number
  medium_action: RuleAction
  high_action: RuleAction
  similarity_enabled: boolean
  similarity: number
  anti_obfuscation: boolean
  scan_prefill: boolean
  code_context_dampen: boolean
  tools_boost_percent: number
  negation_exempt: boolean
  user_turns: number
  redlines?: NSFWRedlineRule[] | null
  keywords?: NSFWKeyword[] | null
  templates?: NSFWTemplate[] | null
  exclusions?: string[] | null
  allowlist?: string[] | null
}

export interface NSFWView {
  enabled: boolean
  shadow: boolean
  medium_threshold: number
  high_threshold: number
  medium_action: RuleAction
  high_action: RuleAction
  similarity_enabled: boolean
  similarity: number
  anti_obfuscation: boolean
  scan_prefill: boolean
  code_context_dampen: boolean
  tools_boost_percent: number
  negation_exempt: boolean
  user_turns: number
  redlines: NSFWRedlineRule[]
  builtin_redlines: NSFWRedlineRule[]
  redlines_customized: boolean
  keywords: NSFWKeyword[]
  builtin_keywords: NSFWKeyword[]
  keywords_customized: boolean
  templates: NSFWTemplate[]
  builtin_templates: NSFWTemplate[]
  templates_customized: boolean
  exclusions: string[]
  builtin_exclusions: string[]
  exclusions_customized: boolean
  allowlist: string[]
  customized: boolean
}

export interface NSFWMatchedTerm {
  term: string
  weight: number
  effective_weight: number
  context?: string
}

export interface NSFWExemptedTerm {
  term: string
  reason: string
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
  assistant_prefill?: string
  history_users?: string[]
  max_output_tokens?: number | null
  thinking_budget?: number | null
  reasoning_effort?: string
  has_tools: boolean
  device_id?: string
  user_agent?: string
}

export interface TestGateStep {
  gate: StageId
  status: 'passed' | 'blocked' | 'shadow' | 'skipped'
  detail?: string
  category?: string
  layer?: string
  keyword?: string
  rule?: string
  action?: string
  shadow?: boolean
  score?: number
  medium_threshold?: number
  high_threshold?: number
  matched_terms?: NSFWMatchedTerm[]
  exempted_terms?: NSFWExemptedTerm[]
}

export interface TestInterceptResult {
  blocked: boolean
  shadow?: boolean
  gate?: StageId
  http_status?: number
  message?: string
  action?: string
  keyword?: string
  rule?: string
  steps: TestGateStep[]
  // timing 是文本预处理与各关卡的耗时（微秒）
  timing: TestTiming
}

// TestTiming 是试跑检测的文本预处理与第 2 至 6 关的耗时（微秒），没有执行的关卡为 0
export interface TestTiming {
  prepare: number
  distill: number
  nsfw: number
  hard: number
  refusal: number
  client: number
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

// PromptMiss 对应 internal/intercept 的 PromptMiss：一份未被规则识别、被拦下的客户端系统提示
export interface PromptMiss {
  fingerprint: string
  preview: string
  chars: number
  // recognized 表示按当前规则这份系统提示已能识别，规则变化后由服务端后台重算
  recognized: boolean
  // observed 为真表示最近一次请求落在仅记录模式，照常放行
  observed: boolean
  hit_count: number
  model: string
  caller: string
  created_at: string
  last_seen_at: string
}

// PromptMissPage 对应 GET /api/intercept/client-prompt
export interface PromptMissPage {
  items: PromptMiss[]
  total: number
  // refreshing 为真表示识别结果正在按新规则后台重算，已能识别的标记是旧规则的结论
  refreshing: boolean
}

// PromptMissText 对应 GET /api/intercept/client-prompt/{fingerprint}
export interface PromptMissText extends PromptMiss {
  text: string
  sentences: string[]
}

// PromptMissTest 对应 POST /api/intercept/client-prompt/test
export interface PromptMissTest {
  recognized: boolean
  matched?: ClientIdentity
}

// ClientIdentity 是客户端身份白名单中的一条：客户端名称与完整身份句
export interface ClientIdentity {
  name: string
  sentence: string
}

// ClientUABypass 是准入 UA 豁免配置：开启后，标准 Antigravity UA 且原始系统提示不含任一豁免触发词的请求跳过客户端准入
export interface ClientUABypass {
  enabled: boolean
  keywords: string[]
}

// ClientIdentitiesView 对应 GET/PUT /api/intercept/client-identities
export interface ClientIdentitiesView {
  identities: ClientIdentity[]
  defaults: ClientIdentity[]
  customized: boolean
  mode: 'off' | 'observe' | 'enforce'
  ua_bypass: ClientUABypass
  ua_bypass_defaults: string[]
  ua_bypass_customized: boolean
}

// ClientIdentityTest 对应 POST /api/intercept/client-identities/test
export interface ClientIdentityTest {
  admitted: boolean
  matched: boolean
  identity: ClientIdentity
  ua_matched: boolean
  ua_bypassed: boolean
  trigger_keyword?: string
}
