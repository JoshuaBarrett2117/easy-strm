package dao

import (
	"context"
	"fmt"

	"easy-strm/internal/domain"
)

// 两个分支分别命中部分索引。仅同账号、同有效本地文件路径的双表行可以合并；
// 同一行为行关联到多个旧定位时保留多行，由服务拒绝歧义。
const directLinkSHA1SQL = `
WITH indexed AS (
	SELECT cloud115_id, file_id, strm_path
	FROM t_strm_file_index
	WHERE NOT is_dir AND sha1 ~ '^[0-9A-Fa-f]{40}$' AND lower(sha1) = $1%s
), legacy AS (
	SELECT c.cloud115_id, f.local_strm_path, f.pick_code, f.file_path, c.net_disk_path
	FROM t_strm_file f JOIN t_strm_config c ON c.id = f.strm_config_id
	WHERE f.strm_config_id >= 0 AND f.sha1 ~ '^[0-9A-Fa-f]{40}$' AND lower(f.sha1) = $1%s
)
SELECT COALESCE(i.cloud115_id, l.cloud115_id), COALESCE(i.file_id, ''),
       COALESCE(l.pick_code, ''), COALESCE(l.file_path, ''), COALESCE(l.net_disk_path, '')
FROM indexed i FULL JOIN legacy l
  ON i.cloud115_id = l.cloud115_id AND i.strm_path = l.local_strm_path
 AND replace(i.strm_path, chr(92), '/') !~ '(^[[:space:]]*$|[[:cntrl:]]|(^|/)[.]{1,2}(/|$)|/$)'
LIMIT 2`

// FindDirectLinkSHA1 按小写摘要查询至多两个候选，账号为零时跨账号判定唯一性。
func (s *StrmConfigDAO) FindDirectLinkSHA1(ctx context.Context, digest string, account int) ([]domain.DirectLinkSHA1Source, error) {
	args := []any{digest}
	indexScope, legacyScope := "", ""
	if account != 0 {
		indexScope, legacyScope = " AND cloud115_id = $2", " AND c.cloud115_id = $2"
		args = append(args, account)
	}
	rows, err := DB.QueryContext(ctx, fmt.Sprintf(directLinkSHA1SQL, indexScope, legacyScope), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sources []domain.DirectLinkSHA1Source
	for rows.Next() {
		var source domain.DirectLinkSHA1Source
		if err := rows.Scan(&source.Cloud115ID, &source.FileID, &source.PickCode, &source.FilePath, &source.NetDiskPath); err != nil {
			return nil, err
		}
		sources = append(sources, source)
	}
	return sources, rows.Err()
}
