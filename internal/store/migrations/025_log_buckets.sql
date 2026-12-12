-- 025: 为请求日志预计算本地日/小时桶键。
--
-- 背景：看板的按日/按小时统计原先对 created_at 做 strftime(..., 'localtime')
-- 后再 GROUP BY，无法利用索引，日志量大时每次打开看板都要全表扫描/临时聚合。
-- 这里把本地时区的 day/hour 键在写入时算好（见 store.InsertLogs），并回填历史行，
-- 使统计查询可直接按索引分组。

ALTER TABLE request_logs ADD COLUMN day_key TEXT NOT NULL DEFAULT '';
ALTER TABLE request_logs ADD COLUMN hour_key TEXT NOT NULL DEFAULT '';

UPDATE request_logs
SET day_key  = strftime('%Y-%m-%d', created_at, 'unixepoch', 'localtime'),
    hour_key = strftime('%Y-%m-%d %H', created_at, 'unixepoch', 'localtime')
WHERE day_key = '';

CREATE INDEX IF NOT EXISTS idx_request_logs_day ON request_logs(day_key);
CREATE INDEX IF NOT EXISTS idx_request_logs_hour ON request_logs(hour_key);
CREATE INDEX IF NOT EXISTS idx_request_logs_day_model ON request_logs(day_key, display_model);