-- 第 5 阶段业务模型：
--   1. STRM 配置并入媒体源：t_strm_config 原地成为“媒体源下的 STRM 输出”，新增可空 media_source_id
--      （FK → t_media_source，删除媒体源时置空，输出保留为“未关联媒体源”）。表名与主键不变，
--      t_strm_file / t_cron_task / t_behavior_checkpoint / t_strm_export_state 等全部引用原样有效。
--   2. 定时只在 t_cron_task 中配置：t_strm_config.cron 只剩旧版本兼容镜像。旧库里“有 cron 但没有对应
--      full_generate 定时任务”的配置（调度器从不读取 t_strm_config.cron，这些配置此前并不会定时执行）
--      补建一条“已停用”的 full_generate 任务保留表达式，不改变现有定时行为；已有任务一律不动。
--   3. 用户角色：t_user.role（admin / user），名为 admin 的用户设为 admin，其余为 user（与此前
--      user_name === 'admin' 的判断完全一致）。
--
-- 幂等：列/约束/索引按存在性判断；一次性数据步骤（备份、媒体源匹配、cron 补建、角色回填）
-- 只在对应列首次新增时执行，整段重复执行不会覆盖用户之后的改动（例如手动解除关联）。
-- 备份：首次执行时把 t_strm_config 整表复制到 t_strm_config_backup_v8（只读快照，不被代码读写），
-- 回滚或核对用；确认第 5 阶段稳定后（第 6 阶段之后）可手工 DROP。
-- +goose Up
-- +goose StatementBegin
SET LOCAL lock_timeout = '60s';

DO $$
DECLARE
    first_run boolean;
BEGIN
    first_run := NOT EXISTS (
        SELECT 1 FROM pg_attribute
        WHERE attrelid = 't_strm_config'::regclass AND attname = 'media_source_id' AND NOT attisdropped);

    IF first_run THEN
        IF to_regclass('t_strm_config_backup_v8') IS NULL THEN
            CREATE TABLE t_strm_config_backup_v8 AS SELECT now() AS backup_time, c.* FROM t_strm_config c;
            COMMENT ON TABLE t_strm_config_backup_v8 IS '第5阶段迁移 00008 前的 t_strm_config 只读快照，代码不读写；第6阶段后可删除';
        END IF;
        ALTER TABLE t_strm_config ADD COLUMN media_source_id integer;
    END IF;

    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 't_strm_config_media_source_id_fkey') THEN
        ALTER TABLE t_strm_config ADD CONSTRAINT t_strm_config_media_source_id_fkey
            FOREIGN KEY (media_source_id) REFERENCES t_media_source(id) ON DELETE SET NULL;
    END IF;
    CREATE INDEX IF NOT EXISTS idx_strm_config_media_source ON t_strm_config (media_source_id);
    COMMENT ON COLUMN t_strm_config.media_source_id IS 'STRM 输出所属媒体源；NULL 表示未关联媒体源的独立 STRM 输出';
    COMMENT ON COLUMN t_strm_config.cron IS '已废弃：只作为旧版本兼容镜像，定时以 t_cron_task 为准';

    IF first_run THEN
        -- 媒体源匹配：同一 115 账号的 115 媒体源，网盘目录与整理目标目录或媒体源目录相同或位于其下。
        -- 优先级：整理目标精确 > 媒体源目录精确 > 整理目标前缀（越长越优先）> 媒体源目录前缀；根目录只精确匹配。
        WITH cfg AS (
            SELECT c.id, c.cloud115_id,
                   CASE WHEN btrim(c.net_disk_path) = '' THEN NULL
                        WHEN rtrim(replace(btrim(c.net_disk_path), E'\\', '/'), '/') = '' THEN '/'
                        WHEN left(replace(btrim(c.net_disk_path), E'\\', '/'), 1) = '/' THEN rtrim(replace(btrim(c.net_disk_path), E'\\', '/'), '/')
                        ELSE '/' || rtrim(replace(btrim(c.net_disk_path), E'\\', '/'), '/') END AS p
            FROM t_strm_config c
            WHERE c.media_source_id IS NULL
        ), src AS (
            SELECT s.id, s.cloud115_id, s.priority, k.kind,
                   CASE WHEN btrim(k.raw) = '' THEN NULL
                        WHEN rtrim(replace(btrim(k.raw), E'\\', '/'), '/') = '' THEN '/'
                        WHEN left(replace(btrim(k.raw), E'\\', '/'), 1) = '/' THEN rtrim(replace(btrim(k.raw), E'\\', '/'), '/')
                        ELSE '/' || rtrim(replace(btrim(k.raw), E'\\', '/'), '/') END AS p
            FROM t_media_source s
            CROSS JOIN LATERAL (VALUES (0, COALESCE(s.organize_target_path, '')), (1, COALESCE(s.path, ''))) AS k(kind, raw)
            WHERE s.source_type = 'cloud115' AND s.cloud115_id IS NOT NULL
        ), ranked AS (
            SELECT DISTINCT ON (cfg.id) cfg.id AS config_id, src.id AS source_id
            FROM cfg
            JOIN src ON src.cloud115_id = cfg.cloud115_id AND src.p IS NOT NULL AND cfg.p IS NOT NULL
             AND (cfg.p = src.p OR (src.p <> '/' AND left(cfg.p, length(src.p) + 1) = src.p || '/'))
            ORDER BY cfg.id,
                     CASE WHEN cfg.p = src.p THEN 0 ELSE 1 END,
                     src.kind,
                     length(src.p) DESC,
                     src.priority ASC NULLS LAST,
                     src.id ASC
        )
        UPDATE t_strm_config c SET media_source_id = ranked.source_id
        FROM ranked WHERE c.id = ranked.config_id;

        -- 旧库残留：有 cron 但没有 full_generate 调度的配置补建“已停用”任务，只保留表达式，不开始执行。
        -- 只接受五段或六段表达式，非法值留在 t_strm_config.cron 与备份表中，避免启动装载报错。
        INSERT INTO t_cron_task(task_key, task_name, task_type, handler, params, timezone, cloud115_id, strm_config_id, cron_expr, status, last_run_message)
        SELECT 'migrated:strm:' || c.id, 'STRM全量生成-' || c.id || '（迁移保留，已停用）', 'full_generate', 'full_generate',
               jsonb_build_object('strm_config_id', c.id, 'cloud115_id', c.cloud115_id), 'Local', c.cloud115_id, c.id,
               btrim(c.cron), 'disabled', '由第5阶段迁移从 STRM 配置的 Cron 字段补建，此前未被调度；确认后再启用'
        FROM t_strm_config c
        WHERE btrim(COALESCE(c.cron, '')) ~ '^\S+(\s+\S+){4,5}$'
          AND NOT EXISTS (SELECT 1 FROM t_cron_task t WHERE t.strm_config_id = c.id AND t.task_type = 'full_generate')
        ON CONFLICT DO NOTHING;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM pg_attribute
        WHERE attrelid = 't_user'::regclass AND attname = 'role' AND NOT attisdropped) THEN
        ALTER TABLE t_user ADD COLUMN role varchar(20) NOT NULL DEFAULT 'user';
        UPDATE t_user SET role = 'admin' WHERE name = 'admin';
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 't_user_role_check') THEN
        ALTER TABLE t_user ADD CONSTRAINT t_user_role_check CHECK (role IN ('admin', 'user'));
    END IF;
    COMMENT ON COLUMN t_user.role IS '用户角色：admin 可访问管理接口，user 为普通用户';
END
$$;
-- +goose StatementEnd
