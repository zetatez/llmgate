package apiv1

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"llmgate/internal/app"
	"llmgate/internal/models"
	"llmgate/internal/store"
)

// parseID 解析路径参数为 int64，失败返回 false（已写响应）。
func parseID(c *gin.Context, name string) (int64, bool) {
	id, err := strconv.ParseInt(c.Param(name), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid " + name})
		return 0, false
	}
	return id, true
}

// keySecretView 是 Key 明文的可复制视图：AK/SK 分别给出；
// Key 保持旧格式（AK 非空时 "AK:SK"，否则即 SK）供老客户端使用。
type keySecretView struct {
	Key string `json:"key"`
	AK  string `json:"ak"`
	SK  string `json:"sk"`
}

// splitKeySecret 仅用于旧版合并密文（"AK:SK"）的读取回退。
func splitKeySecret(full string) keySecretView {
	ak, sk := store.SplitLegacySecret(full)
	return keySecretView{Key: store.JoinSecret(ak, sk), AK: ak, SK: sk}
}

// decryptKeySecret 解密渠道 Key 并返回可复制视图。
// SecretSplit=1：SK 在 APIKeyEnc、AK 在 AKEnc（可空），分别解密，不再猜测冒号；
// SecretSplit=0：旧版合并密文，按首个冒号拆分（未回填时仍能正确读取）。
func decryptKeySecret(a *app.App, k *models.ChannelKey) (keySecretView, error) {
	sk, err := a.Secret.Decrypt(k.APIKeyEnc)
	if err != nil {
		return keySecretView{}, err
	}
	sk = strings.TrimSpace(sk)
	if k.SecretSplit == 0 {
		// 旧行：合并密文，读取时拆分
		return splitKeySecret(sk), nil
	}
	ak := ""
	if k.AKEnc != "" {
		ak, err = a.Secret.Decrypt(k.AKEnc)
		if err != nil {
			return keySecretView{}, err
		}
		ak = strings.TrimSpace(ak)
	}
	return keySecretView{Key: store.JoinSecret(ak, sk), AK: ak, SK: sk}, nil
}

// keyPlain 返回上游请求应使用的明文（与旧行为一致："AK:SK" 或纯 SK）。
func keyPlain(a *app.App, k *models.ChannelKey) (string, error) {
	v, err := decryptKeySecret(a, k)
	if err != nil {
		return "", err
	}
	return store.JoinSecret(v.AK, v.SK), nil
}

// updatedSecret 计算更新后的 AK/SK 明文。
//   - key 非空：旧版整体替换，按首个冒号拆成 AK/SK；
//   - ak/sk 分别提供：只替换提供的部分，未提供的保持当前值（sk 为空串视为未提供）。
//
// changed=false 表示请求没有更换密钥，调用方无需写入。
func updatedSecret(a *app.App, cur *models.ChannelKey, key, ak, sk *string) (newSK, newAK string, changed bool, err error) {
	if key != nil && strings.TrimSpace(*key) != "" {
		newAK, newSK = store.SplitLegacySecret(*key)
		if newSK == "" {
			return "", "", false, errors.New("key must not be empty")
		}
		return newSK, newAK, true, nil
	}
	if sk == nil && ak == nil {
		return "", "", false, nil
	}
	curAK, curSK := "", ""
	if v, derr := decryptKeySecret(a, cur); derr == nil {
		curAK, curSK = v.AK, v.SK
	}
	newAK, newSK = curAK, curSK
	if sk != nil && strings.TrimSpace(*sk) != "" {
		newSK = strings.TrimSpace(*sk)
	}
	if ak != nil {
		newAK = strings.TrimSpace(*ak)
	}
	if newSK == "" {
		return "", "", false, errors.New("sk must not be empty")
	}
	return newSK, newAK, true, nil
}

// maskSecret 返回明文的掩码（保留首尾各 4 位；空串返回空串）。
// 密钥通常为 ASCII，按字节截取即可；过短的值整体掩码，避免泄露。
func maskSecret(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if len(s) <= 10 {
		return "••••"
	}
	return s[:4] + "••••" + s[len(s)-4:]
}

// decode 将请求体解析到 dst，失败返回 false（已写响应）。
func decode(c *gin.Context, dst any) bool {
	if err := c.ShouldBindJSON(dst); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return false
	}
	return true
}
