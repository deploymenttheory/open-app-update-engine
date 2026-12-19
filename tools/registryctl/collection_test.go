package main

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func manifest(t *testing.T, id string) map[string]any {
	return example(t, id, "manual_product")
}

func example(t *testing.T, id, kind string) map[string]any {
	t.Helper()
	data, err := os.ReadFile("../../internal/registry/testdata/v0/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases struct {
		Valid map[string]json.RawMessage `json:"valid"`
	}
	if err = json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	var p map[string]any
	if err = json.Unmarshal(cases.Valid[kind], &p); err != nil {
		t.Fatal(err)
	}
	p["id"] = id
	return p
}

func writeFixture(t *testing.T, dir, name string, value any) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func validateTree(t *testing.T, dir, id, field string, args ...string) {
	t.Helper()
	var out, diagnostics bytes.Buffer
	err := run(append([]string{"validate", "--products", dir}, args...), &out, &diagnostics)
	if field != "" {
		if err == nil || !strings.Contains(err.Error(), id) ||
			!strings.Contains(err.Error(), field) ||
			out.Len() > 0 {
			t.Fatalf("expected error for %s %s, got %v stdout=%q", id, field, err, &out)
		}
		return
	}
	if err != nil || !strings.Contains(out.String(), id) {
		t.Fatalf("validate %s: %v %s", id, err, &out)
	}
	if !strings.Contains(strings.Join(args, " "), "--history") &&
		!strings.Contains(diagnostics.String(), "history") {
		t.Error("missing history warning")
	}
}

func TestProductCollection(t *testing.T) {
	cleanConfigEnv(t)
	const id = "vendor/app"
	dir := t.TempDir()
	writeFixture(t, dir, "vendor/wrong.json", manifest(t, id))
	validateTree(t, dir, id, "path")
	t.Run("control", func(t *testing.T) {
		root := t.TempDir()
		writeFixture(t, root, id+".json", manifest(t, id))
		validateTree(t, root, id, "")
	})
	for _, field := range []string{"channel", "feed", "artifact", "platform", "locator", "download_hosts"} {
		t.Run(field, func(t *testing.T) {
			root := t.TempDir()
			p := manifest(t, id)
			channel := p["channels"].([]any)[0].(map[string]any)
			feed := channel["feeds"].([]any)[0].(map[string]any)
			file := feed["artifacts"].([]any)[0].(map[string]any)
			switch field {
			case "channel":
				second := maps.Clone(channel)
				second["version_scheme"] = "opaque"
				p["channels"] = []any{channel, second}
			case "feed":
				second := maps.Clone(feed)
				other := maps.Clone(file)
				other["id"] = "second"
				second["artifacts"] = []any{other}
				channel["feeds"] = []any{feed, second}
			case "artifact":
				other := maps.Clone(file)
				other["arch"] = "arm64"
				feed["artifacts"] = []any{file, other}
			case "platform":
				feed["platform"] = "macos"
			case "locator", "download_hosts":
				delete(file, "obtain")
				file["url"] = "https://example.org/app.msi"
				file["url_kind"] = "versioned"
				selectExpr := "[{\"version\":\"1\"}]"
				if field == "locator" {
					p["platforms"].(map[string]any)["windows"].(map[string]any)["download_hosts"] = []string{
						"example.org",
					}
					selectExpr = `[{"version":"1","artifacts":{"msi-x64":{"url":"https://example.org/other.msi"}}}]`
				}
				feed["discover"] = map[string]string{
					"strategy": "json",
					"url":      "https://example.org/feed",
					"select":   selectExpr,
				}
			}
			writeFixture(t, root, id+".json", p)
			if field == "channel" || field == "feed" || field == "artifact" {
				field = "duplicate " + field
			}
			validateTree(t, root, id, field)
		})
	}
	t.Run("suite", func(t *testing.T) {
		root := t.TempDir()
		a, b := manifest(t, id), manifest(t, "vendor/tool")
		a["type"] = "suite"
		a["members"] = []string{"vendor/tool"}
		writeFixture(t, root, id+".json", a)
		validateTree(t, root, id, "member")
		b["type"] = "suite"
		b["members"] = []string{id}
		writeFixture(t, root, "vendor/tool.json", b)
		validateTree(t, root, id, "cycle")
	})
	t.Run("move", func(t *testing.T) {
		root := t.TempDir()
		moved := func(from, to string) map[string]string {
			return map[string]string{
				"schema":    "appupdateregistry/v0",
				"kind":      "Product",
				"id":        from,
				"lifecycle": "moved",
				"moved_to":  to,
			}
		}
		writeFixture(t, root, id+".json", moved(id, "vendor/tool"))
		writeFixture(t, root, "vendor/tool.json", moved("vendor/tool", id))
		validateTree(t, root, id, "cycle")
		writeFixture(t, root, "vendor/tool.json", manifest(t, "vendor/tool"))
		validateTree(t, root, id, "")
		current := t.TempDir()
		writeFixture(t, current, id+".json", manifest(t, id))
		validateTree(t, current, id, "reserved", "--history", root)
	})
	t.Run("overlapping glob", func(t *testing.T) {
		root := t.TempDir()
		a, b := manifest(t, id), manifest(t, "vendor/tool")
		identity := func(p map[string]any) map[string]any {
			return p["platforms"].(map[string]any)["windows"].(map[string]any)["identity"].(map[string]any)
		}
		left, right := identity(a), identity(b)
		left["arp"] = []any{map[string]string{"name": "Tool*Pro", "publisher": "Vendor"}}
		writeFixture(t, root, id+".json", a)
		for _, match := range []map[string]string{
			{"name": "*Box*", "publisher": "Vend*"},
			{"name": "tool*", "publisher": "Vendor"},
		} {
			right["arp"] = []any{match}
			writeFixture(t, root, "vendor/tool.json", b)
			validateTree(t, root, id, "")
		}
		right["arp"] = []any{map[string]string{"name": "*Box*", "publisher": "Vendor"}}
		writeFixture(t, root, "vendor/tool.json", b)
		validateTree(t, root, id, "overlap")
		left["overlaps"] = []any{map[string]string{"product": "vendor/tool"}}
		writeFixture(t, root, id+".json", a)
		validateTree(t, root, id, "overlap")
		right["overlaps"] = []any{map[string]string{"product": id}}
		writeFixture(t, root, "vendor/tool.json", b)
		validateTree(t, root, id, "")
	})
	t.Run("grouping", func(t *testing.T) {
		root := t.TempDir()
		writeFixture(t, root, id+".json", example(t, id, "product"))
		validateTree(t, root, id, "grouping")
		profile := filepath.Join(t.TempDir(), "profile.json")
		writeFixture(
			t,
			filepath.Dir(profile),
			"profile.json",
			map[string]any{"grouping": map[string]string{id: "https://example.org/app"}},
		)
		validateTree(t, root, id, "", "--profile", profile)
	})
}
