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

func TestReleasePageIdentity(t *testing.T) {
	const numeric = "https://api.github.com/repositories/49609581/releases?per_page=30&page=2"
	const named = "https://api.github.com/repos/PowerShell/PowerShell/releases?page=3&per_page=30"
	for _, tc := range []struct {
		name, from, next string
		valid            bool
	}{
		{"numeric", github.Releases, numeric, true},
		{"named", numeric, named, true},
		{"foreign id", github.Releases, strings.Replace(numeric, "49609581", "49609582", 1), false},
		{"foreign host", github.Releases, strings.Replace(numeric, "api.github.com", "example.com", 1), false},
		{"query", github.Releases, numeric + "&extra=x", false},
		{"skip", github.Releases, named, false},
		{"cycle", numeric, github.Releases, false},
		{"duplicate next", github.Releases, numeric + ">; rel=\"next\", <" + numeric, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := 0
			rt := transport(func(r *http.Request) (*http.Response, error) {
				requests++
				if r.URL.String() != tc.from || r.Header.Get("Authorization") != "" {
					t.Fatal("unexpected request")
				}
				h := http.Header{}
				h.Set("Link", "<"+tc.next+">; rel=\"next\"")
				return &http.Response{
					StatusCode:    200,
					Header:        h,
					ContentLength: 2,
					Body:          io.NopCloser(strings.NewReader("[]")),
				}, nil
			})
			_, more, err := github.Fetch(t.Context(), rt, tc.from, 256)
			if (err == nil) != tc.valid || tc.valid && (more != tc.next || requests != 1) {
				t.Fatalf("next = %q, requests = %d, err = %v", more, requests, err)
			}
		})
	}
}

func TestMalformedContinuation(t *testing.T) {
	rt := transport(func(_ *http.Request) (*http.Response, error) {
		h := http.Header{
			"Link": {
				`<https://api.github.com/repositories/49609581/releases?per_page=30&page=2>; rel=next`,
			},
		}
		return &http.Response{
			StatusCode:    200,
			Header:        h,
			ContentLength: 2,
			Body:          io.NopCloser(strings.NewReader("[]")),
		}, nil
	})
	_, next, err := github.Fetch(t.Context(), rt, github.Releases, 256)
	if err == nil && next == "" {
		t.Fatal("non-quoted next was mistaken for the end of the history")
	}
}
