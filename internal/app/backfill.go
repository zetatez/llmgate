package app

import (
	"fmt"

	"llmgate/internal/store"
)

// BackfillChannelKeySecrets 把旧版合并密文（"AK:SK"）幂等拆分为独立的 SK/AK 密文。
//
// 只处理 secret_split=0 的历史行：解密 → 按首个冒号拆分 → 分别加密写回并置 split=1。
// 解密失败或 SK 为空的行保持不变（仍走读取侧回退，保证取值正确），不会丢数据。
// 返回成功拆分的行数；失败只记录日志并继续，不影响启动。
func (a *App) BackfillChannelKeySecrets() (int, error) {
	keys, err := store.ListChannelKeysLegacySecret(a.DB)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, k := range keys {
		plain, derr := a.Secret.Decrypt(k.APIKeyEnc)
		if derr != nil || plain == "" {
			continue // 解不开的旧行保持原样，读取侧同样解不开，不会进一步损坏
		}
		ak, sk := store.SplitLegacySecret(plain)
		if sk == "" {
			continue // 不写入空 SK，避免把可用密钥改成空值
		}
		skEnc, eerr := a.Secret.Encrypt(sk)
		if eerr != nil {
			continue
		}
		akEnc := ""
		if ak != "" {
			if akEnc, eerr = a.Secret.Encrypt(ak); eerr != nil {
				continue
			}
		}
		if uerr := store.UpdateChannelKeySecret(a.DB, k.ID, skEnc, akEnc); uerr != nil {
			continue
		}
		n++
	}
	return n, nil
}

func (a *App) backfillChannelKeySecretsLog() {
	n, err := a.BackfillChannelKeySecrets()
	if err != nil {
		fmt.Printf("warn: backfill channel key ak/sk split: %v\n", err)
		return
	}
	if n > 0 {
		fmt.Printf("backfilled ak/sk split for %d channel key(s)\n", n)
	}
}
