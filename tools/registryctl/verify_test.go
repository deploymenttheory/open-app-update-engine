package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func treeHashes(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := fs.WalkDir(os.DirFS(dir), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			out[name] = fmt.Sprintf("%x", sha256.Sum256(readGeneration(t, dir, name)))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRepeatBuild(t *testing.T) {
	root, job, _ := previewInput(t)
	one, two := filepath.Join(root, "one"), filepath.Join(root, "two")
	for _, dir := range []string{one, two} {
		if _, err := generatePreview(t, root, job, dir); err != nil {
			t.Fatal(err)
		}
	}
	before := treeHashes(t, one)
	if len(before) != 11 || !maps.Equal(before, treeHashes(t, two)) {
		t.Fatal("fixed inputs did not reproduce every file")
	}
	now := time.Date(2026, 12, 15, 14, 0, 0, 0, time.UTC)
	var out bytes.Buffer
	if err := runAt(
		[]string{"verify", "--preview", "--input", one},
		&out,
		io.Discard,
		now,
	); err != nil {
		t.Fatal(err)
	}
	var result struct {
		Trusted  *bool  `json:"trusted"`
		Sequence int64  `json:"sequence"`
		Warning  string `json:"warning"`
	}
	if json.Unmarshal(out.Bytes(), &result) != nil || result.Trusted == nil || *result.Trusted ||
		result.Sequence != 42 ||
		!strings.Contains(result.Warning, "untrusted") {
		t.Fatalf("missing unsigned warning: %s", out.String())
	}
	out.Reset()
	if err := runAt(
		[]string{"verify", "--input", two},
		&out,
		io.Discard,
		now,
	); err == nil || !strings.Contains(err.Error(), "--preview") ||
		out.Len() != 0 {
		t.Fatalf("unsigned data accepted without explicit preview: %v", err)
	}
	if !maps.Equal(before, treeHashes(t, one)) {
		t.Fatal("verification modified the input")
	}
}

const (
	entryPoint    = "v0/index.json"
	viewBase      = "v0/builds/42/"
	freshPath     = viewBase + "freshness.json"
	productPath   = viewBase + "google/chrome.json"
	releasePath   = viewBase + "google/chrome/stable/140.0.1000.50.json"
	inventoryPath = "records/2026/inventory.json"
	recordBase    = "records/2026/releases/google/chrome/stable/140.0.1000.50/"
)

type object = map[string]any

func saveJSON(t *testing.T, dir, name string, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	canonical := jsontext.Value(data)
	if err = canonical.Canonicalize(); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, name), canonical, 0o600); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(canonical))
}

func readJSON[T any](t *testing.T, dir, name string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(readGeneration(t, dir, name), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func firstItem(obj object, field string) object { return obj[field].([]any)[0].(object) }

func TestVerifyMutations(t *testing.T) {
	root, job, _ := previewInput(t)
	source := filepath.Join(root, "clean")
	workspace := job["workspace"].(string)
	ancestor := readGeneration(t, workspace, recordBase+"r1.json")
	r := readJSON[object](t, workspace, recordBase+"r1.json")
	r["revision"] = object{
		"number":          2,
		"at":              "2026-12-12T00:00:00Z",
		"reason":          "enrichment",
		"previous_sha256": fmt.Sprintf("%x", sha256.Sum256(ancestor)),
	}
	saveJSON(t, workspace, recordBase+"r2.json", r)
	if _, err := generatePreview(t, root, job, source); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 15, 14, 0, 0, 0, time.UTC)
	verify := func(dir string, at time.Time) (string, error) {
		var out bytes.Buffer
		err := runAt([]string{"verify", "--preview", "--input", dir}, &out, io.Discard, at)
		return out.String(), err
	}
	out, err := verify(source, now.Add(23*time.Hour))
	if err != nil || !strings.Contains(out, `"expired":true`) ||
		!strings.Contains(out, "historical") ||
		!strings.Contains(out, `"trusted":false`) {
		t.Fatalf("expiry warning: %s %v", out, err)
	}
	for _, tc := range []struct{ name, want string }{
		{"freshness pin", freshPath},
		{"product pin", productPath},
		{"release pin", releasePath},
		{"inventory bytes", inventoryPath},
		{"inventory entry", "r1.json"},
		{"inventory traversal", inventoryPath},
		{"inventory duplicate", inventoryPath},
		{"ancestor", "r2.json"},
		{"manifest", "manifest"},
		{"record future", "r2.json"},
		{"source future", "r2.json"},
		{"unknown freshness", freshPath},
		{"future confirmation", freshPath},
		{"mixed timestamp", releasePath},
		{"latest digest", productPath},
		{"check summary", productPath},
		{"wrong flags", releasePath},
		{"missing evidence", releasePath},
		{"view traversal", entryPoint},
		{"duplicate view", entryPoint},
		{"generation base", entryPoint},
		{"year base", entryPoint},
		{"future index", entryPoint},
		{"extra file", "secret.json"},
		{"schema", releasePath},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.CopyFS(dir, os.DirFS(source)); err != nil {
				t.Fatal(err)
			}
			index := readJSON[object](t, dir, entryPoint)
			product := readJSON[object](t, dir, productPath)
			channel := firstItem(product, "channels")
			line := firstItem(channel, "versions")
			release := readJSON[object](t, dir, releasePath)
			fresh := readJSON[object](t, dir, freshPath)
			inventory := readJSON[[]object](t, dir, inventoryPath)
			bad := strings.Repeat("f", 64)
			switch tc.name {
			case "freshness pin":
				index["freshness"].(object)["sha256"] = bad
			case "product pin":
				firstItem(index, "views")["sha256"] = bad
			case "release pin":
				line["sha256"] = bad
			case "inventory bytes":
				data := append(readGeneration(t, dir, inventoryPath), '\n')
				if err := os.WriteFile(filepath.Join(dir, inventoryPath), data, 0o600); err != nil {
					t.Fatal(err)
				}
			case "inventory entry":
				for _, item := range inventory {
					if strings.HasSuffix(item["path"].(string), "r1.json") {
						item["sha256"] = bad
					}
				}
			case "inventory traversal":
				inventory[0]["path"] = "../outside.json"
			case "inventory duplicate":
				inventory = append(inventory, inventory[0])
			case "ancestor", "manifest", "record future", "source future":
				name := recordBase + "r2.json"
				rec := readJSON[object](t, dir, name)
				switch tc.name {
				case "ancestor":
					rec["revision"].(object)["previous_sha256"] = bad
				case "manifest":
					firstItem(rec, "artifacts")["product_manifest_sha256"] = bad
				case "source future":
					for _, value := range []object{rec, release} {
						firstItem(firstItem(value, "artifacts"), "sources")["seen_at"] = "2026-12-30T00:00:00Z"
					}
				case "record future":
					rec["revision"].(object)["at"] = "2026-12-30T00:00:00Z"
				}
				sum := saveJSON(t, dir, name, rec)
				for _, item := range inventory {
					if strings.HasSuffix(item["path"].(string), "r2.json") {
						item["sha256"] = sum
					}
				}
			case "unknown freshness":
				fresh[bad] = "2026-12-11T00:00:00Z"
			case "future confirmation":
				for key := range fresh {
					fresh[key] = "2026-12-16T00:00:00Z"
				}
			case "mixed timestamp":
				release["generated_at"] = "2026-12-15T12:00:00Z"
			case "latest digest":
				firstItem(channel, "latest")["sha256"] = bad
			case "check summary":
				firstItem(channel, "latest")["checks"].(object)["signature"] = "error"
			case "wrong flags":
				firstItem(release, "artifacts")["flags"] = []string{"withdrawn"}
			case "missing evidence":
				a := firstItem(release, "artifacts")
				delete(a["checks"].(object), "signature")
				delete(a["last_checked_at"].(object), "signature")
			case "view traversal":
				firstItem(index, "views")["path"] = "../outside.json"
			case "duplicate view":
				index["views"] = append(index["views"].([]any), firstItem(index, "views"))
			case "generation base":
				index["base_url"] = "https://registry.example/v0/builds/99/"
			case "year base":
				index["current"].(object)["base_url"] = "https://other.example/records/2026/"
			case "future index":
				index["generated_at"] = "2026-12-15T15:00:00Z"
			case "extra file":
				saveJSON(t, dir, "secret.json", object{})
			case "schema":
				release["extra"] = true
			}
			if tc.name != "inventory bytes" {
				index["current"].(object)["tree_digest"] = saveJSON(
					t,
					dir,
					inventoryPath,
					inventory,
				)
			}
			if tc.name != "freshness pin" {
				index["freshness"].(object)["sha256"] = saveJSON(t, dir, freshPath, fresh)
			}
			if tc.name != "release pin" {
				line["sha256"] = saveJSON(t, dir, releasePath, release)
			}
			if tc.name != "product pin" {
				firstItem(index, "views")["sha256"] = saveJSON(t, dir, productPath, product)
			}
			saveJSON(t, dir, entryPoint, index)
			before := treeHashes(t, dir)
			output, err := verify(dir, now)
			if err == nil || !strings.Contains(err.Error(), tc.want) || output != "" {
				t.Errorf("expected %s failure, got %s %v", tc.want, output, err)
			}
			if !maps.Equal(before, treeHashes(t, dir)) {
				t.Error("verification modified input")
			}
		})
	}
}

func assertVerified(t *testing.T, dir string) {
	t.Helper()
	args := []string{"verify", "--preview", "--input", dir}
	if err := runAt(
		args,
		io.Discard,
		io.Discard,
		time.Date(2027, 1, 3, 0, 0, 0, 0, time.UTC),
	); err != nil {
		t.Fatal(err)
	}
}
