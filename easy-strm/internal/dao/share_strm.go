package dao

import (
	"context"
	"database/sql"
	"easy-strm/internal/domain"
	"encoding/json"
	"fmt"

	"github.com/lib/pq"
)

const shareStrmSourceSelect = `SELECT f.id,f.share_id,s.name,m.work_key,s.url,s.password,f.file_name,f.file_id,m.result || jsonb_build_object('_media_id',m.id,'_file_version',f.version,'_share_version',s.version,'_file_size',COALESCE(f.file_size,0),'_available',f.available),
 COALESCE((SELECT json_agg(json_build_object('season_number',e.season_number,'episode_number',e.episode_number) ORDER BY e.season_number,e.episode_number) FROM t_share_media_file_episode e WHERE e.file_id=f.id),'[]'::json)
 FROM t_share_media_file f JOIN t_share_media m ON m.id=f.media_id JOIN t_share_record s ON s.id=f.share_id
 WHERE f.available AND NOT s.share_cancelled AND f.status='identified'`

const shareStrmWorkSourcesSQL = shareStrmSourceSelect + ` AND m.work_key=$1 AND f.id>$2 ORDER BY f.id LIMIT 101`
const shareStrmFileSourceSQL = shareStrmSourceSelect + ` AND f.id=$1`

// StrmWorkSources 仅点查一个作品的有效来源；每页最多100行，调用方以末行ID继续读至空页。
func (d *ShareRecordDAO) StrmWorkSources(ctx context.Context, key string, after int) ([]domain.ShareStrmSource, error) {
	return d.scanStrmSources(ctx, shareStrmWorkSourcesSQL, key, after)
}

// StrmSources 按筛选条件以来源ID游标返回最多100行；前瞻行不返回，Remaining为0表示未计数。
func (d *ShareRecordDAO) StrmSources(ctx context.Context, q domain.ShareLibraryQuery, after int) ([]domain.ShareStrmSource, error) {
	if q.WorkKey != "" && isOnlyStrmWorkQuery(q) {
		return d.StrmWorkSources(ctx, q.WorkKey, after)
	}
	query, args := buildShareStrmSourcesQuery(q, after)
	return d.scanStrmSources(ctx, query, args...)
}

func buildShareStrmSourcesQuery(q domain.ShareLibraryQuery, after int) (string, []interface{}) {
	where, args := libraryWhere(q)
	fileFilter := ""
	if len(q.FileIDs) > 0 {
		args = append(args, pq.Array(q.FileIDs))
		// 新识别出重复来源时必须连同该作品的旧来源一起重命名，不能只导出本批文件。
		fileFilter = ` AND m.work_key IN (SELECT selected_media.work_key FROM t_share_media_file selected_file JOIN t_share_media selected_media ON selected_media.id=selected_file.media_id WHERE selected_file.id=ANY($` + fmt.Sprint(len(args)) + `::integer[]))`
	}
	args = append(args, after)
	query := shareStrmSourceSelect + ` AND m.work_key IN (SELECT work_key FROM (
	 SELECT work_key,tmdb_id,title,original_title,media_type library_media_type,media_year,rating,genre_ids,country_codes,TRUE available FROM t_share_media
	 ) metadata WHERE ` + where + `)` + fileFilter + ` AND f.id>$` + fmt.Sprint(len(args)) + ` ORDER BY f.id LIMIT 101`
	return query, args
}

func isOnlyStrmWorkQuery(q domain.ShareLibraryQuery) bool {
	return q.Keyword == "" && q.TmdbID == 0 && q.MediaType == "" && q.YearMin == 0 && q.YearMax == 0 && q.RatingMin == nil && q.RatingMax == nil && q.Genres == "" && q.Countries == "" && len(q.FileIDs) == 0
}

func (d *ShareRecordDAO) scanStrmSources(ctx context.Context, query string, args ...interface{}) ([]domain.ShareStrmSource, error) {
	rows, err := d.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.ShareStrmSource{}
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var v domain.ShareStrmSource
		var raw, episodes []byte
		if err = rows.Scan(&v.ID, &v.ShareID, &v.ShareName, &v.WorkKey, &v.URL, &v.Password, &v.FileName, &v.RemoteFileID, &raw, &episodes); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &v.Result); err != nil {
			return nil, err
		}
		var identity struct {
			ID           int   `json:"_media_id"`
			FileVersion  int   `json:"_file_version"`
			ShareVersion int   `json:"_share_version"`
			FileSize     int64 `json:"_file_size"`
			Available    bool  `json:"_available"`
		}
		if err = json.Unmarshal(raw, &identity); err != nil {
			return nil, err
		}
		v.MediaID = identity.ID
		v.FileVersion, v.ShareVersion = identity.FileVersion, identity.ShareVersion
		v.FileSize, v.Available = identity.FileSize, identity.Available
		if err = json.Unmarshal(episodes, &v.Episodes); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	if len(out) > 100 {
		out = out[:100]
	}
	return out, rows.Err()
}

// SaveStrmEntry 重复导出保持相同ID，并刷新分享提取码。
func (d *ShareRecordDAO) SaveStrmEntry(ctx context.Context, v domain.ShareStrmEntry) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = d.db.ExecContext(ctx, `INSERT INTO t_share_strm(id,payload) VALUES($1,$2) ON CONFLICT(id) DO UPDATE SET payload=CASE WHEN COALESCE(EXCLUDED.payload->>'file_id','')='' THEN EXCLUDED.payload || jsonb_build_object('file_id',COALESCE(t_share_strm.payload->>'file_id','')) ELSE EXCLUDED.payload END,updated_at=NOW() WHERE t_share_strm.payload IS DISTINCT FROM CASE WHEN COALESCE(EXCLUDED.payload->>'file_id','')='' THEN EXCLUDED.payload || jsonb_build_object('file_id',COALESCE(t_share_strm.payload->>'file_id','')) ELSE EXCLUDED.payload END`, v.ID, string(raw))
	return err
}

// SaveExportedStrmFile 按导出路径维护分享STRM清单，保留首次创建时间并刷新更新时间。
func (d *ShareRecordDAO) SaveExportedStrmFile(ctx context.Context, v domain.StrmFile) error {
	_, err := d.db.ExecContext(ctx, `INSERT INTO t_strm_file(strm_config_id,file_name,file_path,local_strm_path)
		VALUES(-1,$1,$2,$3) ON CONFLICT(strm_config_id,file_path) DO UPDATE SET
		file_name=EXCLUDED.file_name,local_strm_path=EXCLUDED.local_strm_path,update_time=NOW()`, v.FileName, v.FilePath, v.LocalStrmPath)
	return err
}

// GetStrmEntry 获取持久播放映射。
func (d *ShareRecordDAO) GetStrmEntry(ctx context.Context, id string) (domain.ShareStrmEntry, error) {
	var v domain.ShareStrmEntry
	var raw []byte
	err := d.db.QueryRowContext(ctx, `SELECT payload FROM t_share_strm WHERE id=$1`, id).Scan(&raw)
	if err != nil {
		return v, err
	}
	err = json.Unmarshal(raw, &v)
	return v, err
}

// GetStrmPlaybackEntry 原子读取播放映射及数据库版本，防止删除重建同内容映射后复用旧直链。
func (store *ShareRecordDAO) GetStrmPlaybackEntry(ctx context.Context, id string) (domain.ShareStrmEntry, string, error) {
	// PostgreSQL 专用短期启发式：xmin 与 updated_at 不是持久幂等令牌。
	var entry domain.ShareStrmEntry
	var raw []byte
	var revision string
	err := store.db.QueryRowContext(ctx, `SELECT payload, xmin::text || ':' || EXTRACT(EPOCH FROM updated_at)::text FROM t_share_strm WHERE id=$1`, id).Scan(&raw, &revision)
	if err != nil {
		return entry, "", err
	}
	err = json.Unmarshal(raw, &entry)
	return entry, revision, err
}

// LockStrmPlayback 使用事务级锁串行化同一文件转存，连接关闭时锁自动释放。
func (d *ShareRecordDAO) LockStrmPlayback(ctx context.Context, key string) (func(), error) {
	conn, err := d.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	// 115客户端的转存调用不接收context；请求中断后仍持锁到调用返回，避免下一请求重复转存。
	tx, err := conn.BeginTx(context.WithoutCancel(ctx), nil)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, key); err != nil {
		_ = tx.Rollback()
		_ = conn.Close()
		return nil, err
	}
	return func() { _ = tx.Rollback(); _ = conn.Close() }, nil
}

// GetStrmSource 在取得单文件占用后重新读取有效导出来源。
func (d *ShareRecordDAO) GetStrmSource(ctx context.Context, id int) (domain.ShareStrmSource, error) {
	rows, err := d.scanStrmSources(ctx, shareStrmFileSourceSQL, id)
	if err != nil {
		return domain.ShareStrmSource{}, err
	}
	if len(rows) == 0 || rows[0].ID != id {
		return domain.ShareStrmSource{}, sql.ErrNoRows
	}
	return rows[0], nil
}

// NextStrmEntryCandidates 按同一分享码、同一目录、文件路径排序，取当前文件之后的若干播放映射（下一集预热用）。
func (store *ShareRecordDAO) NextStrmEntryCandidates(ctx context.Context, shareCode, dir, current string, limit int) ([]domain.ShareStrmEntry, error) {
	rows, err := store.db.QueryContext(ctx, `SELECT payload FROM t_share_strm
		WHERE payload->>'share_code'=$1 AND starts_with(payload->>'file_path', $2) AND payload->>'file_path' > $3
		ORDER BY payload->>'file_path' LIMIT $4`, shareCode, dir, current, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []domain.ShareStrmEntry
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var entry domain.ShareStrmEntry
		if json.Unmarshal(raw, &entry) == nil {
			entries = append(entries, entry)
		}
	}
	return entries, rows.Err()
}
