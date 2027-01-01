package service

import (
	"testing"

	"easy-strm/internal/domain"
)

func TestShareNextCandidateSameDirVideoOnly(t *testing.T) {
	dir := "剧/Season 1/"
	entries := []domain.ShareStrmEntry{
		{ID: "sub", FilePath: dir + "E01.chs.srt"},
		{ID: "deeper", FilePath: dir + "extras/E01b.mkv"},
		{ID: "next", FilePath: dir + "E02.MKV"},
		{ID: "later", FilePath: dir + "E03.mkv"},
	}
	if got := shareNextCandidate(entries, dir); got == nil || got.ID != "next" {
		t.Fatalf("got %+v", got)
	}
	if got := shareNextCandidate(entries[:2], dir); got != nil {
		t.Fatalf("expected none, got %+v", got)
	}
}

func TestSharePrewarmNextDisabledWithoutFinder(t *testing.T) {
	(&ShareStrmService{}).PrewarmNext("id", "ua")
}
