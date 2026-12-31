package cloud115

import (
	"strings"
	"testing"
)

func TestRenameErrorFieldWhenErrno(t *testing.T) {
	cases := map[string]bool{
		`{"state":false,"errno":40101009,"error":"密码错误"}`: true,
		`{"state":false,"errNo":"990010","error":"x"}`:    true,
		`{"state":false,"errno":0,"error":"x"}`:           false,
		`{"state":true,"error":""}`:                       false,
		`{"state":false,"error":"only message"}`:          false,
		`not json`:                                        false,
	}
	for body, want := range cases {
		got := renameErrorFieldWhenErrno([]byte(body))
		if (got != nil) != want {
			t.Fatalf("%s: rewritten=%v want %v", body, got != nil, want)
		}
		if got != nil && (strings.Contains(string(got), `"error":`) || !strings.Contains(string(got), `"error_msg":`)) {
			t.Fatalf("%s: bad rewrite %s", body, got)
		}
	}
}
