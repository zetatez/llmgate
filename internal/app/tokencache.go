package app

import (
	"sync"
	"time"

	"llmgate/internal/models"
	"llmgate/internal/store"
)

// gatewayTokenCacheTTL 网关令牌鉴权结果的内存缓存时长。
// 网关每个请求都要校验一次 sk-xxx：缓存命中后可直接跳过 token_hash 的数据库查询，
// 显著降低高频转发时的 SQLite 读压力。管理端增删改/轮换令牌时通过
// InvalidateGatewayTokenCache 主动失效，因此禁用/吊销能立即生效。
const gatewayTokenCacheTTL = 30 * time.Second

type cachedGatewayToken struct {
	token   *models.GatewayToken
	expires time.Time
}

// gatewayTokenCache 缓存挂在 App 实例上（而非包级全局），
// 保证不同数据库实例（如测试）之间互不影响。
type gatewayTokenCache struct {
	mu      sync.RWMutex
	entries map[string]cachedGatewayToken
}

// LookupGatewayToken 先查内存缓存，未命中再查库并回填。
// 负缓存（token 不存在/已禁用）同样缓存，避免无效令牌反复打库。
func (a *App) LookupGatewayToken(hash string) (*models.GatewayToken, error) {
	now := time.Now()
	a.tokenCache.mu.RLock()
	entry, ok := a.tokenCache.entries[hash]
	a.tokenCache.mu.RUnlock()
	if ok && now.Before(entry.expires) {
		return entry.token, nil
	}

	token, err := store.GetGatewayTokenByHash(a.DB, hash)
	if err != nil {
		return nil, err
	}

	a.tokenCache.mu.Lock()
	// 防无界增长：阈值内正常写入，超限则整体重置（个人网关令牌数量极少）。
	if len(a.tokenCache.entries) > 10000 {
		a.tokenCache.entries = map[string]cachedGatewayToken{}
	}
	if a.tokenCache.entries == nil {
		a.tokenCache.entries = map[string]cachedGatewayToken{}
	}
	a.tokenCache.entries[hash] = cachedGatewayToken{token: token, expires: now.Add(gatewayTokenCacheTTL)}
	a.tokenCache.mu.Unlock()
	return token, nil
}

// InvalidateGatewayTokenCache 使某个令牌哈希的鉴权缓存立即失效
// （创建/更新/轮换/删除令牌后调用）。
func (a *App) InvalidateGatewayTokenCache(hash string) {
	if hash == "" {
		return
	}
	a.tokenCache.mu.Lock()
	delete(a.tokenCache.entries, hash)
	a.tokenCache.mu.Unlock()
}
