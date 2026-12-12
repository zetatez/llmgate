// 与后端 /api/admin/* 对应的数据模型

export interface Channel {
  id: number
  name: string
  base_url: string
  adapter: string
  priority: number
  weight: number
  timeout_ms: number
  enabled: number
  health_state: string
  extra_headers: string
  note: string
  created_at: number
  updated_at: number
  key_count?: number
  route_count?: number
}

export interface ChannelKeyItem {
  id: number
  channel_id: number
  name: string
  source: string
  remark: string
  masked: string
  key_tail: string
  has_ak: boolean
  ak_masked: string
  sk_masked: string
  enabled: number
  effective_enabled: number
  weight: number
  last_used_at: number
}

export interface ModelRoute {
  id: number
  display_name: string
  channel_id: number
  channel_name: string
  channel_enabled: number
  effective_enabled: number
  upstream_model: string
  priority: number
  weight: number
  enabled: number
  custom: number
}

/** 网关消费令牌（sk-xxx）：管理员可维护多个，均为全局。 */
export interface GatewayToken {
  id: number
  name: string
  enabled: number
  expires_at: number
  last_used_at: number
  created_at: number
  has_token: boolean
  token_tail: string
  /** 仅创建/轮换/回显时返回明文 */
  token?: string
}

export interface RequestLog {
  id: number
  display_model: string
  channel_id: number
  key_id: number
  channel_name?: string
  upstream_model: string
  prompt_tokens: number
  completion_tokens: number
  total_tokens: number
  latency_ms: number
  status: string
  error_code: string
  stream: number
  created_at: number
}

export interface UsagePoint {
  date: string
  requests: number
  success: number
  errors: number
  total_tokens: number
  prompt_tokens: number
}

export interface UsageSummary {
  total_requests: number
  success: number
  errors: number
  total_tokens: number
  prompt_tokens: number
  completion_tokens: number
}

export interface ChannelDayStat {
  channel_id: number
  name: string
  health: string
  today_requests: number
  today_errors: number
}

export interface UsageHourPoint {
  hour: string
  requests: number
  tokens: number
}

export interface DashboardPayload {
  days: number
  week: UsagePoint[]
  week_models: UsageModelPoint[]
  models: ModelUsage[]
  models_prev: ModelUsage[]
  hours: UsageHourPoint[]
  today: UsageSummary
  channel_stats: ChannelDayStat[]
  failures: RequestLog[]
  recent_failures: number
}

export interface UsageModelPoint {
  date: string
  model: string
  requests: number
  tokens: number
}

export interface SettingItem {
  classification: string
  key: string
  val: string
  description: string
}

/** 更新设置时的载荷：仅需 key/val（分类与描述由后端下发）。 */
export interface SettingValue {
  key: string
  val: string
}

export interface ModelUsage {
  model: string
  requests: number
  total_tokens: number
  prompt_tokens: number
  completion_tokens: number
}