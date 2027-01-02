package service

import (
	"database/sql"

	"easy-strm/internal/store"
)

// setPerfBatchRecord 为度量请求挂上与生产一致的批量登记回调。
func setPerfBatchRecord(req *Cloud115StrmSyncRequest, db *sql.DB) {
	req.RecordBatch = func(files []Cloud115StrmFile, localPaths []string) error {
		rows := make([]store.StrmFileUpsert, len(files))
		for i, file := range files {
			rows[i] = store.StrmFileUpsert{FileName: file.Name, FilePath: file.Key, PickCode: file.PickCode, Sha1: file.Sha1, FileSize: file.Size, LocalStrmPath: localPaths[i]}
		}
		return store.UpsertStrmFilesDB(db, 1, rows)
	}
}
