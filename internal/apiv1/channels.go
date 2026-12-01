package apiv1

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"llmgate/internal/adapter"
	"llmgate/internal/app"
	"llmgate/internal/models"
	"llmgate/internal/router"
	"llmgate/internal/store"
)

// RegisterChannelRoutes 挂载渠道及 Key 池管理路由。
// pen 可选：更换 Key 密钥后清除该 Key 的熔断/拒权缓存。
func RegisterChannelRoutes(g *gin.RouterGroup, a *app.App, pens ...*router.Penalizer) {
	var pen *router.Penalizer
	if len(pens) > 0 {
		pen = pens[0]
	}
	g.GET("", listChannels(a))
	g.POST("", createChannel(a))
	g.POST("/:id/test", testChannel(a))
	g.POST("/keys/:keyID/test", testKey(a))
	g.GET("/keys/:keyID/secret", revealKey(a))

	g.GET("/:id", getChannel(a))
	g.PUT("/:id", updateChannel(a))
	g.DELETE("/:id", deleteChannel(a))

	g.GET("/:id/keys", listKeys(a))
	g.POST("/:id/keys", addKeys(a))
	g.PUT("/keys/:keyID", updateKey(a, pen))
	g.DELETE("/keys/:keyID", deleteKey(a))
}

type channelBody struct {
	Name         string            `json:"name"`
	BaseURL      string            `json:"base_url"`
	Adapter      string            `json:"adapter"`
	Priority     int               `json:"priority"`
	Weight       int               `json:"weight"`
	TimeoutMS    int               `json:"timeout_ms"`
	Enabled      *int              `json:"enabled"`
	Note         string            `json:"note"`
	ExtraHeaders map[string]string `json:"extra_headers"` // 渠道附加请求头，如 {"x-opencode-session":"..."}
	Keys         json.RawMessage   `json:"keys"`          // 创建时可同时提交：["sk-x"] 或 [{"name":"主号","key":"sk-x"}]
}

func (b *channelBody) toModel() *models.Channel {
	c := &models.Channel{
		Name:        b.Name,
		BaseURL:     b.BaseURL,
		Adapter:     b.Adapter,
		Priority:    b.Priority,
		Weight:      b.Weight,
		TimeoutMS:   b.TimeoutMS,
		Note:        b.Note,
		HealthState: "healthy",
	}
	if len(b.ExtraHeaders) > 0 {
		if hb, err := json.Marshal(b.ExtraHeaders); err == nil {
			c.ExtraHeaders = string(hb)
		}
	}
	if c.Adapter == "" {
		c.Adapter = "openai"
	}
	if c.Weight <= 0 {
		c.Weight = 1
	}
	if c.TimeoutMS <= 0 {
		c.TimeoutMS = 60000
	}
	c.Enabled = 1
	if b.Enabled != nil {
		c.Enabled = *b.Enabled
	}
	return c
}

type channelCount struct {
	keyCount   int
	routeCount int
}

func channelCounts(db *sql.DB) (map[int64]channelCount, error) {
	out := map[int64]channelCount{}
	for _, q := range []struct {
		sql string
		set func(*channelCount, int)
	}{
		{`SELECT channel_id, COUNT(*) FROM channel_keys GROUP BY channel_id`, func(c *channelCount, n int) { c.keyCount = n }},
		{`SELECT channel_id, COUNT(*) FROM model_routes GROUP BY channel_id`, func(c *channelCount, n int) { c.routeCount = n }},
	} {
		rows, err := db.Query(q.sql)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			var n int
			if err := rows.Scan(&id, &n); err != nil {
				rows.Close()
				return nil, err
			}
			cc := out[id]
			q.set(&cc, n)
			out[id] = cc
		}
		rows.Close()
	}
	return out, nil
}

func listChannels(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		list, err := store.ListChannels(a.DB)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if counts, err := channelCounts(a.DB); err == nil {
			for _, ch := range list {
				if n, ok := counts[ch.ID]; ok {
					ch.KeyCount, ch.RouteCount = n.keyCount, n.routeCount
				}
			}
		}
		c.JSON(http.StatusOK, gin.H{"data": list})
	}
}

func getChannel(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := parseID(c, "id")
		if !ok {
			return
		}
		ch, err := store.GetChannel(a.DB, id)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if ch == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "channel not found"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": ch})
	}
}

func createChannel(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		var b channelBody
		if !decode(c, &b) {
			return
		}
		if b.Name == "" || b.BaseURL == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "name and base_url are required"})
			return
		}
		ch := b.toModel()
		id, err := store.CreateChannel(a.DB, ch)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		// 创建渠道时随 body 提交的 Key 一并加密保存（单次绑定，避免二次读流）
		if len(b.Keys) > 0 {
			entries, err := parseKeyEntries(b.Keys)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
			for _, e := range entries {
				if _, _, err := entrySecret(e); err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
					return
				}
			}
			if err := encryptAndAddKeyItems(a, id, 0, entries); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
		}
		c.JSON(http.StatusOK, gin.H{"data": gin.H{"id": id}})
	}
}

// updateChannel 部分更新渠道：只更新请求体中出现的字段（其余保持不变），
// 避免"快捷启停"等只传单字段的调用清空其它配置。
func updateChannel(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := parseID(c, "id")
		if !ok {
			return
		}
		var b struct {
			Name         *string           `json:"name"`
			BaseURL      *string           `json:"base_url"`
			Adapter      *string           `json:"adapter"`
			Priority     *int              `json:"priority"`
			Weight       *int              `json:"weight"`
			TimeoutMS    *int              `json:"timeout_ms"`
			Enabled      *int              `json:"enabled"`
			Note         *string           `json:"note"`
			ExtraHeaders map[string]string `json:"extra_headers"`
		}
		if !decode(c, &b) {
			return
		}
		cur, err := store.GetChannel(a.DB, id)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if cur == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "channel not found"})
			return
		}
		if b.Name != nil {
			cur.Name = *b.Name
		}
		if b.BaseURL != nil {
			cur.BaseURL = *b.BaseURL
		}
		if b.Adapter != nil && *b.Adapter != "" {
			cur.Adapter = *b.Adapter
		}
		if b.Priority != nil {
			cur.Priority = *b.Priority
		}
		if b.Weight != nil {
			cur.Weight = *b.Weight
			if cur.Weight <= 0 {
				cur.Weight = 1
			}
		}
		if b.TimeoutMS != nil {
			cur.TimeoutMS = *b.TimeoutMS
			if cur.TimeoutMS <= 0 {
				cur.TimeoutMS = 60000
			}
		}
		if b.Enabled != nil {
			cur.Enabled = *b.Enabled
		}
		if b.Note != nil {
			cur.Note = *b.Note
		}
		if b.ExtraHeaders != nil {
			if hb, err := json.Marshal(b.ExtraHeaders); err == nil {
				cur.ExtraHeaders = string(hb)
			}
		}
		if err := store.UpdateChannel(a.DB, cur); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": cur})
	}
}

func deleteChannel(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := parseID(c, "id")
		if !ok {
			return
		}
		if err := store.DeleteChannel(a.DB, id); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				c.JSON(http.StatusNotFound, gin.H{"error": "channel not found"})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": "deleted"})
	}
}

// testChannel 用渠道第一个启用 Key 请求上游 /v1/models，验证连通性。
func testChannel(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := parseID(c, "id")
		if !ok {
			return
		}
		ch, err := store.GetChannel(a.DB, id)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if ch == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "channel not found"})
			return
		}
		if ch.Adapter == "deepgram" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "deepgram channel: use a WebSocket /v1/listen client to test"})
			return
		}
		apiKey, err := a.FirstEnabledKey(id)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		adpt := adapter.Get(ch.Adapter)
		if adpt == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "unknown adapter type: " + ch.Adapter})
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), time.Duration(ch.TimeoutMS)*time.Millisecond)
		defer cancel()

		start := time.Now()
		resp, err := adpt.Do(ctx, adapter.ChannelFrom(ch), apiKey, adapter.TestRequest())
		if err != nil {
			c.JSON(http.StatusOK, gin.H{"data": gin.H{"ok": false, "error": err.Error(), "latency_ms": time.Since(start).Milliseconds()}})
			return
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode >= 400 {
			c.JSON(http.StatusOK, gin.H{"data": gin.H{"ok": false, "status": resp.StatusCode, "error": string(body), "latency_ms": time.Since(start).Milliseconds()}})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": gin.H{"ok": true, "status": resp.StatusCode, "latency_ms": time.Since(start).Milliseconds()}})
	}
}

// revealKey 返回 Key 明文（管理员可查看全部），按 AK:SK 拆分便于分别复制。
func revealKey(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := parseID(c, "keyID")
		if !ok {
			return
		}
		key, err := store.GetChannelKey(a.DB, id)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if key == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "key not found"})
			return
		}
		view, err := decryptKeySecret(a, key)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "key decrypt failed"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": view})
	}
}

// testKey 用指定 Key 请求上游 /v1/models，验证该 Key 的连通性。
func testKey(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := parseID(c, "keyID")
		if !ok {
			return
		}
		key, err := store.GetChannelKey(a.DB, id)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if key == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "key not found"})
			return
		}
		ch, err := store.GetChannel(a.DB, key.ChannelID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if ch == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "channel not found"})
			return
		}
		if ch.Adapter == "deepgram" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "deepgram channel: use a WebSocket /v1/listen client to test"})
			return
		}
		apiKey, err := keyPlain(a, key)
		if err != nil || apiKey == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "decrypt key failed"})
			return
		}
		adpt := adapter.Get(ch.Adapter)
		if adpt == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "unknown adapter type: " + ch.Adapter})
			return
		}
		timeout := ch.TimeoutMS
		if timeout <= 0 {
			timeout = 60000
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), time.Duration(timeout)*time.Millisecond)
		defer cancel()

		start := time.Now()
		resp, err := adpt.Do(ctx, adapter.ChannelFrom(ch), apiKey, adapter.TestRequest())
		if err != nil {
			c.JSON(http.StatusOK, gin.H{"data": gin.H{"ok": false, "error": err.Error(), "latency_ms": time.Since(start).Milliseconds()}})
			return
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode >= 400 {
			c.JSON(http.StatusOK, gin.H{"data": gin.H{"ok": false, "status": resp.StatusCode, "error": string(body), "latency_ms": time.Since(start).Milliseconds()}})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": gin.H{"ok": true, "status": resp.StatusCode, "latency_ms": time.Since(start).Milliseconds()}})
	}
}

func truncateStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

var _ = truncateStr // 保留工具函数（后续错误摘要可能用到）

// ---- Key 池 ----

type keyView struct {
	ID               int64  `json:"id"`
	ChannelID        int64  `json:"channel_id"`
	UserID           int64  `json:"user_id"`    // 归属用户；0 = 管理员/全局
	OwnerName        string `json:"owner_name"` // 归属用户名（0 时为空）
	Name             string `json:"name"`       // Key 名称（管理用）
	Source           string `json:"source"`     // 来源
	Remark           string `json:"remark"`     // 备注
	Masked           string `json:"masked"`
	KeyTail          string `json:"key_tail"`          // 明文末 4 位（辨认用）
	HasAK            bool   `json:"has_ak"`            // 是否为 AK:SK 形式（AK 部分非空）
	AKMasked         string `json:"ak_masked"`         // AK 部分掩码（无 AK 时为空）
	SKMasked         string `json:"sk_masked"`         // SK 部分掩码
	Enabled          int    `json:"enabled"`           // Key 自身状态（独立管理）
	EffectiveEnabled int    `json:"effective_enabled"` // 有效状态 = 渠道启用 && Key 启用
	Weight           int    `json:"weight"`
	LastUsedAt       int64  `json:"last_used_at"`
}

func toKeyView(a *app.App, k *models.ChannelKey) keyView {
	v := keyView{ID: k.ID, ChannelID: k.ChannelID, UserID: k.UserID, Name: k.Name, Source: k.Source, Remark: k.Remark,
		Masked: "sk-****", KeyTail: a.KeyTail(k.APIKeyEnc), Enabled: k.Enabled, Weight: k.Weight, LastUsedAt: k.LastUsedAt}
	// 列表直接给出 AK/SK 的掩码，界面无需再为展示去拉明文，
	// 避免"复制 SK 后 AK 变成 —"这类因按需加载导致的显示跳变。
	if parts, err := decryptKeySecret(a, k); err == nil {
		v.HasAK = parts.AK != ""
		v.AKMasked = maskSecret(parts.AK)
		v.SKMasked = maskSecret(parts.SK)
	}
	return v
}

func listKeys(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := parseID(c, "id")
		if !ok {
			return
		}
		// 渠道启用状态用于计算 Key 的"有效状态"（不修改 Key 存储值）
		channelEnabled := 0
		if ch, err := store.GetChannel(a.DB, id); err == nil && ch != nil {
			channelEnabled = ch.Enabled
		}
		keys, err := store.ListChannelKeys(a.DB, id)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		owners := userNames(a)
		out := make([]keyView, 0, len(keys))
		for _, k := range keys {
			v := toKeyView(a, k)
			v.OwnerName = owners[k.UserID]
			if channelEnabled == 1 && k.Enabled == 1 {
				v.EffectiveEnabled = 1
			}
			out = append(out, v)
		}
		c.JSON(http.StatusOK, gin.H{"data": out})
	}
}

// userNames 返回 id -> 用户名（用于 Key 归属展示）。
func userNames(a *app.App) map[int64]string {
	m := map[int64]string{}
	list, err := store.ListUsers(a.DB)
	if err != nil {
		return m
	}
	for _, u := range list {
		name := u.Name
		if name == "" {
			name = u.Username
		}
		m[u.ID] = name
	}
	return m
}

// addKeysBody 兼容两种体：
//
//	{"keys": ["sk-a", "sk-b"]}                                             纯字符串
//	{"keys": [{"name": "主号", "source": "官网", "remark": "...", "key": "sk-a"}]}  带名称/来源/备注
type addKeysBody struct {
	Keys json.RawMessage `json:"keys"`
}

type keyEntry struct {
	Name   string `json:"name"`
	Source string `json:"source"`
	Remark string `json:"remark"`
	Key    string `json:"key"` // 旧字段：SK 或 "AK:SK"
	AK     string `json:"ak"`  // 可选：Access Key
	SK     string `json:"sk"`  // 可选：Secret Key（与 AK 一起提交）
}

// entrySecret 解析一条 Key 录入：显式 ak/sk 优先，否则按旧版 key 字段（"AK:SK" 或纯 SK）拆分。
func entrySecret(e keyEntry) (ak, sk string, err error) {
	ak = strings.TrimSpace(e.AK)
	sk = strings.TrimSpace(e.SK)
	if ak != "" || sk != "" {
		if sk == "" {
			return "", "", errors.New("sk must not be empty")
		}
		return ak, sk, nil
	}
	ak, sk = store.SplitLegacySecret(e.Key)
	if sk == "" {
		return "", "", errors.New("key must not be empty")
	}
	return ak, sk, nil
}

// parseKeyEntries 解析 keys 字段为 keyEntry 列表。
func parseKeyEntries(raw json.RawMessage) ([]keyEntry, error) {
	entries := []keyEntry{}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return entries, nil
	}
	if trimmed[0] == '[' {
		var objs []keyEntry
		if err := json.Unmarshal(trimmed, &objs); err == nil {
			return objs, nil
		}
		var strs []string
		if err := json.Unmarshal(trimmed, &strs); err != nil {
			return nil, errors.New("keys must be a string array or an array of {name,source,remark,key} objects")
		}
		for _, s := range strs {
			entries = append(entries, keyEntry{Key: s})
		}
		return entries, nil
	}
	return nil, errors.New("keys must be an array")
}

func addKeys(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := parseID(c, "id")
		if !ok {
			return
		}
		var b addKeysBody
		if !decode(c, &b) {
			return
		}
		entries, err := parseKeyEntries(b.Keys)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if len(entries) == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "keys must not be empty"})
			return
		}
		for _, e := range entries {
			if _, _, err := entrySecret(e); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
		}
		if err := encryptAndAddKeyItems(a, id, 0, entries); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": gin.H{"added": len(entries)}})
	}
}

func encryptAndAddKeyItems(a *app.App, channelID, userID int64, entries []keyEntry) error {
	items := make([]store.KeyInput, 0, len(entries))
	for _, e := range entries {
		ak, sk, err := entrySecret(e)
		if err != nil {
			return err
		}
		skEnc, err := a.Secret.Encrypt(sk)
		if err != nil {
			return err
		}
		akEnc := ""
		if ak != "" {
			if akEnc, err = a.Secret.Encrypt(ak); err != nil {
				return err
			}
		}
		items = append(items, store.KeyInput{UserID: userID, Name: e.Name, Source: e.Source, Remark: e.Remark, Encrypted: skEnc, AKEncrypted: akEnc})
	}
	return store.AddChannelKeys(a.DB, channelID, items)
}

func updateKey(a *app.App, pen *router.Penalizer) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := parseID(c, "keyID")
		if !ok {
			return
		}
		var b struct {
			Name    *string `json:"name"`
			Source  *string `json:"source"`
			Remark  *string `json:"remark"`
			Key     *string `json:"key"` // 旧字段：整体替换，按首个冒号拆成 AK/SK
			AK      *string `json:"ak"`  // 提供即替换 AK（空串 = 清除 AK）
			SK      *string `json:"sk"`  // 提供即替换 SK
			Enabled *int    `json:"enabled"`
			Weight  *int    `json:"weight"`
			UserID  *int64  `json:"user_id"` // 提供即变更归属（0 = 管理员/全局）
		}
		if !decode(c, &b) {
			return
		}
		cur, err := store.GetChannelKey(a.DB, id)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if cur == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "key not found"})
			return
		}
		if b.Name != nil {
			cur.Name = *b.Name
		}
		if b.Source != nil {
			cur.Source = *b.Source
		}
		if b.Remark != nil {
			cur.Remark = *b.Remark
		}
		if b.Enabled != nil {
			cur.Enabled = *b.Enabled
		}
		if b.Weight != nil && *b.Weight > 0 {
			cur.Weight = *b.Weight
		}
		if b.UserID != nil {
			if *b.UserID > 0 {
				if owner, err := store.GetUser(a.DB, *b.UserID); err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
					return
				} else if owner == nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": "owner user not found"})
					return
				}
			}
			cur.UserID = *b.UserID
		}
		if err := store.UpdateChannelKey(a.DB, cur); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if newSK, newAK, changed, err := updatedSecret(a, cur, b.Key, b.AK, b.SK); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		} else if changed {
			skEnc, err := a.Secret.Encrypt(newSK)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			akEnc := ""
			if newAK != "" {
				if akEnc, err = a.Secret.Encrypt(newAK); err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
					return
				}
			}
			if err := store.UpdateChannelKeySecret(a.DB, id, skEnc, akEnc); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			cur.APIKeyEnc = skEnc
			cur.AKEnc = akEnc
			cur.SecretSplit = 1
			if pen != nil {
				pen.ClearKey(id) // 新密钥立即恢复可用，不再受旧密钥熔断影响
			}
		}
		v := toKeyView(a, cur)
		v.OwnerName = userNames(a)[cur.UserID]
		c.JSON(http.StatusOK, gin.H{"data": v})
	}
}

func deleteKey(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := parseID(c, "keyID")
		if !ok {
			return
		}
		if err := store.DeleteChannelKey(a.DB, id); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": "deleted"})
	}
}
