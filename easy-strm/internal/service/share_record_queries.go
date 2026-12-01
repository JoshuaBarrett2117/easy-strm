package service

import (
	"context"
	"easy-strm/internal/domain"
	"fmt"
	"strings"
)

// ListMedia 获取已识别媒体分页，保留完整任务扫描的原有读取入口。
func (s *ShareRecordService) ListMedia(ctx context.Context, id, page, size int, duplicates bool) (domain.ShareMediaPage, error) {
	return s.dao.ListMedia(ctx, id, page, size, duplicates)
}

// ListFiles 获取分享文件分页。
func (s *ShareRecordService) ListFiles(ctx context.Context, id, page, size int) (domain.ShareMediaPage, error) {
	return s.dao.ListFiles(ctx, id, page, size)
}

// ListReviewItems 查询手动核对队列，并统一校验筛选和分页参数。
func (s *ShareRecordService) ListReviewItems(ctx context.Context, statuses, keyword string, shareID, mediaID, page, size int) (domain.ShareReviewPage, error) {
	if page < 1 || page > 10000000 || shareID < 0 || mediaID < 0 || size < 1 || size > 100 {
		return domain.ShareReviewPage{}, fmt.Errorf("分页参数无效")
	}
	allowed := map[string]bool{"failed": true, "pending": true}
	parts := strings.Split(statuses, ",")
	selected := make([]string, 0, 2)
	seen := map[string]bool{}
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" || seen[part] {
			continue
		}
		if !allowed[part] {
			return domain.ShareReviewPage{}, fmt.Errorf("核对状态无效")
		}
		seen[part] = true
		selected = append(selected, part)
	}
	if len(selected) == 0 {
		selected = []string{"failed", "pending"}
	}
	result, err := s.dao.ListReviewItems(ctx, selected, strings.TrimSpace(keyword), shareID, mediaID, page, size)
	if err != nil {
		return result, err
	}
	for i := range result.Data {
		item := &result.Data[i]
		if s.tmdb != nil {
			input := shareEpisodeInput(ctx, item.FileName, item.MediaType)
			parsed := s.tmdb.ParseFilename(input)
			item.ParsedTitle, item.ParsedYear = parsed.Title, parsed.Year
			if len(item.Episodes) == 0 && parsed.MediaType == "tv" && (parsed.Episode > 0 || len(parsed.Episodes) > 0) {
				numbers := parsed.Episodes
				if len(numbers) == 0 {
					numbers = []int{parsed.Episode}
				}
				for _, number := range numbers {
					item.Episodes = append(item.Episodes, domain.ShareEpisode{SeasonNumber: parsed.Season, EpisodeNumber: number})
				}
			}
			if item.MediaType == "" || item.MediaType == "auto" {
				item.MediaType = parsed.MediaType
			}
		}
	}
	return result, nil
}

// shouldIdentifyShareMedia 继续任务仅处理未尝试候选，不重试失败或覆盖已识别记录。
func shouldIdentifyShareMedia(media domain.ShareMedia, mediaType string, retry, pendingOnly bool, failedOnly ...bool) bool {
	if retry || (len(failedOnly) > 0 && failedOnly[0]) {
		return media.Status == "failed"
	}
	if pendingOnly {
		return media.Status == "pending" || media.Status == ""
	}
	return retry || media.Status != "identified" || media.Result == nil || (mediaType != "auto" && media.Result.MediaType != mediaType)
}

// ShareHubSummary 分享库标签待处理数；只读汇总，不触发任何同步或回填。
func (s *ShareRecordService) ShareHubSummary(ctx context.Context) (domain.ShareHubSummary, error) {
	return s.dao.ShareHubSummary(ctx)
}
