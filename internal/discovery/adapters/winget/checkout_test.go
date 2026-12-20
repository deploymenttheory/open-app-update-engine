package winget

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
)

func TestWinGetPinnedCheckout(t *testing.T) {
	source := t.TempDir()
	repo, err := git.PlainInit(source, false)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	dir := "manifests/e/Example/Editor/1.7"
	if err := os.MkdirAll(filepath.Join(source, dir), 0o700); err != nil {
		t.Fatal(err)
	}
	put := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(source, dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, e := tree.Add(dir + "/" + name); e != nil {
			t.Fatal(e)
		}
	}
	publish := func(tag string) string {
		t.Helper()
		put("Example.Editor.yaml", "PackageIdentifier: Example.Editor\nPackageVersion: '1.7'\n")
		put(
			"Example.Editor.installer.yaml",
			"PackageIdentifier: Example.Editor\nPackageVersion: '1.7'\nManifestType: installer\nScope: machine\nInstallerType: msi\nInstallerLocale: en-US\nInstallers:\n- Architecture: x64\n  InstallerUrl: https://files.example.org/"+tag+".msi\n  InstallerSha256: "+strings.Repeat(
				"a",
				64,
			)+"\n- Architecture: arm64\n  InstallerUrl: https://files.example.org/"+tag+"-arm.msi\n  InstallerSha256: "+strings.Repeat(
				"b",
				64,
			)+"\n",
		)
		h, e := tree.Commit(
			tag,
			&git.CommitOptions{
				Author: &object.Signature{
					Name:  "Tests",
					Email: "tests@example.org",
					When:  time.Unix(1700000000, 0),
				},
			},
		)
		if e != nil {
			t.Fatal(e)
		}
		return h.String()
	}
	before := publish("first")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	s, err := checkout(ctx, source, 1<<16)
	if err != nil {
		t.Fatal(err)
	}
	path := s.dir
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	for _, arch := range []string{"x64", "arm64"} {
		c, e := s.Lookup(
			ctx,
			Query{ID: "Example.Editor", Scope: "machine", Type: "msi", Arch: arch, Locale: "en-US"},
		)
		if e != nil || c.Commit != before || !strings.Contains(c.URL, "/first") {
			t.Fatalf("expected original claim, got %+v %v", c, e)
		}
		if arch == "x64" && publish("second") == before {
			t.Fatal("upstream did not advance")
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("checkout left behind: %v", err)
	}
}
