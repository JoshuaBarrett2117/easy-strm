-- M0 清理：删除生产库里代码、baseline 与迁移都不再引用的 13 张遗留表，补 t_strm_file.pick_code 索引，
-- 日志保留天数默认改为 7 天。
--   * 分享导出恢复/对账账本（旧设计，已被 t_share_export_* 检查点取代，代码零引用）：
--     t_share_export_recovery_{token,fence,bootstrap,catalog}、t_share_export_reconciliation{,_member,_ack,_action}。
--     它们挂着 *_a2_no_delete / *_a2_no_truncate / monotonic / interval 行触发器，只拦 DELETE/TRUNCATE/UPDATE，
--     不拦 DROP TABLE；触发器随表删除，之后再删它们专用的 4 个触发器函数。
--     这 8 张表之间有互相引用的外键（fence <-> bootstrap、fence <-> reconciliation），必须在同一条 DROP TABLE 里删。
--   * 媒体库旧表 t_task_step、t_pending_media_item、t_media_sync_index（docs 已说明新代码不读写），
--     以及只被这 3 张表的 updated_at 触发器使用的函数 update_media_library_timestamp()。
--   * 备份表 t_strm_file_bak_20261019（约 54 MB，全库最大表）、t_strm_config_backup_v8（00008 的只读快照，
--     约定第 6 阶段后删除）。
-- 不加 CASCADE：若将来有视图或其他表引用了其中某张表，迁移会报错回滚，而不是连带删除别的对象。
-- 全新安装没有这些表/函数，IF EXISTS 让迁移直接通过。
-- pick_code：dao/playback_record_dao.go 按 (cloud115_id, pick_code) 给直链播放记录补片名，
--   t_strm_file 没有 pick_code 索引，每次全表扫描（约 3 万行）。普通 btree（等值查找）；3 万行建索引毫秒级。
-- 日志保留：默认值从 1 天改为 7 天（applog / 系统设置 / 前端默认一致）；已配置小于 7 的值提升到 7。
-- idx_share_export_src_keys_gin 虽然生产 0 次扫描，但 shareExportStaleBatchSQL（全量对账的 stale 判定，
--   export_keys @> ...）正是它服务的查询，而对账自 10-16 后没跑过，所以保留。
-- Down：只删除 pick_code 索引。删除的遗留表均为空表或备份快照，不重建；日志保留天数不回退（用户可在设置页改）。
-- +goose Up
-- +goose StatementBegin
SET LOCAL lock_timeout = '60s';
DROP TABLE IF EXISTS
    t_share_export_reconciliation_action,
    t_share_export_reconciliation_ack,
    t_share_export_reconciliation_member,
    t_share_export_reconciliation,
    t_share_export_recovery_catalog,
    t_share_export_recovery_bootstrap,
    t_share_export_recovery_fence,
    t_share_export_recovery_token,
    t_task_step,
    t_pending_media_item,
    t_media_sync_index,
    t_strm_file_bak_20261019,
    t_strm_config_backup_v8;
DROP FUNCTION IF EXISTS share_export_recovery_ledger_no_delete();
DROP FUNCTION IF EXISTS share_export_recovery_ledger_no_truncate();
DROP FUNCTION IF EXISTS share_export_recovery_token_guard();
DROP FUNCTION IF EXISTS share_export_recovery_catalog_guard();
DROP FUNCTION IF EXISTS update_media_library_timestamp();
CREATE INDEX IF NOT EXISTS idx_strm_file_pick_code ON t_strm_file USING btree (pick_code);
UPDATE t_system_config SET config_val = '7'
WHERE config_key = 'log_save_day_limit'
  AND CASE WHEN config_val ~ '^[0-9]{1,6}$' THEN config_val::integer < 7 ELSE true END;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
SET LOCAL lock_timeout = '60s';
DROP INDEX IF EXISTS idx_strm_file_pick_code;
-- +goose StatementEnd
