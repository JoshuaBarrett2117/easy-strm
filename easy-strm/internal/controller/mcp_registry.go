package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
	"easy-strm/internal/service"
)

// MCPTool 是一个带有显式 JSON Schema 和副作用标注的 MCP 工具。
type MCPTool struct {
	Name            string
	Description     string
	InputSchema     map[string]interface{}
	ReadOnlyHint    bool
	DestructiveHint bool
	IdempotentHint  bool
	Handler         func(context.Context, map[string]json.RawMessage) (interface{}, error)
}

// MCPRegistry 管理 MCP 工具的注册、发现和分发。
type MCPRegistry struct {
	tools map[string]MCPTool
	order []string
}

// NewMCPRegistry 创建 MCP 工具注册表。
func NewMCPRegistry(tools ...MCPTool) *MCPRegistry {
	r := &MCPRegistry{tools: make(map[string]MCPTool, len(tools))}
	for _, tool := range tools {
		if tool.Name != "" && tool.Handler != nil {
			r.Register(tool)
		}
	}
	return r
}

// Register 注册一个名称唯一的工具。
func (r *MCPRegistry) Register(tool MCPTool) {
	if _, exists := r.tools[tool.Name]; !exists {
		r.order = append(r.order, tool.Name)
	}
	r.tools[tool.Name] = tool
}

// Tools 返回稳定顺序的 MCP 工具描述。
func (r *MCPRegistry) Tools() []map[string]interface{} {
	names := append([]string(nil), r.order...)
	sort.Strings(names)
	result := make([]map[string]interface{}, 0, len(names))
	for _, name := range names {
		tool := r.tools[name]
		result = append(result, map[string]interface{}{
			"name": tool.Name, "description": tool.Description, "inputSchema": tool.InputSchema,
			"annotations": map[string]bool{"readOnlyHint": tool.ReadOnlyHint, "destructiveHint": tool.DestructiveHint, "idempotentHint": tool.IdempotentHint},
		})
	}
	return result
}

// Call 校验工具存在性、参数 JSON 和 destructive 操作确认，然后执行工具。
func (r *MCPRegistry) Call(ctx context.Context, name string, raw json.RawMessage) (interface{}, error) {
	tool, ok := r.tools[name]
	if !ok {
		return nil, fmt.Errorf("tool not found: %s", name)
	}
	args := map[string]json.RawMessage{}
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &args); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
	}
	if err := validateMCPArgumentKeys(tool.InputSchema, args); err != nil {
		return nil, err
	}
	if tool.DestructiveHint && !confirmationValue(args) {
		return map[string]interface{}{"confirmation_required": true, "tool": name, "message": "该工具会修改或删除数据，请传入 confirm=true 后重试"}, nil
	}
	return tool.Handler(ctx, args)
}

func validateMCPArgumentKeys(schema map[string]interface{}, args map[string]json.RawMessage) error {
	properties, _ := schema["properties"].(map[string]interface{})
	if len(properties) == 0 {
		if len(args) > 0 {
			return fmt.Errorf("unknown argument: %s", firstUnknownArgument(args))
		}
		return nil
	}
	for key := range args {
		if _, ok := properties[key]; !ok {
			return fmt.Errorf("unknown argument: %s", key)
		}
	}
	return nil
}

func firstUnknownArgument(args map[string]json.RawMessage) string {
	for key := range args {
		return key
	}
	return ""
}

func confirmationValue(args map[string]json.RawMessage) bool {
	var value bool
	_ = json.Unmarshal(args["confirm"], &value)
	return value
}

func decodeArg[T any](args map[string]json.RawMessage, key string, target *T, required bool) error {
	raw, ok := args[key]
	if !ok || len(raw) == 0 {
		if required {
			return fmt.Errorf("missing required argument: %s", key)
		}
		return nil
	}
	if err := json.Unmarshal(raw, target); err != nil {
		return fmt.Errorf("invalid argument %s: %w", key, err)
	}
	return nil
}
func requiredString(args map[string]json.RawMessage, key string) (string, error) {
	var value string
	if err := decodeArg(args, key, &value, true); err != nil {
		return "", err
	}
	if strings.TrimSpace(value) == "" {
		return "", fmt.Errorf("argument %s must not be empty", key)
	}
	return value, nil
}
func requiredInt(args map[string]json.RawMessage, key string) (int, error) {
	var v int
	return v, decodeArg(args, key, &v, true)
}
func objectSchema(properties map[string]interface{}, required ...string) map[string]interface{} {
	schema := map[string]interface{}{"type": "object", "properties": properties, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}
func stringProperty(description string) map[string]interface{} {
	return map[string]interface{}{"type": "string", "description": description}
}
func intProperty(description string) map[string]interface{} {
	return map[string]interface{}{"type": "integer", "description": description}
}
func boolProperty(description string, defaultValue bool) map[string]interface{} {
	return map[string]interface{}{"type": "boolean", "description": description, "default": defaultValue}
}

func withConfirm(properties map[string]interface{}) map[string]interface{} {
	return mergeProperties(properties, map[string]interface{}{"confirm": boolProperty("确认执行写操作", false)})
}

func mergeProperties(groups ...map[string]interface{}) map[string]interface{} {
	result := make(map[string]interface{})
	for _, group := range groups {
		for key, value := range group {
			result[key] = value
		}
	}
	return result
}

func decodeRenamePreset(args map[string]json.RawMessage, id int) (*dao.RenamePreset, error) {
	preset := &dao.RenamePreset{ID: id, Enabled: true}
	if err := decodeArg(args, "name", &preset.Name, true); err != nil {
		return nil, err
	}
	if err := decodeArg(args, "media_type", &preset.MediaType, true); err != nil {
		return nil, err
	}
	if err := decodeArg(args, "template", &preset.Template, true); err != nil {
		return nil, err
	}
	if err := decodeArg(args, "enabled", &preset.Enabled, false); err != nil {
		return nil, err
	}
	return preset, nil
}

func decodeMediaCategory(args map[string]json.RawMessage, id int) (*domain.MediaCategory, error) {
	category := &domain.MediaCategory{ID: id, Enabled: true}
	if err := decodeArg(args, "name", &category.Name, true); err != nil {
		return nil, err
	}
	if err := decodeArg(args, "media_type", &category.MediaType, true); err != nil {
		return nil, err
	}
	if err := decodeArg(args, "target_path", &category.TargetPath, true); err != nil {
		return nil, err
	}
	if err := decodeArg(args, "match_rules", &category.MatchRules, true); err != nil {
		return nil, err
	}
	if err := decodeArg(args, "enabled", &category.Enabled, false); err != nil {
		return nil, err
	}
	return category, nil
}

// MCPDependencies 是 MCP 暴露的最小业务依赖集合。
type MCPAuthenticator interface{ ValidateAPIKey(string) (bool, error) }

type MCPDependencies struct {
	API                MCPAuthenticator
	Tasks              *service.TaskService
	Dashboard          *service.DashboardService
	MediaSources       *service.MediaSourceService
	FileManager        *service.FileManagerService
	TMDB               *service.TmdbService
	Rename             *service.RenameService
	Organize           *service.OrganizeService
	STRM               *service.StrmService
	Cloud115           *service.Cloud115Service
	Cron               *service.CronService
	Emby               *service.EmbyService
	Categories         *service.MediaCategoryService
	Settings           *service.SystemConfigService
	ShareRecordService *service.ShareRecordService
}

func sanitizeCloud115Accounts(accounts []*domain.Cloud115) []map[string]interface{} {
	result := make([]map[string]interface{}, 0, len(accounts))
	for _, account := range accounts {
		result = append(result, sanitizeCloud115Account(account))
	}
	return result
}

func sanitizeCloud115Account(account *domain.Cloud115) map[string]interface{} {
	if account == nil {
		return nil
	}
	return map[string]interface{}{"id": account.ID, "name": account.Name, "cookie_source": account.CookieSource, "expires_in": account.ExpiresIn, "transfer_account_id": account.TransferAccountID, "transfer_directory": account.TransferDirectory, "account_type": account.AccountType, "quota_used": account.QuotaUsed, "priority": account.Priority, "status": account.Status, "cooling_start_time": account.CoolingStartTime, "transfer_method": account.TransferMethod, "alist_configured": account.AlistUrl != ""}
}

func sanitizeShareRecordPage(page domain.ShareRecordPage) map[string]interface{} {
	data := make([]domain.ShareRecord, len(page.Data))
	for i := range page.Data {
		data[i] = sanitizeShareRecord(page.Data[i])
	}
	return map[string]interface{}{"data": data, "total": page.Total}
}

func sanitizeShareRecord(record domain.ShareRecord) domain.ShareRecord {
	record.Password = ""
	return record
}

func jsonArgs[T any](args map[string]json.RawMessage, target *T) error {
	b, e := json.Marshal(args)
	if e != nil {
		return e
	}
	return json.Unmarshal(b, target)
}
