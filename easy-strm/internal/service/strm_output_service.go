package service

import (
	"context"
	"fmt"
	"sort"

	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
)

// 第 5 阶段业务模型：媒体源 = 来源，下挂“整理目标”（媒体源字段）与“STRM 输出”（t_strm_config 行，media_source_id 指向媒体源）。
// STRM 输出的定时只在统一定时任务（t_cron_task）中配置，这里的新接口不读写 cron。

// MediaSourceLookup 读取媒体源（便于测试替换）。
type MediaSourceLookup func(id int) (*domain.MediaSource, error)

// MediaSourceLister 列出全部媒体源（便于测试替换）。
type MediaSourceLister func() ([]*domain.MediaSource, error)

// SetMediaSourceReaders 注入媒体源读取；未注入时使用 dao.MediaSourceDAO。
func (s *StrmService) SetMediaSourceReaders(get MediaSourceLookup, list MediaSourceLister) {
	s.getMediaSource, s.listMediaSources = get, list
}

func (s *StrmService) mediaSourceByID(id int) (*domain.MediaSource, error) {
	if s.getMediaSource != nil {
		return s.getMediaSource(id)
	}
	return dao.NewMediaSourceDAO().GetByID(id)
}

func (s *StrmService) allMediaSources() ([]*domain.MediaSource, error) {
	if s.listMediaSources != nil {
		return s.listMediaSources()
	}
	return dao.NewMediaSourceDAO().GetAll("", "")
}

// ListOutputs 列出 STRM 输出及其媒体源和定时任务。
func (s *StrmService) ListOutputs(filter domain.StrmOutputFilter) ([]*domain.StrmOutputView, error) {
	list, err := s.strmConfigDAO.ListOutputs(filter)
	if err != nil {
		return nil, err
	}
	disabled, settingErr := strmSubtitleSyncDisabled(context.Background())
	if settingErr != nil {
		logger.Warnf("读取字幕同步开关失败，按默认开启展示: %v", settingErr)
	}
	for _, item := range list {
		item.SubtitleSyncEnabled = !disabled[item.ID]
	}
	return list, nil
}

// ShareSubtitleSyncEnabled 分享 STRM 的字幕同步开关（默认开启）。
func ShareSubtitleSyncEnabled(ctx context.Context) bool {
	disabled, err := strmSubtitleSyncDisabled(ctx)
	if err != nil {
		logger.Warnf("读取分享字幕同步开关失败，按默认开启展示: %v", err)
	}
	return !disabled[ShareSubtitleConfigID]
}

// SetShareSubtitleSync 保存分享 STRM 的字幕同步开关。
func SetShareSubtitleSync(enabled bool) error {
	return setStrmSubtitleSync(ShareSubtitleConfigID, enabled)
}

// 字幕同步开关读写（便于测试替换）。
var (
	strmSubtitleSyncDisabled = dao.StrmSubtitleSyncDisabled
	setStrmSubtitleSync      = dao.SetStrmSubtitleSync
)

// validateOutputSource 媒体源必须存在、为 115 类型且与输出同一账号。
func (s *StrmService) validateOutputSource(mediaSourceID *int, cloud115ID int) error {
	if mediaSourceID == nil {
		return nil
	}
	source, err := s.mediaSourceByID(*mediaSourceID)
	if err != nil {
		return fmt.Errorf("读取媒体源失败: %w", err)
	}
	if source == nil {
		return fmt.Errorf("媒体源不存在: %d", *mediaSourceID)
	}
	if source.SourceType != domain.SourceTypeCloud115 || source.Cloud115ID == nil {
		return fmt.Errorf("只有 115 云盘媒体源可以挂 STRM 输出")
	}
	if *source.Cloud115ID != cloud115ID {
		return fmt.Errorf("STRM 输出的 115 账号必须与媒体源「%s」一致", source.Name)
	}
	return nil
}

// SaveOutput 新增或更新 STRM 输出（不含定时）。新增时账号与网盘目录可由媒体源补全。
func (s *StrmService) SaveOutput(input domain.StrmOutputInput) (*domain.StrmConfig, error) {
	c := &domain.StrmConfig{ID: input.ID, MediaSourceID: input.MediaSourceID, Cloud115Id: input.Cloud115Id, NetDiskPath: input.NetDiskPath,
		LocalPath: input.LocalPath, Extension: input.Extension, BehaviorSyncEnabled: input.BehaviorSyncEnabled, BehaviorSyncInterval: input.BehaviorSyncInterval}
	if c.ID > 0 {
		old, err := s.strmConfigDAO.GetByID(c.ID)
		if err != nil {
			return nil, err
		}
		if old == nil {
			return nil, fmt.Errorf("STRM 输出不存在: %d", c.ID)
		}
	}
	if c.MediaSourceID != nil && (c.Cloud115Id == 0 || c.NetDiskPath == "") {
		source, err := s.mediaSourceByID(*c.MediaSourceID)
		if err != nil {
			return nil, err
		}
		if source != nil && source.Cloud115ID != nil {
			if c.Cloud115Id == 0 {
				c.Cloud115Id = *source.Cloud115ID
			}
			if c.NetDiskPath == "" {
				c.NetDiskPath = source.OrganizeTargetPath
				if c.NetDiskPath == "" {
					c.NetDiskPath = source.Path
				}
			}
		}
	}
	if c.Cloud115Id <= 0 {
		return nil, fmt.Errorf("请选择 115 账号")
	}
	var err error
	if c.NetDiskPath, err = normalizeCloud115DirectoryPath(c.NetDiskPath, "115 网盘目录", false); err != nil {
		return nil, err
	}
	if c.LocalPath == "" {
		return nil, fmt.Errorf("本地输出目录不能为空")
	}
	if c.BehaviorSyncInterval <= 0 {
		c.BehaviorSyncInterval = 600
	}
	if err = s.validateOutputSource(c.MediaSourceID, c.Cloud115Id); err != nil {
		return nil, err
	}
	if err = s.strmConfigDAO.SaveOutput(c); err != nil {
		return nil, err
	}
	if input.SubtitleSyncEnabled != nil {
		if err = setStrmSubtitleSync(c.ID, *input.SubtitleSyncEnabled); err != nil {
			return nil, err
		}
	}
	subtitle := "unchanged"
	if input.SubtitleSyncEnabled != nil {
		subtitle = fmt.Sprint(*input.SubtitleSyncEnabled)
	}
	logger.Infof("STRM 输出已保存: id=%d media_source=%v account=%d subtitle_sync=%s", c.ID, derefInt(c.MediaSourceID), c.Cloud115Id, subtitle)
	return s.strmConfigDAO.GetByID(c.ID)
}

// SetOutputMediaSource 把 STRM 输出挂到媒体源或解除关联。
func (s *StrmService) SetOutputMediaSource(id int, mediaSourceID *int) error {
	cfg, err := s.strmConfigDAO.GetByID(id)
	if err != nil {
		return err
	}
	if cfg == nil {
		return fmt.Errorf("STRM 输出不存在: %d", id)
	}
	if err = s.validateOutputSource(mediaSourceID, cfg.Cloud115Id); err != nil {
		return err
	}
	if err = s.strmConfigDAO.SetOutputMediaSource(id, mediaSourceID); err != nil {
		return err
	}
	logger.Infof("STRM 输出 %d 所属媒体源改为 %v", id, derefInt(mediaSourceID))
	return nil
}

// AutoAttachOutput 旧接口新建的配置按迁移同一规则自动挂到媒体源；匹配不上保持未关联。
func (s *StrmService) AutoAttachOutput(cfg *domain.StrmConfig) {
	if cfg == nil || cfg.MediaSourceID != nil {
		return
	}
	sources, err := s.allMediaSources()
	if err != nil {
		logger.Warnf("自动关联媒体源失败（保持未关联）: %v", err)
		return
	}
	source := MatchMediaSourceForOutput(sources, cfg.Cloud115Id, cfg.NetDiskPath)
	if source == nil {
		return
	}
	if err = s.strmConfigDAO.SetOutputMediaSource(cfg.ID, &source.ID); err != nil {
		logger.Warnf("自动关联媒体源失败（保持未关联）: %v", err)
		return
	}
	id := source.ID
	cfg.MediaSourceID = &id
}

// MatchMediaSourceForOutput 与迁移 00008 的匹配规则一致：同一 115 账号的 115 媒体源，
// 网盘目录等于或位于整理目标目录 / 媒体源目录之下；精确优先，其次整理目标优先，再按路径越长、优先级越高、ID 越小。
func MatchMediaSourceForOutput(sources []*domain.MediaSource, cloud115ID int, netDiskPath string) *domain.MediaSource {
	target := normalizeStrmPath(netDiskPath)
	if target == "" {
		return nil
	}
	type candidate struct {
		source       *domain.MediaSource
		inexact      int
		kind, length int
	}
	var list []candidate
	for _, source := range sources {
		if source == nil || source.SourceType != domain.SourceTypeCloud115 || source.Cloud115ID == nil || *source.Cloud115ID != cloud115ID {
			continue
		}
		for kind, raw := range []string{source.OrganizeTargetPath, source.Path} {
			p := normalizeStrmPath(raw)
			if p == "" {
				continue
			}
			switch {
			case p == target:
				list = append(list, candidate{source, 0, kind, len(p)})
			case p != "/" && hasStrmPathPrefix(target, p):
				list = append(list, candidate{source, 1, kind, len(p)})
			}
		}
	}
	if len(list) == 0 {
		return nil
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.inexact != b.inexact {
			return a.inexact < b.inexact
		}
		if a.kind != b.kind {
			return a.kind < b.kind
		}
		if a.length != b.length {
			return a.length > b.length
		}
		if a.source.Priority != b.source.Priority {
			return a.source.Priority < b.source.Priority
		}
		return a.source.ID < b.source.ID
	})
	return list[0].source
}

// FindOutputForOrganize 整理后生成 STRM：先在该媒体源自己的 STRM 输出里按目标路径匹配，
// 媒体源没有输出时回退到旧规则（同账号全部配置中匹配）。
func (s *StrmService) FindOutputForOrganize(mediaSourceID, cloud115ID int, targetPath string) (*domain.StrmConfig, error) {
	configs, err := s.strmConfigDAO.GetAll("id", "asc")
	if err != nil {
		return nil, fmt.Errorf("查询STRM配置列表失败: %v", err)
	}
	owned := []*domain.StrmConfig{}
	for _, cfg := range configs {
		if cfg.MediaSourceID != nil && *cfg.MediaSourceID == mediaSourceID {
			owned = append(owned, cfg)
		}
	}
	if len(owned) > 0 {
		if match := findBestMatchingStrmConfig(owned, cloud115ID, targetPath); match != nil {
			return match, nil
		}
		if len(owned) == 1 && owned[0].Cloud115Id == cloud115ID {
			return owned[0], nil
		}
	}
	return findBestMatchingStrmConfig(configs, cloud115ID, targetPath), nil
}

func derefInt(v *int) interface{} {
	if v == nil {
		return nil
	}
	return *v
}
