package macos

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestApplePackage(t *testing.T) {
	name := filepath.Join(t.TempDir(), "inert.pkg")
	cmd := exec.CommandContext(
		t.Context(),
		"/usr/bin/pkgbuild",
		"--nopayload",
		"--identifier",
		"org.example.inert",
		"--version",
		"1.7",
		name,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("pkgbuild: %v %s", err, out)
	}
	m, err := readPackage(name)
	if err != nil || m.ID != "org.example.inert" || m.Version != "1.7" || m.Stapled {
		t.Fatalf("%+v %v", m, err)
	}
}
