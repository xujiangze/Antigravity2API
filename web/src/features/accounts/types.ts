import type { QuotaBucket } from '@/features/quota/types'

// AccountState 对应 internal/app 的账户状态
type AccountState = 'ready' | 'cooling' | 'pending' | 'error' | 'disabled'

// PacingMode 对应 internal/app 的账户配速模式：inherit 继承全局设置，custom 使用账户自己的配速窗口与配速比例，off 关闭
export type PacingMode = 'inherit' | 'custom' | 'off'

// PacingGroup 对应 internal/app 的 pacingGroup，是一个额度组的配速：spend 为配速窗口内的花费（每周额度的比例），limit 为开始配速的界线（配速比例减配速提前量），paced 为当前是否配速中，until 为预计恢复时刻（仅配速中有）
export interface PacingGroup {
  spend: number
  limit: number
  paced: boolean
  until?: string
}

// AccountPacing 对应 internal/app 的 account.pacing，mode 为配速模式，window_hours 与 percent 为生效的配速窗口小时数与配速比例（继承全局或账户自定义，关闭时仍是生效值），headroom_percent 为全局的配速提前量，enabled 为配速对该账户生效（全局开关开启且账户未关闭），paused_until 为暂停配速的截止时刻（未暂停时省略），stale 为额度读取已过期、窗口内花费可能偏低，groups 按额度组列出有每周桶的额度组的配速
export interface AccountPacing {
  enabled: boolean
  mode: PacingMode
  window_hours: number
  percent: number
  headroom_percent: number
  paused_until?: string
  stale: boolean
  groups: Record<string, PacingGroup>
}

// Account 对应 internal/app 的 account，id 即账户邮箱，label 是备注名，proxy 中的密码显示为 xxxxx，priority 是调度优先级，verify_url 是上游要求验证时给出的验证链接，quota_at 是额度的读取时间，shared 按额度组列出共用同一额度池的其他就绪账户，family 是共用同一组每周额度（同一 Google One 家庭群组）的其他账户，ai_credits 为是否开启 AI 积分超额使用，credit_balance 与 credit_minimum 是 Google One AI 积分余额与以积分生成所需的最低余额（付费套餐没有积分时省略），pacing 是额度配速的生效设置、暂停与各额度组在配速窗口内的花费，device 是设备档案及由它决定的主机名与 User-Agent
export interface Account {
  id: string
  label?: string
  state: AccountState
  tier: string
  project: string
  proxy?: string
  priority: number
  added_at: string
  token_expiry?: string
  active: number
  error?: string
  verify_url?: string
  cooldown?: Record<string, string>
  exhausted?: Record<string, string>
  quota: QuotaBucket[]
  quota_at?: string
  shared?: Partial<Record<'gemini' | '3p', string[]>>
  family?: string[]
  ai_credits: boolean
  credit_balance?: number
  credit_minimum?: number
  pacing: AccountPacing
  device: Record<string, string>
}

// SwitchResult 对应 POST /api/accounts/{id}/switch 的返回，account 为本机官方客户端切换到的账户
export interface SwitchResult {
  account: string
}

// LoginMode 对应 internal/app 的登录方式
type LoginMode = 'browser' | 'code'

// Pairing 对应 internal/app 的 pairingToken，供 login --remote 使用
export interface Pairing {
  token: string
  expires_at: string
}

// Login 对应 internal/app 的 loginState
export interface Login {
  id: string
  mode: LoginMode
  url: string
  state: 'pending' | 'completed' | 'failed' | 'canceled'
  account?: string
  error?: string
  expires_at: string
}
