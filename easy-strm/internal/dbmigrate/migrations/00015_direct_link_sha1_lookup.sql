-- 直链兼容反查。旧记录的 sha1 可能是网盘路径，仅索引完整摘要，允许同一摘要对应多个文件。
-- +goose Up
-- +goose StatementBegin
SET LOCAL lock_timeout = '60s';
CREATE INDEX IF NOT EXISTS idx_strm_file_index_direct_link_sha1
    ON t_strm_file_index USING btree (lower(sha1), cloud115_id)
    WHERE NOT is_dir AND sha1 ~ '^[0-9A-Fa-f]{40}$';
CREATE INDEX IF NOT EXISTS idx_strm_file_direct_link_sha1
    ON t_strm_file USING btree (lower(sha1), strm_config_id)
    WHERE sha1 ~ '^[0-9A-Fa-f]{40}$';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
SET LOCAL lock_timeout = '60s';
DROP INDEX IF EXISTS idx_strm_file_index_direct_link_sha1;
DROP INDEX IF EXISTS idx_strm_file_direct_link_sha1;
-- +goose StatementEnd
