package service

import (
	"fmt"
	"strings"

	"easy-strm/internal/domain"
)

// SystemConfigService 系统配置服务。
// 负责配置读取、批量更新与日志保留天数配置解析。
type SystemConfigService struct {
	systemConfigDAO systemConfigStore
}

type systemConfigStore interface {
	SystemConfigReader
	GetAll() ([]*domain.SystemConfig, error)
	Upsert(string, string) error
}

var mcpRuleSettingDefaults = map[string]map[string]bool{
	"organize": {
		"scrape_enabled_on_organize": true,
	},
	"scrape": {
		"scrape_write_nfo":    true,
		"scrape_write_poster": true,
		"scrape_write_fanart": true,
		"scrape_write_thumb":  true,
	},
}

// GetRuleSettings 返回 MCP 允许读取的整理或刮削规则设置。
func (s *SystemConfigService) GetRuleSettings(group string) (map[string]bool, error) {
	defaults, ok := mcpRuleSettingDefaults[group]
	if !ok {
		return nil, fmt.Errorf("不支持的规则设置分组: %s", group)
	}
	result := make(map[string]bool, len(defaults))
	for key, defaultValue := range defaults {
		result[key] = defaultValue
		config, err := s.systemConfigDAO.GetByKey(key)
		if err != nil {
			return nil, err
		}
		if config != nil {
			result[key] = parseBoolConfig(config.ConfigVal, defaultValue)
		}
	}
	return result, nil
}

// UpdateRuleSettings 更新 MCP 允许写入的整理或刮削规则设置。
func (s *SystemConfigService) UpdateRuleSettings(group string, values map[string]bool) (map[string]bool, error) {
	defaults, ok := mcpRuleSettingDefaults[group]
	if !ok {
		return nil, fmt.Errorf("不支持的规则设置分组: %s", group)
	}
	for key := range values {
		if _, allowed := defaults[key]; !allowed {
			return nil, fmt.Errorf("不允许更新系统配置: %s", key)
		}
	}
	for key, value := range values {
		if err := s.systemConfigDAO.Upsert(key, fmt.Sprintf("%t", value)); err != nil {
			return nil, err
		}
	}
	return s.GetRuleSettings(group)
}

func parseBoolConfig(value string, defaultValue bool) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return defaultValue
	}
}

// NewSystemConfigService 创建系统配置服务实例。
func NewSystemConfigService(systemConfigDAO systemConfigStore) *SystemConfigService {
	return &SystemConfigService{systemConfigDAO: systemConfigDAO}
}

// GetAll 获取所有系统配置。
func (s *SystemConfigService) GetAll() ([]*domain.SystemConfig, error) {
	configs, err := s.systemConfigDAO.GetAll()
	if err != nil {
		return nil, err
	}
	filtered := make([]*domain.SystemConfig, 0, len(configs))
	foundDirectory := false
	for _, config := range configs {
		if config != nil && config.ConfigKey == ShareTransferDirectoryKey {
			foundDirectory = true
		}
		if config != nil && !isRemovedSystemConfigKey(config.ConfigKey) && config.ConfigKey != "metatube_token" {
			filtered = append(filtered, config)
		}
	}
	if !foundDirectory {
		filtered = append(filtered, &domain.SystemConfig{ConfigKey: ShareTransferDirectoryKey, ConfigVal: "/EmbyCache"})
	}
	return filtered, nil
}

// GetByKey 按 Key 获取系统配置。
func (s *SystemConfigService) GetByKey(key string) (*domain.SystemConfig, error) {
	if isRemovedSystemConfigKey(key) || key == "metatube_token" {
		return nil, nil
	}
	row, err := s.systemConfigDAO.GetByKey(key)
	if err == nil && row == nil && key == ShareTransferDirectoryKey {
		row = &domain.SystemConfig{ConfigKey: key, ConfigVal: "/EmbyCache"}
	}
	return row, err
}

// Upsert 更新或创建单个系统配置。
func (s *SystemConfigService) Upsert(key, value string) error {
	values := map[string]string{key: value}
	if err := NormalizeShareTransferSettings(values); err != nil {
		return err
	}
	value = values[key]
	if isRemovedSystemConfigKey(key) {
		return fmt.Errorf("系统配置 %s 已停用", key)
	}
	if err := ValidateShareWorkerSettings(map[string]string{key: value}); err != nil {
		return err
	}
	return s.systemConfigDAO.Upsert(key, value)
}

// BatchUpsert 批量更新系统配置，返回成功写入的配置。
func (s *SystemConfigService) BatchUpsert(configs map[string]string) map[string]string {
	updated := make(map[string]string)
	if err := NormalizeShareTransferSettings(configs); err != nil {
		return updated
	}
	if err := ValidateShareWorkerSettings(configs); err != nil {
		return updated
	}
	for key, value := range configs {
		if isRemovedSystemConfigKey(key) {
			continue
		}
		if err := s.systemConfigDAO.Upsert(key, value); err == nil && key != "metatube_token" {
			updated[key] = value
		}
	}
	return updated
}

func isRemovedSystemConfigKey(key string) bool {
	// 全局 API 密钥只能通过专用接口访问，避免通用设置接口泄露明文。
	return key == "share_strm_incremental_watermark" || key == AIRecognitionConfigKey || key == "alist_url" || key == "alist_token" || key == GlobalAPIKeyKey || key == GlobalAPIEnabledKey || key == GlobalAPIBaseURLKey || key == notifyTaskKeysKey || key == notifyTaskScopeConfiguredKey ||
		// STRM 签名密钥只在进程内使用；Emby 地址统一读 t_emby_server（emby_url/emby_api_key 已废弃）。
		key == StrmSignKeyKey || key == StrmSignPreviousKeyKey || key == StrmSignEnforceKey || key == "emby_url" || key == "emby_api_key"
}

// DefaultLogSaveDayLimit 日志保留天数默认值（与 applog 默认一致）。
const DefaultLogSaveDayLimit = 7

// GetLogSaveDayLimit 获取日志保留天数，配置不存在时返回默认值 7。
func (s *SystemConfigService) GetLogSaveDayLimit() (string, int, error) {
	config, err := s.systemConfigDAO.GetByKey("log_save_day_limit")
	if err != nil || config == nil {
		return "log_save_day_limit", DefaultLogSaveDayLimit, err
	}

	var days int
	fmt.Sscanf(config.ConfigVal, "%d", &days)
	return config.ConfigKey, days, nil
}

// UpdateLogSaveDayLimit 更新日志保留天数。
func (s *SystemConfigService) UpdateLogSaveDayLimit(days int) error {
	return s.systemConfigDAO.Upsert("log_save_day_limit", fmt.Sprintf("%d", days))
}
