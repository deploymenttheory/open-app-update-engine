package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

func TestAppendObservations(t *testing.T) {
	j, v, w := compareFixture(t)
	t.Setenv("RUNNER_TEMP", t.TempDir())
	collect := func(body, pin string) map[string]any {
		t.Helper()
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		var claim map[string]any
		if err = json.Unmarshal(raw, &claim); err != nil {
			t.Fatal(err)
		}
		job := map[string]any{
			"schema":  "artifact/v1",
			"run":     "offline",
			"commit":  strings.Repeat("a", 40),
			"profile": v.Profile,
			"claims":  []map[string]any{claim},
		}
		if pin != "" {
			job["pins"] = map[string]string{"102": pin}
		}
		out, err := stage(t, j, job, artifactRT(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode:    200,
				Body:          io.NopCloser(strings.NewReader(body)),
				ContentLength: 3,
				Request:       r,
			}, nil
		}), "collect")
		if err != nil {
			t.Fatal(err)
		}
		var obs map[string]any
		if err = json.Unmarshal([]byte(out), &obs); err != nil {
			t.Fatal(err)
		}
		obs["availability"].(map[string]any)["at"] = observed
		return obs
	}
	obs := collect("abc", "")
	var err error
	key := registry.ReleaseKey{Product: "vendor/app", Channel: "stable", Version: "102"}
	dir := filepath.Join(j.root, "workspace")
	runBatch := func(rev, held int) error {
		report := compareOutput(t, j, v, "json", map[string]any{"catalogue": "winget", "claim": w})
		writeFixture(
			t,
			j.root,
			"batch.json",
			map[string]any{
				"schema": "append/v1",
				"key":    key,
				"at":     observed,
				"items": []any{
					map[string]any{"observation": obs, "comparison": json.RawMessage(report)},
				},
			},
		)
		var result bytes.Buffer
		err := run(
			[]string{
				"append",
				"--products",
				filepath.Join(j.root, "products"),
				"--profile",
				filepath.Join(j.root, "profile.json"),
				"--input",
				filepath.Join(j.root, "batch.json"),
				"--output",
				dir,
			},
			&result,
			io.Discard,
		)
		if err == nil &&
			result.String() != fmt.Sprintf(
				`{"revision":%d,"held":%d,"pending":0}`+"\n",
				rev,
				held,
			) {
			t.Fatalf("summary %s", result.String())
		}
		return err
	}
	wd := *w.Digest
	w.Digest = &wd
	w.Digest.Value = strings.Repeat("c", 64)
	if err = runBatch(0, 1); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(dir, "records")); !os.IsNotExist(err) {
		t.Fatal("comparison hold leaked into records")
	}
	w.Digest.Value = abc
	if err = runBatch(1, 0); err != nil {
		t.Fatal(err)
	}
	snapshot, err := registry.ReadSnapshot(dir)
	if err != nil {
		t.Fatal(err)
	}
	a, ok := snapshot.Resolve(key, 1, "windows", "msi-x64", abc)
	if !ok || len(a.Sources) != 2 || a.Sources[0].Source != "feed" ||
		a.Sources[1].Source != "winget" ||
		a.Sources[1].Digest == nil ||
		string(a.Sources[1].Digest.Value) != abc ||
		a.FeedID != "manual-windows" {
		t.Fatalf("lost provenance: %+v", a)
	}
	obs["version"] = "103"
	if err = runBatch(1, 0); err == nil {
		t.Fatal("accepted wrong version")
	}
	fresh := fmt.Sprintf("%x", sha256.Sum256([]byte("def")))
	v.Digest.Value = fresh
	w.Digest.Value = fresh
	obs = collect("def", abc)
	if obs["status"] != "hold" {
		t.Fatal("expected collect to hold a pin mismatch")
	}
	if err = runBatch(1, 1); err != nil {
		t.Fatal(err)
	}
	writeFixture(
		t,
		dir,
		"reviews/replacements.json",
		[]map[string]string{
			{
				"reviewer":   "operator",
				"reference":  "ticket/7",
				"product":    "vendor/app",
				"channel":    "stable",
				"version":    "102",
				"target":     target,
				"old_sha256": abc,
				"new_sha256": fresh,
			},
		},
	)
	if err = runBatch(2, 0); err != nil {
		t.Fatal(err)
	}
}
