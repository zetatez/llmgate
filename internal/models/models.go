package models

import "time"

// GatewayToken 是网关消费令牌（sk-xxx）：管理员可维护多个，供不同客户端使用。
type GatewayToken struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`         // 备注名，便于区分用途
	TokenHash  string `json:"-"`            // 令牌哈希（鉴权用）
	TokenEnc   string `json:"-"`            // AES 加密的令牌（支持回显）
	Enabled    int    `json:"enabled"`      // 1 启用 / 0 禁用
	ExpiresAt  int64  `json:"expires_at"`   // 过期时间（unix 秒），0 = 永不过期
	LastUsedAt int64  `json:"last_used_at"` // 最近使用时间
	CreatedAt  int64  `json:"created_at"`
}

// Channel 表示一个上游套餐（渠道）。
type Channel struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	BaseURL       string `json:"base_url"`
	Adapter       string `json:"adapter"`
	Priority      int    `json:"priority"`
	Weight        int    `json:"weight"`
	TimeoutMS     int    `json:"timeout_ms"`
	Enabled       int    `json:"enabled"`
	HealthState   string `json:"health_state"`   // healthy / cooldown
	CooldownUntil int64  `json:"cooldown_until"` // 冷却截止（unix 秒），0=无
	ExtraHeaders  string `json:"extra_headers"`  // 渠道附加请求头（JSON 字符串），如 {"x-opencode-session":"..."}
	Note          string `json:"note"`
	CreatedAt     int64  `json:"created_at"`
	UpdatedAt     int64  `json:"updated_at"`
	// 仅列表接口填充，便于管理端展示规模
	KeyCount   int `json:"key_count"`
	RouteCount int `json:"route_count"`
}

// ChannelKey 是渠道下的一个 API Key。
type ChannelKey struct {
	ID          int64  `json:"id"`
	ChannelID   int64  `json:"channel_id"`
	Name        string `json:"name"`   // Key 备注名，便于区分管理
	Source      string `json:"source"` // 来源（如官网/中转/朋友）
	Remark      string `json:"remark"` // 备注
	APIKeyEnc   string `json:"-"`      // AES-GCM 加密后的 hex
	AKEnc       string `json:"-"`      // AES-GCM 加密后的 Access Key（可空；SK 仍存 APIKeyEnc）
	SecretSplit int    `json:"-"`      // 1 = AK/SK 已分开存储；0 = 旧版合并 "AK:SK"
	Enabled     int    `json:"enabled"`
	Weight      int    `json:"weight"`
	LastUsedAt  int64  `json:"last_used_at"`
	CreatedAt   int64  `json:"created_at"`
}

// ModelRoute 定义对外模型名到上游渠道的映射。
type ModelRoute struct {
	ID            int64  `json:"id"`
	DisplayName   string `json:"display_name"`
	ChannelID     int64  `json:"channel_id"`
	UpstreamModel string `json:"upstream_model"`
	UpstreamName  string `json:"upstream_name"` // 上游官方展示名（如 DeepSeek-V4.1-Flash），用于跨渠道识别同一模型
	Priority      int    `json:"priority"`
	Weight        int    `json:"weight"`
	Enabled       int    `json:"enabled"`
	Custom        int    `json:"custom"` // 1=管理员手工创建的自定义路由；0=自动同步路由
	CreatedAt     int64  `json:"created_at"`
	UpdatedAt     int64  `json:"updated_at"`
}

// RequestLog 记录一次网关转发的用量与结果。
type RequestLog struct {
	ID               int64  `json:"id"`
	DisplayModel     string `json:"display_model"`
	ChannelID        int64  `json:"channel_id"`
	KeyID            int64  `json:"key_id"`
	ChannelName      string `json:"channel_name"` // 查询时联表填充，非存储字段
	UpstreamModel    string `json:"upstream_model"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	TotalTokens      int64  `json:"total_tokens"`
	LatencyMS        int64  `json:"latency_ms"`
	Status           string `json:"status"` // success / error
	ErrorCode        string `json:"error_code"`
	Stream           int    `json:"stream"`
	CreatedAt        int64  `json:"created_at"`
}

// Setting 为全局配置 KV。
type Setting struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Now 返回当前 unix 秒（写入时间字段统一入口）。
func Now() int64 { return time.Now().Unix() }
