package cloud115

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"easy-strm/internal/domain"
)

func TestDirectLinkSHA1GetFileByID(t *testing.T) {
	const cookie = "UID=1;CID=2;SEID=3;KID=4"
	calls := 0
	body := `{"state":true,"data":[{"fid":"123","cid":"0","n":"movie.mkv","s":"42","sha":"abcd","pc":"real-pick"}]}`
	client := &Client{httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		calls++
		if request.URL.Query().Get("file_id") != "123" || request.URL.Query().Has("pick_code") {
			t.Fatal("须按文件 ID 查询")
		}
		if _, ok := request.Context().Deadline(); !ok {
			t.Fatal("查询缺少超时")
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
	})}}
	file, err := client.GetFileByID(t.Context(), "123", 7, cookie)
	if err != nil || file == nil || file.FileID != "123" || file.PickCode != "real-pick" || file.Sha1 != "abcd" {
		t.Fatalf("元数据=%+v 错误=%v", file, err)
	}
	body = `{"state":false,"errno":911,"error":"private-body"}`
	_, err = client.GetFileByID(t.Context(), "123", 7, cookie)
	var upstream *domain.DirectLinkError
	if !errors.As(err, &upstream) || strings.Contains(err.Error(), "private") {
		t.Fatalf("未安全返回上游错误: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := client.GetFileByID(ctx, "123", 7, cookie); !errors.Is(err, context.Canceled) || calls != 2 {
		t.Fatalf("取消后仍发出请求: %v 次数=%d", err, calls)
	}
}
