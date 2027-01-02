-- M1 安全与兜底：
--   1.5 Emby 地址统一：EmbyService 改读默认 t_emby_server（与 Emby 管理、监控、反代同一份），
--       t_system_config 的 emby_url / emby_api_key 废弃。若还没有任何 Emby 实例而旧配置填了地址，先用旧值回填一条默认实例，
--       再删除这两项旧配置（emby_enabled 仍是刷新开关，保留）。
--   1.7 每周保留模式全量（默认关闭）：把仍是初始形态的 STRM 全量生成任务（停用、未勾选“生成前清空”、
--       cron 仍是初始的每天 0 点）改为每周日 05:00 的保留模式全量，状态保持停用，由用户自行开启；
--       t_strm_config.cron 是该任务周期的镜像，同步更新。已被用户改过的任务不动。
-- 幂等：回填只在 t_emby_server 为空时执行；删除与更新条件在重复执行时不再命中。
-- Down：把本迁移改过的全量任务周期改回每天 0 点；删除的旧 Emby 配置不恢复（地址以 t_emby_server 为准）。
-- +goose Up
-- +goose StatementBegin
INSERT INTO t_emby_server(name, base_url, api_key, enabled, is_default)
SELECT '默认 Emby', trim(u.config_val), COALESCE((SELECT trim(k.config_val) FROM t_system_config k WHERE k.config_key='emby_api_key'), ''), true, true
FROM t_system_config u
WHERE u.config_key='emby_url' AND trim(u.config_val)<>'' AND NOT EXISTS (SELECT 1 FROM t_emby_server);
-- +goose StatementEnd
DELETE FROM t_system_config WHERE config_key IN ('emby_url', 'emby_api_key');
UPDATE t_strm_config c SET cron='0 0 5 * * 0'
FROM t_cron_task t
WHERE t.strm_config_id=c.id AND t.handler='full_generate' AND t.status='disabled'
  AND COALESCE(t.params->>'clear_before_generate', 'false')<>'true' AND t.cron_expr IN ('0 0 * * *', '0 0 0 * * *');
UPDATE t_cron_task SET cron_expr='0 0 5 * * 0',
  task_name=CASE WHEN task_name LIKE 'STRM全量生成-%' THEN 'STRM每周全量（保留）-' || substr(task_name, length('STRM全量生成-') + 1) ELSE task_name END
WHERE handler='full_generate' AND status='disabled'
  AND COALESCE(params->>'clear_before_generate', 'false')<>'true' AND cron_expr IN ('0 0 * * *', '0 0 0 * * *');

-- +goose Down
UPDATE t_strm_config c SET cron='0 0 * * *'
FROM t_cron_task t
WHERE t.strm_config_id=c.id AND t.handler='full_generate' AND t.cron_expr='0 0 5 * * 0' AND t.task_name LIKE 'STRM每周全量（保留）-%';
UPDATE t_cron_task SET cron_expr='0 0 * * *', task_name='STRM全量生成-' || substr(task_name, length('STRM每周全量（保留）-') + 1)
WHERE handler='full_generate' AND cron_expr='0 0 5 * * 0' AND task_name LIKE 'STRM每周全量（保留）-%';
