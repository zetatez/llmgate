-- 022: channel_keys 增加 ak_enc（独立加密存储的 Access Key）与 secret_split 标记。
-- 旧行仍把 "AK:SK" 合存在 api_key_enc 中，secret_split=0；启动时的回填会幂等拆分并置 1。
-- 读取侧同时保留按首个冒号拆分的回退，未回填完成也不影响取值正确性。
ALTER TABLE channel_keys ADD COLUMN ak_enc TEXT NOT NULL DEFAULT '';
ALTER TABLE channel_keys ADD COLUMN secret_split INTEGER NOT NULL DEFAULT 0;
