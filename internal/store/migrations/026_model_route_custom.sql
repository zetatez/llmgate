-- 026: 显式区分「自定义路由」与「自动同步路由」。
--
-- 背景：此前前端用 display_name 是否等于 upstream_model（或以其厂商前缀结尾）来推断
-- 自定义路由。自动同步会把同一模型在不同渠道间复用规范化展示名（如
-- MiniMaxAI/MiniMax-M2.5、z-ai/glm-5 与上游 minimax/...、zai-org/GLM-5 并不满足该后缀规则），
-- 导致大量自动路由被误判为「Custom Routes」。
--
-- 现在写入时显式标记：管理员手工创建的路由 custom=1，puller 自动同步的路由 custom=0。

ALTER TABLE model_routes ADD COLUMN custom INTEGER NOT NULL DEFAULT 0;

-- 回填历史手工路由：无法从旧数据可靠还原来源，这里用保守规则——
-- 「展示名不带厂商前缀且与上游模型名不同」视为手工别名（level1/level2/level3 等）。
-- 带 '/' 的历史手工别名无法自动识别，可在界面上重新保存一次以标记为 custom。
UPDATE model_routes
SET custom = 1
WHERE display_name <> upstream_model
  AND INSTR(display_name, '/') = 0;