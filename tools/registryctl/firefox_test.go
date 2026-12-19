package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/deploymenttheory/open-app-update-engine/internal/discovery"
)

const firefoxEndpoint = "https://product-details.mozilla.org/1.0/firefox_versions.json"

func firefox(t *testing.T, products, fixture, output string) (string, error) {
	t.Helper()
	var out, diag bytes.Buffer
	err := run(
		[]string{
			"discover",
			"--source",
			"json",
			"--product",
			"mozilla/firefox",
			"--products",
			products,
			"--fixture",
			fixture,
			"--profile",
			"../../profiles/pilot.json",
			"--output",
			output,
		},
		&out,
		&diag,
	)
	return out.String(), err
}

func TestFirefoxJSON(t *testing.T) {
	cleanConfigEnv(t)
	out, err := firefox(t, "testdata/firefox", "../../examples/firefox.json", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Feeds []discovery.FeedResult `json:"feeds"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Feeds) != 2 {
		t.Fatalf("expected both feeds: %s %v", out, err)
	}
	want := map[string]string{
		"mozilla/firefox/stable/macos/pkg":       "https://archive.mozilla.org/pub/firefox/releases/120.0/mac/en-US/Firefox%20120.0.pkg",
		"mozilla/firefox/stable/windows/msi-x64": "https://archive.mozilla.org/pub/firefox/releases/120.0/win64/en-US/Firefox%20Setup%20120.0.msi",
	}
	for _, feed := range got.Feeds {
		if len(feed.Candidates) != 1 {
			t.Fatal(feed)
		}
		c := feed.Candidates[0]
		if c.Version != "120.0" || c.URL != want[c.Target] || c.Source != firefoxEndpoint ||
			!strings.HasPrefix(c.Ref, "sha256:") ||
			!strings.HasPrefix(c.Profile, "sha256:") {
			t.Fatal(c)
		}
		delete(want, c.Target)
	}
	if len(want) != 0 {
		t.Fatal(want)
	}
	var modes bytes.Buffer
	if err := run(
		[]string{"sources", "--source", "json"},
		&modes,
		&bytes.Buffer{},
	); err != nil ||
		!strings.Contains(modes.String(), `"mode":"live"`) {
		t.Fatalf("vendor JSON is still replay-only: %s %v", modes.String(), err)
	}
}

func TestVendorJSONFailure(t *testing.T) {
	cleanConfigEnv(t)
	for _, failure := range []string{"missing", "truncated", "conflict"} {
		t.Run(failure, func(t *testing.T) {
			dir := t.TempDir()
			output := filepath.Join(dir, "out")
			good := "../../examples/firefox.json"
			products := "testdata/firefox"
			if _, err := firefox(t, products, good, output); err != nil {
				t.Fatal(err)
			}
			cursor := filepath.Join(
				output,
				"discovery/mozilla/firefox/stable/macos/firefox-macos-en-us.json",
			)
			before, err := os.ReadFile(cursor)
			if err != nil {
				t.Fatal(err)
			}
			goodBytes, err := os.ReadFile(good)
			if err != nil {
				t.Fatal(err)
			}
			updated := strings.ReplaceAll(string(goodBytes), "120.0", "122.0")
			broken := updated
			switch failure {
			case "missing":
				broken = strings.ReplaceAll(updated, "LATEST_FIREFOX_VERSION", "unrelated")
			case "truncated":
				broken = updated[:len(updated)-12]
			case "conflict":
				d := map[string]string{
					"strategy": "json",
					"url":      firefoxEndpoint,
					"select":   `["a","b"].map(x,{"version":doc.LATEST_FIREFOX_VERSION,"artifacts":{"pkg":{"url":"https://archive.mozilla.org/"+x+".pkg"}}})`,
				}
				// Preserve omitted optional fields from the original YAML.
				var data map[string]any
				raw, err := os.ReadFile("testdata/firefox/mozilla/firefox.yaml")
				if err != nil {
					t.Fatal(err)
				}
				if err := yaml.Unmarshal(raw, &data); err != nil {
					t.Fatal(err)
				}
				data["channels"].([]any)[0].(map[string]any)["feeds"].([]any)[0].(map[string]any)["discover"] = d
				products = filepath.Join(dir, "products")
				writeFixture(t, products, "mozilla/firefox.json", data)
			}
			path := filepath.Join(dir, "recording.json")
			if err := os.WriteFile(path, []byte(broken), 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := firefox(t, products, path, output)
			if err == nil || strings.Contains(out, "macos") ||
				(failure == "conflict" && !strings.Contains(out, "win64")) {
				t.Fatalf("failed feed leaked or lost sibling: %s %v", out, err)
			}
			after, err := os.ReadFile(cursor)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("cursor changed on error")
			}
			if err := os.WriteFile(path, []byte(updated), 0o600); err != nil {
				t.Fatal(err)
			}
			out, err = firefox(t, "testdata/firefox", path, output)
			if err != nil || !strings.Contains(out, "Firefox%20122.0.pkg") {
				t.Fatalf("recovery failed %v %s", err, out)
			}
		})
	}
}
