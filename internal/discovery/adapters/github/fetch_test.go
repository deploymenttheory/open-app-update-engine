package github_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/deploymenttheory/open-app-update-engine/internal/discovery/adapters/github"
)

type transport func(*http.Request) (*http.Response, error)

func (t transport) RoundTrip(r *http.Request) (*http.Response, error) { return t(r) }
func TestReleaseLinks(t *testing.T) {
	for _, next := range []string{"https://api.github.com/repos/PowerShell/PowerShell/releases?per_page=30&page=2", "https://evil.example/page", "https://api.github.com/repos/other/project/releases?page=2"} {
		rt := transport(func(r *http.Request) (*http.Response, error) {
			if r.Header.Get("Authorization") != "" {
				t.Fatal("unexpected auth")
			}
			h := http.Header{}
			h.Set("Link", "<"+next+">; rel=\"next\"")
			return &http.Response{
				StatusCode:    200,
				Header:        h,
				ContentLength: 2,
				Body:          io.NopCloser(strings.NewReader("[]")),
			}, nil
		})
		body, more, err := github.Fetch(t.Context(), rt, github.Releases, 256)
		if strings.Contains(next, "PowerShell") {
			if err != nil || string(body) != "[]" || more != next {
				t.Fatalf("lost next page %s %s %v", body, more, err)
			}
		} else if err == nil {
			t.Fatal("accepted off-scope pagination")
		}
	}
}
