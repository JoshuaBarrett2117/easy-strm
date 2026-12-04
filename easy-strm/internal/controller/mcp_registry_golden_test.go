package controller

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"easy-strm/internal/service"
)

// 表征测试：锁定核心 MCP 工具集合的名称、描述、JSON Schema 与副作用标注，
// 保证对 NewCoreMCPRegistry 的结构重构不改变任何对外契约。
// 有意变更工具定义时，以 UPDATE_GOLDEN=1 重新生成快照。
func TestCoreMCPRegistryContractGolden(t *testing.T) {
	registry := NewCoreMCPRegistry(MCPDependencies{
		Tasks: &service.TaskService{}, Dashboard: &service.DashboardService{}, MediaSources: &service.MediaSourceService{},
		FileManager: &service.FileManagerService{}, TMDB: &service.TmdbService{}, Rename: &service.RenameService{},
		Organize: &service.OrganizeService{}, STRM: &service.StrmService{}, Cloud115: &service.Cloud115Service{},
		Cron: &service.CronService{}, Emby: &service.EmbyService{}, Categories: &service.MediaCategoryService{},
		Settings: &service.SystemConfigService{}, ShareRecordService: &service.ShareRecordService{},
	})
	got, err := json.MarshalIndent(registry.Tools(), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	golden := filepath.Join("testdata", "mcp_core_tools.golden.json")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("MCP 工具契约发生变化，请确认是否为预期变更")
	}
}
