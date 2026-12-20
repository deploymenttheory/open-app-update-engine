package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

func inspectionFixture(t *testing.T, platform string) (replayJob, map[string]any) {
	t.Helper()
	j, job := jobFixture(t)
	if platform == "macos" {
		j.product["platforms"] = map[string]any{"macos": map[string]any{
			"identity": map[string]any{
				"bundle_ids": []string{"org.example.demo"},
				"pkg_ids":    []string{"org.example.demo"},
			},
			"signing": map[string]any{
				"method":    "developer_id",
				"team_ids":  []string{"AB12345678"},
				"notarized": true,
			},
			"download_hosts": []string{"files.example.org"},
		}}
		j.feed["platform"] = "macos"
		j.file["type"] = "pkg"
		j.file["id"] = "pkg"
		j.file["arch"] = "universal"
		j.file["url"] = "https://files.example.org/app-{version}.pkg"
		claim := job["claims"].([]map[string]any)[0]
		claim["arch"] = "universal"
		claim["target"] = "vendor/app/stable/macos/pkg"
		claim["url"] = "https://files.example.org/app-1.7.pkg"
	}
	return j, job
}

func prepareInspection(t *testing.T, j replayJob, job map[string]any, body []byte) string {
	t.Helper()
	raw, err := json.Marshal(j.product)
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := registry.Validate(raw)
	if err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(canonical))
	writeFixture(t, j.root, "products/vendor/app.json", j.product)
	token := "registryctl-" + strings.Repeat("A", 26)
	path := filepath.Join(os.Getenv("RUNNER_TEMP"), token)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, j.root, "out/inspect.json", map[string]any{
		"ticket":  token,
		"expires": "2099-01-01T00:00:00Z",
		"observation": map[string]any{
			"job":                     job,
			"size":                    len(body),
			"sha256":                  fmt.Sprintf("%x", sha256.Sum256(body)),
			"product_manifest_sha256": digest,
		},
	})
	return digest
}

func assertClean(t *testing.T) {
	t.Helper()
	files, err := os.ReadDir(os.Getenv("RUNNER_TEMP"))
	if err != nil || len(files) != 0 {
		t.Fatalf("staged bytes left %v %v", files, err)
	}
}

func checkBadHandoff(t *testing.T, platform string) {
	t.Helper()
	for _, mode := range []string{"bytes", "manifest"} {
		t.Run(mode, func(t *testing.T) {
			j, job := inspectionFixture(t, platform)
			prepareInspection(t, j, job, []byte("abc"))
			if mode == "bytes" {
				if err := os.WriteFile(
					filepath.Join(os.Getenv("RUNNER_TEMP"), "registryctl-"+strings.Repeat("A", 26)),
					[]byte("xyz"),
					0o600,
				); err != nil {
					t.Fatal(err)
				}
			} else {
				j.product["name"] = "Different reviewed product"
			}
			out, err := stage(t, j, job, nil, "inspect")
			if err == nil || out != "" {
				t.Fatalf("invalid handoff accepted: %s %v", out, err)
			}
			assertClean(t)
		})
	}
}
