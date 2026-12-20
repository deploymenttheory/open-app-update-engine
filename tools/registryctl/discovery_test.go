package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSourceList(t *testing.T) {
	cleanConfigEnv(t)
	var out, diagnostic bytes.Buffer
	if err := run(
		[]string{"sources", "--source", "json"},
		&out,
		&diagnostic,
	); err != nil ||
		out.String() != "{\"sources\":[{\"strategy\":\"json\",\"mode\":\"fixture\"},{\"strategy\":\"json\",\"mode\":\"live\"}]}\n" {
		t.Fatalf("expected fixture and live JSON, got %s %v", &out, err)
	}
	out.Reset()
	if err := run(
		[]string{"sources", "--source", "winget", "--format", "table"},
		&out,
		&diagnostic,
	); err != nil ||
		out.String() != "winget\tderived,comparison\n" {
		t.Fatalf("WinGet roles: %s %v", &out, err)
	}
	for _, command := range []string{"sources", "discover"} {
		out.Reset()
		if err := run(
			[]string{command, "--source", "unknown"},
			&out,
			&diagnostic,
		); err == nil ||
			out.Len() != 0 {
			t.Fatalf("%s accepted an unknown source: %s", command, &out)
		}
	}
}

const (
	endpoint = "https://feeds.example.org/data"
	target   = "vendor/app/stable/windows/msi-x64"
	feedKey  = "vendor/app/stable/windows/manual-windows"
	observed = "2026-01-02T03:04:05Z"
)

type replayJob struct {
	root                                  string
	product, channel, feed, file, profile map[string]any
	pages                                 map[string]any
}

func newReplay(t *testing.T) replayJob {
	cleanConfigEnv(t)
	p := manifest(t, "vendor/app")
	p["access"] = "public"
	p["platforms"].(map[string]any)["windows"].(map[string]any)["download_hosts"] = []string{
		"files.example.org",
	}
	ch := p["channels"].([]any)[0].(map[string]any)
	f := ch["feeds"].([]any)[0].(map[string]any)
	a := f["artifacts"].([]any)[0].(map[string]any)
	delete(a, "obtain")
	a["url_kind"] = "versioned"
	a["url"] = "https://files.example.org/app-{version}.msi"
	f["discover"] = map[string]any{"strategy": "json", "url": endpoint, "select": "doc.rows"}
	profile := map[string]any{
		"policy":  "json-v1",
		"origins": map[string]any{"json": []string{"https://feeds.example.org"}},
		"limits": map[string]int{
			"fetches":    4,
			"pages":      2,
			"bytes":      2048,
			"candidates": 8,
			"cost":       1000,
		},
		"selections": map[string]any{
			target: map[string]any{
				"locale":   "en-US",
				"os":       "windows",
				"versions": map[string]string{"build7": "1.7"},
			},
		},
	}
	return replayJob{
		t.TempDir(),
		p,
		ch,
		f,
		a,
		profile,
		map[string]any{
			endpoint: map[string]any{
				"body": map[string]any{"rows": []any{map[string]string{"version": "1.7"}}},
			},
		},
	}
}

func (j replayJob) run(t *testing.T, extra ...string) (string, string, error) {
	t.Helper()
	writeFixture(t, j.root, "products/vendor/app.json", j.product)
	writeFixture(t, j.root, "profile.json", j.profile)
	writeFixture(t, j.root, "fixture.json", map[string]any{"seen_at": observed, "pages": j.pages})
	var out, diag bytes.Buffer
	args := []string{
		"discover",
		"--fixture",
		filepath.Join(j.root, "fixture.json"),
		"--profile",
		filepath.Join(j.root, "profile.json"),
		"--products",
		filepath.Join(j.root, "products"),
		"--output",
		filepath.Join(j.root, "out"),
	}
	err := run(slices.Concat(args, extra), &out, &diag)
	return out.String(), diag.String(), err
}

func TestDiscoveryProfile(t *testing.T) {
	j := newReplay(t)
	j.feed["discover"].(map[string]any)["select"] = `doc.rows.map(r, {"version":r.version.trim(),"artifacts":{"msi-x64":{"digest":{"algorithm":"sha256","encoding":"hex","value":r.pin}}}})`
	pin := strings.Repeat("aB", 32)
	j.pages[endpoint] = map[string]any{
		"body": map[string]any{"rows": []any{map[string]string{"version": " 1.7 ", "pin": pin}}},
	}
	out, diag, err := j.run(
		t,
		"--product",
		"vendor/app",
		"--channel",
		"stable",
		"--platform",
		"windows",
		"--source",
		"json",
	)
	if err != nil {
		t.Fatalf("discover failed: %v %s", err, diag)
	}
	raw, err := os.ReadFile(filepath.Join(j.root, "profile.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{target, feedKey, observed, pin, "https://files.example.org/app-1.7.msi", fmt.Sprintf("sha256:%x", sha256.Sum256(raw))} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %s", want, out)
		}
	}
}

func TestDiscoveryProfileRejects(t *testing.T) {
	for name, expr := range map[string]string{
		"unknown function":      `network.get(final_url)`,
		"over cost":             `lists.range(500).map(n,{"version":string(n+1)})`,
		"undeclared target":     `[{"version":"1","artifacts":{"unknown":{}}}]`,
		"two locators":          `doc.rows`,
		"malformed tail":        `[{"version":"2"},{}]`,
		"conflicting duplicate": `[{"version":"1","current":true},{"version":"1"}]`,
		"invalid digest":        `[{"version":"1","artifacts":{"msi-x64":{"digest":{"encoding":"hex","algorithm":"sha256","value":"zz"}}}}]`,
		"unknown field":         `[{"version":"1","other":true}]`,
		"invalid scheme":        `[{"version":"v2"}]`,
		"header":                `[{"version":headers.Authorization}]`,
		"multiple current":      `[{"version":"1","current":true},{"version":"2","current":true}]`,
		"too many candidates":   `lists.range(9).map(n,{"version":string(n)})`,
	} {
		t.Run(name, func(t *testing.T) {
			j := newReplay(t)
			j.feed["discover"].(map[string]any)["select"] = expr
			j.pages[endpoint].(map[string]any)["headers"] = map[string]string{
				"Authorization": "987654321",
			}
			if name == "two locators" {
				j.pages[endpoint].(map[string]any)["body"] = []any{}
				j.feed["discover"].(map[string]any)["select"] = "doc"
				j.pages[endpoint].(map[string]any)["body"] = []any{
					map[string]any{
						"version": "1",
						"artifacts": map[string]any{
							"msi-x64": map[string]string{"url": "https://files.example.org/other"},
						},
					},
				}
			}
			out, diag, err := j.run(t)
			if err == nil || strings.Contains(out, "msi-x64") ||
				strings.Contains(fmt.Sprint(out, diag, err), "987654321") {
				t.Fatalf("expected clean rejection, got %.150s %s %v", out, diag, err)
			}
		})
	}
}

func (j replayJob) rows(rows ...map[string]any) {
	j.pages[endpoint] = map[string]any{"body": map[string]any{"rows": rows}}
}

func (j replayJob) state(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(j.root, "out", "discovery", feedKey+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestBaseline(t *testing.T) {
	for _, tc := range []struct {
		name, scheme, first, second, want string
		marker                            bool
	}{
		{"newest", "dotted", "2", "10", "10", false},
		{"tie", "dotted", "1", "1.0", "", false},
		{"vendor", "opaque", "red", "zulu", "red", true},
		{"unmarked", "opaque", "blue", "red", "", false},
		{"rolling", "dotted", "101", "102", "100", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := newReplay(t)
			j.channel["version_scheme"] = tc.scheme
			j.rows(
				map[string]any{"version": tc.first, "current": tc.marker},
				map[string]any{"version": tc.second},
			)
			if tc.name == "rolling" {
				j.file["url_kind"] = "rolling"
				j.file["url"] = "https://files.example.org/current.msi"
				j.pages[endpoint].(map[string]any)["served"] = map[string]string{"msi-x64": "100"}
			}
			out, diag, err := j.run(t)
			if tc.want == "" {
				if err == nil || strings.Contains(out, target) {
					t.Fatalf("expected no baseline, got %s %v", out, err)
				}
				return
			}
			if err != nil || strings.Count(out, `"target"`) != 1 ||
				!strings.Contains(out, `"version":"`+tc.want+`"`) {
				t.Fatalf("expected only %q, got %.220s %s %v", tc.want, out, diag, err)
			}
			if tc.marker &&
				(!strings.Contains(out, `"current":true`) || !strings.Contains(out, observed)) {
				t.Fatal(out)
			}
			if !bytes.Contains(j.state(t), []byte(`"cursor":{"`+target+`":"`+tc.want+`"}`)) {
				t.Fatal("wrong cursor")
			}
			if tc.name != "newest" {
				return
			}
			j.rows(
				map[string]any{"version": "3"},
				map[string]any{"version": "10"},
				map[string]any{"version": "12"},
				map[string]any{"version": "11"},
			)
			out, _, err = j.run(t)
			if err != nil || strings.Count(out, `"target"`) != 2 ||
				!strings.Contains(out, `"version":"11"`) ||
				!strings.Contains(out, `"version":"12"`) {
				t.Fatalf("expected 11 and 12 after restart: %s %v", out, err)
			}
			state := j.state(t)
			j.rows([]map[string]any{}...)
			_, diag, err = j.run(t)
			if err != nil || !strings.Contains(diag, "empty") || !bytes.Equal(state, j.state(t)) {
				t.Fatalf("empty feed changed state or lacked diagnostic: %s %v", diag, err)
			}
		})
	}
}

func TestFeedIsolation(t *testing.T) {
	for _, failure := range []string{"redirect", "too large", "invalid page", "header size", "partial page", "malformed tail", "pagination budget", "redirect budget", "unapproved origin", "private download", "credential", "unapproved host"} {
		t.Run(failure, func(t *testing.T) {
			j := newReplay(t)
			if _, _, err := j.run(t); err != nil {
				t.Fatal(err)
			}
			var saved map[string]any
			if err := json.Unmarshal(j.state(t), &saved); err != nil {
				t.Fatal(err)
			}
			saved["pending"] = saved["candidates"]
			writeFixture(t, j.root, "out/discovery/"+feedKey+".json", saved)
			before := j.state(t)
			second := map[string]any{
				"id":       "second",
				"platform": "windows",
				"discover": map[string]any{
					"strategy": "json",
					"url":      endpoint + "/other",
					"select":   "doc.rows",
				},
				"artifacts": []any{
					map[string]any{
						"id":       "other",
						"arch":     "arm64",
						"type":     "msi",
						"scope":    "machine",
						"url_kind": "versioned",
						"url":      "https://files.example.org/second-{version}.msi",
					},
				},
			}
			j.channel["feeds"] = []any{j.feed, second}
			j.rows(map[string]any{"version": "2"})
			page := j.pages[endpoint].(map[string]any)
			page["headers"] = map[string]string{"Authorization": "secret-value"}
			j.pages[endpoint+"/other"] = map[string]any{
				"body": map[string]any{"rows": []any{map[string]string{"version": "9"}}},
			}
			switch failure {
			case "redirect":
				j.pages[endpoint] = map[string]any{
					"redirect": "https://bad.example.org/secret-value",
				}
				j.pages["https://bad.example.org/secret-value"] = page
			case "too large":
				page["body"].(map[string]any)["extra"] = strings.Repeat("x", 2100)
			case "invalid page":
				page["next"] = true
			case "header size":
				page["headers"] = map[string]string{"Authorization": strings.Repeat("x", 2200)}
			case "partial page":
				page["next"] = endpoint + "/missing"
			case "malformed tail":
				j.rows(map[string]any{"version": "3"}, map[string]any{})
			case "pagination budget":
				page["next"] = endpoint
			case "redirect budget":
				j.pages[endpoint] = map[string]any{"redirect": endpoint}
			case "unapproved origin":
				j.feed["discover"].(map[string]any)["url"] = "https://files.example.org/feed"
				j.pages["https://files.example.org/feed"] = page
			default:
				delete(j.file, "url")
				address := map[string]string{"private download": "https://127.0.0.1/test", "credential": "https://files.example.org/a?token=secret-value", "unapproved host": "https://bad.example.org/test"}[failure]
				if failure == "private download" {
					j.product["platforms"].(map[string]any)["windows"].(map[string]any)["download_hosts"] = []string{
						"127.0.0.1",
						"files.example.org",
					}
				}
				j.rows(
					map[string]any{
						"version":   "2",
						"artifacts": map[string]any{"msi-x64": map[string]string{"url": address}},
					},
				)
			}
			out, diag, err := j.run(t)
			if err == nil || !strings.Contains(err.Error(), feedKey) ||
				!strings.Contains(out, "/windows/second") ||
				strings.Contains(fmt.Sprint(err, out, diag), "secret-value") ||
				!bytes.Equal(before, j.state(t)) {
				t.Fatalf(
					"expected isolated failure and retained state, got %.180s %s %v",
					out,
					diag,
					err,
				)
			}
		})
	}
}

func TestDiscoveryProfileSelection(t *testing.T) {
	j := newReplay(t)
	s := j.feed["discover"].(map[string]any)
	s["params"] = map[string]string{"locale": "en-US", "os": "windows"}
	s["select"] = `doc.rows.filter(r,r.locale==params.locale && r.os==params.os).map(r,{"version":r.tag})`
	j.rows(
		map[string]any{"locale": "de-DE", "os": "windows", "tag": "99"},
		map[string]any{"locale": "en-US", "os": "windows", "tag": "build7"},
	)
	out, _, err := j.run(t)
	if err != nil || !strings.Contains(out, `"version":"1.7"`) ||
		!strings.Contains(out, "build7") ||
		strings.Contains(out, "99.msi") {
		t.Fatalf("wrong mapped variant: %s %v", out, err)
	}
	s["params"].(map[string]string)["locale"] = "de-DE"
	if _, _, err = j.run(t); err == nil {
		t.Fatal("accepted unreviewed variant")
	}
}

func TestBaselinePending(t *testing.T) {
	j := newReplay(t)
	_, _, err := j.run(t)
	if err != nil {
		t.Fatal(err)
	}
	check := func(versions ...string) {
		t.Helper()
		var state struct {
			Pending []struct {
				Version string `json:"version"`
			} `json:"pending"`
		}
		if err := json.Unmarshal(
			j.state(t),
			&state,
		); err != nil ||
			len(state.Pending) != len(versions) {
			t.Fatalf("expected pending %v, got %v %v", versions, state, err)
		}
		for i, v := range versions {
			if state.Pending[i].Version != v {
				t.Fatal(state)
			}
		}
	}
	check("1.7")
	j.rows(map[string]any{"version": "1.7"}, map[string]any{"version": "2"})
	if _, _, err = j.run(t); err != nil {
		t.Fatal(err)
	}
	check("1.7", "2")
	j.rows(map[string]any{"version": "2"})
	if _, _, err = j.run(t); err != nil {
		t.Fatal(err)
	}
	check("2")
}

func TestDiscoveryProfilePages(t *testing.T) {
	j := newReplay(t)
	j.pages[endpoint] = map[string]any{"redirect": endpoint + "/start"}
	j.pages[endpoint+"/start"] = map[string]any{
		"next": endpoint + "?page=2",
		"body": map[string]any{"rows": []any{map[string]string{"version": "5"}}},
	}
	j.pages[endpoint+"?page=2"] = map[string]any{
		"body": map[string]any{"rows": []any{map[string]string{"version": "10"}}},
	}
	out, _, err := j.run(t, "--format", "table")
	if err != nil || !strings.Contains(out, target+"\t10\t") || strings.Contains(out, "app-5.msi") {
		t.Fatalf("bad paginated table: %q %v", out, err)
	}
}

func TestDiscoveryProfileBoundaries(t *testing.T) {
	for name, expr := range map[string]string{
		"null current":  `[{"version":"1","current":null}]`,
		"null artifact": `[{"version":"1","artifacts":{"msi-x64":null}}]`,
		"wrong shape":   `{"version":"1"}`,
		"budget":        `doc.rows.map(r,{"version":r.version})`,
		"placeholder":   `[{"version":"../outside"}]`,
	} {
		t.Run(name, func(t *testing.T) {
			j := newReplay(t)
			j.feed["discover"].(map[string]any)["select"] = expr
			if name == "budget" {
				j.profile["limits"].(map[string]int)["cost"] = 1
			}
			if name == "placeholder" {
				j.channel["version_scheme"] = "opaque"
				j.rows(map[string]any{"version": "../outside", "current": true})
				j.feed["discover"].(map[string]any)["select"] = "doc.rows"
			}
			if out, _, err := j.run(t); err == nil {
				t.Fatalf("expected rejection: %.170s", out)
			}
		})
	}
}

func TestBaselineCorruptCursor(t *testing.T) {
	j := newReplay(t)
	writeFixture(t, j.root, "out/discovery/"+feedKey+".json", map[string]any{})
	if _, _, err := j.run(t); err == nil {
		t.Fatal("missing cursor was silently replaced")
	}
}

func TestSourceListManifest(t *testing.T) {
	j := newReplay(t)
	j.feed["discover"] = map[string]any{
		"strategy": "github",
		"params":   map[string]string{"repo": "example/app"},
	}
	if _, _, err := j.run(t); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("expected unavailable strategy, got %v", err)
	}
}
