package service

import (
	"reflect"
	"testing"
)

func TestNormalizeShareTreePath(t *testing.T) {
	cases := map[string]string{
		"":                "",
		"/":               "",
		" 剧集/绝命毒师/ ":      "剧集/绝命毒师",
		"//剧集//Season 1/": "剧集/Season 1",
		`剧集\Season 1`:     "剧集/Season 1",
	}
	for input, want := range cases {
		got, err := normalizeShareTreePath(input)
		if err != nil || got != want {
			t.Fatalf("%q -> %q (%v), want %q", input, got, err, want)
		}
	}
	for _, bad := range []string{"../etc", "a/./b", "a/.."} {
		if _, err := normalizeShareTreePath(bad); err != ErrShareTreeInvalid {
			t.Fatalf("%q 应无效: %v", bad, err)
		}
	}
}

func TestBuildShareTreeAncestorsAndSplit(t *testing.T) {
	if got := buildShareTreeAncestors(""); len(got) != 0 {
		t.Fatalf("root: %v", got)
	}
	if got := buildShareTreeAncestors("a/b/c"); !reflect.DeepEqual(got, []string{"a", "a/b", "a/b/c"}) {
		t.Fatalf("ancestors: %v", got)
	}
	if dir, name := splitShareFilePath("a/b/c.mkv"); dir != "a/b" || name != "c.mkv" {
		t.Fatalf("split: %q %q", dir, name)
	}
	if dir, name := splitShareFilePath("c.mkv"); dir != "" || name != "c.mkv" {
		t.Fatalf("split root: %q %q", dir, name)
	}
	if shareTreePrefix("") != "" || shareTreePrefix("a/b") != "a/b/" {
		t.Fatal("prefix")
	}
}
