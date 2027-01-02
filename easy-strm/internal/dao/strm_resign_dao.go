package dao

import (
	"context"
	"database/sql"
	"fmt"
)

// StrmResignDAO 为 STRM 签名重写提供文件清单与指纹更新，只读写登记表，不碰播放路径。
type StrmResignDAO struct{ db *sql.DB }

// NewStrmResignDAO 使用给定连接池创建 DAO。
func NewStrmResignDAO(db *sql.DB) *StrmResignDAO { return &StrmResignDAO{db: db} }

// OwnedStrmPaths 返回本服务登记过的全部 STRM 文件路径（导出状态、普通 STRM 清单、增量索引的已归属文件），去重排序。
func (d *StrmResignDAO) OwnedStrmPaths(ctx context.Context) ([]string, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT p FROM (
  SELECT output_path AS p FROM t_strm_export_state WHERE state<>'missing' AND output_path<>''
  UNION SELECT local_strm_path FROM t_strm_file WHERE COALESCE(local_strm_path,'')<>''
  UNION SELECT strm_path FROM t_strm_file_index WHERE owned AND NOT is_dir AND strm_path<>''
) paths ORDER BY p`)
	if err != nil {
		return nil, fmt.Errorf("查询 STRM 清单失败: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err = rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// UpdateResignedFingerprints 文件内容重签后同步登记指纹：只改与旧内容指纹一致的行，其他状态（外部改写等）原样保留。
// exportOld/exportNew 为 t_strm_export_state.content_fingerprint，indexOld/indexNew 为 t_strm_file_index.content_hash。
func (d *StrmResignDAO) UpdateResignedFingerprints(ctx context.Context, path, exportOld, exportNew, indexOld, indexNew string) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `UPDATE t_strm_export_state SET content_fingerprint=$3 WHERE output_path=$1 AND content_fingerprint=$2`, path, exportOld, exportNew); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE t_strm_file_index SET content_hash=$3 WHERE strm_path=$1 AND owned AND content_hash=$2`, path, indexOld, indexNew); err != nil {
		return err
	}
	return tx.Commit()
}

// PendingContents 返回增量索引中进行中的移动（pending_content 非空）。
func (d *StrmResignDAO) PendingContents(ctx context.Context) (map[string]string, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT strm_path, pending_content FROM t_strm_file_index WHERE pending_content<>''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var p, c string
		if err = rows.Scan(&p, &c); err != nil {
			return nil, err
		}
		out[p] = c
	}
	return out, rows.Err()
}

// UpdatePendingContent 把进行中的移动内容替换为重签后的内容（仅当仍是旧内容）。
func (d *StrmResignDAO) UpdatePendingContent(ctx context.Context, path, old, next string) error {
	_, err := d.db.ExecContext(ctx, `UPDATE t_strm_file_index SET pending_content=$3 WHERE strm_path=$1 AND pending_content=$2`, path, old, next)
	return err
}
