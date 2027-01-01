package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"easy-strm/internal/domain"

	driver "github.com/SheltonZhu/115driver/pkg/driver"
)

const directLinkTestDigest = "AbCdEf0123456789abcdEf0123456789abcdef01"

func TestDirectLinkSHA1Lookup(t *testing.T) {
	source := domain.DirectLinkSHA1Source{Cloud115ID: 7, FileID: "123"}
	other := domain.DirectLinkSHA1Source{Cloud115ID: 8, PickCode: "pick"}
	legacy := domain.DirectLinkSHA1Source{Cloud115ID: 7, PickCode: "legacy"}
	dbErr := errors.New("database unavailable")
	for _, tc := range []struct {
		name        string
		account     int
		rows        []domain.DirectLinkSHA1Source
		dbErr, want error
	}{
		{"全局唯一", 0, []domain.DirectLinkSHA1Source{source}, nil, nil},
		{"限定账号", 8, []domain.DirectLinkSHA1Source{other}, nil, nil},
		{"跨账号重复", 0, []domain.DirectLinkSHA1Source{source, other}, nil, domain.ErrDirectLinkSHA1Ambiguous},
		{"同账号冲突", 7, []domain.DirectLinkSHA1Source{source, legacy}, nil, domain.ErrDirectLinkSHA1Ambiguous},
		{"越权", 7, []domain.DirectLinkSHA1Source{other}, nil, domain.ErrDirectLinkSHA1NotFound},
		{"空账号", 0, []domain.DirectLinkSHA1Source{{PickCode: "pick"}}, nil, domain.ErrDirectLinkSHA1NotFound},
		{"空白提取码", 7, []domain.DirectLinkSHA1Source{{Cloud115ID: 7, PickCode: " "}}, nil, domain.ErrDirectLinkSHA1NotFound},
		{"根目录 ID", 7, []domain.DirectLinkSHA1Source{{Cloud115ID: 7, FileID: "0"}}, nil, domain.ErrDirectLinkSHA1NotFound},
		{"摘要冒充根文件", 7, []domain.DirectLinkSHA1Source{{Cloud115ID: 7, FilePath: directLinkTestDigest, NetDiskPath: "/"}}, nil, domain.ErrDirectLinkSHA1NotFound},
		{"未命中", 0, nil, nil, domain.ErrDirectLinkSHA1NotFound},
		{"查询失败", 0, nil, dbErr, dbErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewDirectLinkSHA1Service(func(ctx context.Context, sha1 string, id int) ([]domain.DirectLinkSHA1Source, error) {
				if ctx != t.Context() || sha1 != strings.ToLower(directLinkTestDigest) || id != tc.account {
					t.Fatal("查询未正确传递上下文、摘要或账号")
				}
				return tc.rows, tc.dbErr
			}, nil)
			got, err := s.Lookup(t.Context(), directLinkTestDigest, tc.account)
			if !errors.Is(err, tc.want) || err == nil && got != tc.rows[0] {
				t.Fatalf("结果=%+v 错误=%v", got, err)
			}
		})
	}
}

func TestDirectLinkSHA1LegacyPaths(t *testing.T) {
	for _, tc := range []struct {
		base, file, want string
	}{
		{"/影视/", "剧集/a.mkv", "/影视/剧集/a.mkv"},
		{"/", "a.mkv", "/a.mkv"},
		{`\影视`, `剧集\a.mkv`, "/影视/剧集/a.mkv"},
		{"", "/电影/a.mkv", "/电影/a.mkv"},
		{"/影视", "/影视/a.mkv", "/影视/a.mkv"},
		{"/影视", "/影视2/a.mkv", ""},
		{"", "a.mkv", ""},
		{"/影视", "../a.mkv", ""},
		{"/影视", `a\..\evil.mkv`, ""},
		{"/影视", "/影视/../a.mkv", ""},
		{"/影视", "https://example.test/a", ""},
		{"/影视", "C:/evil.mkv", ""},
		{"/影视", "//server/a", ""},
		{"/影视", "a/./b", ""},
		{"/影视", "a\n.mkv", ""},
		{"/影视", "a/", ""},
		{"/影视", " ", ""},
		{"/a/../b", "a.mkv", ""},
		{"/影视", "", ""},
	} {
		s := NewDirectLinkSHA1Service(func(context.Context, string, int) ([]domain.DirectLinkSHA1Source, error) {
			return []domain.DirectLinkSHA1Source{{Cloud115ID: 7, NetDiskPath: tc.base, FilePath: tc.file}}, nil
		}, nil)
		got, err := s.Lookup(t.Context(), directLinkTestDigest, 7)
		if tc.want == "" && !errors.Is(err, domain.ErrDirectLinkSHA1NotFound) || tc.want != "" && (err != nil || got.FilePath != tc.want) {
			t.Errorf("根=%q 文件=%q 得到=%q 错误=%v", tc.base, tc.file, got.FilePath, err)
		}
	}
}

func TestDirectLinkSHA1VerifyFile(t *testing.T) {
	source := domain.DirectLinkSHA1Source{Cloud115ID: 7, FileID: "123", PickCode: "actual", FilePath: "/电影/a.mkv"}
	valid := driver.File{FileID: "123", Sha1: strings.ToLower(directLinkTestDigest), PickCode: "actual"}
	for _, tc := range []struct {
		name           string
		file           *driver.File
		upstream, want error
	}{
		{"命中", &valid, nil, nil},
		{"缺失", nil, nil, domain.ErrDirectLinkSHA1NotFound},
		{"已删除", nil, driver.ErrNotExist, domain.ErrDirectLinkSHA1NotFound},
		{"接口故障", nil, errors.New("private"), domain.ErrDirectLinkSHA1Upstream},
		{"目录", &driver.File{FileID: "123", Sha1: valid.Sha1, PickCode: "actual", IsDirectory: true}, nil, domain.ErrDirectLinkSHA1NotFound},
		{"ID错误", &driver.File{FileID: "456", Sha1: valid.Sha1, PickCode: "actual"}, nil, domain.ErrDirectLinkSHA1NotFound},
		{"摘要错误", &driver.File{FileID: "123", Sha1: strings.Repeat("0", 40), PickCode: "actual"}, nil, domain.ErrDirectLinkSHA1NotFound},
		{"缺少提取码", &driver.File{FileID: "123", Sha1: valid.Sha1}, nil, domain.ErrDirectLinkSHA1NotFound},
		{"双表定位冲突", &driver.File{FileID: "123", Sha1: valid.Sha1, PickCode: "other"}, nil, domain.ErrDirectLinkSHA1Ambiguous},
		{"双表文件名冲突", &driver.File{FileID: "123", Sha1: valid.Sha1, PickCode: "actual", Name: "b.mkv"}, nil, domain.ErrDirectLinkSHA1Ambiguous},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewDirectLinkSHA1Service(nil, func(ctx context.Context, fid string, id int, cookie string) (*driver.File, error) {
				if ctx != t.Context() || fid != "123" || id != 7 || cookie != "fixture" {
					t.Fatal("按 ID 查询参数错误")
				}
				return tc.file, tc.upstream
			})
			file, err := s.VerifyFile(t.Context(), source, directLinkTestDigest, "fixture")
			if !errors.Is(err, tc.want) || err == nil && file.PickCode != "actual" || err != nil && file != nil {
				t.Fatalf("文件=%+v 错误=%v", file, err)
			}
		})
	}
}
