-- t_strm_file 按本地 STRM 输出路径等值查找的索引。
-- 背景：导出时的输出路径归属查询（dao/strm_export.go 的 UNION ALL 第三分支
--   SELECT ... FROM t_strm_file WHERE local_strm_path=$1）在生产已执行约 52 万次，
--   share_delete / share_work_reexport 也按 local_strm_path=ANY(...) 查找；该列原先没有索引，
--   每次都全表扫描 t_strm_file（生产约 3 万行，累计 84 万次顺序扫描）。
-- 用 hash 索引：只需要等值与 =ANY，且 local_strm_path 是 varchar(1000)，长中文路径可能超过 btree 单键约 2.7KB 上限，
-- hash 索引没有键长限制，不会让超长路径的写入失败。
-- 幂等：IF NOT EXISTS；只加索引不改数据。在 goose 事务内执行（不能 CONCURRENTLY），
-- 3 万行建索引只需毫秒级，期间短暂阻塞该表写入，按现有迁移惯例设置 lock_timeout。
-- +goose Up
-- +goose StatementBegin
SET LOCAL lock_timeout = '60s';
CREATE INDEX IF NOT EXISTS idx_strm_file_local_strm_path ON t_strm_file USING hash (local_strm_path);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
SET LOCAL lock_timeout = '60s';
DROP INDEX IF EXISTS idx_strm_file_local_strm_path;
-- +goose StatementEnd
