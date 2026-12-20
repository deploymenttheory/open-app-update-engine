package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

func canonicalExample(t *testing.T, data []byte) []byte {
	t.Helper()
	b, err := registry.Validate(data)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func previewInput(t *testing.T) (string, map[string]any, map[string]json.RawMessage) {
	t.Helper()
	cleanConfigEnv(t)
	root := t.TempDir()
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
	v := cases.Valid
	workspace := filepath.Join(root, "workspace")
	put := func(name string, b []byte) {
		file := filepath.Join(workspace, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	manifest := canonicalExample(t, v["product"])
	writeFixture(
		t,
		root,
		"profile.json",
		map[string]any{
			"grouping": map[string]string{"google/chrome": "https://example.org/chrome"},
		},
	)
	writeFixture(t, root, "products/google/chrome.json", v["product"])
	id := fmt.Sprintf("%x", sha256.Sum256(manifest))
	put("records/2026/manifests/"+id+".json", manifest)
	put(
		"records/2026/releases/google/chrome/stable/140.0.1000.50/r1.json",
		canonicalExample(t, v["release"]),
	)
	put("records/2026/private/debug.json", []byte("sensitive"))
	put("records/2026/installer.msi", []byte("binary"))
	put("private/session.json", []byte("diagnostic"))
	put(
		"records/2026/releases/google/chrome/stable/140.0.1000.50/r1.json.sigstore",
		[]byte("detached"),
	)
	more := bytes.ReplaceAll(
		v["signature"],
		[]byte("2026-12-10T18:06:40Z"),
		[]byte("2026-12-14T03:10:02Z"),
	)
	observation := map[string]any{
		"sha256":                  "25d7edfe2d2a52aeef024412b657ffaf3f5c7a8cc9f3df8a7d2e9e9e31cd7269",
		"product_manifest_sha256": id,
		"metadata": map[string]any{
			"evidence": []json.RawMessage{v["signature"], v["notarization"]},
		},
	}
	return root, map[string]any{
		"schema":              "build/v1",
		"workspace":           workspace,
		"base_url":            "https://registry.example/",
		"sequence":            42,
		"generated_at":        "2026-12-15T13:00:00Z",
		"expires_at":          "2026-12-16T13:00:00Z",
		"products_commit":     strings.Repeat("a", 40),
		"comparator_revision": 1,
		"observations":        []any{observation},
		"evidence":            []json.RawMessage{v["availability"], v["reputation"], more},
	}, v
}

func generatePreview(t *testing.T, dir string, job map[string]any, output string) (string, error) {
	t.Helper()
	writeFixture(t, dir, "build.json", job)
	var report bytes.Buffer
	err := run(
		[]string{
			"build",
			"--profile",
			filepath.Join(dir, "profile.json"),
			"--input",
			filepath.Join(dir, "build.json"),
			"--products",
			filepath.Join(dir, "products"),
			"--output",
			output,
		},
		&report,
		io.Discard,
	)
	return report.String(), err
}

func TestBuildGeneration(t *testing.T) {
	root, job, v := previewInput(t)
	dest := filepath.Join(root, "generation")
	report, err := generatePreview(t, root, job, dest)
	if err != nil || !strings.Contains(report, `"trusted":false`) {
		t.Fatalf("preview report %s %v", report, err)
	}
	copyDir := t.TempDir()
	if err = os.CopyFS(copyDir, os.DirFS(dest)); err != nil {
		t.Fatal(err)
	}
	get := func(name string) []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(copyDir, name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	index := get("v0/index.json")
	var idx registry.Index
	if !bytes.Equal(index, canonicalExample(t, index)) || json.Unmarshal(index, &idx) != nil ||
		string(idx.BaseURL) != `"https://registry.example/v0/builds/42/"` ||
		len(idx.Views) != 1 ||
		idx.Sequence != 42 {
		t.Fatalf("index %s", index)
	}
	pin := func(file string, expected registry.SHA256) []byte {
		b := get(file)
		if fmt.Sprintf("%x", sha256.Sum256(b)) != string(expected) {
			t.Fatal("pin mismatch", file)
		}
		return b
	}
	const base = "v0/builds/42/"
	product := pin(base+string(idx.Views[0].Path), idx.Views[0].SHA256)
	if !bytes.Equal(product, canonicalExample(t, v["product_view"])) {
		t.Fatalf("different ProductView: %s", product)
	}
	var p registry.ProductView
	if err = json.Unmarshal(product, &p); err != nil {
		t.Fatal(err)
	}
	ch := p.Channels[0]
	line := ch.Versions[0]
	for _, entry := range ch.Latest {
		if entry.Release != line.Release ||
			!bytes.Equal(
				pin(base+string(entry.Release), line.SHA256),
				canonicalExample(t, v["release_view"]),
			) {
			t.Fatal("broken latest link or missing native check")
		}
	}
	fresh := pin(base+idx.Freshness.Path, idx.Freshness.SHA256)
	if _, err = registry.ValidateFreshness(
		fresh,
	); err != nil ||
		!bytes.Contains(fresh, []byte("2026-12-14T03:10:02Z")) {
		t.Fatal("incorrect freshness")
	}
	inv := pin("records/2026/inventory.json", idx.Current.TreeDigest)
	var paths []struct {
		Path string          `json:"path"`
		SHA  registry.SHA256 `json:"sha256"`
	}
	if json.Unmarshal(inv, &paths) != nil || len(paths) != 6 {
		t.Fatalf("inventory %s", inv)
	}
	for _, item := range paths {
		canonicalExample(t, pin("records/2026/"+item.Path, item.SHA))
	}
	count := 0
	err = filepath.WalkDir(copyDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			count++
			if filepath.Ext(path) != ".json" {
				t.Error("unexpected file", path)
			}
		}
		return nil
	})
	if err != nil || count != 11 {
		t.Fatalf("unexpected public files %d %v", count, err)
	}
}

func readGeneration(t *testing.T, root, file string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, file))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestGenerationRollover(t *testing.T) {
	root, job, v := previewInput(t)
	first := filepath.Join(root, "first")
	if _, err := generatePreview(t, root, job, first); err != nil {
		t.Fatal(err)
	}
	job["workspace"] = first
	job["sequence"] = 43
	job["generated_at"] = "2027-01-03T00:00:00Z"
	job["expires_at"] = "2027-01-04T00:00:00Z"
	delete(job, "observations")
	job["evidence"] = []json.RawMessage{
		bytes.ReplaceAll(
			v["signature"],
			[]byte("2026-12-10T18:06:40Z"),
			[]byte("2027-01-01T13:00:00Z"),
		),
	}
	second := filepath.Join(root, "second")
	if _, err := generatePreview(t, root, job, second); err != nil {
		t.Fatal(err)
	}
	const inventory = "records/2026/inventory.json"
	original := readGeneration(t, first, inventory)
	if !bytes.Equal(original, readGeneration(t, second, inventory)) {
		t.Fatal("archive changed")
	}
	var idx registry.Index
	if json.Unmarshal(readGeneration(t, second, "v0/index.json"), &idx) != nil ||
		len(idx.Archives) != 1 ||
		idx.Archives[0].Year != 2026 ||
		idx.Current.Year != 2027 ||
		string(idx.Archives[0].TreeDigest) != fmt.Sprintf("%x", sha256.Sum256(original)) {
		t.Fatal("missing archive")
	}
	if !bytes.Contains(
		readGeneration(t, second, "v0/builds/43/freshness.json"),
		[]byte("2027-01-01T13:00:00Z"),
	) {
		t.Fatal("lost confirmation")
	}
	job["workspace"] = second
	job["sequence"] = 44
	job["evidence"] = []json.RawMessage{
		bytes.ReplaceAll(
			v["timeout"],
			[]byte("2026-12-10T18:08:00Z"),
			[]byte("2026-12-25T00:00:00Z"),
		),
	}
	invalid := filepath.Join(root, "invalid")
	if _, err := generatePreview(t, root, job, invalid); err == nil {
		t.Fatal("rewrote a closed year")
	}
	if _, err := os.Stat(invalid); !os.IsNotExist(err) {
		t.Fatal("partial output")
	}
	job["evidence"] = []json.RawMessage{
		bytes.ReplaceAll(
			v["timeout"],
			[]byte("2026-12-10T18:08:00Z"),
			[]byte("2027-01-02T00:00:00Z"),
		),
	}
	third := filepath.Join(root, "third")
	if _, err := generatePreview(t, root, job, third); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(
		readGeneration(t, second, "v0/builds/43/freshness.json"),
		readGeneration(t, third, "v0/builds/44/freshness.json"),
	) ||
		!bytes.Contains(
			readGeneration(t, third, "records/2027/inventory.json"),
			[]byte("availability-"),
		) {
		t.Fatal("wrong evidence year or lost unrelated confirmation")
	}
	assertVerified(t, first)
	assertVerified(t, second)
	assertVerified(t, third)
}

func TestReviewedTransition(t *testing.T) {
	root, job, v := previewInput(t)
	changed := canonicalExample(
		t,
		bytes.ReplaceAll(v["product"], []byte("EQHXZ8M8AV"), []byte("ABC1234567")),
	)
	id := fmt.Sprintf("%x", sha256.Sum256(changed))
	writeFixture(t, root, "products/google/chrome.json", json.RawMessage(changed))
	job["generated_at"] = "2026-12-21T00:00:00Z"
	job["expires_at"] = "2026-12-22T00:00:00Z"
	output := filepath.Join(root, "transition")
	if _, err := generatePreview(t, root, job, output); err == nil {
		t.Fatal("accepted signer change without review")
	}
	transition := canonicalExample(
		t,
		bytes.ReplaceAll(v["transition"], []byte(strings.Repeat("e", 64)), []byte(id)),
	)
	job["notices"] = []json.RawMessage{transition}
	if _, err := generatePreview(t, root, job, output); err == nil {
		t.Fatal("accepted self-authorised notice")
	}
	writeFixture(
		t,
		root,
		"profile.json",
		map[string]any{
			"grouping": map[string]string{"google/chrome": "https://example.org/chrome"},
			"reviews": map[string]string{
				fmt.Sprintf("%x", sha256.Sum256(transition)): "maintainer",
			},
		},
	)
	if _, err := generatePreview(t, root, job, output); err != nil {
		t.Fatal(err)
	}
	view := readGeneration(t, output, "v0/builds/42/google/chrome/stable/140.0.1000.50.json")
	if !bytes.Contains(view, canonicalExample(t, v["signature"])) ||
		!bytes.Contains(view, transition) {
		t.Fatal("lost original signature or transition")
	}
	assertVerified(t, output)
}

func TestBuildAmbiguous(t *testing.T) {
	root, job, v := previewInput(t)
	inner := bytes.ReplaceAll(v["signature"], []byte("container"), []byte("payload"))
	job["evidence"] = []json.RawMessage{inner}
	const location = "v0/builds/42/google/chrome/stable/140.0.1000.50.json"
	plain := filepath.Join(root, "omitted")
	report, err := generatePreview(t, root, job, plain)
	if err != nil || !strings.Contains(report, "signature") ||
		bytes.Contains(readGeneration(t, plain, location), []byte(`"signature"`)) {
		t.Fatal("guessed context", report, err)
	}
	context := map[string]json.RawMessage{}
	if err = json.Unmarshal(v["signature"], &context); err != nil {
		t.Fatal(err)
	}
	writeFixture(
		t,
		root,
		"profile.json",
		map[string]any{
			"grouping": map[string]string{"google/chrome": "https://example.org/chrome"},
			"contexts": map[string]any{
				"google/chrome/stable/macos/pkg": map[string]any{"signature": context["context"]},
			},
		},
	)
	chosen := filepath.Join(root, "selected")
	report, err = generatePreview(t, root, job, chosen)
	if err != nil || strings.Contains(report, "signature") ||
		!bytes.Contains(readGeneration(t, chosen, location), canonicalExample(t, v["signature"])) {
		t.Fatal("lost reviewed context", report, err)
	}
	assertVerified(t, plain)
	assertVerified(t, chosen)
}

func TestGenerationRejects(t *testing.T) {
	for name, change := range map[string]func(map[string]any){
		"expiry":      func(j map[string]any) { j["expires_at"] = j["generated_at"] },
		"scheme":      func(j map[string]any) { j["base_url"] = "http://registry.example/" },
		"credentials": func(j map[string]any) { j["base_url"] = "https://private@registry.example/" },
		"comparator":  func(j map[string]any) { j["comparator_revision"] = 2 },
		"foreign observation": func(j map[string]any) {
			j["observations"].([]any)[0].(map[string]any)["sha256"] = strings.Repeat("a", 64)
		},
		"wrong target": func(j map[string]any) {
			j["observations"].([]any)[0].(map[string]any)["job"] = map[string]any{"claims": []any{map[string]any{"target": "google/chrome/stable/windows/msi-x64"}}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			root, job, _ := previewInput(t)
			change(job)
			dest := filepath.Join(root, "bad")
			if _, err := generatePreview(t, root, job, dest); err == nil {
				t.Fatal("accepted invalid generation")
			}
			if _, err := os.Stat(dest); !os.IsNotExist(err) {
				t.Fatal("wrote invalid generation")
			}
		})
	}
}

func TestBuildViewOrder(t *testing.T) {
	root, job, _ := previewInput(t)
	for _, id := range []string{"example/app", "example/app-beta"} {
		p := manifest(t, id)
		p["platforms"].(map[string]any)["windows"].(map[string]any)["identity"] = map[string]any{
			"arp": []any{map[string]any{"name": id}},
		}
		writeFixture(t, root, "products/"+id+".json", p)
	}
	output := filepath.Join(root, "sorted")
	if _, err := generatePreview(t, root, job, output); err != nil {
		t.Fatal(err)
	}
	var idx registry.Index
	if json.Unmarshal(readGeneration(t, output, "v0/index.json"), &idx) != nil ||
		len(idx.Views) != 3 ||
		idx.Views[0].Path != "example/app-beta.json" ||
		idx.Views[1].Path != "example/app.json" {
		t.Fatalf("incorrect path order %v", idx.Views)
	}
}
