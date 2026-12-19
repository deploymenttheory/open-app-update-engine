package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	releases = "https://api.github.com/repos/PowerShell/PowerShell/releases?per_page=30&page=1"
	pageTwo  = "https://api.github.com/repos/PowerShell/PowerShell/releases?per_page=30&page=2"
	pkg      = "powershell-7.6.0-osx-arm64.pkg"
	msi      = "PowerShell-7.6.0-win-x64.msi"
)

func releaseJob(t *testing.T, dir, mode string) (string, string, error) {
	t.Helper()
	body := "### SHA256 Hashes\r\n- " + pkg + "\r\n  - " + strings.Repeat(
		"a",
		64,
	) + "\r\n- " + msi + "\r\n  - " + strings.Repeat(
		"b",
		64,
	)
	if mode == "missing" {
		body = "### Release notes"
	}
	if mode == "duplicate" {
		body += "\n- " + msi + "\n  - " + strings.Repeat("c", 64)
	}
	asset := func(name string) map[string]any {
		return map[string]any{
			"name":                 name,
			"browser_download_url": "https://github.com/PowerShell/PowerShell/releases/download/v7.6.0/" + name,
			"digest":               "sha256:" + strings.Repeat("d", 64),
		}
	}
	assets := []any{
		asset(pkg),
		asset(msi),
		asset("PowerShell-7.6.0-win-x64.zip"),
		asset("powershell-7.6.0-lts-osx-arm64.pkg"),
	}
	if mode == "ambiguous" {
		assets = append(assets, asset(msi))
	}
	entry := func(id int, tag string, draft, pre bool) map[string]any {
		return map[string]any{
			"id":         id,
			"draft":      draft,
			"prerelease": pre,
			"tag_name":   tag,
			"assets":     assets,
			"body":       body,
		}
	}
	pages := map[string]any{
		releases: map[string]any{
			"headers": map[string]string{"Authorization": "private-sentinel"},
			"next":    pageTwo,
			"body": []any{
				entry(42, "v7.6.0", false, false),
				entry(43, "v7.6.0", false, true),
				entry(44, "v7.6.0", true, false),
			},
		},
	}
	if mode != "partial" {
		pages[pageTwo] = map[string]any{"body": []any{entry(45, "v7.7.0-preview.2", false, true)}}
	}
	writeFixture(t, dir, "github.json", map[string]any{"seen_at": observed, "pages": pages})
	var out, diag bytes.Buffer
	err := run(
		[]string{
			"discover",
			"--source",
			"github",
			"--products",
			"testdata/powershell",
			"--fixture",
			filepath.Join(dir, "github.json"),
			"--output",
			filepath.Join(dir, "out"),
			"--profile",
			"../../profiles/pilot.json",
		},
		&out,
		&diag,
	)
	if strings.Contains(fmt.Sprint(err, out.String(), diag.String()), "private-sentinel") {
		t.Fatal("authentication escaped")
	}
	return out.String(), body, err
}

func TestPowerShellRelease(t *testing.T) {
	cleanConfigEnv(t)
	out, body, err := releaseJob(t, t.TempDir(), "ok")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{pkg, msi, `"version":"7.6.0"`, `"tag":"v7.6.0"`, `"release":"42"`, fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(body))), strings.Repeat("a", 64), strings.Repeat("b", 64), "sha256:" + strings.Repeat("d", 64)} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %s: %s", want, out)
		}
	}
	if strings.Count(out, `"target"`) != 2 || strings.Contains(out, ".zip") ||
		strings.Contains(out, "-lts-") {
		t.Fatal(out)
	}
	out, _, err = releaseJob(t, t.TempDir(), "missing")
	if err != nil || strings.Contains(out, `"digest":`) || !strings.Contains(out, msi) {
		t.Fatalf("missing checksum should retain versioned locator: %s %v", out, err)
	}
}

func TestReleasePagination(t *testing.T) {
	cleanConfigEnv(t)
	dir := t.TempDir()
	if _, _, err := releaseJob(t, dir, "ok"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(
		dir,
		"out/discovery/microsoft/powershell/stable/windows/powershell-windows.json",
	)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"partial", "ambiguous", "duplicate"} {
		out, _, err := releaseJob(t, dir, mode)
		if err == nil || strings.Contains(out, "powershell-windows") {
			t.Fatalf("%s accepted %s %v", mode, out, err)
		}
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatalf("cursor changed after %s", mode)
		}
	}
}

func TestGitHubSourceModes(t *testing.T) {
	cleanConfigEnv(t)
	var all, diagnostic bytes.Buffer
	if err := run([]string{"sources", "--format", "table"}, &all, &diagnostic); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ source, want string }{
		{"json", "json\tfixture\njson\tlive\n"},
		{"github", "github\tfixture\ngithub\tlive\n"},
	} {
		var out, diag bytes.Buffer
		if err := run(
			[]string{"sources", "--source", test.source, "--format", "table"},
			&out,
			&diag,
		); err != nil ||
			out.String() != test.want || !strings.Contains(all.String(), test.want) {
			t.Fatalf("sources %s: got %q, %v", test.source, out.String(), err)
		}
	}
}
