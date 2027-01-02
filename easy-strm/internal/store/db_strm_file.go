package store

import (
	"database/sql"

	pkglogger "easy-strm/internal/pkg/logger"

	"github.com/lib/pq"
)

// GetStrmFilesByConfigID 根据STRM配置ID获取所有STRM文件记录

func GetStrmFilesByConfigID(strmConfigID int) ([]*StrmFile, error) {
	pkglogger.Debug("Getting strm files by config ID: %d", strmConfigID)
	rows, err := db.Query("SELECT id, strm_config_id, file_name, file_path, COALESCE(pick_code, ''), COALESCE(sha1, ''), COALESCE(file_size, 0), COALESCE(local_strm_path, ''), create_time, update_time FROM t_strm_file WHERE strm_config_id = $1", strmConfigID)
	if err != nil {
		pkglogger.Error("Failed to get strm files by config ID %d: %v", strmConfigID, err)
		return nil, err
	}
	defer rows.Close()

	var strmFileList []*StrmFile
	for rows.Next() {
		strmFile := &StrmFile{}
		err := rows.Scan(&strmFile.ID, &strmFile.StrmConfigID, &strmFile.FileName, &strmFile.FilePath, &strmFile.PickCode, &strmFile.Sha1, &strmFile.FileSize, &strmFile.LocalStrmPath, &strmFile.CreateTime, &strmFile.UpdateTime)
		if err != nil {
			pkglogger.Error("Failed to scan strm file row: %v", err)
			return nil, err
		}
		strmFileList = append(strmFileList, strmFile)
	}

	return strmFileList, nil
}

// UpsertStrmFile 创建或更新STRM文件记录

func UpsertStrmFile(strmConfigID int, fileName, filePath, pickCode, sha1 string, fileSize int64, localStrmPath string) (*StrmFile, error) {
	pkglogger.Debug("Upserting strm file: %s", fileName)
	strmFile := &StrmFile{}
	err := db.QueryRow(`
		INSERT INTO t_strm_file (strm_config_id, file_name, file_path, pick_code, sha1, file_size, local_strm_path)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (strm_config_id, file_path) DO UPDATE SET file_name = $2, pick_code = $4, sha1 = $5, file_size = $6, local_strm_path = $7
		RETURNING id, strm_config_id, file_name, file_path, pick_code, sha1, file_size, local_strm_path, create_time, update_time
	`, strmConfigID, fileName, filePath, pickCode, sha1, fileSize, localStrmPath).Scan(&strmFile.ID, &strmFile.StrmConfigID, &strmFile.FileName, &strmFile.FilePath, &strmFile.PickCode, &strmFile.Sha1, &strmFile.FileSize, &strmFile.LocalStrmPath, &strmFile.CreateTime, &strmFile.UpdateTime)
	if err != nil {
		pkglogger.Error("Failed to upsert strm file: %v", err)
		return nil, err
	}
	return strmFile, nil
}

// DeleteStrmFileByPath 根据配置ID和文件路径删除STRM文件记录

func DeleteStrmFileByPath(strmConfigID int, filePath string) error {
	pkglogger.Debug("Deleting strm file by config ID %d and path: %s", strmConfigID, filePath)
	_, err := db.Exec("DELETE FROM t_strm_file WHERE strm_config_id = $1 AND file_path = $2", strmConfigID, filePath)
	if err != nil {
		pkglogger.Error("Failed to delete strm file: %v", err)
		return err
	}
	return nil
}

// StrmFileUpsert 是批量登记的一行 t_strm_file。
type StrmFileUpsert struct {
	FileName, FilePath, PickCode, Sha1, LocalStrmPath string
	FileSize                                          int64
}

// UpsertStrmFiles 按 (strm_config_id,file_path) 批量登记，语义与逐个 UpsertStrmFile 相同（同批 file_path 去重，后者为准）。
func UpsertStrmFiles(strmConfigID int, rows []StrmFileUpsert) error {
	return UpsertStrmFilesDB(db, strmConfigID, rows)
}

// UpsertStrmFilesDB 同 UpsertStrmFiles，使用指定连接池（测试用）。
func UpsertStrmFilesDB(database *sql.DB, strmConfigID int, rows []StrmFileUpsert) error {
	if len(rows) == 0 {
		return nil
	}
	index := make(map[string]int, len(rows))
	unique := make([]StrmFileUpsert, 0, len(rows))
	for _, row := range rows {
		if i, ok := index[row.FilePath]; ok {
			unique[i] = row
			continue
		}
		index[row.FilePath] = len(unique)
		unique = append(unique, row)
	}
	names := make([]string, len(unique))
	paths := make([]string, len(unique))
	picks := make([]string, len(unique))
	shas := make([]string, len(unique))
	sizes := make([]int64, len(unique))
	locals := make([]string, len(unique))
	for i, row := range unique {
		names[i], paths[i], picks[i], shas[i], sizes[i], locals[i] = row.FileName, row.FilePath, row.PickCode, row.Sha1, row.FileSize, row.LocalStrmPath
	}
	_, err := database.Exec(`INSERT INTO t_strm_file (strm_config_id, file_name, file_path, pick_code, sha1, file_size, local_strm_path)
		SELECT $1, n, p, pc, sh, sz, l FROM unnest($2::text[], $3::text[], $4::text[], $5::text[], $6::bigint[], $7::text[]) AS t(n, p, pc, sh, sz, l)
		ON CONFLICT (strm_config_id, file_path) DO UPDATE SET file_name = EXCLUDED.file_name, pick_code = EXCLUDED.pick_code,
		sha1 = EXCLUDED.sha1, file_size = EXCLUDED.file_size, local_strm_path = EXCLUDED.local_strm_path`,
		strmConfigID, pq.Array(names), pq.Array(paths), pq.Array(picks), pq.Array(shas), pq.Array(sizes), pq.Array(locals))
	if err != nil {
		pkglogger.Error("Failed to upsert strm files: %v", err)
	}
	return err
}
