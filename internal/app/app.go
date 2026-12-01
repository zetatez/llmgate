// Package app 持有跨模块共享的运行时上下文（配置 + 数据库）。
package app

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"

	"llmgate/internal/config"
	"llmgate/internal/models"
	"llmgate/internal/secret"
	"llmgate/internal/store"
)

// App 是各 handler 共享的依赖容器。
type App struct {
	Cfg    *config.Config
	DB     *sql.DB
	Secret *secret.Manager
}

// New 创建 App。管理令牌策略：
//   - 环境变量 LGM_ADMIN_TOKEN 始终优先，每次启动都会覆盖库内 admin_token_hash；
//   - 未提供环境变量时，首次启动自动生成并打印一次。
//
// 同时初始化 API Key 加密器（种子来自 env 或自动生成并持久化到 settings）。
func New(cfg *config.Config, db *sql.DB) (*App, error) {
	a := &App{Cfg: cfg, DB: db}

	hash, err := a.GetSetting("admin_token_hash")
	if err != nil {
		return nil, fmt.Errorf("read admin_token_hash: %w", err)
	}
	token := cfg.AdminToken
	if token == "" {
		// 无环境变量：仅当库内无令牌时才生成（保持既有登录）
		if hash == "" {
			token, err = GenSecret(24)
			if err != nil {
				return nil, err
			}
			fmt.Println("==================================================")
			fmt.Printf("  首次启动：管理员令牌 = %s\n", token)
			fmt.Println("  请立即保存，写入 LGM_ADMIN_TOKEN 环境变量")
			fmt.Println("==================================================")
		}
	}
	if token != "" {
		newHash := HashToken(token)
		if hash != "" && hash != newHash {
			// 管理令牌被轮换：吊销全部既有管理员会话，避免旧令牌泄露后旧会话仍继续可用
			if err := store.DeleteAllAdminSessions(db); err != nil {
				return nil, fmt.Errorf("revoke admin sessions: %w", err)
			}
		}
		if err := a.SetSetting("admin_token_hash", newHash); err != nil {
			return nil, err
		}
	}

	// 加密种子：优先 env，其次兼容读取旧库遗留值（不再写入数据库）。
	// 若两者都没有，则自动生成一次并打印（请立即写入 .env 的 LGM_ENCRYPT_SEED，
	// 否则重启后会生成新种子，既有加密数据将无法解密）。
	legacySeed, err := a.GetSetting("encrypt_seed")
	if err != nil {
		return nil, fmt.Errorf("read encrypt_seed: %w", err)
	}
	master := cfg.EncryptSeed
	if master == "" {
		if legacySeed != "" {
			master = legacySeed
			fmt.Println("[encrypt seed] 沿用数据库遗留的加密种子（新版本不再落库）；建议将 LGM_ENCRYPT_SEED 写入 .env，并从 settings 清除 encrypt_seed")
		} else {
			gen, gerr := GenSecret(32)
			if gerr != nil {
				return nil, gerr
			}
			master = gen
			fmt.Println("==================================================")
			fmt.Println("  首次启动：API Key 加密种子（不再落库，请立即写入 .env）")
			fmt.Printf("  LGM_ENCRYPT_SEED=%s\n", master)
			fmt.Println("==================================================")
		}
	}
	mgr, _, err := secret.New(master)
	if err != nil {
		return nil, fmt.Errorf("init secret: %w", err)
	}
	a.Secret = mgr
	a.backfillChannelKeySecretsLog()
	return a, nil
}

// HashToken 以 sha256 哈希令牌用于存储与比对。
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// VerifyToken 常量时间比对令牌哈希。
func (a *App) VerifyToken(token string, hash string) bool {
	return subtleCompare(HashToken(token), hash)
}

func subtleCompare(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var v byte
	for i := range a {
		v |= a[i] ^ b[i]
	}
	return v == 0
}

// GetSetting 读取设置，不存在返回空串。
func (a *App) GetSetting(key string) (string, error) {
	var v string
	err := a.DB.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return v, err
}

// FirstEnabledKey 返回渠道第一个启用 Key 的明文（连通性测试/拉取模型/探活共用）。
// 优先全局 Key（user_id=0，管理员录入），避免后台任务占用用户录入的私有付费 Key；
// 无全局 Key 时回退到任意启用 Key，保持功能可用。
func (a *App) FirstEnabledKey(channelID int64) (string, error) {
	keys, err := store.ListChannelKeys(a.DB, channelID)
	if err != nil {
		return "", err
	}
	pick := func(globalOnly bool) (string, bool) {
		for _, k := range keys {
			if k.Enabled != 1 || (globalOnly && k.UserID != 0) {
				continue
			}
			plain, err := a.Secret.Decrypt(k.APIKeyEnc)
			if err == nil && plain != "" {
				return plain, true
			}
		}
		return "", false
	}
	if plain, ok := pick(true); ok {
		return plain, nil
	}
	if plain, ok := pick(false); ok {
		return plain, nil
	}
	return "", errors.New("channel has no enabled key")
}

// NewGatewayToken 生成一个新的网关消费令牌：返回明文（sk-xxx，仅一次性展示）与加密串。
func (a *App) NewGatewayToken() (plain, encrypted string, err error) {
	token, err := GenSecret(24) // 48 hex chars
	if err != nil {
		return "", "", err
	}
	plain = "sk-" + token
	enc, err := a.Secret.Encrypt(plain)
	if err != nil {
		return "", "", err
	}
	return plain, enc, nil
}

// KeyTail 返回密钥明文末 4 位（用于界面辨认该密钥），解密失败返回空串。
func (a *App) KeyTail(enc string) string {
	plain, err := a.Secret.Decrypt(enc)
	if err != nil || plain == "" {
		return ""
	}
	if len(plain) <= 4 {
		return "****"
	}
	return plain[len(plain)-4:]
}

// TokenTail 返回用户令牌明文末 4 位（界面临辨认），无密文返回空串。
func (a *App) TokenTail(u *models.User) string {
	if u == nil || u.TokenEnc == "" {
		return ""
	}
	plain, err := a.Secret.Decrypt(u.TokenEnc)
	if err != nil || plain == "" {
		return ""
	}
	if len(plain) <= 4 {
		return "****"
	}
	return plain[len(plain)-4:]
}

// SetSetting 写入或更新设置。
func (a *App) SetSetting(key, value string) error {
	_, err := a.DB.Exec(`
		INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// GenSecret 生成 n 字节随机 hex（用于加密种子等）。
func GenSecret(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
