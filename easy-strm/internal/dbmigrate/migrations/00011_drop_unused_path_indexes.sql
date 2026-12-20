-- 删除生产中自统计重置以来 0 次扫描、且没有代码路径需要的两个路径索引，减少写放大与存储。
--   * share_media_file_path_idx（t_share_media_file(share_id, md5(file_name))，生产约 144MB，baseline 定义）：
--     分享同步按名称回查（shareSyncBatchSQL 的 file_id='' 分支）实际按 share_id 索引扫描后过滤，从不使用它；
--     无 file_id 文件的“分享+完整文件名”等值查找由部分唯一索引 share_media_file_path_unique 覆盖；
--     唯一写明 md5(file_name) 条件且不带 file_id='' 的 AddMediaCandidate 没有任何调用方。
--   * idx_strm_file_file_path（t_strm_file(file_path)，生产约 58MB，仓库内无定义，为历史手工/旧迁移遗留）：
--     代码中按 file_path 查询 t_strm_file 都同时带 strm_config_id，由唯一索引 idx_strm_file_config_path 覆盖。
--     只有当它确实是普通 btree(file_path) 单列索引时才删除；定义不符（如 pattern_ops、唯一、表达式）则保留不动。
-- 保留 share_media_selection_pending：ShareHubSummary（分享库标签/首页待处理面板）的待导出计数使用同一谓词。
-- 幂等：IF EXISTS / 按定义判断；在 goose 事务内执行（DROP INDEX CONCURRENTLY 不能在事务或 DO 块中），
-- 删除索引只改目录、不重写表，持锁时间很短，按惯例设置 lock_timeout。
-- Down：按原定义重建两个索引（idx_strm_file_file_path 按 btree(file_path) 重建）。
-- +goose Up
-- +goose StatementBegin
SET LOCAL lock_timeout = '60s';
DROP INDEX IF EXISTS share_media_file_path_idx;
DO $drop_strm_file_path$
BEGIN
    IF EXISTS (
        SELECT 1 FROM pg_index i
        WHERE i.indexrelid = to_regclass('idx_strm_file_file_path')
          AND i.indrelid = to_regclass('t_strm_file')
          AND pg_get_indexdef(i.indexrelid) ~ '^CREATE INDEX idx_strm_file_file_path ON (\S+\.)?t_strm_file USING btree \(file_path\)$'
    ) THEN
        DROP INDEX idx_strm_file_file_path;
    ELSIF to_regclass('idx_strm_file_file_path') IS NOT NULL THEN
        RAISE NOTICE 'idx_strm_file_file_path 定义与预期不符，保留不删除：%', pg_get_indexdef(to_regclass('idx_strm_file_file_path'));
    END IF;
END $drop_strm_file_path$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
SET LOCAL lock_timeout = '60s';
CREATE INDEX IF NOT EXISTS share_media_file_path_idx ON t_share_media_file USING btree (share_id, md5(file_name));
CREATE INDEX IF NOT EXISTS idx_strm_file_file_path ON t_strm_file USING btree (file_path);
-- +goose StatementEnd
