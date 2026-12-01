package cloud115

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	pkglogger "easy-strm/internal/pkg/logger"
)

type logPrivacyRoundTripFunc func(*http.Request) (*http.Response, error)

func (f logPrivacyRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDirectoryTreeResponsesNeverReachLogs(t *testing.T) {
	var output bytes.Buffer
	pkglogger.SetOutputs(&output, &output, &output, &output)
	pkglogger.SetLevel(pkglogger.DEBUG)
	pkglogger.SetFormat("json")
	t.Cleanup(func() {
		pkglogger.SetOutputs(os.Stdout, os.Stdout, os.Stderr, os.Stderr)
		pkglogger.SetLevel(pkglogger.INFO)
		pkglogger.SetFormat("")
	})
	client := &Client{httpClient: &http.Client{Transport: logPrivacyRoundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("synthetic-private-response-body"))}, nil
	})}}
	if _, err := client.ExportDirectoryTree115("123", "456", "synthetic-private-cookie"); err == nil || strings.Contains(err.Error(), "synthetic-private") {
		t.Fatal("目录树解析失败不得向上返回原始响应体")
	}
	if _, err := client.GetExportDirectoryTreeStatus("123", "synthetic-private-cookie"); err == nil || strings.Contains(err.Error(), "synthetic-private") {
		t.Fatal("目录树状态解析失败不得向上返回原始响应体")
	}
	if strings.Contains(output.String(), "synthetic-private") {
		t.Fatal("目录树日志不得输出 Cookie 或响应体")
	}
}
