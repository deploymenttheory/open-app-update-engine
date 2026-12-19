package main

import (
	"bytes"
	"errors"
	"flag"
	"strings"
	"testing"
)

func TestRunPrintsReleaseVersion(t *testing.T) {
	version = "1.2.3"

	t.Cleanup(func() { version = "" })

	var stdout, stderr bytes.Buffer
	if err := run([]string{"-version"}, &stdout, &stderr); err != nil {
		t.Fatalf("run: %v", err)
	}

	if got, want := stdout.String(), "1.2.3\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
}

func TestRunPrintsUsageWithoutArguments(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := run(nil, &stdout, &stderr); err != nil {
		t.Fatalf("run: %v", err)
	}

	if !strings.Contains(stderr.String(), "-version") {
		t.Errorf("usage does not mention -version: %q", stderr.String())
	}
}

func TestRunRejectsUnknownFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer

	err := run([]string{"-nope"}, &stdout, &stderr)
	if err == nil || errors.Is(err, flag.ErrHelp) {
		t.Errorf("err = %v, want a parse error", err)
	}
}

func TestCurrentVersionIsNeverEmpty(t *testing.T) {
	if currentVersion() == "" {
		t.Error("currentVersion returned an empty string")
	}
}
