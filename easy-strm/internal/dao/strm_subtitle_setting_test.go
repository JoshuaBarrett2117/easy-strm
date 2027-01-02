package dao

import (
	"context"
	"testing"

	"easy-strm/internal/pkg/pgtest"
)

func TestStrmSubtitleSyncSetting(t *testing.T) {
	database := pgtest.Start(t)
	previous := DB
	DB = database
	defer func() { DB = previous }()
	ctx := context.Background()
	disabled, err := StrmSubtitleSyncDisabled(ctx)
	if err != nil || len(disabled) != 0 {
		t.Fatalf("默认全部开启: %v %v", disabled, err)
	}
	if err = SetStrmSubtitleSync(3, false); err != nil {
		t.Fatal(err)
	}
	if err = SetStrmSubtitleSync(4, true); err != nil {
		t.Fatal(err)
	}
	// 形似前缀但不是本功能的键不应被读取。
	if _, err = database.Exec(`INSERT INTO t_system_config(config_key,config_val) VALUES('strmXsubtitleXsync:9','false')`); err != nil {
		t.Fatal(err)
	}
	disabled, err = StrmSubtitleSyncDisabled(ctx)
	if err != nil || len(disabled) != 1 || !disabled[3] {
		t.Fatalf("关闭的输出: %v %v", disabled, err)
	}
	if err = SetStrmSubtitleSync(3, true); err != nil {
		t.Fatal(err)
	}
	if disabled, _ = StrmSubtitleSyncDisabled(ctx); len(disabled) != 0 {
		t.Fatalf("重新开启后: %v", disabled)
	}
	if SetStrmSubtitleSync(0, true) == nil {
		t.Fatal("无效 ID 应报错")
	}
}
