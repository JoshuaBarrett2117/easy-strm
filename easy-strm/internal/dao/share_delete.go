package dao

import (
	"context"
	"database/sql"
	"github.com/lib/pq"
)

// ShareDeletePath 分享导出候选路径及数据库中的归属证据。
//   - Linked：导出状态的播放映射属于待删分享，或此前删除已登记（share-delete:<映射ID>），数据库确定归属本分享；
//   - Claimed：存在其他有效归属（同属分享库但映射不在待删集合、或其他导出 owner），且状态不是 missing。
//
// 两者都为 false 时数据库没有归属信息（历史改名路径、旧清单），由 Service 读取文件内容判定。
type ShareDeletePath struct {
	Path    string
	Linked  bool
	Claimed bool
}

// ShareDeleteURL 获取待删除分享链接，用于兼容没有分享ID的历史播放映射。
func (d *ShareRecordDAO) ShareDeleteURL(ctx context.Context, id int) (string, error) {
	var url string
	err := d.db.QueryRowContext(ctx, "SELECT url FROM t_share_record WHERE id=$1", id).Scan(&url)
	return url, err
}

// ShareDeleteEntries 获取同一分享码的所有播放映射。
//
// 这里不再按“是否仍在手动选择里”做排除：选择表只增不删，一旦排除就会让
// 已删除分享的映射与磁盘 STRM 永久滞留（历史上累积了数万条孤儿）。
// 选中项是否还有其它来源，由 deleteShareStrmRecords 在删除后按剩余导出状态判断。
func (d *ShareRecordDAO) ShareDeleteEntries(ctx context.Context, code string) ([]string, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT id FROM t_share_strm WHERE payload->>'share_code'=$1`, code)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ShareDeletePaths 查询当前及历史分享导出清单，并按导出状态给出每个路径的归属证据（见 ShareDeletePath）。
// 只返回分享库（share:default 状态/历史或 strm_config_id=-1 清单）中出现过的路径；其他 owner 的导出状态只用于标记 Claimed。
func (d *ShareRecordDAO) ShareDeletePaths(ctx context.Context, entries []string) ([]ShareDeletePath, error) {
	rows, err := d.db.QueryContext(ctx, shareDeletePathsSQL, pq.Array(entries))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	paths := []ShareDeletePath{}
	for rows.Next() {
		var p ShareDeletePath
		if err = rows.Scan(&p.Path, &p.Linked, &p.Claimed); err != nil {
			return nil, err
		}
		paths = append(paths, p)
	}
	return paths, rows.Err()
}

// shareDeletePathsSQL 先按路径聚合分享库清单：linked=任一来源确定属于待删映射，claimed=分享库内其他映射仍有效持有；
// 再对既非 linked 也非 claimed 的路径按 output_path 索引检查其他 owner 的有效导出状态。
const shareDeletePathsSQL = `SELECT output_path,linked,claimed OR (NOT linked AND EXISTS(
  SELECT 1 FROM t_strm_export_state o WHERE o.output_path=p.output_path AND o.owner_key<>'share:default' AND o.state<>'missing'))
 FROM (SELECT output_path,bool_or(linked) AS linked,bool_or(claimed) AS claimed FROM (
  SELECT output_path,COALESCE(share_strm_id=ANY($1::text[]),FALSE) AS linked,
   state<>'missing' AND COALESCE(share_strm_id,'')<>'' AND NOT share_strm_id=ANY($1::text[]) AS claimed
   FROM t_strm_export_state WHERE owner_key='share:default'
  UNION ALL SELECT output_path,reason IN (SELECT 'share-delete:'||unnest($1::text[])),FALSE FROM t_strm_export_history WHERE owner_key='share:default'
  UNION ALL SELECT local_strm_path,FALSE,FALSE FROM t_strm_file WHERE strm_config_id=-1
 ) paths WHERE COALESCE(output_path,'')<>'' GROUP BY output_path) p`

// RememberShareDeletePaths 在删除文件前登记清理归属，部分失败或事务失败后仍能找回历史路径。
func (d *ShareRecordDAO) RememberShareDeletePaths(ctx context.Context, entry string, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	_, err := d.db.ExecContext(ctx, `INSERT INTO t_strm_export_history(owner_key,output_path,reason)
 SELECT 'share:default',unnest($1::text[]),$2 ON CONFLICT(owner_key,output_path) DO UPDATE SET reason=EXCLUDED.reason`, pq.Array(paths), "share-delete:"+entry)
	return err
}

// FreezeShareForDelete 大分享分批删除前先标记失效，阻止导出在分批释放路径锁期间重新选择该分享的来源。
func (d *ShareRecordDAO) FreezeShareForDelete(ctx context.Context, id int) error {
	_, err := d.db.ExecContext(ctx, "UPDATE t_share_record SET share_cancelled=TRUE,version=version+1,updated_at=now() WHERE id=$1 AND NOT share_cancelled", id)
	return err
}

// DeleteShareStrmPaths 在单个事务中清理一批已删除 STRM 的文件、历史与导出状态登记。
func (d *ShareRecordDAO) DeleteShareStrmPaths(ctx context.Context, paths []string) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = deleteShareStrmRecords(ctx, tx, nil, paths); err != nil {
		return err
	}
	return tx.Commit()
}

func deleteShareStrmRecords(ctx context.Context, tx *sql.Tx, entries, paths []string) error {
	if len(paths) > 0 {
		for _, query := range []string{
			"DELETE FROM t_strm_file WHERE strm_config_id=-1 AND local_strm_path=ANY($1::text[])",
			"DELETE FROM t_strm_export_history WHERE owner_key='share:default' AND output_path=ANY($1::text[])",
			"DELETE FROM t_strm_export_state WHERE owner_key='share:default' AND output_path=ANY($1::text[])",
		} {
			if _, err := tx.ExecContext(ctx, query, pq.Array(paths)); err != nil {
				return err
			}
		}
	}
	if len(entries) > 0 {
		// 只有当该剧集没有其它映射仍在导出时，才清掉指向它的手动选择；
		// 否则会误删仍由其它有效分享提供的选集。放在删除映射之前执行，
		// 这样 $1 仍是完整的待删集合。
		if _, err := tx.ExecContext(ctx, `DELETE FROM t_share_media_selection s
 WHERE s.media_item_key IN (SELECT e.export_key FROM t_strm_export_state e
   WHERE e.owner_key='share:default' AND e.share_strm_id=ANY($1::text[]))
   AND NOT EXISTS(SELECT 1 FROM t_strm_export_state o
     WHERE o.owner_key='share:default' AND o.export_key=s.media_item_key
       AND NOT o.share_strm_id=ANY($1::text[]))`, pq.Array(entries)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM t_share_strm WHERE id::text=ANY($1::text[])", pq.Array(entries))
		return err
	}
	return nil
}
