package dao

import (
	"context"
	"testing"
)

// 隔离 PG：ESTRM_MIGRATE_PG_BIN=/usr/lib/postgresql/17/bin TMPDIR=/tmp go test ./internal/dao -run ShareHubSummary
func TestShareHubSummaryPostgres(t *testing.T) {
	database := taskHistoryPostgres(t)
	ctx := context.Background()
	exec := func(query string, args ...interface{}) {
		t.Helper()
		if _, err := database.ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	exec(`INSERT INTO t_share_record(id,url,name,share_cancelled) VALUES (1,'u1','已同步',false),(2,'u2','未同步',false),(3,'u3','未同步但已失效',true),(4,'u4','未同步2',false)`)
	exec(`INSERT INTO t_share_media_file(id,share_id,file_name,status,available) VALUES
	 (1,1,'a.mkv','pending',true),(2,1,'b.mkv','pending',true),(3,1,'c.mkv','failed',true),
	 (4,1,'d.mkv','failed',false),(5,1,'e.mkv','identified',true),(6,1,'f.mkv','pending',false)`)

	got, err := NewShareRecordDAO(database).ShareHubSummary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.UnsyncedShares != 2 || got.PendingFiles != 2 || got.FailedFiles != 1 || got.UnappliedSelections != 0 {
		t.Fatalf("summary: %+v", got)
	}
	// 与手动核对队列（failed、有效文件）同口径
	review, err := NewShareRecordDAO(database).ListReviewItems(ctx, []string{"failed"}, "", 0, 0, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if review.Total != got.FailedFiles {
		t.Fatalf("review total %d != failed %d", review.Total, got.FailedFiles)
	}
}
