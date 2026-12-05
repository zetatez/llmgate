package modelpull

import "strings"

// modelSuffix 去掉厂商前缀（vendor/）只保留模型本身部分。
// 上游 id 常带命名空间（deepseek/deepseek-v4.1-flash），
// 而官方展示名（DeepSeek-V4.1-Flash）不带，比较前需先收敛。
func modelSuffix(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "/"); i >= 0 {
		return s[i+1:]
	}
	return s
}

// normalizeTight 生成"紧凑分隔"规范化名：小写、非字母数字折叠为单个 '-'、去首尾 '-'。
// 例如 DeepSeek-V4.1-Flash 与 deepseek-v4.1-flash 都得到 deepseek-v4-1-flash。
func normalizeTight(s string) string {
	s = strings.ToLower(modelSuffix(s))
	var b strings.Builder
	dash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if b.Len() > 0 && !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

// normalizeLoose 去掉所有分隔符，用于容忍 v4.1 / v4-1 / v41 这类写法差异。
func normalizeLoose(s string) string {
	return strings.ReplaceAll(normalizeTight(s), "-", "")
}
