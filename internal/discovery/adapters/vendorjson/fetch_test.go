package vendorjson_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/deploymenttheory/open-app-update-engine/internal/discovery/adapters/vendorjson"
)

type transport func(*http.Request) (*http.Response, error)

func (fn transport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestVendorJSONTransport(t *testing.T) {
	for _, test := range []struct {
		code   int
		body   string
		length int64
		ok     bool
	}{
		{200, `{"v":1}`, 7, true}, {200, `{"v":1}`, 12, false}, {206, `{"v":1}`, 7, false}, {200, `{"v":123456}`, -1, false}, {200, `{"v":`, -1, false},
	} {
		rt := transport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Scheme != "https" || r.Header.Get("Authorization") != "" {
				t.Fatal(r.URL)
			}
			return &http.Response{
				StatusCode:    test.code,
				ContentLength: test.length,
				Body:          io.NopCloser(strings.NewReader(test.body)),
				Header:        http.Header{"Set-Cookie": {"private"}},
			}, nil
		})
		body, err := vendorjson.Fetch(t.Context(), rt, "https://vendor.example/feed", 8)
		if (err == nil) != test.ok || test.ok && string(body) != test.body ||
			!test.ok && len(body) > 0 {
			t.Fatalf("status %d, body %s, error %v", test.code, body, err)
		}
	}
}
