package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func caskReplay(t *testing.T, arch string, primary bool, record map[string]any) (string, error) {
	t.Helper()
	dir := t.TempDir()
	raw, err := os.ReadFile("testdata/cask/mozilla/firefox.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var p map[string]any
	if err := yaml.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	f := p["channels"].([]any)[0].(map[string]any)["feeds"].([]any)[0].(map[string]any)
	f["artifacts"].([]any)[0].(map[string]any)["arch"] = arch
	if primary {
		f["discover"] = map[string]any{
			"strategy": "derived",
			"params":   map[string]string{"catalogue": "cask", "id": "firefox"},
		}
	}
	writeFixture(t, dir, "products/mozilla/firefox.json", p)
	writeFixture(
		t,
		dir,
		"fixture.json",
		map[string]any{
			"seen_at": observed,
			"pages":   map[string]any{"https://formulae.brew.sh/api/cask/firefox.json": record},
		},
	)
	var profile map[string]any
	data, err := os.ReadFile("../../profiles/pilot.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &profile); err != nil {
		t.Fatal(err)
	}
	profile["origins"].(map[string]any)["cask"] = []string{"https://formulae.brew.sh"}
	profile["selections"].(map[string]any)["mozilla/firefox/stable/macos/pkg"] = map[string]string{
		"os":     "sonoma",
		"locale": "en-US",
	}
	writeFixture(t, dir, "profile.json", profile)
	var out, diag bytes.Buffer
	err = run(
		[]string{
			"discover",
			"--platform",
			"macos",
			"--source",
			"cask",
			"--fixture",
			filepath.Join(dir, "fixture.json"),
			"--profile",
			filepath.Join(dir, "profile.json"),
			"--output",
			filepath.Join(dir, "out"),
			"--products",
			filepath.Join(dir, "products"),
		},
		&out,
		&diag,
	)
	return out.String(), err
}

func caskRecord() map[string]any {
	return map[string]any{
		"token":        "firefox",
		"tap_git_head": strings.Repeat("c", 40),
		"version":      "120.0",
		"url":          "https://archive.mozilla.org/base.pkg",
		"sha256":       strings.Repeat("a", 64),
		"variations": map[string]any{
			"arm64_sonoma": map[string]string{
				"url":    "https://archive.mozilla.org/arm.pkg",
				"sha256": strings.Repeat("b", 64),
			},
			"sonoma": map[string]string{"url": "https://archive.mozilla.org/intel.pkg"},
		},
	}
}

func TestCaskVariation(t *testing.T) {
	cleanConfigEnv(t)
	for _, primary := range []bool{true, false} {
		for arch, file := range map[string]string{"arm64": "arm", "x64": "intel"} {
			doc := caskRecord()
			raw, _ := json.Marshal(doc)
			out, err := caskReplay(t, arch, primary, map[string]any{"body": doc})
			if err != nil {
				t.Fatal(err)
			}
			for _, v := range []string{"https://archive.mozilla.org/" + file + ".pkg", strings.Repeat(map[string]string{"arm64": "b", "x64": "a"}[arch], 64), strings.Repeat("c", 40), fmt.Sprintf("sha256:%x", sha256.Sum256(raw)), map[bool]string{true: "derived", false: "comparison"}[primary]} {
				if !strings.Contains(out, v) {
					t.Fatalf("missing %s: %s", v, out)
				}
			}
		}
	}
	doc := caskRecord()
	doc["variations"].(map[string]any)["intel_sonoma"] = map[string]string{
		"url": "https://archive.mozilla.org/conflict.pkg",
	}
	if _, err := caskReplay(t, "x64", true, map[string]any{"body": doc}); err == nil {
		t.Fatal("selected conflicting variations")
	}
}

func TestCaskMissingClaim(t *testing.T) {
	cleanConfigEnv(t)
	for _, value := range []string{"no_check", ""} {
		doc := caskRecord()
		if value == "" {
			delete(doc, "sha256")
		} else {
			doc["sha256"] = value
		}
		out, err := caskReplay(t, "x64", false, map[string]any{"body": doc})
		if err != nil || !strings.Contains(out, "intel.pkg") || strings.Contains(out, `"digest"`) {
			t.Fatalf("expected URL without hash: %s %v", out, err)
		}
	}
	if out, err := caskReplay(
		t,
		"x64",
		false,
		map[string]any{"status": 404},
	); err == nil ||
		out != "" {
		t.Fatalf("404 should fail: %v %s", err, out)
	}
}

func TestCaskSourceModes(t *testing.T) {
	cleanConfigEnv(t)
	var all, diagnostic bytes.Buffer
	if err := run([]string{"sources", "--format", "table"}, &all, &diagnostic); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ source, want string }{
		{"json", "json\tfixture\njson\tlive\n"},
		{"cask", "cask\tderived,comparison\n"},
	} {
		var out, diag bytes.Buffer
		if err := run(
			[]string{"sources", "--source", test.source, "--format", "table"},
			&out,
			&diag,
		); err != nil ||
			out.String() != test.want || !strings.Contains(all.String(), test.want) {
			t.Fatalf("sources %s: got %q, %v", test.source, out.String(), err)
		}
	}
}
