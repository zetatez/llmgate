package app

import (
	"strings"
	"sync"
	"time"
)

// 路由/渠道 Key 缓存的键前缀。Router 写入，管理端改动后按前缀失效。
const (
	CacheKeyCandidatePrefix   = "cand:"
	CacheKeyChannelKeysPrefix = "keys:"
)

type ttlEntry struct {
	value   any
	expires time.Time
}

// ttlCache 是一个带过期时间的内存 KV 缓存（并发安全）。
// 零值可用；挂在 App 实例上，保证不同数据库实例之间互不影响。
type ttlCache struct {
	mu      sync.Mutex
	entries map[string]ttlEntry
}

func (c *ttlCache) get(key string) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	if time.Now().After(e.expires) {
		delete(c.entries, key)
		return nil, false
	}
	return e.value, true
}

func (c *ttlCache) set(key string, value any, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]ttlEntry{}
	}
	// 防无界增长：模型/渠道数量通常很少，超限时整体重置即可。
	if len(c.entries) > 50000 {
		c.entries = map[string]ttlEntry{}
	}
	c.entries[key] = ttlEntry{value: value, expires: time.Now().Add(ttl)}
}

func (c *ttlCache) deletePrefix(prefix string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.entries {
		if strings.HasPrefix(k, prefix) {
			delete(c.entries, k)
		}
	}
}

// CacheGet 读取路由缓存项。
func (a *App) CacheGet(key string) (any, bool) { return a.routeCache.get(key) }

// CacheSet 写入路由缓存项。
func (a *App) CacheSet(key string, value any, ttl time.Duration) {
	a.routeCache.set(key, value, ttl)
}

// InvalidateRouteCache 清空模型候选与渠道 Key 缓存。
// 管理端新增/修改/删除渠道、路由或 Key 后调用，令配置改动立即生效。
func (a *App) InvalidateRouteCache() {
	a.routeCache.deletePrefix(CacheKeyCandidatePrefix)
	a.routeCache.deletePrefix(CacheKeyChannelKeysPrefix)
}
