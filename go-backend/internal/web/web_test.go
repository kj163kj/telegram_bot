package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDecodeVersionAndTrailingData(t *testing.T) {
	for _, tc := range []struct {
		body, header, want string
		invalid            bool
	}{
		{`{"expected_version":4,"values":{}}`, "", "4", false},
		{`{"expected_version":4}`, "4", "4", false},
		{`{"expected_version":4}`, "5", "", true},
		{`{} {}`, "", "", true},
	} {
		r := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(tc.body))
		r.Header.Set("X-Expected-Version", tc.header)
		var p map[string]any
		err := DecodeJSON(r, &p)
		if (err != nil) != tc.invalid {
			t.Fatalf("body=%s err=%v", tc.body, err)
		}
		if !tc.invalid && r.Header.Get("X-Expected-Version") != tc.want {
			t.Fatal("body version not propagated")
		}
	}
}
