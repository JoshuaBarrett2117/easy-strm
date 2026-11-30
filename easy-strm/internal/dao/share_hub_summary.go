package dao

import (
	"context"

	"easy-strm/internal/domain"
)

// shareHubSummarySQL 一条语句返回分享库四个标签的待处理数，口径与各列表一致：
// 导入=未失效且没有任何文件记录的分享；识别/核对=有效文件中 pending/failed（同手动核对队列）；
// STRM=selection_revision>exported_revision（有部分索引 share_media_selection_pending）。
const shareHubSummarySQL = `SELECT
 (SELECT count(*) FROM t_share_record s WHERE NOT s.share_cancelled AND NOT EXISTS(SELECT 1 FROM t_share_media_file f WHERE f.share_id=s.id)),
 (SELECT count(*) FROM t_share_media_file f WHERE f.available AND f.status='pending'),
 (SELECT count(*) FROM t_share_media_file f WHERE f.available AND f.status='failed'),
 (SELECT count(*) FROM t_share_media_selection s WHERE s.selection_revision>s.exported_revision)`

// ShareHubSummary 读取分享库标签上的待处理数。
func (d *ShareRecordDAO) ShareHubSummary(ctx context.Context) (domain.ShareHubSummary, error) {
	var out domain.ShareHubSummary
	err := d.db.QueryRowContext(ctx, shareHubSummarySQL).Scan(&out.UnsyncedShares, &out.PendingFiles, &out.FailedFiles, &out.UnappliedSelections)
	return out, err
}
