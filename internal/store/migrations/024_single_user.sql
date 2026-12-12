-- 024: 取消多用户设计，改为单用户（管理员）模式。
--
-- 目标：
--   * 渠道与 Key 不再归属某个用户，全部为平台/管理员所有（user_id 概念移除）；
--   * 网关消费令牌（sk-xxx）改为全局 token 表，管理员可维护多个；
--   * 删除用户账号、用户会话、积分/账单/价格等不再使用的表与列；
--   * 迁移时保留第一个仍可用的消费令牌，避免既有客户端失效。

CREATE TABLE IF NOT EXISTS gateway_tokens (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    name         TEXT    NOT NULL DEFAULT '',
    token_hash   TEXT    NOT NULL UNIQUE,
    token_enc    TEXT    NOT NULL DEFAULT '',
    enabled      INTEGER NOT NULL DEFAULT 1,
    expires_at   INTEGER NOT NULL DEFAULT 0,
    last_used_at INTEGER NOT NULL DEFAULT 0,
    created_at   INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_gateway_tokens_enabled ON gateway_tokens(enabled);

-- 保留第一个账号的消费令牌，升级后既有 sk-xxx 客户端无需换 key。
INSERT INTO gateway_tokens (name, token_hash, token_enc, enabled, expires_at, last_used_at, created_at)
SELECT COALESCE(NULLIF(TRIM(name), ''), NULLIF(TRIM(username), ''), 'default'),
       token_hash, token_enc, status, token_expires_at, token_last_used_at, created_at
FROM users
WHERE token_hash != '' AND token_enc != ''
ORDER BY id ASC
LIMIT 1;

-- 资源统一为全局。
UPDATE channels SET user_id = 0;
UPDATE channel_keys SET user_id = 0;

-- 删除多用户与计费相关表。
DROP TABLE IF EXISTS user_sessions;
DROP TABLE IF EXISTS users;
DROP TABLE IF EXISTS model_prices;

-- 清理不再使用的列（先删除相关索引，SQLite 才允许 DROP COLUMN）。
DROP INDEX IF EXISTS idx_channels_user;
ALTER TABLE channels DROP COLUMN user_id;

DROP INDEX IF EXISTS idx_channel_keys_user;
ALTER TABLE channel_keys DROP COLUMN user_id;

DROP INDEX IF EXISTS idx_request_logs_key_owner;
ALTER TABLE request_logs DROP COLUMN key_owner_id;
ALTER TABLE request_logs DROP COLUMN user_id;
ALTER TABLE request_logs DROP COLUMN cost;

ALTER TABLE model_routes DROP COLUMN price_input;
ALTER TABLE model_routes DROP COLUMN price_output;