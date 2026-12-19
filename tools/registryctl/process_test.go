package main

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkerProcess(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "registryctl.exe")
	build := exec.CommandContext(
		t.Context(),
		"go",
		"build",
		"-ldflags",
		"-X main.version=1.2.3",
		"-o",
		binary,
		".",
	)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	out, err := exec.CommandContext(t.Context(), binary).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "registryctl") {
		t.Fatalf("expected registryctl help on empty invocation, got %q (%v)", out, err)
	}
	for _, arg := range []string{"--nope", "missing"} {
		out, err := exec.CommandContext(t.Context(), binary, arg).Output()
		var failure *exec.ExitError
		if !errors.As(err, &failure) || len(out) != 0 ||
			!strings.Contains(string(failure.Stderr), arg) {
			t.Errorf("%s: expected nonzero with stderr only, stdout=%q err=%v", arg, out, err)
		}
	}
	out, err = exec.CommandContext(t.Context(), binary, "--version").Output()
	if err != nil || string(out) != "1.2.3\n" {
		t.Errorf("version=%q err=%v", out, err)
	}
}
