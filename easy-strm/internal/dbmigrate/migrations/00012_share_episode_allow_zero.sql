-- 分享文件季集映射允许第 0 集（SxxE00 / 第0集 / TMDB 收录的本季第 0 集）。
--   * 基线 t_share_media_file_episode 的 CHECK (episode_number > 0) 把集号 0 当作“未知”拒绝写入；
--     现在未知集号以“没有映射行”表示，集号 0 是合法值，约束放宽为 >= 0，负数仍拒绝。
--   * 选择相关表（t_share_export_candidate_item / t_share_media_selection，00003）已是 >= 0，不改动。
--   * 存量库的约束名可能与基线不同：按定义删除该表上所有“episode_number > 0”的 CHECK，再补建统一命名的 >= 0 约束。
-- 幂等：按目录判断后删除/新增；只放宽约束，已有数据必然满足，加约束的校验扫描很快；按惯例设置 lock_timeout。
-- Down：恢复 > 0 约束；若库里已有第 0 集映射，Down 会因数据不满足而失败（不静默删除数据）。
-- +goose Up
-- +goose StatementBegin
SET LOCAL lock_timeout = '60s';
DO $share_episode_allow_zero$
DECLARE
    item record;
BEGIN
    FOR item IN
        SELECT c.conname
        FROM pg_constraint c
        WHERE c.conrelid = to_regclass('t_share_media_file_episode')
          AND c.contype = 'c'
          AND pg_get_constraintdef(c.oid) ~ 'episode_number\s*>\s*0\)'
    LOOP
        EXECUTE format('ALTER TABLE t_share_media_file_episode DROP CONSTRAINT %I', item.conname);
    END LOOP;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = to_regclass('t_share_media_file_episode')
          AND conname = 't_share_media_file_episode_episode_number_check'
    ) THEN
        ALTER TABLE t_share_media_file_episode
            ADD CONSTRAINT t_share_media_file_episode_episode_number_check CHECK (episode_number >= 0);
    END IF;
END $share_episode_allow_zero$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
SET LOCAL lock_timeout = '60s';
ALTER TABLE t_share_media_file_episode DROP CONSTRAINT IF EXISTS t_share_media_file_episode_episode_number_check;
ALTER TABLE t_share_media_file_episode
    ADD CONSTRAINT t_share_media_file_episode_episode_number_check CHECK (episode_number > 0);
-- +goose StatementEnd
