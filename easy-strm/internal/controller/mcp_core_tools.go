package controller

import (
	"context"
	"encoding/json"
	"fmt"

	"easy-strm/internal/domain"
	"easy-strm/internal/service"
)

// 本文件按业务领域注册核心 MCP 工具。
// 每个 register* 函数只关心一个服务（单一职责），依赖缺失时以卫语句直接返回，
// 新增领域时只需新增一个 register 函数并在 NewCoreMCPRegistry 中登记（开闭原则）。

// mcpHandler 是 MCP 工具处理函数的签名。
type mcpHandler = func(context.Context, map[string]json.RawMessage) (interface{}, error)

// toolHints 以参数对象取代原先 readOnly/destructive/idempotent 三个布尔标志参数。
type toolHints struct {
	readOnly    bool
	destructive bool
	idempotent  bool
}

var (
	// readTool 只读查询：无副作用、可重复调用。
	readTool = toolHints{readOnly: true, idempotent: true}
	// idempotentWriteTool 写操作，重复执行结果相同（更新、删除、取消、刷新等）。
	idempotentWriteTool = toolHints{destructive: true, idempotent: true}
	// writeTool 写操作，重复执行会产生新的副作用（创建、启动任务等）。
	writeTool = toolHints{destructive: true}
)

// toolSet 封装向注册表添加工具的动作。
type toolSet struct{ registry *MCPRegistry }

func (s toolSet) add(name, description string, schema map[string]interface{}, hints toolHints, handler mcpHandler) {
	if handler == nil {
		return
	}
	s.registry.Register(MCPTool{
		Name: name, Description: description, InputSchema: schema,
		ReadOnlyHint: hints.readOnly, DestructiveHint: hints.destructive, IdempotentHint: hints.idempotent,
		Handler: handler,
	})
}

// NewCoreMCPRegistry 创建核心 Easy Stream MCP 工具集合。
func NewCoreMCPRegistry(d MCPDependencies) *MCPRegistry {
	tools := toolSet{registry: NewMCPRegistry()}
	registerDashboardTools(tools, d.Dashboard)
	registerTaskTools(tools, d.Tasks)
	registerMediaSourceTools(tools, d.MediaSources)
	registerFileManagerTools(tools, d.FileManager)
	registerTMDBTools(tools, d.TMDB)
	registerRenameTools(tools, d.Rename)
	registerFilenameRecognitionTools(tools, d.TMDB)
	registerMediaCategoryTools(tools, d.Categories)
	registerRuleSettingsTools(tools, d.Settings)
	registerOrganizeTools(tools, d.Organize)
	registerStrmTools(tools, d.STRM)
	registerCloud115Tools(tools, d.Cloud115)
	registerShareRecordTools(tools, d.ShareRecordService)
	registerCronTools(tools, d.Cron)
	registerEmbyTools(tools, d.Emby)
	return tools.registry
}

// ---------- 通用 Schema 与处理函数构件 ----------

var emptySchema = objectSchema(map[string]interface{}{})

func enumProperty(values ...string) map[string]interface{} {
	return map[string]interface{}{"type": "string", "enum": values}
}

func enumPropertyWithDefault(defaultValue string, values ...string) map[string]interface{} {
	property := enumProperty(values...)
	property["default"] = defaultValue
	return property
}

func mediaTypeProperty() map[string]interface{} { return enumProperty("movie", "tv") }

func intArrayProperty(description string) map[string]interface{} {
	return map[string]interface{}{"type": "array", "description": description, "items": map[string]interface{}{"type": "integer"}}
}

// confirmedIDSchema 构造 "{id, confirm}" 两个必填参数的常见写操作 Schema。
func confirmedIDSchema(idKey string, idProperty map[string]interface{}, confirmDescription string) map[string]interface{} {
	return objectSchema(map[string]interface{}{idKey: idProperty, "confirm": boolProperty(confirmDescription, false)}, idKey, "confirm")
}

// optionalArg 解码可选参数并忽略解码错误，保持“参数无效即按缺省处理”的既有语义。
func optionalArg[T any](args map[string]json.RawMessage, key string, target *T) {
	_ = decodeArg(args, key, target, false)
}

func noArgs(fetch func() (interface{}, error)) mcpHandler {
	return func(context.Context, map[string]json.RawMessage) (interface{}, error) { return fetch() }
}

func withIntArg(key string, handle func(int) (interface{}, error)) mcpHandler {
	return func(_ context.Context, args map[string]json.RawMessage) (interface{}, error) {
		id, err := requiredInt(args, key)
		if err != nil {
			return nil, err
		}
		return handle(id)
	}
}

func withStringArg(key string, handle func(string) (interface{}, error)) mcpHandler {
	return func(_ context.Context, args map[string]json.RawMessage) (interface{}, error) {
		value, err := requiredString(args, key)
		if err != nil {
			return nil, err
		}
		return handle(value)
	}
}

// actionAck 执行无返回值的写操作，成功后返回 {idKey: id, flag: true}。
func actionAck[ID any](idKey string, id ID, flag string, act func(ID) error) (interface{}, error) {
	if err := act(id); err != nil {
		return nil, err
	}
	return map[string]interface{}{idKey: id, flag: true}, nil
}

func lift[T any](value T, err error) (interface{}, error) { return value, err }

// ---------- 各领域工具 ----------

func registerDashboardTools(tools toolSet, dashboard *service.DashboardService) {
	if dashboard == nil {
		return
	}
	tools.add("system_status", "获取系统 Dashboard 状态与任务概览", emptySchema, readTool, noArgs(func() (interface{}, error) {
		return lift(dashboard.GetDashboardStats())
	}))
}

func registerTaskTools(tools toolSet, tasks *service.TaskService) {
	if tasks == nil {
		return
	}
	taskID := stringProperty("任务 ID")
	tools.add("tasks_recent", "获取最近任务列表", emptySchema, readTool, noArgs(func() (interface{}, error) { return lift(tasks.GetUnified()) }))
	tools.add("task_get", "获取指定任务详情", objectSchema(map[string]interface{}{"task_id": taskID}, "task_id"), readTool,
		withStringArg("task_id", func(id string) (interface{}, error) { return lift(tasks.Get(id)) }))
	tools.add("task_cancel", "取消指定任务；必须显式 confirm=true", confirmedIDSchema("task_id", taskID, "确认取消"), idempotentWriteTool,
		withStringArg("task_id", func(id string) (interface{}, error) { return actionAck("task_id", id, "cancelled", tasks.Cancel) }))
	tools.add("task_resume", "恢复指定任务；必须显式 confirm=true", confirmedIDSchema("task_id", taskID, "确认恢复"), writeTool,
		withStringArg("task_id", func(id string) (interface{}, error) { return actionAck("task_id", id, "resumed", tasks.Resume) }))
}

func registerMediaSourceTools(tools toolSet, sources *service.MediaSourceService) {
	if sources == nil {
		return
	}
	sourceID := intProperty("媒体源 ID")
	tools.add("media_sources_list", "列出媒体源（不返回凭据）", objectSchema(map[string]interface{}{
		"sort_field": stringProperty("排序字段"), "sort_order": enumPropertyWithDefault("asc", "asc", "desc"),
	}), readTool, func(_ context.Context, a map[string]json.RawMessage) (interface{}, error) {
		sortField, sortOrder := "", ""
		optionalArg(a, "sort_field", &sortField)
		optionalArg(a, "sort_order", &sortOrder)
		if sortOrder == "" {
			sortOrder = "asc"
		}
		return lift(sources.GetAll(sortField, sortOrder))
	})
	tools.add("media_source_get", "获取媒体源详情（不返回凭据）", objectSchema(map[string]interface{}{"source_id": sourceID}, "source_id"), readTool,
		withIntArg("source_id", func(id int) (interface{}, error) { return lift(sources.GetByID(id)) }))
	tools.add("media_source_files_browse", "分页浏览媒体源文件，可按视频和关键词筛选", objectSchema(map[string]interface{}{
		"source_id": sourceID, "path": stringProperty("相对路径"), "page": intProperty("页码，默认 1"), "page_size": intProperty("页大小，默认 50"),
		"sort_field": stringProperty("排序字段"), "sort_order": stringProperty("排序方向"), "filter": stringProperty("文件过滤器"), "search": stringProperty("搜索词"),
	}, "source_id"), readTool, func(_ context.Context, a map[string]json.RawMessage) (interface{}, error) {
		var id int
		if err := decodeArg(a, "source_id", &id, true); err != nil {
			return nil, err
		}
		query := mediaSourceBrowseQuery{page: 1, pageSize: 50}
		query.decode(a)
		return lift(sources.GetFiles(id, query.path, query.page, query.pageSize, query.sortField, query.sortOrder, query.filter, query.search))
	})
	tools.add("media_source_delete", "删除媒体源；必须显式 confirm=true", confirmedIDSchema("source_id", sourceID, "确认删除"), idempotentWriteTool,
		withIntArg("source_id", func(id int) (interface{}, error) { return actionAck("source_id", id, "deleted", sources.Delete) }))
}

// mediaSourceBrowseQuery 以参数对象收拢文件浏览的可选参数及其缺省值。
type mediaSourceBrowseQuery struct {
	path, sortField, sortOrder, filter, search string
	page, pageSize                             int
}

func (q *mediaSourceBrowseQuery) decode(args map[string]json.RawMessage) {
	defaultPage, defaultPageSize := q.page, q.pageSize
	optionalArg(args, "path", &q.path)
	optionalArg(args, "page", &q.page)
	optionalArg(args, "page_size", &q.pageSize)
	optionalArg(args, "sort_field", &q.sortField)
	optionalArg(args, "sort_order", &q.sortOrder)
	optionalArg(args, "filter", &q.filter)
	optionalArg(args, "search", &q.search)
	if q.page == 0 {
		q.page = defaultPage
	}
	if q.pageSize == 0 {
		q.pageSize = defaultPageSize
	}
}

func registerFileManagerTools(tools toolSet, files *service.FileManagerService) {
	if files == nil {
		return
	}
	tools.add("file_manager_locations", "列出文件管理位置", emptySchema, readTool, noArgs(func() (interface{}, error) { return lift(files.ListLocations()) }))
	tools.add("file_manager_browse", "浏览文件管理位置", objectSchema(map[string]interface{}{
		"location_type": enumProperty("local", "cloud115"), "location_id": intProperty("位置 ID"), "path": stringProperty("相对路径"),
	}, "location_type", "location_id"), readTool, func(_ context.Context, a map[string]json.RawMessage) (interface{}, error) {
		var location domain.FileManagerLocationRef
		if err := decodeArg(a, "location_type", &location.Type, true); err != nil {
			return nil, err
		}
		if err := decodeArg(a, "location_id", &location.ID, true); err != nil {
			return nil, err
		}
		var path string
		optionalArg(a, "path", &path)
		return lift(files.Browse(location, path))
	})
}

func registerTMDBTools(tools toolSet, tmdb *service.TmdbService) {
	if tmdb == nil {
		return
	}
	tools.add("tmdb_filename_parse", "解析媒体文件名，不访问外部服务", objectSchema(map[string]interface{}{"filename": stringProperty("文件名")}, "filename"), readTool,
		withStringArg("filename", func(name string) (interface{}, error) { return tmdb.ParseFilename(name), nil }))
	tools.add("tmdb_search", "搜索 TMDB 电影或剧集", objectSchema(map[string]interface{}{
		"query": stringProperty("关键词"), "year": intProperty("年份"), "media_type": enumPropertyWithDefault("movie", "movie", "tv"),
	}, "query"), readTool, func(_ context.Context, a map[string]json.RawMessage) (interface{}, error) {
		var query, mediaType string
		var year int
		if err := decodeArg(a, "query", &query, true); err != nil {
			return nil, err
		}
		optionalArg(a, "year", &year)
		optionalArg(a, "media_type", &mediaType)
		if mediaType == "tv" {
			return lift(tmdb.SearchTV(query, year))
		}
		return lift(tmdb.SearchMovieBySource(query, year, "auto"))
	})
	tools.add("tmdb_detail", "获取 TMDB 详情", objectSchema(map[string]interface{}{"tmdb_id": intProperty("TMDB ID"), "media_type": mediaTypeProperty()}, "tmdb_id", "media_type"), readTool,
		func(_ context.Context, a map[string]json.RawMessage) (interface{}, error) {
			var id int
			var mediaType string
			if err := decodeArg(a, "tmdb_id", &id, true); err != nil {
				return nil, err
			}
			if err := decodeArg(a, "media_type", &mediaType, true); err != nil {
				return nil, err
			}
			if mediaType == "tv" {
				return lift(tmdb.GetTVDetail(id))
			}
			return lift(tmdb.GetMovieDetail(id))
		})
	tools.add("tmdb_identify", "根据文件名识别媒体候选", objectSchema(map[string]interface{}{"filename": stringProperty("文件名"), "media_type": mediaTypeProperty()}, "filename"), readTool,
		func(_ context.Context, a map[string]json.RawMessage) (interface{}, error) {
			filename, err := requiredString(a, "filename")
			if err != nil {
				return nil, err
			}
			var mediaType string
			optionalArg(a, "media_type", &mediaType)
			if mediaType == "" {
				return lift(tmdb.IdentifyFile(filename))
			}
			return lift(tmdb.IdentifyFileWithPathBySourceAndType(filename, "auto", mediaType))
		})
}

func registerRenameTools(tools toolSet, rename *service.RenameService) {
	if rename == nil {
		return
	}
	presetID := intProperty("预设 ID")
	tools.add("rename_preview", "预览文件重命名，不产生文件副作用", objectSchema(map[string]interface{}{
		"source_id": intProperty("媒体源 ID"), "file_id": stringProperty("文件 ID"), "tmdb_id": intProperty("TMDB ID"), "media_type": stringProperty("媒体类型"),
		"title": stringProperty("标题"), "year": intProperty("年份"), "season": intProperty("季"), "episode": intProperty("集"), "template": stringProperty("模板"),
	}, "source_id", "file_id"), readTool, func(_ context.Context, a map[string]json.RawMessage) (interface{}, error) {
		var req domain.RenamePreviewRequest
		if err := jsonArgs(a, &req); err != nil {
			return nil, err
		}
		return lift(rename.PreviewRename(&req))
	})
	tools.add("rename_presets_list", "列出更名预设", objectSchema(map[string]interface{}{"media_type": mediaTypeProperty()}), readTool,
		func(_ context.Context, a map[string]json.RawMessage) (interface{}, error) {
			var mediaType string
			if err := decodeArg(a, "media_type", &mediaType, false); err != nil {
				return nil, err
			}
			return lift(rename.GetPresets(mediaType))
		})
	tools.add("rename_preset_get", "获取指定更名预设", objectSchema(map[string]interface{}{"preset_id": presetID}, "preset_id"), readTool,
		withIntArg("preset_id", func(id int) (interface{}, error) { return lift(rename.GetPreset(id)) }))

	presetProperties := map[string]interface{}{
		"name": stringProperty("预设名称"), "media_type": mediaTypeProperty(),
		"template": stringProperty("Jinja 更名模板"), "enabled": boolProperty("是否启用", true),
	}
	tools.add("rename_preset_create", "创建更名预设并校验 Jinja 模板；必须显式 confirm=true",
		objectSchema(withConfirm(presetProperties), "name", "media_type", "template", "confirm"), writeTool,
		func(_ context.Context, a map[string]json.RawMessage) (interface{}, error) {
			return saveDecoded(a, 0, decodeRenamePreset, rename.CreatePreset)
		})
	tools.add("rename_preset_update", "更新更名预设并校验 Jinja 模板；必须显式 confirm=true",
		objectSchema(withConfirm(mergeProperties(map[string]interface{}{"preset_id": presetID}, presetProperties)), "preset_id", "name", "media_type", "template", "confirm"), idempotentWriteTool,
		withIntArgAndArgs("preset_id", func(id int, a map[string]json.RawMessage) (interface{}, error) {
			return saveDecoded(a, id, decodeRenamePreset, rename.UpdatePreset)
		}))
	tools.add("rename_preset_delete", "删除更名预设；必须显式 confirm=true", confirmedIDSchema("preset_id", presetID, "确认删除"), idempotentWriteTool,
		withIntArg("preset_id", func(id int) (interface{}, error) { return actionAck("preset_id", id, "deleted", rename.DeletePreset) }))
}

// withIntArgAndArgs 与 withIntArg 相同，但把完整参数继续交给处理函数（用于“按 ID 更新”）。
func withIntArgAndArgs(key string, handle func(int, map[string]json.RawMessage) (interface{}, error)) mcpHandler {
	return func(_ context.Context, args map[string]json.RawMessage) (interface{}, error) {
		id, err := requiredInt(args, key)
		if err != nil {
			return nil, err
		}
		return handle(id, args)
	}
}

// saveDecoded 统一“解码实体 → 保存 → 返回实体”的创建/更新流程。
func saveDecoded[T any](args map[string]json.RawMessage, id int, decode func(map[string]json.RawMessage, int) (*T, error), save func(*T) error) (interface{}, error) {
	entity, err := decode(args, id)
	if err != nil {
		return nil, err
	}
	if err := save(entity); err != nil {
		return nil, err
	}
	return entity, nil
}

func registerFilenameRecognitionTools(tools toolSet, tmdb *service.TmdbService) {
	if tmdb == nil {
		return
	}
	tools.add("filename_recognition_rules_get", "获取文件名识别规则", emptySchema, readTool, noArgs(func() (interface{}, error) {
		return tmdb.GetFilenameRecognitionRules(), nil
	}))
	tools.add("filename_recognition_rules_validate_samples", "使用当前规则校验文件名样例",
		objectSchema(map[string]interface{}{"samples": map[string]interface{}{"type": "array", "items": stringProperty("文件名")}}, "samples"), readTool,
		func(_ context.Context, a map[string]json.RawMessage) (interface{}, error) {
			var samples []string
			if err := decodeArg(a, "samples", &samples, true); err != nil {
				return nil, err
			}
			return lift(tmdb.ValidateFilenameRecognitionSamples(samples))
		})
	tools.add("filename_recognition_rules_save", "保存并立即启用文件名识别规则；必须显式 confirm=true",
		objectSchema(withConfirm(filenameRecognitionRulesProperties()), "rules", "confirm"), idempotentWriteTool,
		func(_ context.Context, a map[string]json.RawMessage) (interface{}, error) {
			var rules []service.FilenameRecognitionRule
			if err := decodeArg(a, "rules", &rules, true); err != nil {
				return nil, err
			}
			return lift(tmdb.SaveFilenameRecognitionRules(rules))
		})
	tools.add("filename_recognition_rules_reset", "恢复内置文件名识别规则；必须显式 confirm=true",
		objectSchema(map[string]interface{}{"confirm": boolProperty("确认重置", false)}, "confirm"), idempotentWriteTool,
		noArgs(func() (interface{}, error) { return lift(tmdb.ResetFilenameRecognitionRules()) }))
}

func filenameRecognitionRulesProperties() map[string]interface{} {
	rule := map[string]interface{}{
		"type": "object", "additionalProperties": false,
		"properties": map[string]interface{}{
			"id": stringProperty("规则 ID"), "name": stringProperty("规则名称"), "description": stringProperty("描述"), "pattern": stringProperty("Go 正则"),
			"media_type": mediaTypeProperty(), "default_season": intProperty("默认季"), "example": stringProperty("示例文件名"),
			"enabled": boolProperty("是否启用", true), "priority": intProperty("优先级"),
		},
	}
	return map[string]interface{}{"rules": map[string]interface{}{"type": "array", "items": rule}}
}

func registerMediaCategoryTools(tools toolSet, categories *service.MediaCategoryService) {
	if categories == nil {
		return
	}
	categoryID := intProperty("分类 ID")
	tools.add("media_categories_list", "列出媒体分类规则", emptySchema, readTool, noArgs(func() (interface{}, error) { return lift(categories.GetAll()) }))
	categoryProperties := map[string]interface{}{
		"name": stringProperty("分类名称"), "media_type": mediaTypeProperty(), "target_path": stringProperty("目标路径"),
		"match_rules": map[string]interface{}{"type": "object"}, "enabled": boolProperty("是否启用", true),
	}
	tools.add("media_category_create", "创建媒体分类规则；必须显式 confirm=true",
		objectSchema(withConfirm(categoryProperties), "name", "media_type", "target_path", "match_rules", "confirm"), writeTool,
		func(_ context.Context, a map[string]json.RawMessage) (interface{}, error) {
			return saveDecoded(a, 0, decodeMediaCategory, categories.Create)
		})
	tools.add("media_category_update", "更新媒体分类规则；必须显式 confirm=true",
		objectSchema(withConfirm(mergeProperties(map[string]interface{}{"category_id": categoryID}, categoryProperties)), "category_id", "name", "media_type", "target_path", "match_rules", "confirm"), idempotentWriteTool,
		withIntArgAndArgs("category_id", func(id int, a map[string]json.RawMessage) (interface{}, error) {
			return saveDecoded(a, id, decodeMediaCategory, categories.Update)
		}))
	tools.add("media_category_delete", "删除媒体分类规则；必须显式 confirm=true", confirmedIDSchema("category_id", categoryID, "确认删除"), idempotentWriteTool,
		withIntArg("category_id", func(id int) (interface{}, error) { return actionAck("category_id", id, "deleted", categories.Delete) }))
}

func registerRuleSettingsTools(tools toolSet, settings *service.SystemConfigService) {
	if settings == nil {
		return
	}
	for _, group := range []string{"organize", "scrape"} {
		group := group
		tools.add(group+"_rule_settings_get", "读取安全白名单内的"+group+"规则设置", emptySchema, readTool, noArgs(func() (interface{}, error) {
			return lift(settings.GetRuleSettings(group))
		}))
		tools.add(group+"_rule_settings_update", "更新安全白名单内的"+group+"规则设置；必须显式 confirm=true",
			objectSchema(map[string]interface{}{"settings": map[string]interface{}{"type": "object"}, "confirm": boolProperty("确认更新", false)}, "settings", "confirm"), idempotentWriteTool,
			func(_ context.Context, a map[string]json.RawMessage) (interface{}, error) {
				var values map[string]bool
				if err := decodeArg(a, "settings", &values, true); err != nil {
					return nil, err
				}
				return lift(settings.UpdateRuleSettings(group, values))
			})
	}
}

func registerOrganizeTools(tools toolSet, organize *service.OrganizeService) {
	if organize == nil {
		return
	}
	tools.add("organize_candidates", "列出可整理文件候选", objectSchema(map[string]interface{}{
		"source_id": intProperty("媒体源 ID"), "source_path": stringProperty("源路径"), "media_type": stringProperty("媒体类型"),
		"file_ids": map[string]interface{}{"type": "array", "items": map[string]string{"type": "string"}},
	}, "source_id"), readTool, func(_ context.Context, a map[string]json.RawMessage) (interface{}, error) {
		var sourceID int
		if err := decodeArg(a, "source_id", &sourceID, true); err != nil {
			return nil, err
		}
		var sourcePath, mediaType string
		var fileIDs []string
		optionalArg(a, "source_path", &sourcePath)
		optionalArg(a, "media_type", &mediaType)
		optionalArg(a, "file_ids", &fileIDs)
		return lift(organize.ListOrganizeCandidates(sourceID, sourcePath, mediaType, fileIDs))
	})
}

func registerStrmTools(tools toolSet, strm *service.StrmService) {
	if strm == nil {
		return
	}
	tools.add("strm_configs_list", "列出 STRM 配置（不返回凭据）", emptySchema, readTool, noArgs(func() (interface{}, error) {
		return lift(strm.GetAllConfig("id", "asc"))
	}))
	tools.add("strm_config_get", "获取 STRM 配置详情", objectSchema(map[string]interface{}{"config_id": intProperty("配置 ID")}, "config_id"), readTool,
		withIntArg("config_id", func(id int) (interface{}, error) { return lift(strm.GetConfigByID(id)) }))
}

func registerCloud115Tools(tools toolSet, cloud *service.Cloud115Service) {
	if cloud == nil {
		return
	}
	tools.add("cloud115_accounts_list", "列出 115 账号（凭据字段由领域模型脱敏）", emptySchema, readTool, noArgs(func() (interface{}, error) {
		accounts, err := cloud.GetAll("priority", "asc")
		if err != nil {
			return nil, err
		}
		return sanitizeCloud115Accounts(accounts), nil
	}))
	tools.add("cloud115_account_get", "获取 115 账号详情（不返回凭据）", objectSchema(map[string]interface{}{"account_id": intProperty("账号 ID")}, "account_id"), readTool,
		withIntArg("account_id", func(id int) (interface{}, error) {
			account, err := cloud.GetByID(id)
			if err != nil {
				return nil, err
			}
			return sanitizeCloud115Account(account), nil
		}))
}

func registerCronTools(tools toolSet, cron *service.CronService) {
	if cron == nil {
		return
	}
	tools.add("cron_tasks_list", "列出定时任务", emptySchema, readTool, noArgs(func() (interface{}, error) { return lift(cron.GetAll()) }))
	tools.add("cron_task_get", "获取定时任务详情", objectSchema(map[string]interface{}{"task_id": intProperty("定时任务 ID")}, "task_id"), readTool,
		withIntArg("task_id", func(id int) (interface{}, error) { return lift(cron.GetByID(id)) }))
}

func registerEmbyTools(tools toolSet, emby *service.EmbyService) {
	if emby == nil {
		return
	}
	tools.add("emby_status", "检查 Emby 连接状态", emptySchema, readTool, noArgs(func() (interface{}, error) {
		connected, info, err := emby.CheckConnection()
		return map[string]interface{}{"enabled": emby.IsEnabled(), "connected": connected, "system": info}, err
	}))
	tools.add("emby_libraries", "列出 Emby 媒体库", emptySchema, readTool, noArgs(func() (interface{}, error) { return lift(emby.ListLibraries()) }))
	tools.add("emby_refresh", "刷新 Emby 媒体库；必须显式 confirm=true", objectSchema(map[string]interface{}{
		"library_id": stringProperty("媒体库 ID，可为空表示全部"), "confirm": boolProperty("确认刷新", false),
	}, "confirm"), idempotentWriteTool, func(_ context.Context, a map[string]json.RawMessage) (interface{}, error) {
		var libraryID string
		optionalArg(a, "library_id", &libraryID)
		if libraryID != "" {
			return lift(emby.RefreshLibrary(libraryID))
		}
		return lift(emby.RefreshAll())
	})
}

// ---------- 分享记录 ----------

func registerShareRecordTools(tools toolSet, shares *service.ShareRecordService) {
	if shares == nil {
		return
	}
	registerShareIdentifyTools(tools, shares)
	registerShareRecordCRUDTools(tools, shares)
}

// shareIdentifyMode 以参数对象描述一次批量识别的筛选方式。
type shareIdentifyMode struct {
	retryFailed, pendingOnly, failedOnly bool
}

// 分享识别批量工具名称：share_records_identify_batch、share_records_retry_failed、
// share_records_identify_pending、share_records_process_all。
func registerShareIdentifyTools(tools toolSet, shares *service.ShareRecordService) {
	shareIDs := intArrayProperty("分享记录 ID；为空表示全部分享")
	startIdentify := func(name, description string, properties map[string]interface{}, mode shareIdentifyMode) {
		tools.add(name, description, objectSchema(properties, "confirm"), writeTool, startShareIdentifyHandler(shares, mode))
	}
	startIdentify("share_records_identify_batch", "批量触发选中或全部分享媒体识别；必须显式 confirm=true",
		map[string]interface{}{"media_ids": intArrayProperty("媒体 ID；为空表示全部媒体"), "share_ids": shareIDs, "confirm": boolProperty("确认启动识别任务", false)},
		shareIdentifyMode{})
	startIdentify("share_records_retry_failed", "批量重试失败的分享媒体识别；必须显式 confirm=true",
		map[string]interface{}{"share_ids": shareIDs, "confirm": boolProperty("确认启动重试任务", false)},
		shareIdentifyMode{retryFailed: true, failedOnly: true})
	startIdentify("share_records_identify_pending", "继续识别待处理的分享媒体；必须显式 confirm=true",
		map[string]interface{}{"share_ids": shareIDs, "confirm": boolProperty("确认启动任务", false)},
		shareIdentifyMode{pendingOnly: true})
	startIdentify("share_records_process_all", "一键处理全部分享媒体识别；必须显式 confirm=true",
		map[string]interface{}{"confirm": boolProperty("确认处理全部分享", false)},
		shareIdentifyMode{retryFailed: true})
}

func startShareIdentifyHandler(shares *service.ShareRecordService, mode shareIdentifyMode) mcpHandler {
	return func(ctx context.Context, a map[string]json.RawMessage) (interface{}, error) {
		var mediaIDs, shareIDs []int
		if err := decodeArg(a, "media_ids", &mediaIDs, false); err != nil {
			return nil, err
		}
		if err := decodeArg(a, "share_ids", &shareIDs, false); err != nil {
			return nil, err
		}
		if mode.pendingOnly && mode.failedOnly {
			return nil, fmt.Errorf("待识别与失败筛选不能同时启用")
		}
		taskID, err := shares.StartBatchIdentify(ctx, mediaIDs, mode.retryFailed, shareIDs, mode.pendingOnly, mode.failedOnly)
		if err != nil {
			return nil, err
		}
		return map[string]interface{}{
			"task_id": taskID, "selected_by_media_ids": len(mediaIDs) > 0, "selected_by_share_ids": len(shareIDs) > 0,
			"retry_failed": mode.retryFailed, "pending_only": mode.pendingOnly, "failed_only": mode.failedOnly,
		}, nil
	}
}

func registerShareRecordCRUDTools(tools toolSet, shares *service.ShareRecordService) {
	shareID := intProperty("分享记录 ID")
	listProperties := map[string]interface{}{
		"share_id": shareID, "keyword": stringProperty("按名称或链接搜索"), "status": stringProperty("媒体状态过滤"),
		"page": intProperty("页码，默认 1"), "page_size": intProperty("页大小，默认 20"),
	}
	tools.add("share_records_list", "列出分享记录（不返回密码）", objectSchema(listProperties), readTool,
		func(ctx context.Context, a map[string]json.RawMessage) (interface{}, error) {
			query, err := decodeShareRecordQuery(a)
			if err != nil {
				return nil, err
			}
			page, err := shares.List(ctx, query)
			return sanitizeShareRecordPage(page), err
		})
	tools.add("share_record_get", "获取分享记录详情（不返回密码）", objectSchema(listProperties, "share_id"), readTool,
		func(ctx context.Context, a map[string]json.RawMessage) (interface{}, error) {
			id, err := requiredInt(a, "share_id")
			if err != nil {
				return nil, err
			}
			return getShareRecord(ctx, shares, id)
		})

	editableProperties := map[string]interface{}{
		"name": stringProperty("分享名称"), "url": stringProperty("115 分享链接"), "password": stringProperty("访问密码"),
		"note": stringProperty("备注"), "media_type": stringProperty("媒体类型：auto、movie 或 tv"),
	}
	tools.add("share_record_create", "创建分享记录；必须显式 confirm=true", objectSchema(withConfirm(editableProperties), "url", "confirm"), writeTool,
		func(ctx context.Context, a map[string]json.RawMessage) (interface{}, error) {
			var record domain.ShareRecord
			if err := jsonArgs(a, &record); err != nil {
				return nil, err
			}
			if err := shares.Create(ctx, &record); err != nil {
				return nil, err
			}
			return sanitizeShareRecord(record), nil
		})
	updateProperties := mergeProperties(map[string]interface{}{"share_id": shareID, "version": intProperty("版本号")}, editableProperties)
	tools.add("share_record_update", "更新分享记录；必须显式 confirm=true",
		objectSchema(withConfirm(updateProperties), "share_id", "name", "url", "media_type", "version", "confirm"), writeTool,
		func(ctx context.Context, a map[string]json.RawMessage) (interface{}, error) {
			var record domain.ShareRecord
			if err := jsonArgs(a, &record); err != nil {
				return nil, err
			}
			if err := decodeArg(a, "share_id", &record.ID, true); err != nil {
				return nil, err
			}
			if err := shares.Update(ctx, &record); err != nil {
				return nil, err
			}
			return sanitizeShareRecord(record), nil
		})
	tools.add("share_record_delete", "提交分享删除任务，完成结果通过task_id查询；必须显式 confirm=true",
		objectSchema(withConfirm(map[string]interface{}{"share_id": shareID}), "share_id", "confirm"), idempotentWriteTool,
		func(ctx context.Context, a map[string]json.RawMessage) (interface{}, error) {
			id, err := requiredInt(a, "share_id")
			if err != nil {
				return nil, err
			}
			taskID, err := shares.StartDelete(ctx, id)
			if err != nil {
				return nil, err
			}
			return map[string]interface{}{"share_id": id, "task_id": taskID}, nil
		})
}

func decodeShareRecordQuery(args map[string]json.RawMessage) (domain.ShareRecordQuery, error) {
	query := domain.ShareRecordQuery{Summary: true}
	err := firstError(
		decodeArg(args, "share_id", &query.ShareID, false),
		decodeArg(args, "keyword", &query.Keyword, false),
		decodeArg(args, "status", &query.Status, false),
		decodeArg(args, "page", &query.Page, false),
		decodeArg(args, "page_size", &query.PageSize, false),
	)
	return query, err
}

func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func getShareRecord(ctx context.Context, shares *service.ShareRecordService, id int) (interface{}, error) {
	page, err := shares.List(ctx, domain.ShareRecordQuery{ShareID: id, Summary: false, Page: 1, PageSize: 1})
	if err != nil {
		return nil, err
	}
	if len(page.Data) == 0 {
		return nil, fmt.Errorf("分享记录不存在: %d", id)
	}
	return sanitizeShareRecord(page.Data[0]), nil
}
