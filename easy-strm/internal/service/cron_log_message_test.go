package service

import (
	"strings"
	"testing"
)

func TestTruncateCronLogMessage(t *testing.T) {
	if got := truncateCronLogMessage("115请求失败 (/user/behavior/detail)", 500); got != "115请求失败 (/user/behavior/detail)" {
		t.Fatalf("短消息不应截断: %q", got)
	}
	long := strings.Repeat("错", 600)
	got := truncateCronLogMessage(long, 500)
	if r := []rune(got); len(r) != 501 || !strings.HasSuffix(got, "…") {
		t.Fatalf("长消息应按 rune 截断到 500 + 省略号，实际 %d", len(r))
	}
}
