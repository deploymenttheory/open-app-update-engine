package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidate(t *testing.T) {
	cleanConfigEnv(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "vendor", "app.yaml")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	invoke := func(content string, success bool) {
		t.Helper()
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		err := run([]string{"validate", "--products", dir}, &stdout, &stderr)
		if success {
			var got struct {
				Products []string `json:"products"`
			}
			if err != nil || json.Unmarshal(stdout.Bytes(), &got) != nil ||
				len(got.Products) != 1 ||
				got.Products[0] != "vendor/app" {
				t.Fatalf("valid product: %v, stdout=%q", err, &stdout)
			}
		} else if err == nil || stdout.Len() != 0 || !strings.Contains(err.Error(), "app.yaml") {
			t.Fatalf("bad product: %v, stdout=%q", err, &stdout)
		}
	}
	const product = "schema: appupdateregistry/v0\nkind: Product\nid: vendor/app\nlifecycle: moved\nmoved_to: vendor/new\n"
	invoke(product, true)
	invoke(product+"kind: Product\n", false)
	invoke(strings.Replace(product, "vendor/new", "INVALID", 1), false)
}
