package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/deploymenttheory/open-app-update-engine/internal/collection"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

func TestMacNative(t *testing.T) {
	j, job := inspectionFixture(t, "macos")
	pkg := filepath.Join(t.TempDir(), "inert.pkg")
	cmd := exec.CommandContext(
		t.Context(),
		"/usr/bin/pkgbuild",
		"--nopayload",
		"--identifier",
		"org.example.demo",
		"--version",
		"1.7",
		pkg,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("inert PKG: %v %s", err, out)
	}
	raw, err := os.ReadFile(pkg)
	if err != nil {
		t.Fatal(err)
	}
	prepareInspection(t, j, job, raw)
	out, err := stage(t, j, job, nil, "inspect")
	var got collection.Observation
	if err != nil || json.Unmarshal([]byte(out), &got) != nil || got.Status != "hold" ||
		got.Metadata == nil {
		t.Fatalf("expected unsigned package observation: %v %s", err, out)
	}
	if got.Metadata.PackageVersion != "1.7" || len(got.Metadata.Evidence) != 3 {
		t.Fatal(out)
	}
	var ev registry.Evidence
	if json.Unmarshal(got.Metadata.Evidence[0], &ev) != nil || ev.Result != "fail" ||
		ev.Signature == nil ||
		ev.Signature.Valid {
		t.Fatalf("expected failed signature: %s", out)
	}
	assertClean(t)
}
