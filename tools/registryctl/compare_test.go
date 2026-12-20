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
	"time"

	"github.com/deploymenttheory/open-app-update-engine/internal/discovery"
)

func compareFixture(t *testing.T) (replayJob, discovery.Result, discovery.Result) {
	t.Helper()
	j := newReplay(t)
	j.product["external"] = map[string]any{
		"winget":     []string{"Example.Editor"},
		"chocolatey": []string{"editor"},
	}
	writeFixture(t, j.root, "profile.json", j.profile)
	data, err := os.ReadFile(filepath.Join(j.root, "profile.json"))
	if err != nil {
		t.Fatal(err)
	}
	vendor := discovery.Result{
		Target:  target,
		Version: "102",
		URL:     "https://files.example.org/app-102.msi",
		URLKind: "versioned",
		Arch:    "x64",
		Source:  endpoint,
		Ref:     "sha256:" + abc,
		Profile: fmt.Sprintf("sha256:%x", sha256.Sum256(data)),
		Digest:  &discovery.Digest{Algorithm: "sha256", Value: abc, Encoding: "hex"},
	}
	vendor.SeenAt = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	win := vendor
	win.Source = treeURL
	win.Ref = strings.Repeat("c", 40)
	win.Role = "comparison"
	win.Provenance = map[string]string{
		"id":     "Example.Editor",
		"scope":  "machine",
		"type":   "msi",
		"locale": "en-US",
	}
	return j, vendor, win
}

func compareOutput(
	t *testing.T,
	j replayJob,
	selected discovery.Result,
	format string,
	assertions ...map[string]any,
) string {
	t.Helper()
	writeFixture(t, j.root, "products/vendor/app.json", j.product)
	writeFixture(
		t,
		j.root,
		"input.json",
		map[string]any{"selected": selected, "assertions": assertions},
	)
	var out, diag bytes.Buffer
	err := run(
		[]string{
			"compare",
			"--input",
			filepath.Join(j.root, "input.json"),
			"--products",
			filepath.Join(j.root, "products"),
			"--profile",
			filepath.Join(j.root, "profile.json"),
			"--format",
			format,
		},
		&out,
		&diag,
	)
	if err != nil {
		t.Fatalf("compare: %v %s", err, &diag)
	}
	return out.String()
}

func TestCompareLag(t *testing.T) {
	j, v, w := compareFixture(t)
	w.Version = "101"
	w.URL = "https://files.example.org/app-101.msi"
	for _, format := range []string{"json", "table"} {
		out := compareOutput(
			t,
			j,
			v,
			format,
			map[string]any{"catalogue": "winget", "claim": w},
			map[string]any{"catalogue": "chocolatey", "failure": "timeout"},
		)
		for _, token := range []string{"102", "101", "lag", "timeout", "winget", "chocolatey", v.Target} {
			if !strings.Contains(out, token) {
				t.Fatalf("missing %q in %s", token, out)
			}
		}
		if format == "json" {
			var got struct {
				Selected discovery.Result `json:"selected"`
				Hold     bool             `json:"hold"`
			}
			if json.Unmarshal([]byte(out), &got) != nil || got.Hold ||
				got.Selected.Version != "102" ||
				got.Selected.Ref != v.Ref {
				t.Fatal(out)
			}
		}
	}
}

func TestCompareTargets(t *testing.T) {
	for _, tc := range []struct{ mode, expected string }{
		{"agree", "agree"}, {"conflict", "conflict"}, {"different-url", "incomparable"}, {"algorithm", "incomparable"}, {"locale", "incomparable"}, {"format", "incomparable"}, {"scope", "incomparable"}, {"architecture", "incomparable"}, {"variant", "incomparable"}, {"missing", "missing"}, {"mapping", "agree"}, {"other-id", "incomparable"}, {"different-profile", "incomparable"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			j, v, w := compareFixture(t)
			switch tc.mode {
			case "conflict":
				w.Digest = &discovery.Digest{
					Algorithm: "sha256",
					Encoding:  "hex",
					Value:     strings.Repeat("b", 64),
				}
			case "different-url":
				w.URL = "https://files.example.org/other.msi"
			case "algorithm":
				w.Digest = &discovery.Digest{
					Algorithm: "sha512",
					Encoding:  "hex",
					Value:     strings.Repeat("b", 128),
				}
			case "locale":
				w.Provenance["locale"] = "fr-FR"
			case "format":
				w.Provenance["type"] = "exe"
			case "scope":
				w.Provenance["scope"] = "user"
			case "architecture":
				w.Arch = "arm64"
			case "variant":
				w.Target = "vendor/app/stable/windows/msi-other"
			case "missing":
				w.URL = ""
			case "mapping":
				v.Version = "1.7"
				w.Version = "build7"
				v.URL = "https://files.example.org/app-1.7.msi"
				w.URL = v.URL
			case "other-id":
				w.Provenance["id"] = "Unrelated.App"
			case "different-profile":
				w.Profile = "sha256:" + strings.Repeat("d", 64)
			}
			out := compareOutput(t, j, v, "json", map[string]any{"catalogue": "winget", "claim": w})
			var got struct {
				Hold       bool `json:"hold"`
				Assertions []struct {
					Verdict string           `json:"verdict"`
					Claim   discovery.Result `json:"claim"`
				} `json:"assertions"`
			}
			if json.Unmarshal([]byte(out), &got) != nil || got.Hold != (tc.mode == "conflict") ||
				len(got.Assertions) != 1 ||
				got.Assertions[0].Verdict != tc.expected ||
				got.Assertions[0].Claim.Version != w.Version {
				t.Fatal(out)
			}
		})
	}
}

func TestCompareOrigin(t *testing.T) {
	j, v, w := compareFixture(t)
	w.Provenance["upstream"] = "vendor/feed"
	c := w
	c.Source = "https://community.chocolatey.org/api/v2/package/editor/102"
	c.Provenance = map[string]string{"requested": "editor", "upstream": "vendor/feed"}
	out := compareOutput(
		t,
		j,
		v,
		"json",
		map[string]any{"catalogue": "winget", "claim": w},
		map[string]any{"catalogue": "chocolatey", "claim": c},
	)
	if strings.Count(out, `"verdict":"agree"`) != 2 || !strings.Contains(out, `"shared":true`) {
		t.Fatal(out)
	}
	delete(j.file, "url")
	j.feed["discover"] = map[string]any{
		"strategy": "derived",
		"params":   map[string]string{"catalogue": "winget", "id": "Example.Editor"},
	}
	w.Role = "derived"
	out = compareOutput(t, j, w, "json")
	if !strings.Contains(out, `"role":"derived"`) || !strings.Contains(out, `"hold":false`) {
		t.Fatal(out)
	}
}

func TestCompareMacFormats(t *testing.T) {
	j, v, c := compareFixture(t)
	j.product["platforms"] = map[string]any{"macos": map[string]any{
		"identity": map[string]any{
			"bundle_ids": []string{"org.example.demo"},
			"pkg_ids":    []string{"org.example.demo"},
		},
		"signing": map[string]any{
			"method":   "developer_id",
			"team_ids": []string{"AB12345678"},
		},
		"download_hosts": []string{"files.example.org"},
	}}
	j.product["external"] = map[string]any{"cask": []string{"editor"}}
	j.feed["platform"] = "macos"
	j.file["type"] = "pkg"
	j.file["id"] = "pkg"
	j.file["arch"] = "universal"
	j.file["url"] = "https://files.example.org/app-{version}.pkg"
	v.Target = "vendor/app/stable/macos/pkg"
	v.Arch = "universal"
	v.URL = "https://files.example.org/app-102.pkg"
	j.profile["selections"] = map[string]any{
		v.Target: map[string]string{"locale": "en-US", "os": "macos"},
	}
	writeFixture(t, j.root, "profile.json", j.profile)
	data, err := os.ReadFile(filepath.Join(j.root, "profile.json"))
	if err != nil {
		t.Fatal(err)
	}
	v.Profile = fmt.Sprintf("sha256:%x", sha256.Sum256(data))
	c.Arch = v.Arch
	c.Target = v.Target
	c.Profile = v.Profile
	c.Source = "https://formulae.brew.sh/api/cask/editor.json"
	c.Provenance = map[string]string{"token": "editor", "type": "dmg"}
	c.URL = "https://files.example.org/app-102.dmg"
	out := compareOutput(t, j, v, "json", map[string]any{"catalogue": "cask", "claim": c})
	if !strings.Contains(out, `"verdict":"incomparable"`) {
		t.Fatal(out)
	}
}

func TestCompareCatalogueConflict(t *testing.T) {
	j, v, w := compareFixture(t)
	v.Digest = nil
	c := w
	c.Source = "https://community.chocolatey.org/api/v2/package/editor/102"
	c.Provenance = map[string]string{"requested": "editor"}
	c.Digest = &discovery.Digest{
		Algorithm: "SHA-256",
		Value:     strings.Repeat("f", 64),
		Encoding:  "hex",
	}
	for _, order := range [][]map[string]any{
		{{"catalogue": "winget", "claim": w}, {"catalogue": "chocolatey", "claim": c}},
		{{"catalogue": "chocolatey", "claim": c}, {"catalogue": "winget", "claim": w}},
	} {
		out := compareOutput(t, j, v, "json", order...)
		if !strings.Contains(out, `"hold":true`) ||
			strings.Count(out, `"verdict":"conflict"`) != 2 {
			t.Fatal("missed same-file catalogue disagreement")
		}
	}
}
