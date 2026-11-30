-- 任务历史（第 3 阶段任务体系）：任务进入终态后从 Redis 归档到 PostgreSQL，Redis 只保留运行中与刚结束的任务。
-- 幂等：表/索引均 IF NOT EXISTS；保留天数配置 ON CONFLICT DO NOTHING，不覆盖已有值。
-- 不改动任何已有表，旧任务由应用启动时从 Redis 补写（见 dao.TaskRedisDAO.ArchiveTerminalTasks）。
-- +goose Up
-- +goose StatementBegin
SET LOCAL lock_timeout = '60s';
CREATE TABLE IF NOT EXISTS t_task_history (
    id                TEXT PRIMARY KEY,
    task_type         TEXT NOT NULL DEFAULT '',
    task_name         TEXT NOT NULL DEFAULT '',
    status            TEXT NOT NULL DEFAULT '',
    display_status    TEXT NOT NULL DEFAULT '',
    effective_status  TEXT NOT NULL DEFAULT '',
    priority          INTEGER NOT NULL DEFAULT 5,
    progress          INTEGER NOT NULL DEFAULT 0,
    total_files       INTEGER NOT NULL DEFAULT 0,
    processed_files   INTEGER NOT NULL DEFAULT 0,
    success_files     INTEGER NOT NULL DEFAULT 0,
    failed_files      INTEGER NOT NULL DEFAULT 0,
    error_message     TEXT NOT NULL DEFAULT '',
    metadata          JSONB NOT NULL DEFAULT '{}'::jsonb,
    failed_items      JSONB NOT NULL DEFAULT '[]'::jsonb,
    failed_item_count INTEGER NOT NULL DEFAULT 0,
    created_at        TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    started_at        TIMESTAMP,
    finished_at       TIMESTAMP,
    updated_at        TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    archived_at       TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_task_history_created
    ON t_task_history(created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_task_history_type_created
    ON t_task_history(task_type, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_task_history_status_created
    ON t_task_history(effective_status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_task_history_updated
    ON t_task_history(updated_at);
INSERT INTO t_system_config(config_key, config_val)
VALUES('task_history_retention_days', '30')
ON CONFLICT(config_key) DO NOTHING;
-- +goose StatementEnd
