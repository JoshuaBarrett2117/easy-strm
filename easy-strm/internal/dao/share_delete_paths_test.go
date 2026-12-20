package dao

import (
	"context"
	"testing"
)

// ShareDeletePaths 按导出状态给出归属证据：本分享映射/删除登记为 Linked，其他有效映射或其他 owner 为 Claimed，
// 只有历史/旧清单路径两者皆无；missing 状态不算有效持有；只出现在其他 owner 的路径不返回。
func TestShareDeletePathsOwnershipEvidencePostgres(t *testing.T) {
	database := taskHistoryPostgres(t)
	for _, statement := range []string{
		`INSERT INTO t_strm_export_state(owner_key,export_key,output_path,share_strm_id,state) VALUES
 ('share:default','k1','/o/own.strm','e1','active'),
 ('share:default','k2','/o/other.strm','e2','active'),
 ('share:default','k3','/o/other-missing.strm','e2','missing'),
 ('cloud115:1','k4','/o/cloud.strm',NULL,'active'),
 ('cloud115:1','k5','/o/cloud-only.strm',NULL,'active'),
 ('share:default','k6','/o/unlinked.strm',NULL,'active'),
 ('share:default','k7','/o/conflict.strm','e2','active')`,
		`INSERT INTO t_strm_export_history(owner_key,output_path,reason) VALUES
 ('share:default','/o/renamed.strm','路径变化'),('share:default','/o/marked.strm','share-delete:e1'),('share:default','/o/conflict.strm','share-delete:e1')`,
		`INSERT INTO t_strm_file(strm_config_id,file_name,file_path,local_strm_path) VALUES (-1,'a','a','/o/cloud.strm'),(-1,'b','b','/o/legacy.strm')`,
	} {
		if _, err := database.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	paths, err := NewShareRecordDAO(database).ShareDeletePaths(context.Background(), []string{"e1"})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][2]bool{}
	for _, p := range paths {
		got[p.Path] = [2]bool{p.Linked, p.Claimed}
	}
	want := map[string][2]bool{
		"/o/own.strm":           {true, false},
		"/o/other.strm":         {false, true},
		"/o/other-missing.strm": {false, false},
		"/o/cloud.strm":         {false, true},
		"/o/unlinked.strm":      {false, false},
		"/o/conflict.strm":      {true, true},
		"/o/renamed.strm":       {false, false},
		"/o/marked.strm":        {true, false},
		"/o/legacy.strm":        {false, false},
	}
	if len(got) != len(want) {
		t.Fatalf("候选路径数量错误: %v", got)
	}
	for path, evidence := range want {
		if got[path] != evidence {
			t.Fatalf("%s 归属证据错误: got %v want %v", path, got[path], evidence)
		}
	}
}
