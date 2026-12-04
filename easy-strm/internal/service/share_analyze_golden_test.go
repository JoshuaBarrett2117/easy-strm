package service

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 表征测试：锁定 AnalyzeShareFilename 对典型目录结构的完整解析结果（含未导出字段），
// 保证结构重构不改变识别输入。有意变更规则时以 UPDATE_GOLDEN=1 重新生成。
var shareAnalyzeCorpus = []string{
	"Apollo-13.mkv",
	"盗梦空间.Inception.2010.1080p.BluRay.mkv",
	"Inception (2010)/Inception.2010.mkv",
	"[电影合集]/星际穿越 Interstellar 2014.mkv",
	"整理好的圆盘 2.24PB",
	"电视剧/权力的游戏 Game of Thrones (2011)/Season 1/Game.of.Thrones.S01E01.mkv",
	"电视剧/权力的游戏 (2011)/S03 (2013)/Game.of.Thrones.S03E02.2013.mkv",
	"Breaking Bad (2008)/Season 5 (2012)/Breaking.Bad.S05E01.mkv",
	"Friends/Disc 1/VIDEO_TS.iso",
	"老友记 Friends (1994)/老友记 第一季/Disc2.iso",
	"Show/Season 2/Show.S02E03.2019.mp4",
	"漫长的季节 (2023)/漫长的季节.EP01.2023.mp4",
	"Sherlock.Series.1.Episode.II.mkv",
	"The.Office.US.S01E01.720p.mkv",
	"[tmdbid=1396] Breaking Bad/S01E01.mkv",
	"综艺/奔跑吧 2024/第01期.mp4",
	"纪录片/地球脉动 Planet Earth II (2016)/Planet.Earth.II.S01E01.2016.mkv",
	"movies/Avatar.2009.Extended.Cut.2160p.UHD.BluRay.x265.mkv",
	"一部名字非常非常非常非常非常非常非常非常非常非常非常非常非常非常非常非常非常非常非常非常非常非常非常长的电影 (2020).mkv",
	"Season 1/E01.mkv",
	"Doctor.Who.2005/Season 01 (2005)/Doctor.Who.2005.S01E01.mkv",
	"影视\\Windows 路径\\Movie.2001.mkv",
	"三体 (2023)/Season 1/三体.S01E05.2023.2160p.WEB-DL.mp4",
	"电影/[周星驰] 功夫 Kung Fu Hustle (2004)/BDMV.m2ts",
	"",
}

func TestAnalyzeShareFilenameGolden(t *testing.T) {
	var builder strings.Builder
	for _, name := range shareAnalyzeCorpus {
		fmt.Fprintf(&builder, "%q\n%+v\n\n", name, AnalyzeShareFilename(name))
	}
	got := builder.String()
	golden := filepath.Join("testdata", "share_analyze.golden.txt")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatal("AnalyzeShareFilename 输出发生变化，请确认是否为预期变更")
	}
}
