-- 分享增量导出触发器按 media_id 反查源文件状态的索引。
-- 背景：t_share_media 的语句级触发器 share_export_produce 在 INSERT/UPDATE 时两次执行
--   JOIN t_share_export_source_state src ON src.media_id = (changed.value->>'id')::integer
-- （refs 收集 work_key、evidence 收集 export_keys）。该表原先只有 source_file_id / share_id / work_key 索引，
-- 因此每次识别成功后的作品 upsert（identifyShareMediaTx 中的 shareMediaUpsertSQL）都会两次全表扫描
-- t_share_export_source_state，生产实测单次 upsert 均值约 362ms。补 media_id 索引后两处连接走索引。
-- 幂等：IF NOT EXISTS；只加索引不改数据与触发器语义。在 goose 事务内执行（不能 CONCURRENTLY），
-- 建索引期间短暂阻塞该表写入，按现有迁移惯例设置 lock_timeout。
-- +goose Up
-- +goose StatementBegin
SET LOCAL lock_timeout = '60s';
CREATE INDEX IF NOT EXISTS idx_share_export_src_media ON t_share_export_source_state(media_id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
SET LOCAL lock_timeout = '60s';
DROP INDEX IF EXISTS idx_share_export_src_media;
-- +goose StatementEnd
