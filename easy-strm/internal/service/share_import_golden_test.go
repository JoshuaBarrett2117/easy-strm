package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 表征测试：锁定 ParseImport 对各类混排文案的完整输出（记录、名称候选、访问码、告警、忽略行），
// 保证结构重构不改变解析结果。有意变更解析规则时以 UPDATE_GOLDEN=1 重新生成。
var shareImportCorpus = []string{
	"🔗 【115】大包：动漫 394部 14T\r\n[https://115cdn.com/s/test1?password=0000#](https://115cdn.com/s/test1?password=0000#)",
	"整理好的圆盘 2.24PB：[https://115.com/s/test2?password=abcd#](https://115.com/s/test2?password=abcd#)",
	"https://115.com/s/test3\n演唱会原盘 820T 永久有效\n访问码：5089\n复制这段内容，可在115App中直接打开！",
	"/share.115.com/test4\n纪录片 21T\n访问码：n9f5",
	"经典台剧 [https://115.com/s/test5#](https://115.com/s/test5#) faf5 4T 有效",
	"https://115cdn.com/s/test6?password=9527#\n2025年电影更新至9月 6.6T\nhttps://115.com/u/promo",
	"音乐 [https://115.com/s/test7?password=8888&#](https://115.com/s/test7?password=8888\\&#)\\",
	"[周星驰] [原盘电影集 国粤语] https://share.115.com/test8?password=gd41#",
	"[电影合集](https://115.com/s/test9) 密码：1111",
	strings.Join([]string{
		"宣传，全球顶级封装", "列表：", "电影一", "https://115.com/s/one?password=1111",
		"电影二", "https://115cdn.com/s/two?password=2222", "",
		"https://115.com/s/three", "电影三", "访问码：3333", "复制这段内容，可直接打开！",
		"https://115.com/s/four", "电影四", "访问码：4444", "复制这段内容，可直接打开！", "",
		"不同名称 https://share.115.com/one?password=9999",
		"电影二 https://115.com/s/two?password=2222#",
		"https://115.com/u/promotional", "https://115.com/s/unknown",
	}, "\n"),
	"https://115.com/s/a https://115.com/s/b",
	"电影 https://115.com/s/a?password=1111 密码：2222",
	"电影一 https://115.com/s/first 密码：1111\n电影二\nhttps://115.com/s/second\n电影三\n访问码：3333\n复制这段内容，可直接打开！\n电影四\nhttps://115.com/s/fourth",
	"电影一 https://115.com/s/first 密码：1111\n电影二\nhttps://115.com/s/second",
	"https://115.com/s/x1\n夹在中间的标题\nhttps://115.com/s/x2",
	"前置标题\nhttps://115.com/s/y1\n后置标题",
	"同行名称 https://115.com/s/z1\n前面一行\n",
	"标题A\n同行B https://115.com/s/w1",
	"https://115.com/s/v1，。；\n有效\n永久有效",
	"",
	"普通文案",
	"https://evil115.com/s/abc",
	"https://example.com/115.com/s/abc",
}

type shareImportGoldenCase struct {
	Input   string      `json:"input"`
	Preview interface{} `json:"preview"`
	Error   string      `json:"error,omitempty"`
}

func TestShareImportGolden(t *testing.T) {
	s := &ShareRecordService{}
	cases := make([]shareImportGoldenCase, 0, len(shareImportCorpus))
	for _, text := range shareImportCorpus {
		preview, err := s.ParseImport(text)
		item := shareImportGoldenCase{Input: text, Preview: preview}
		if err != nil {
			item.Error = err.Error()
		}
		cases = append(cases, item)
	}
	got, err := json.MarshalIndent(cases, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	golden := filepath.Join("testdata", "share_import.golden.json")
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
		t.Fatal("ParseImport 输出发生变化，请确认是否为预期变更")
	}
}
