package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func cleanConfigEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"CONFIG", "PRODUCTS", "PRODUCT", "PLATFORM", "CHANNEL", "SOURCE", "OUTPUT", "FORMAT"} {
		t.Setenv("REGISTRY_"+key, "")
	}
}

func TestConfigPrecedence(t *testing.T) {
	cleanConfigEnv(t)
	file := filepath.Join(t.TempDir(), "job.yaml")
	if err := os.WriteFile(file, []byte("product: [vendor/file]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	check := func(want []string, flags ...string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if err := run(append([]string{"config"}, flags...), &stdout, &stderr); err != nil {
			t.Fatalf("config %q: %v (%s)", flags, err, stderr.String())
		}
		var got struct {
			Product []string `json:"product"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.Product == nil || !slices.Equal(got.Product, want) {
			t.Errorf("config %q: got %v, want %v", flags, got.Product, want)
		}
	}
	for range 2 {
		t.Setenv("REGISTRY_CONFIG", file)
		t.Setenv("REGISTRY_PRODUCT", "vendor/env,vendor/other")
		check([]string{"vendor/flag"}, "--product", "vendor/flag")
		check(
			[]string{"vendor/first", "vendor/second"},
			"--product",
			"vendor/first",
			"--product",
			"vendor/second",
		)
		check([]string{"vendor/env", "vendor/other"})
		t.Setenv("REGISTRY_PRODUCT", "")
		check([]string{"vendor/file"})
		t.Setenv("REGISTRY_CONFIG", "")
		check([]string{})
	}
}

func TestConfigIO(t *testing.T) {
	cleanConfigEnv(t)
	t.Setenv("REGISTRY_TOKEN", "secret-sentinel")
	binary := filepath.Join(t.TempDir(), "registryctl.exe")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", binary, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	invoke := func(success bool, flags ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), binary, append([]string{"config"}, flags...)...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		if strings.Contains(stdout.String()+stderr.String(), "secret-sentinel") {
			t.Fatal("secret disclosed")
		}
		if success {
			if err != nil || stderr.Len() != 0 {
				t.Fatalf("config %q: %v %s", flags, err, &stderr)
			}
		} else if err == nil || stdout.Len() != 0 || stderr.Len() == 0 {
			t.Fatalf(
				"expected nonzero with diagnostic only, got %v stdout=%q stderr=%q",
				err,
				&stdout,
				&stderr,
			)
		}
		return stdout.String()
	}

	out := invoke(true, "--format", "json")
	dec := json.NewDecoder(strings.NewReader(out))
	var got map[string]any
	if err := dec.Decode(&got); err != nil {
		t.Fatal(err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		t.Fatalf("expected EOF, got %v", err)
	}
	want := map[string]any{
		"config":   "",
		"products": "products",
		"product":  []any{},
		"source":   "",
		"platform": "",
		"channel":  "",
		"output":   "build",
		"format":   "json",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}

	for _, flags := range [][]string{
		{"--platform", "linux"},
		{"--source", "bogus"},
		{"--format", "xml"},
		{"--product", "../file"},
		{"--channel", "Bad Channel"},
	} {
		invoke(false, flags...)
	}

	file := filepath.Join(t.TempDir(), "job.yaml")
	for _, content := range []string{
		"unknown: secret-sentinel", "product: vendor/app", "platform: bad", "format: [json]",
		"unknown: {}", "config: secret-sentinel", "platform: macos\n---\nunknown: secret-sentinel",
	} {
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		invoke(false, "--config", file)
	}

	if err := os.WriteFile(
		file,
		[]byte(
			"products: manifests\nplatform: windows\nchannel: stable\nsource: github\noutput: file-output\n",
		),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REGISTRY_OUTPUT", "env-output")
	t.Setenv("REGISTRY_CONFIG", "does-not-exist")
	table := invoke(
		true,
		"--config",
		file,
		"--platform",
		"macos",
		"--product",
		"vendor/app",
		"--format",
		"table",
	)
	for _, row := range []string{"products manifests", "product vendor/app", "platform macos", "channel stable", "source github", "output env-output", "format table"} {
		if !strings.Contains(strings.Join(strings.Fields(table), " "), row) {
			t.Errorf("missing %q in table %q", row, table)
		}
	}
}
