package dao

import (
	"context"
	"database/sql"
	"easy-strm/internal/domain"
	"encoding/json"
)

// 历史同步写入的路径可能以反斜杠分隔（如分享 9 的旧记录），目录树统一按 "/" 归一化后再切分。
// 目录树查询只按 share_id 取该分享的文件（idx_share_media_share_id），再用 starts_with 过滤路径前缀：
// 一次请求只扫描单个分享的行，不需要额外的路径索引。排序统一使用 COLLATE "C"（按码点），
// 保证列表顺序与 ShareTreeFileIndex 计算的下标一致、与数据库默认排序规则无关。
const shareTreeChildrenSQL = `WITH scope AS MATERIALIZED (
 SELECT f.id,substr(replace(f.file_name,chr(92),'/'),char_length($2::text)+1) rest,f.file_size
 FROM t_share_media_file f WHERE f.share_id=$1 AND starts_with(replace(f.file_name,chr(92),'/'),$2::text)
), dirs AS (
 SELECT split_part(rest,'/',1) name,count(*) file_count,COALESCE(sum(file_size),0)::bigint total_size
 FROM scope WHERE strpos(rest,'/')>1 GROUP BY 1
), files AS (
 SELECT id,rest FROM scope WHERE strpos(rest,'/')=0 AND rest<>''
), page AS MATERIALIZED (
 SELECT id,rest FROM files ORDER BY rest COLLATE "C",id LIMIT $3 OFFSET $4
), episodes AS (
 SELECT e.file_id,json_agg(json_build_object('season_number',e.season_number,'episode_number',e.episode_number) ORDER BY e.season_number,e.episode_number) episodes
 FROM t_share_media_file_episode e JOIN page p ON p.id=e.file_id GROUP BY e.file_id
)
SELECT (SELECT count(*) FROM dirs),(SELECT count(*) FROM files),
 COALESCE((SELECT json_agg(d ORDER BY d.name COLLATE "C") FROM (SELECT name,$2::text||name path,file_count,total_size FROM dirs ORDER BY name COLLATE "C" LIMIT $5) d),'[]'::json),
 COALESCE((SELECT json_agg(p ORDER BY p.name COLLATE "C",p.id) FROM (
  SELECT page.id,page.rest name,replace(f.file_name,chr(92),'/') path,f.file_size,f.available,COALESCE(f.status,'') status,COALESCE(f.media_id,0) media_id,
   COALESCE(m.title,'') title,COALESCE(m.media_year,0) AS "year",COALESCE(NULLIF(m.library_media_type,''),m.media_type,'') media_type,
   COALESCE(episodes.episodes,'[]'::json) episodes
  FROM page JOIN t_share_media_file f ON f.id=page.id LEFT JOIN t_share_media m ON m.id=f.media_id
  LEFT JOIN episodes ON episodes.file_id=page.id) p),'[]'::json)`

// ListShareTree 返回分享某目录（prefix 为空或以 "/" 结尾）下的子目录汇总与一页直接文件。
func (d *ShareRecordDAO) ListShareTree(ctx context.Context, shareID int, prefix string, offset, limit, maxDirs int) (domain.ShareTreePage, error) {
	out := domain.ShareTreePage{ShareID: shareID, Dirs: []domain.ShareTreeDir{}, Files: []domain.ShareTreeFile{}, Offset: offset, Limit: limit}
	var dirs, files []byte
	if err := d.db.QueryRowContext(ctx, shareTreeChildrenSQL, shareID, prefix, limit, offset, maxDirs).Scan(&out.DirTotal, &out.FileTotal, &dirs, &files); err != nil {
		return out, err
	}
	if err := json.Unmarshal(dirs, &out.Dirs); err != nil {
		return out, err
	}
	if err := json.Unmarshal(files, &out.Files); err != nil {
		return out, err
	}
	for i := range out.Files {
		if out.Files[i].Episodes == nil {
			out.Files[i].Episodes = []domain.ShareEpisode{}
		}
	}
	return out, nil
}

// GetShareFilePath 返回分享内某文件记录的相对路径；文件不属于该分享时返回 sql.ErrNoRows。
func (d *ShareRecordDAO) GetShareFilePath(ctx context.Context, shareID, fileID int) (string, error) {
	var path string
	err := d.db.QueryRowContext(ctx, `SELECT replace(file_name,chr(92),'/') FROM t_share_media_file WHERE id=$1 AND share_id=$2`, fileID, shareID).Scan(&path)
	return path, err
}

// ShareTreeFileIndex 返回文件在其目录（prefix）直接文件列表中的下标，排序与 ListShareTree 一致。
func (d *ShareRecordDAO) ShareTreeFileIndex(ctx context.Context, shareID int, prefix, name string, fileID int) (int, error) {
	var index int
	err := d.db.QueryRowContext(ctx, `SELECT count(*) FROM (
	 SELECT f.id,substr(replace(f.file_name,chr(92),'/'),char_length($2::text)+1) rest FROM t_share_media_file f
	 WHERE f.share_id=$1 AND starts_with(replace(f.file_name,chr(92),'/'),$2::text)) s
	 WHERE strpos(rest,'/')=0 AND rest<>'' AND (rest COLLATE "C"<$3::text COLLATE "C" OR (rest=$3::text AND id<$4))`, shareID, prefix, name, fileID).Scan(&index)
	return index, err
}

// ShareRecordExists 判断分享记录是否存在。
func (d *ShareRecordDAO) ShareRecordExists(ctx context.Context, shareID int) (bool, error) {
	var exists bool
	err := d.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM t_share_record WHERE id=$1)`, shareID).Scan(&exists)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return exists, err
}
