-- 023: model_routes 增加 upstream_name（上游官方展示名）。
-- 自动拉取时记录如 "DeepSeek-V4.1-Flash"，用于跨渠道识别"同一个模型"，
-- 从而把不同渠道的不同上游 id 挂到同一个对外模型名下，避免换渠道后下游名字失效。
ALTER TABLE model_routes ADD COLUMN upstream_name TEXT NOT NULL DEFAULT '';
