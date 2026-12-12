package apiv1

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"llmgate/internal/app"
	"llmgate/internal/models"
	"llmgate/internal/store"
)

// RegisterGatewayTokenRoutes 挂载网关消费令牌（sk-xxx）管理。单用户模式下
// 所有令牌等价，管理员可创建多个供不同客户端使用。
func RegisterGatewayTokenRoutes(g *gin.RouterGroup, a *app.App) {
	g.GET("", listGatewayTokens(a))
	g.POST("", createGatewayToken(a))
	g.GET("/:id/secret", revealGatewayToken(a))
	g.PUT("/:id", updateGatewayToken(a))
	g.POST("/:id/rotate", rotateGatewayToken(a))
	g.DELETE("/:id", deleteGatewayToken(a))
}

type gatewayTokenView struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Enabled    int    `json:"enabled"`
	ExpiresAt  int64  `json:"expires_at"`
	LastUsedAt int64  `json:"last_used_at"`
	CreatedAt  int64  `json:"created_at"`
	HasToken   bool   `json:"has_token"`
	TokenTail  string `json:"token_tail"`
	Token      string `json:"token,omitempty"` // 仅创建/轮换/回显时返回明文
}

func toGatewayTokenView(a *app.App, t *models.GatewayToken, plain string) gatewayTokenView {
	return gatewayTokenView{
		ID: t.ID, Name: t.Name, Enabled: t.Enabled,
		ExpiresAt: t.ExpiresAt, LastUsedAt: t.LastUsedAt, CreatedAt: t.CreatedAt,
		HasToken: t.TokenEnc != "", TokenTail: a.TokenTail(t.TokenEnc), Token: plain,
	}
}

func listGatewayTokens(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		list, err := store.ListGatewayTokens(a.DB)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		out := make([]gatewayTokenView, 0, len(list))
		for _, t := range list {
			out = append(out, toGatewayTokenView(a, t, ""))
		}
		c.JSON(http.StatusOK, gin.H{"data": out})
	}
}

func createGatewayToken(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		var b struct {
			Name          string `json:"name"`
			ExpiresInDays int64  `json:"expires_in_days"`
		}
		if !decode(c, &b) {
			return
		}
		name := strings.TrimSpace(b.Name)
		if name == "" {
			name = "default"
		}
		plain, enc, err := a.NewGatewayToken()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		exp := int64(0)
		if b.ExpiresInDays > 0 {
			exp = models.Now() + b.ExpiresInDays*24*3600
		}
		t := &models.GatewayToken{
			Name: name, TokenHash: app.HashToken(plain), TokenEnc: enc,
			Enabled: 1, ExpiresAt: exp, CreatedAt: models.Now(),
		}
		id, err := store.CreateGatewayToken(a.DB, t)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		t.ID = id
		a.InvalidateGatewayTokenCache(t.TokenHash)
		c.JSON(http.StatusOK, gin.H{"data": toGatewayTokenView(a, t, plain)})
	}
}

func revealGatewayToken(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := parseID(c, "id")
		if !ok {
			return
		}
		t, err := store.GetGatewayToken(a.DB, id)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if t == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "token not found"})
			return
		}
		if t.TokenEnc == "" {
			c.JSON(http.StatusNotFound, gin.H{"error": "token cannot be recovered"})
			return
		}
		plain, err := a.Secret.Decrypt(t.TokenEnc)
		if err != nil || plain == "" {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "token decrypt failed"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": toGatewayTokenView(a, t, plain)})
	}
}

func updateGatewayToken(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := parseID(c, "id")
		if !ok {
			return
		}
		var b struct {
			Name          *string `json:"name"`
			Enabled       *int    `json:"enabled"`
			ExpiresInDays *int64  `json:"expires_in_days"`
		}
		if !decode(c, &b) {
			return
		}
		t, err := store.GetGatewayToken(a.DB, id)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if t == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "token not found"})
			return
		}
		if b.Name != nil {
			t.Name = strings.TrimSpace(*b.Name)
			if t.Name == "" {
				t.Name = "default"
			}
		}
		if b.Enabled != nil {
			t.Enabled = *b.Enabled
		}
		if b.ExpiresInDays != nil {
			if *b.ExpiresInDays > 0 {
				t.ExpiresAt = models.Now() + *b.ExpiresInDays*24*3600
			} else {
				t.ExpiresAt = 0
			}
		}
		if err := store.UpdateGatewayToken(a.DB, t); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		a.InvalidateGatewayTokenCache(t.TokenHash)
		c.JSON(http.StatusOK, gin.H{"data": toGatewayTokenView(a, t, "")})
	}
}

func rotateGatewayToken(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := parseID(c, "id")
		if !ok {
			return
		}
		t, err := store.GetGatewayToken(a.DB, id)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if t == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "token not found"})
			return
		}
		plain, enc, err := a.NewGatewayToken()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		oldHash := t.TokenHash
		newHash := app.HashToken(plain)
		if err := store.SetGatewayTokenSecret(a.DB, id, newHash, enc); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		// 旧哈希与新哈希都失效：旧 key 立即停止鉴权，新 key 立即可用。
		a.InvalidateGatewayTokenCache(oldHash)
		a.InvalidateGatewayTokenCache(newHash)
		t.TokenHash, t.TokenEnc = newHash, enc
		c.JSON(http.StatusOK, gin.H{"data": toGatewayTokenView(a, t, plain)})
	}
}

func deleteGatewayToken(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := parseID(c, "id")
		if !ok {
			return
		}
		// 删除前取出哈希，确保已缓存的鉴权结果立即失效。
		if t, err := store.GetGatewayToken(a.DB, id); err == nil && t != nil {
			a.InvalidateGatewayTokenCache(t.TokenHash)
		}
		if err := store.DeleteGatewayToken(a.DB, id); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": "deleted"})
	}
}
