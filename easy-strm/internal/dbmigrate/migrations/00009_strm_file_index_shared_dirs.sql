-- 增量同步身份索引允许多个 115 账号共用同一个本地 STRM 输出树。
-- 原 t_strm_file_index.strm_path 是全局 UNIQUE：两个账号映射到同一输出根时，后来者连根目录/分类目录的
-- 目录行都写不进去（ErrBehaviorPathConflict），整个事件被跳过，导致该账号的增量从未生效。
-- 改为：
--   * 文件行（is_dir=false）strm_path 仍全局唯一——同一个 .strm 只能有一个归属账号；
--   * 目录行（is_dir=true）按 (cloud115_id, strm_path) 唯一——同一本地目录可被多个账号各自登记。
-- 幂等：约束/索引按存在性处理，重复执行无副作用。
-- Down：删除与其他账号重复的目录行（只删索引行，不动本地目录，保留 cloud115_id 最小的一行），恢复全局唯一约束。
-- +goose Up
-- +goose StatementBegin
SET LOCAL lock_timeout = '60s';
CREATE UNIQUE INDEX IF NOT EXISTS uq_strm_file_index_file_path ON t_strm_file_index (strm_path) WHERE NOT is_dir;
CREATE UNIQUE INDEX IF NOT EXISTS uq_strm_file_index_dir_path ON t_strm_file_index (cloud115_id, strm_path) WHERE is_dir;
ALTER TABLE t_strm_file_index DROP CONSTRAINT IF EXISTS t_strm_file_index_strm_path_key;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
SET LOCAL lock_timeout = '60s';
DELETE FROM t_strm_file_index dup
USING t_strm_file_index keep
WHERE dup.is_dir AND keep.strm_path = dup.strm_path AND keep.cloud115_id < dup.cloud115_id;
DO $down$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 't_strm_file_index_strm_path_key') THEN
        ALTER TABLE t_strm_file_index ADD CONSTRAINT t_strm_file_index_strm_path_key UNIQUE (strm_path);
    END IF;
END $down$;
DROP INDEX IF EXISTS uq_strm_file_index_dir_path;
DROP INDEX IF EXISTS uq_strm_file_index_file_path;
-- +goose StatementEnd
