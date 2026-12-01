// 用户端（多用户）API：/api/user/*。
// 与管理员端（/api/admin/*，令牌鉴权）相互独立：用户以「用户名 + 密码」登录，
// 会话为 httpOnly Cookie（随机令牌，库内只存哈希）。
package apiv1

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"

	"llmgate/internal/adapter"
	"llmgate/internal/app"
	"llmgate/internal/models"
	"llmgate/internal/router"
	"llmgate/internal/store"
)

// userSessionCookie 用户端 httpOnly 会话 Cookie 名。
const userSessionCookie = "llmgate_user_session"

// ctxUserPortalKey 用户端中间件写入的当前用户（*models.User）。
const ctxUserPortalKey = "llmgate.portal.user"

// HashPassword 生成 bcrypt 密码哈希。
func HashPassword(password string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(b), err
}

// CheckPassword 校验密码是否匹配哈希。
func CheckPassword(hash, password string) bool {
	if hash == "" {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

// RegisterUserPortal 挂载用户端路由（无模型同步回调，测试用）。
func RegisterUserPortal(g *gin.RouterGroup, a *app.App, pens ...*router.Penalizer) {
	registerUserPortal(g, a, nil, firstPen(pens))
}

// RegisterUserPortalWithSync 挂载用户端路由，并允许所有登录用户手动触发模型同步。
func RegisterUserPortalWithSync(g *gin.RouterGroup, a *app.App, syncNow func() map[string]any, pens ...*router.Penalizer) {
	registerUserPortal(g, a, syncNow, firstPen(pens))
}

func firstPen(pens []*router.Penalizer) *router.Penalizer {
	if len(pens) > 0 {
		return pens[0]
	}
	return nil
}

func registerUserPortal(g *gin.RouterGroup, a *app.App, syncNow func() map[string]any, pen *router.Penalizer) {
	g.Use(csrfOriginCheck())
	g.POST("/login", userLogin(a))
	g.POST("/logout", userLogout(a))

	authed := g.Group("")
	authed.Use(userAuthMiddleware(a))
	authed.GET("/me", userMe(a))
	authed.GET("/profile", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"data": toUserView(a, currentUser(c))})
	})
	authed.GET("/overview", userOverview(a))
	authed.GET("/dashboard", userDashboard(a))
	authed.PUT("/password", userChangePassword(a))

	// 渠道（套餐）/ 路由 / 共享统计
	RegisterUserResourceRoutes(authed, a)

	authed.GET("/keys", userListKeys(a))
	authed.POST("/keys", userAddKeys(a))
	authed.PUT("/keys/:id", userUpdateKey(a, pen))
	authed.DELETE("/keys/:id", userDeleteKey(a))
	authed.POST("/keys/:id/test", userTestKey(a))
	authed.GET("/keys/:id/secret", userRevealKey(a))

	authed.GET("/token", userGetToken(a))
	authed.PUT("/token", userUpsertToken(a))
	authed.POST("/token/rotate", userRotateToken(a))
	authed.DELETE("/token", userDeleteToken(a))

	authed.GET("/logs", userLogs(a))
	authed.GET("/logs/count", userLogsCount(a))
	authed.GET("/members", listMembers(a))
	authed.GET("/gateway-endpoints", gatewayEndpoints(a))
	if syncNow != nil {
		authed.POST("/model-sync", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"data": syncNow()})
		})
	}
	authed.POST("/logout-all", userLogoutAll(a))
}

// setUserSession 种下（或清除，maxAge<0 时）用户端 httpOnly 会话 Cookie。
func setUserSession(c *gin.Context, token string, maxAge int) {
	secure := isSecureRequest(c)
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(userSessionCookie, token, maxAge, "/", "", secure, true)
}

// userLogin 校验用户名+密码并建立会话（带失败限速防爆破）。
func userLogin(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		var b struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if !decode(c, &b) {
			return
		}
		username := strings.ToLower(strings.TrimSpace(b.Username))
		key := "user|" + remoteKey(c) + "|" + strings.ToLower(username)
		if !authLimiter.allow(key) {
			tooManyLogins(c)
			return
		}
		u, err := store.GetUserByUsername(a.DB, username)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if u == nil || u.Status != 1 || !CheckPassword(u.PasswordHash, b.Password) {
			authLimiter.fail(key)
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "invalid username or password"})
			return
		}
		authLimiter.reset(key)
		token, err := app.GenSecret(32)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if err := store.CreateUserSession(a.DB, u.ID, app.HashToken(token), models.Now()+sessionTTL); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		_ = store.TouchUserLogin(a.DB, u.ID)
		setUserSession(c, token, int(sessionTTL))
		// 同一浏览器切换身份：登录普通用户时吊销并清除管理端会话
		clearAdminSessionFor(a, c)
		v := toPortalUser(u)
		v.GatewayPrefix = a.Cfg.GatewayPrefix
		c.JSON(http.StatusOK, gin.H{"data": v})
	}
}

// userLogout 删除会话并清除 Cookie。
func userLogout(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		if token, err := c.Cookie(userSessionCookie); err == nil && token != "" {
			_ = store.DeleteUserSession(a.DB, app.HashToken(token))
		}
		setUserSession(c, "", -1)
		c.JSON(http.StatusOK, gin.H{"data": "ok"})
	}
}

// userAuthMiddleware 校验用户端会话 Cookie。
func userAuthMiddleware(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		token, _ := c.Cookie(userSessionCookie)
		if token == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		u, err := store.GetUserBySessionHash(a.DB, app.HashToken(token))
		if err != nil {
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
			return
		}
		if u == nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		c.Set(ctxUserPortalKey, u)
		c.Next()
	}
}

// currentUser 取当前登录用户（中间件已保证非 nil）。
func currentUser(c *gin.Context) *models.User {
	v, _ := c.Get(ctxUserPortalKey)
	u, _ := v.(*models.User)
	return u
}

// portalUserView 用户端展示的自身信息。
type portalUserView struct {
	ID            int64  `json:"id"`
	Username      string `json:"username"`
	Name          string `json:"name"`
	Status        int    `json:"status"`
	LastLoginAt   int64  `json:"last_login_at"`
	GatewayPrefix string `json:"gateway_prefix"`
	// 共享池账本：仅调用次数与上传/下载 token
	CallsSpent     int64 `json:"calls_spent"`
	CallsEarned    int64 `json:"calls_earned"`
	CallsBalance   int64 `json:"calls_balance"`
	InSpent        int64 `json:"in_spent"`
	OutSpent       int64 `json:"out_spent"`
	InServed       int64 `json:"in_served"`
	OutServed      int64 `json:"out_served"`
	DebtFloorCalls int64 `json:"debt_floor_calls"`
}

func toPortalUser(u *models.User) portalUserView {
	return portalUserView{
		ID: u.ID, Username: u.Username, Name: u.Name,
		Status: u.Status, LastLoginAt: u.LastLoginAt,
		CallsSpent: u.CallsSpent, CallsEarned: u.CallsEarned, CallsBalance: u.CallsEarned - u.CallsSpent + u.BaseCalls,
		InSpent: u.InSpent, OutSpent: u.OutSpent, InServed: u.InServed, OutServed: u.OutServed,
		DebtFloorCalls: u.DebtFloorCalls,
	}
}

func userMe(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		v := toPortalUser(currentUser(c))
		v.GatewayPrefix = a.Cfg.GatewayPrefix
		c.JSON(http.StatusOK, gin.H{"data": v})
	}
}

// userChangePassword 用户自助改密码：校验旧密码 → 更新哈希 → 注销其它设备并续签当前会话。
func userChangePassword(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		u := currentUser(c)
		// 限速：同一用户 15 分钟内最多 8 次尝试（防爆破当前密码）
		if !opLimit.allow("pwd:"+fmt.Sprint(u.ID), 8, 15*time.Minute) {
			tooManyLogins(c)
			return
		}
		var b struct {
			CurrentPassword string `json:"current_password"`
			NewPassword     string `json:"new_password"`
		}
		if !decode(c, &b) {
			return
		}
		if !CheckPassword(u.PasswordHash, b.CurrentPassword) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "current password is incorrect"})
			return
		}
		if len(b.NewPassword) < 6 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "new password must be at least 6 characters"})
			return
		}
		hash, err := HashPassword(b.NewPassword)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if err := store.SetUserPassword(a.DB, u.ID, hash); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		// 改密后强制其它设备下线；为当前客户端续签一个新会话，避免自己被登出
		_ = store.DeleteUserSessionsForUser(a.DB, u.ID)
		token, err := app.GenSecret(32)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if err := store.CreateUserSession(a.DB, u.ID, app.HashToken(token), models.Now()+sessionTTL); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		setUserSession(c, token, int(sessionTTL))
		c.JSON(http.StatusOK, gin.H{"data": "ok"})
	}
}

// ---------------- Key ----------------

type userKeyView struct {
	ID          int64  `json:"id"`
	ChannelID   int64  `json:"channel_id"`
	ChannelName string `json:"channel_name"`
	Name        string `json:"name"`
	Source      string `json:"source"`
	Remark      string `json:"remark"`
	Masked      string `json:"masked"`
	KeyTail     string `json:"key_tail"`
	HasAK       bool   `json:"has_ak"`
	AKMasked    string `json:"ak_masked"`
	SKMasked    string `json:"sk_masked"`
	Enabled     int    `json:"enabled"`
	Weight      int    `json:"weight"`
	LastUsedAt  int64  `json:"last_used_at"`
	CreatedAt   int64  `json:"created_at"`
}

func channelNameMap(a *app.App) (map[int64]string, error) {
	rows, err := a.DB.Query(`SELECT id, name FROM channels`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[int64]string{}
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		m[id] = name
	}
	return m, rows.Err()
}

func userListKeys(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		u := currentUser(c)
		keys, err := store.ListKeysByUser(a.DB, u.ID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		names, err := channelNameMap(a)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		out := make([]userKeyView, 0, len(keys))
		for _, k := range keys {
			v := userKeyView{
				ID: k.ID, ChannelID: k.ChannelID, ChannelName: names[k.ChannelID],
				Name: k.Name, Source: k.Source, Remark: k.Remark,
				Masked: "sk-****", KeyTail: a.KeyTail(k.APIKeyEnc), Enabled: k.Enabled, Weight: k.Weight,
				LastUsedAt: k.LastUsedAt, CreatedAt: k.CreatedAt,
			}
			if parts, err := decryptKeySecret(a, k); err == nil {
				v.HasAK = parts.AK != ""
				v.AKMasked = maskSecret(parts.AK)
				v.SKMasked = maskSecret(parts.SK)
			}
			out = append(out, v)
		}
		c.JSON(http.StatusOK, gin.H{"data": out})
	}
}

func userAddKeys(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		u := currentUser(c)
		var b struct {
			ChannelID int64           `json:"channel_id"`
			Keys      json.RawMessage `json:"keys"`
		}
		if !decode(c, &b) {
			return
		}
		ch, err := store.GetChannel(a.DB, b.ChannelID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		// 渠道被禁用时仍允许登记 Key（只是暂不参与路由），便于提前准备密钥。
		if ch == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "channel not found"})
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
		items := make([]store.KeyInput, 0, len(entries))
		for _, e := range entries {
			ak, sk, _ := entrySecret(e)
			skEnc, err := a.Secret.Encrypt(sk)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			akEnc := ""
			if ak != "" {
				if akEnc, err = a.Secret.Encrypt(ak); err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
					return
				}
			}
			items = append(items, store.KeyInput{UserID: u.ID, Name: e.Name, Source: e.Source, Remark: e.Remark, Encrypted: skEnc, AKEncrypted: akEnc})
		}
		if err := store.AddChannelKeys(a.DB, ch.ID, items); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": gin.H{"added": len(items)}})
	}
}

// ownedKey 取当前用户名下的 Key（非本人返回 nil）。
func ownedKey(a *app.App, c *gin.Context, keyID int64) *models.ChannelKey {
	u := currentUser(c)
	k, err := store.GetChannelKey(a.DB, keyID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return nil
	}
	if k == nil || k.UserID != u.ID {
		c.JSON(http.StatusNotFound, gin.H{"error": "key not found"})
		return nil
	}
	return k
}

func userUpdateKey(a *app.App, pen *router.Penalizer) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := parseID(c, "id")
		if !ok {
			return
		}
		cur := ownedKey(a, c, id)
		if cur == nil {
			return
		}
		var b struct {
			Name    *string `json:"name"`
			Source  *string `json:"source"`
			Remark  *string `json:"remark"`
			Key     *string `json:"key"` // 旧字段：SK 或 "AK:SK"
			AK      *string `json:"ak"`  // 提供即替换 AK（空串 = 清除 AK）
			SK      *string `json:"sk"`  // 提供即替换 SK
			Enabled *int    `json:"enabled"`
			Weight  *int    `json:"weight"`
		}
		if !decode(c, &b) {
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
			if err := store.UpdateChannelKeySecret(a.DB, cur.ID, skEnc, akEnc); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			if pen != nil {
				pen.ClearKey(cur.ID) // 新密钥立即恢复可用，不再受旧密钥熔断影响
			}
		}
		c.JSON(http.StatusOK, gin.H{"data": "ok"})
	}
}

func userDeleteKey(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := parseID(c, "id")
		if !ok {
			return
		}
		if cur := ownedKey(a, c, id); cur == nil {
			return
		}
		if err := store.DeleteChannelKey(a.DB, id); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": "deleted"})
	}
}

// userRevealKey 返回本人 Key 明文，按 AK:SK 拆分便于分别复制。
func userRevealKey(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := parseID(c, "id")
		if !ok {
			return
		}
		cur := ownedKey(a, c, id)
		if cur == nil {
			return
		}
		view, err := decryptKeySecret(a, cur)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "key decrypt failed"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": view})
	}
}

// userTestKey 用用户自己的 Key 请求所属渠道上游 /v1/models，验证连通性（仅限本人 Key）。
func userTestKey(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := parseID(c, "id")
		if !ok {
			return
		}
		u := currentUser(c)
		// 限速：同一用户每分钟最多 12 次连通性测试（防反复触发上游请求）
		if !opLimit.allow("test:"+fmt.Sprint(u.ID), 12, time.Minute) {
			tooManyLogins(c)
			return
		}
		cur := ownedKey(a, c, id)
		if cur == nil {
			return
		}
		ch, err := store.GetChannel(a.DB, cur.ChannelID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if ch == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "channel not found"})
			return
		}
		apiKey, err := keyPlain(a, cur)
		if err != nil || apiKey == "" {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "key decrypt failed"})
			return
		}
		adpt := adapter.Get(ch.Adapter)
		if adpt == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "unknown adapter: " + ch.Adapter})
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
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if resp.StatusCode >= 400 {
			c.JSON(http.StatusOK, gin.H{"data": gin.H{"ok": false, "status": resp.StatusCode, "error": strings.TrimSpace(string(body)), "latency_ms": time.Since(start).Milliseconds()}})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": gin.H{"ok": true, "status": resp.StatusCode, "latency_ms": time.Since(start).Milliseconds()}})
	}
}

// ---------------- 消费令牌（users 表内，一人一 token） ----------------

// tokenPlain 解密令牌明文（供用户在界面上随时复制自己的令牌）。
func tokenPlain(a *app.App, enc string) string {
	p, err := a.Secret.Decrypt(enc)
	if err != nil {
		return ""
	}
	return p
}

// resolveExpiry 依 expires_in_days 计算过期时间：nil=不变(keep)，>0=now+N天，<=0=永不过期。
func resolveExpiry(in *int, keep int64) int64 {
	if in == nil {
		return keep
	}
	if *in > 0 {
		return models.Now() + int64(*in)*86400
	}
	return 0
}

// userGetToken 返回本人的消费令牌。
func userGetToken(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		u := currentUser(c)
		c.JSON(http.StatusOK, gin.H{"data": tokenViewOf(a, u, tokenPlain(a, u.TokenEnc))})
	}
}

// userUpsertToken 创建或更新本人令牌（不轮换密钥）：无则创建，有则仅更新过期时间。
func userUpsertToken(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		u := currentUser(c)
		var b struct {
			ExpiresInDays *int `json:"expires_in_days"`
		}
		if !decode(c, &b) {
			return
		}
		if u.TokenEnc == "" {
			plain, enc, err := a.NewGatewayToken()
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			exp := resolveExpiry(b.ExpiresInDays, 0)
			if err := store.SetUserToken(a.DB, u.ID, app.HashToken(plain), enc, exp); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			u.TokenEnc, u.TokenExpiresAt = enc, exp
			c.JSON(http.StatusOK, gin.H{"data": tokenViewOf(a, u, plain)})
			return
		}
		exp := resolveExpiry(b.ExpiresInDays, u.TokenExpiresAt)
		if err := store.SetUserToken(a.DB, u.ID, u.TokenHash, u.TokenEnc, exp); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		u.TokenExpiresAt = exp
		c.JSON(http.StatusOK, gin.H{"data": tokenViewOf(a, u, tokenPlain(a, u.TokenEnc))})
	}
}

// userRotateToken 轮换本人令牌密钥（保留过期时间），返回新明文。
func userRotateToken(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		u := currentUser(c)
		plain, enc, err := a.NewGatewayToken()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if err := store.SetUserToken(a.DB, u.ID, app.HashToken(plain), enc, u.TokenExpiresAt); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		u.TokenEnc = enc
		c.JSON(http.StatusOK, gin.H{"data": tokenViewOf(a, u, plain)})
	}
}

// userDeleteToken 吊销本人令牌。
func userDeleteToken(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		u := currentUser(c)
		placeholder, err := app.GenSecret(24)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if err := store.SetUserToken(a.DB, u.ID, app.HashToken("revoked:"+placeholder), "", 0); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": "deleted"})
	}
}

// ---------------- 用量 ----------------

func userLogs(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		u := currentUser(c)
		f := store.LogFilter{UserID: u.ID, DisplayModel: c.Query("display_model"), Status: c.Query("status")}
		if v := c.Query("limit"); v != "" {
			fmt.Sscanf(v, "%d", &f.Limit)
		}
		if v := c.Query("offset"); v != "" {
			fmt.Sscanf(v, "%d", &f.Offset)
		}
		list, err := store.QueryLogs(a.DB, f)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": list})
	}
}

// userLogsCount 返回当前用户日志总数（分页用）。
func userLogsCount(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		u := currentUser(c)
		f := store.LogFilter{UserID: u.ID, DisplayModel: c.Query("display_model"), Status: c.Query("status")}
		n, err := store.CountLogs(a.DB, f)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": n})
	}
}

// userLogoutAll 注销该用户的所有登录会话（含其它设备），并清除当前 Cookie。
func userLogoutAll(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		u := currentUser(c)
		if err := store.DeleteUserSessionsForUser(a.DB, u.ID); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		setUserSession(c, "", -1)
		c.JSON(http.StatusOK, gin.H{"data": "ok"})
	}
}

func userOverview(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		u := currentUser(c)
		week, err := store.UserUsageByDay(a.DB, u.ID, 7)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		today, err := store.UserUsageSummary(a.DB, u.ID, dayStartOffset(0))
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		total, err := store.UserUsageSummary(a.DB, u.ID, 0)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": gin.H{"week": week, "today": today, "total": total}})
	}
}
