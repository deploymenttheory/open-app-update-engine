package discovery_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/deploymenttheory/open-app-update-engine/internal/discovery"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

func TestDiscoveryProfileProvenance(t *testing.T) {
	raw, err := os.ReadFile("../registry/testdata/v0/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var examples struct {
		Valid map[string]json.RawMessage `json:"valid"`
	}
	if err := json.Unmarshal(raw, &examples); err != nil {
		t.Fatal(err)
	}
	var product registry.Product
	if err := json.Unmarshal(examples.Valid["product"], &product); err != nil {
		t.Fatal(err)
	}
	ch := product.Channels[0]
	f := ch.Feeds[0]
	const profile = `{"policy":"json-v1","origins":{"json":["https://versionhistory.googleapis.com"]},"grouping":{"google/chrome":"reviewed schema example"},"limits":{"bytes":1024,"cost":500,"pages":1,"fetches":1,"candidates":5}}`
	replay := func(served, secret string) discovery.Result {
		t.Helper()
		root := t.TempDir()
		store := func(name, data string) string {
			path := filepath.Join(root, name)
			if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
			return path
		}
		fixture := fmt.Sprintf(
			`{"seen_at":"2026-01-02T03:04:05Z","pages":{"https://versionhistory.googleapis.com/v1/chrome/platforms/mac/channels/stable/versions":{"body":{"versions":[{"version":"101"},{"version":"102"}]},"served":{"pkg":%q},"headers":{"Authorization":%q}}}}`,
			served,
			secret,
		)
		r, err := discovery.Open(store("profile", profile), store("input", fixture))
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Validate([]registry.Product{product}); err != nil {
			t.Fatal(err)
		}
		got, err := r.Discover(t.Context(), root, product, ch, f)
		if err != nil || len(got.Candidates) != 1 {
			t.Fatalf("rolling replay: %v %v", got, err)
		}
		item := got.Candidates[0]
		if item.Version != served || len(item.Reported) != 2 || item.Reported[0] != "101" ||
			item.Reported[1] != "102" {
			t.Fatalf("lost raw claims: %v", item)
		}
		return item
	}
	first := replay("100", "private")
	if first.Ref == replay("101", "private").Ref {
		t.Fatal("different rolling observations shared a source reference")
	}
	if first.Ref != replay("100", "redacted").Ref {
		t.Fatal("private headers affected public provenance")
	}
}
