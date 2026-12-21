package discovery

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/deploymenttheory/open-app-update-engine/internal/discovery/adapters/github"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

const historyProfile = "../../profiles/pilot.json"

func historyProduct(t *testing.T) registry.Product {
	t.Helper()
	raw, err := os.ReadFile("../../tools/registryctl/testdata/powershell/microsoft/powershell.yaml")
	if err != nil {
		t.Fatal(err)
	}
	data, err := registry.Validate(raw)
	if err != nil {
		t.Fatal(err)
	}
	var p registry.Product
	if err = json.Unmarshal(data, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func historyURL(i int) string {
	if i == 1 {
		return github.Releases
	}
	return fmt.Sprintf(
		"https://api.github.com/repositories/49609581/releases?per_page=30&page=%d",
		i,
	)
}

func historyPage(t *testing.T, i, size int) json.RawMessage {
	t.Helper()
	version := fmt.Sprintf("6.0.%d", i)
	names := []string{"unrelated.zip"}
	switch i {
	case 1:
		version = "7.7.0"
		names = []string{"powershell-7.7.0-osx-arm64.pkg"}
	case 2:
		version = "7.5.0"
		names = []string{"powershell-7.5.0-osx-arm64.pkg", "PowerShell-7.5.0-win-x64.msi"}
	case 8:
		version = "7.6.0"
		names = []string{"PowerShell-7.6.0-win-x64.msi"}
	}
	assets := make([]map[string]string, 0, len(names))
	for _, name := range names {
		assets = append(
			assets,
			map[string]string{
				"name":                 name,
				"browser_download_url": "https://github.com/PowerShell/PowerShell/releases/download/v" + version + "/" + name,
			},
		)
	}
	raw, err := json.Marshal(
		[]map[string]any{
			{
				"id":         i,
				"tag_name":   "v" + version,
				"prerelease": false,
				"draft":      false,
				"assets":     assets,
				"body":       "",
			},
		},
	)
	if err != nil || len(raw) > size {
		t.Fatalf("page %d: %d bytes, %v", i, len(raw), err)
	}
	return bytes.Replace(
		raw,
		[]byte(`"body":""`),
		[]byte(`"body":"`+strings.Repeat("x", size-len(raw))+`"`),
		1,
	)
}

func historyRecording(t *testing.T, pages []page) *Replay {
	t.Helper()
	rec := recording{SeenAt: time.Now().UTC(), Pages: map[string]json.RawMessage{}}
	for i, p := range pages {
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		rec.Pages[historyURL(i+1)] = data
	}
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "pages.json")
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := Open(historyProfile, path)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func historyPages(t *testing.T, size int) []page {
	t.Helper()
	pages := make([]page, 8)
	for i := range pages {
		pages[i].Body = historyPage(t, i+1, size)
		if i+1 < len(pages) {
			pages[i].Next = historyURL(i + 2)
		}
	}
	return pages
}

func checkHistory(t *testing.T, r *Replay, dir string) []string {
	t.Helper()
	p := historyProduct(t)
	ch := p.Channels[0]
	refs := make([]string, 0, 2)
	for _, f := range ch.Feeds {
		result, err := r.Discover(t.Context(), dir, p, ch, f)
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Candidates) != 1 {
			t.Fatal("wanted one baseline", result.Key)
		}
		c := result.Candidates[0]
		version, name := "7.7.0", "powershell-7.7.0-osx-arm64.pkg"
		if f.Platform == "windows" {
			version, name = "7.6.0", "PowerShell-7.6.0-win-x64.msi"
		}
		if c.Version != version || c.Evidence["tag"] != "v"+version ||
			c.URL != "https://github.com/PowerShell/PowerShell/releases/download/v"+version+"/"+name {
			t.Fatal(c)
		}
		refs = append(refs, c.Ref)
	}
	if len(refs) != 2 {
		t.Fatal("missing a platform")
	}
	return refs
}

func TestReleaseHistoryBounds(t *testing.T) {
	pages := historyPages(t, 1420000)
	refs := checkHistory(t, historyRecording(t, pages), t.TempDir())
	live, server := historyLive(t, pages)
	if got := checkHistory(t, live, t.TempDir()); !slices.Equal(refs, got) {
		t.Fatal("live and recorded references differ")
	}
	if len(server.requests) != len(pages) {
		t.Fatal(server.requests)
	}
	for i, address := range server.requests {
		if address != historyURL(i+1) {
			t.Fatal("wrong request order", server.requests)
		}
	}
}

type historyServer struct {
	pages    map[string]page
	requests []string
	failOnce string
}

func (s *historyServer) RoundTrip(req *http.Request) (*http.Response, error) {
	addr := req.URL.String()
	s.requests = append(s.requests, addr)
	if s.failOnce == addr {
		s.failOnce = ""
		return nil, io.ErrUnexpectedEOF
	}
	p, ok := s.pages[addr]
	if !ok {
		return nil, fmt.Errorf("unexpected URL %s", addr)
	}
	h := http.Header{}
	if p.Next != "" {
		h.Set("Link", "<"+p.Next+">; rel=\"next\"")
	}
	return &http.Response{
		StatusCode:    http.StatusOK,
		Header:        h,
		ContentLength: int64(len(p.Body)),
		Body:          io.NopCloser(bytes.NewReader(p.Body)),
	}, nil
}

func historyLive(t *testing.T, pages []page) (*Replay, *historyServer) {
	t.Helper()
	r, err := OpenLive(historyProfile, "github")
	if err != nil {
		t.Fatal(err)
	}
	s := &historyServer{pages: map[string]page{}}
	for i, p := range pages {
		s.pages[historyURL(i+1)] = p
	}
	r.releases.transport = s
	return r, s
}

func TestReleaseHistoryRollback(t *testing.T) {
	const size = 1024
	pages := historyPages(t, size)
	dir := t.TempDir()
	checkHistory(t, historyRecording(t, pages), dir)
	p := historyProduct(t)
	ch := p.Channels[0]
	for _, mode := range []string{"live", "replay"} {
		for _, fault := range []string{"exact", "missing", "skip", "cycle", "page bytes", "total bytes", "pages", "fetches", "legacy budget"} {
			t.Run(mode+"/"+fault, func(t *testing.T) {
				chain := slices.Clone(pages)
				switch fault {
				case "skip":
					chain[0].Next = historyURL(3)
				case "cycle":
					chain[2].Next = historyURL(2)
				case "missing":
					if mode == "replay" {
						chain = chain[:len(chain)-1]
					}
				}
				var r *Replay
				var server *historyServer
				if mode == "live" {
					r, server = historyLive(t, chain)
					if fault == "missing" {
						server.failOnce = historyURL(len(pages))
					}
				} else {
					r = historyRecording(t, chain)
				}
				bounds := &r.profile.Limits
				bounds.Bytes = size
				bounds.GitHubBytes = size * len(pages)
				bounds.Pages = len(pages)
				bounds.Fetches = len(pages)
				switch fault {
				case "exact":
					checkHistory(t, r, t.TempDir())
					return
				case "page bytes":
					bounds.Bytes--
				case "total bytes":
					bounds.GitHubBytes--
				case "pages":
					bounds.Pages--
				case "fetches":
					bounds.Fetches--
				case "legacy budget":
					bounds.GitHubBytes = 0
				}
				for _, f := range ch.Feeds {
					file := filepath.Join(
						dir,
						"discovery",
						string(p.ID),
						string(ch.ID),
						string(f.Platform),
						string(f.ID)+".json",
					)
					before, err := os.ReadFile(file)
					if err != nil {
						t.Fatal(err)
					}
					got, err := r.Discover(t.Context(), dir, p, ch, f)
					if err == nil || len(got.Candidates) > 0 {
						t.Errorf("accepted incomplete history for %s", f.ID)
					}
					after, err := os.ReadFile(file)
					if err != nil || !bytes.Equal(before, after) {
						t.Errorf("changed cursor for %s", f.ID)
					}
				}
				if server != nil && fault == "missing" && len(server.requests) != len(pages) {
					t.Errorf("failed shared history was fetched again: %v", server.requests)
				}
			})
		}
	}
}
