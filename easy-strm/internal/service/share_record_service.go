package service

import (
	"context"
	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
	"fmt"
	neturl "net/url"
	"regexp"
	"strings"
	"sync"
)

var (
	shareRecordURLPattern  = regexp.MustCompile(`https?://(?:www\.)?(?:115cdn\.com|115\.com)/s/[A-Za-z0-9_]+[^\s\])>]*`)
	shareAccessCodePattern = regexp.MustCompile(`(?:访问码|提取码|密码)\s*[：:]\s*([A-Za-z0-9]+)`)
)

type ShareRecordService struct {
	enrichMu          sync.Mutex
	coordOnce         sync.Once
	coordinator       *ShareOperationCoordinator
	operations        *shareOperationQueue
	taskSettingsStore ShareTaskSettingsStore
	dao               *dao.ShareRecordDAO
	tmdb              *TmdbService
	tasks             *TaskService
	parser            ShareRecordParser
	autoExport        func([]int) (string, bool, error)
	autoExportContext func(context.Context, []int) (string, bool, error)
}

// ShareRecordParser 获取分享中的文件列表。
type ShareRecordParser interface {
	ParseShareLink(context.Context, string, string) (*domain.ParseShareResponse, error)
}

func NewShareRecordService(d *dao.ShareRecordDAO, t *TmdbService, tasks *TaskService, parser ShareRecordParser) *ShareRecordService {
	return &ShareRecordService{dao: d, tmdb: t, tasks: tasks, parser: parser, coordinator: NewShareOperationCoordinator()}
}

// SetAutoStrmExportContext 注入保留请求与任务上下文的自动导出入口。
func (s *ShareRecordService) SetAutoStrmExportContext(export func(context.Context, []int) (string, bool, error)) {
	s.autoExportContext = export
}
func (s *ShareRecordService) List(ctx context.Context, q domain.ShareRecordQuery) (domain.ShareRecordPage, error) {
	page, err := s.dao.List(ctx, q)
	for i := range page.Data {
		if !q.Summary {
			normalizeShareMaskedMedia(&page.Data[i])
		}
		normalizeShareGallery(&page.Data[i])
	}
	return page, err
}

// normalizeShareMaskedMedia 统一历史失败项和新扫描目录的展示状态，不调用识别接口。
func normalizeShareMaskedMedia(record *domain.ShareRecord) {
	record.MaskedCount = 0
	for i := range record.Media {
		media := &record.Media[i]
		if isMaskedSharePath(media.FileName) {
			media.Status = "masked"
			media.Result = nil
			media.Error = "目录名称已脱敏，已跳过识别"
			record.MaskedCount++
		}
	}
}

func (s *ShareRecordService) Create(ctx context.Context, r *domain.ShareRecord) error {
	if r.MediaType == "" {
		r.MediaType = "auto"
	}
	if r.MediaType != "auto" && r.MediaType != "movie" && r.MediaType != "tv" {
		return fmt.Errorf("媒体类型必须为自动、电影或电视剧")
	}
	parsedURL, parsedPassword, parsedName, err := parseShareRecordInput(r.URL)
	if err != nil {
		return err
	}
	r.URL = parsedURL
	if strings.TrimSpace(r.Name) == "" {
		r.Name = parsedName
	}
	if parsedPassword != "" {
		r.Password = parsedPassword
	}
	for i := range r.Media {
		if !isShareVideoFile(strings.TrimSpace(r.Media[i].FileName)) {
			return fmt.Errorf("分享文件必须是支持的视频文件")
		}
		if r.Media[i].MetadataSource == "" {
			r.Media[i].MetadataSource = domain.MetadataSourceAuto
		}
	}
	return s.dao.Create(ctx, r)
}

// parseShareRecordInput 从完整的115分享文案中提取规范链接和访问码。
func parseShareRecordInput(input string) (string, string, string, error) {
	rawURL := shareRecordURLPattern.FindString(strings.TrimSpace(input))
	if rawURL == "" {
		return "", "", "", fmt.Errorf("未识别到有效的115分享链接")
	}
	parsed, err := neturl.Parse(rawURL)
	if err != nil || shareCodeRe.FindStringSubmatch(rawURL) == nil {
		return "", "", "", fmt.Errorf("115分享链接格式不正确")
	}
	password := strings.TrimSpace(parsed.Query().Get("password"))
	if password == "" {
		if match := shareAccessCodePattern.FindStringSubmatch(input); len(match) > 1 {
			password = strings.TrimSpace(match[1])
		}
	}
	return rawURL, password, extractShareRecordName(input, rawURL), nil
}

func extractShareRecordName(input, rawURL string) string {
	start := strings.Index(input, rawURL)
	if start < 0 {
		return ""
	}
	rest := input[start+len(rawURL):]
	if strings.HasPrefix(rest, "](") {
		if end := strings.Index(rest, ")"); end >= 0 {
			rest = rest[end+1:]
		}
	}
	for _, marker := range []string{"访问码", "提取码", "密码", "复制这段"} {
		if index := strings.Index(rest, marker); index >= 0 {
			rest = rest[:index]
		}
	}
	// 仅去除文案外围的 Markdown/空白字符，名称本身可能合法包含括号。
	return strings.TrimSpace(strings.Trim(rest, "[] ：:\r\n"))
}
func (s *ShareRecordService) Update(ctx context.Context, r *domain.ShareRecord) error {
	if s.Coordinator().pendingShare(r.ID) {
		return fmt.Errorf("该分享正在等待或执行清理，请在任务中心查看")
	}
	release, err := s.Coordinator().acquire(ctx, nil, shareResource{key: shareKey(r.ID)}, shareResource{key: fmt.Sprintf("share-config:%d", r.ID), exclusive: true})
	if err != nil {
		return err
	}
	defer release()

	if r.MediaType != "auto" && r.MediaType != "movie" && r.MediaType != "tv" {
		return fmt.Errorf("媒体类型必须为自动、电影或电视剧")
	}
	return s.dao.Update(ctx, r)
}
func (s *ShareRecordService) AddMedia(ctx context.Context, m *domain.ShareMedia) error {
	if s.Coordinator().pendingShare(m.ShareID) {
		return fmt.Errorf("该分享正在等待或执行清理")
	}
	release, err := s.Coordinator().acquire(ctx, nil, shareResource{key: shareKey(m.ShareID)})
	if err != nil {
		return err
	}
	defer release()

	if !isShareVideoFile(strings.TrimSpace(m.FileName)) {
		return fmt.Errorf("分享文件必须是支持的视频文件")
	}
	if m.MetadataSource == "" {
		m.MetadataSource = domain.MetadataSourceAuto
	}
	return s.dao.AddMedia(ctx, m)
}
