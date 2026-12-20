package domain

// 分享目录树：基于 t_share_media_file.file_name（分享内相对路径，"/" 分隔、无前导斜杠）按目录懒加载。

const (
	// ShareTreeDefaultFileLimit 单次返回某目录下直接文件的默认条数。
	ShareTreeDefaultFileLimit = 500
	// ShareTreeMaxFileLimit 单次返回直接文件的上限，定位到深位置时前端按页继续加载。
	ShareTreeMaxFileLimit = 2000
	// ShareTreeMaxDirs 单次返回子目录的上限；超过时 DirTotal 大于 len(Dirs)。
	ShareTreeMaxDirs = 5000
)

// ShareTreeQuery 读取分享目录某一层的条件。Path 为空表示分享根目录。
type ShareTreeQuery struct {
	ShareID int
	Path    string
	Offset  int
	Limit   int
}

// ShareTreeDir 目录节点：FileCount/TotalSize 为该目录下（含所有子目录）的已同步文件数与总大小。
type ShareTreeDir struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	FileCount int    `json:"file_count"`
	TotalSize int64  `json:"total_size"`
}

// ShareTreeFile 文件节点，附带识别状态、关联媒体标题与季集。
type ShareTreeFile struct {
	ID        int            `json:"id"`
	Name      string         `json:"name"`
	Path      string         `json:"path"`
	FileSize  int64          `json:"file_size"`
	Available bool           `json:"available"`
	Status    string         `json:"status"`
	MediaID   int            `json:"media_id,omitempty"`
	Title     string         `json:"title,omitempty"`
	Year      int            `json:"year,omitempty"`
	MediaType string         `json:"media_type,omitempty"`
	Episodes  []ShareEpisode `json:"episodes"`
}

// ShareTreePage 某一层目录的内容：全部子目录（至多 ShareTreeMaxDirs 个）+ 按页的直接文件。
type ShareTreePage struct {
	ShareID   int             `json:"share_id"`
	Path      string          `json:"path"`
	Dirs      []ShareTreeDir  `json:"dirs"`
	DirTotal  int             `json:"dir_total"`
	Files     []ShareTreeFile `json:"files"`
	FileTotal int             `json:"file_total"`
	Offset    int             `json:"offset"`
	Limit     int             `json:"limit"`
}

// ShareTreeReveal 定位结果：Ancestors 为从根往下需要依次展开的目录路径（不含根，含目标所在目录）。
// 定位文件时 FileID/FilePath 非空，FileIndex 为该文件在所在目录直接文件列表（与 ShareTreePage 同序）中的下标。
type ShareTreeReveal struct {
	ShareID   int      `json:"share_id"`
	Dir       string   `json:"dir"`
	Ancestors []string `json:"ancestors"`
	FileID    int      `json:"file_id,omitempty"`
	FilePath  string   `json:"file_path,omitempty"`
	FileIndex int      `json:"file_index"`
}
