package registry

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	december   = "2026-12-31T23:59:59Z"
	january    = "2027-01-01T00:00:01Z"
	original   = "records/2026/releases/example/editor/stable/1.2/r1.json"
	nextRecord = "records/2027/releases/example/editor/stable/1.2/r2.json"
	editor     = `{"schema":"appupdateregistry/v0","kind":"Product","id":"example/editor","type":"app",
 "name":"Editor","vendor":{"name":"Example"},"access":"public","lifecycle":"active",
 "platforms":{"windows":{"identity":{"arp":[{"name":"Editor"}]},
 "signing":{"method":"authenticode","signers":[{"subject_o":"Example"}]},"download_hosts":["files.example.org"]}},
 "channels":[{"id":"stable","track":"stable","version_scheme":"dotted","feeds":[{"id":"main","platform":"windows",
 "discover":{"strategy":"json","url":"https://files.example.org/feed","select":"doc.rows"},
 "artifacts":[{"id":"msi-x64","arch":"x64","type":"msi","scope":"machine","url_kind":"versioned","url":"https://files.example.org/x64-{version}.msi"},
 {"id":"msi-arm64","arch":"arm64","type":"msi","scope":"machine","url_kind":"versioned","url":"https://files.example.org/arm64-{version}.msi"}]}]}]}`
)

func sampleBatch(t *testing.T, arch, letter, at string) Batch {
	t.Helper()
	manifest, err := Validate([]byte(editor))
	if err != nil {
		t.Fatal(err)
	}
	url, kind := HTTPS("https://files.example.org/"+arch+"-1.2.msi"), "versioned"
	a := Artifact{
		ID: Slug(
			"msi-" + arch,
		),
		Arch:                  Arch(arch),
		Type:                  "msi",
		Scope:                 "machine",
		Platform:              "windows",
		FeedID:                "main",
		URL:                   &url,
		URLKind:               &kind,
		FirstSeen:             UTC(at),
		ProductManifestSHA256: SHA256(fmt.Sprintf("%x", sha256.Sum256(manifest))),
		Digests:               Digests{SHA256: SHA256(strings.Repeat(letter, 64))},
		DigestOrigin:          "computed",
		VersionBinding: VersionBinding{
			Method: "versioned_reference",
			Ref:    Text(url),
		},
		Installs: []Install{},
		Sources:  []SourceStatement{{Source: "feed", Ref: "main", SeenAt: UTC(at)}},
	}
	return Batch{
		Key:      ReleaseKey{"example/editor", "stable", "1.2"},
		At:       UTC(at),
		Manifest: []byte(editor),
		Items:    []Admission{{Status: "bound", Artifact: a}},
	}
}

func stored(t *testing.T, dir, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestLateRevision(t *testing.T) {
	dir := t.TempDir()
	first := sampleBatch(t, "x64", "a", december)
	late := sampleBatch(t, "arm64", "b", january)
	if _, err := AppendRelease(t.Context(), dir, first); err != nil {
		t.Fatal(err)
	}
	before := stored(t, dir, original)
	canonical, err := Validate(before)
	if err != nil || !bytes.Equal(before, canonical) {
		t.Fatalf("original not canonical: %v", err)
	}
	for _, b := range []Batch{late, late, first} {
		if _, err = AppendRelease(t.Context(), dir, b); err != nil {
			t.Fatal(err)
		}
	}
	s, err := ReadSnapshot(dir)
	if err != nil {
		t.Fatal(err)
	}
	chain := s.Releases[first.Key]
	if len(chain) != 2 || len(chain[0].Artifacts) != 1 || len(chain[1].Artifacts) != 2 {
		t.Fatalf("incomplete chain %+v", chain)
	}
	latest := chain[1]
	rev := latest.Revision
	if rev.Reason != "artifact_added" || rev.Number != 2 || rev.At != january ||
		rev.PreviousSHA256 == nil ||
		string(*rev.PreviousSHA256) != fmt.Sprintf("%x", sha256.Sum256(before)) ||
		latest.FirstSeen != december ||
		!bytes.Equal(stored(t, dir, original), before) {
		t.Fatalf("bad revision %+v", latest)
	}
	seen := map[Slug]UTC{}
	for _, a := range latest.Artifacts {
		seen[a.ID] = a.FirstSeen
	}
	if seen["msi-x64"] != december || seen["msi-arm64"] != january {
		t.Fatalf("bad first observations %v", seen)
	}
	manifest, err := Validate([]byte(editor))
	if err != nil ||
		!bytes.Equal(
			stored(t, dir, fmt.Sprintf("records/2026/manifests/%x.json", sha256.Sum256(manifest))),
			manifest,
		) {
		t.Fatal("missing canonical manifest")
	}
	if _, err = Validate(stored(t, dir, nextRecord)); err != nil {
		t.Fatal(err)
	}
}

func place(t *testing.T, dir, name string, data []byte) {
	t.Helper()
	file := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestReplacementPin(t *testing.T) {
	dir := t.TempDir()
	first := sampleBatch(t, "x64", "a", december)
	change := sampleBatch(t, "x64", "c", january)
	old := SHA256(strings.Repeat("a", 64))
	fresh := SHA256(strings.Repeat("c", 64))
	if _, err := AppendRelease(t.Context(), dir, first); err != nil {
		t.Fatal(err)
	}
	before := stored(t, dir, original)
	const review = `[{"reviewer":"maintainer","reference":"review/123","product":"example/editor","channel":"stable","version":"1.2","target":"example/editor/stable/windows/msi-x64","old_sha256":"%s","new_sha256":"%s"}]`
	valid := fmt.Sprintf(review, old, fresh)
	for _, wrong := range []string{"[]", strings.Replace(valid, "msi-x64", "msi-arm64", 1), strings.Replace(valid, string(old), strings.Repeat("b", 64), 1), strings.Replace(valid, string(fresh), strings.Repeat("d", 64), 1), strings.Replace(valid, "maintainer", " ", 1), strings.Replace(valid, "review/123", "", 1), strings.Replace(valid, "1.2", "1.02", 1)} {
		place(t, dir, "reviews/replacements.json", []byte(wrong))
		cursor, err := AppendRelease(t.Context(), dir, change)
		if err != nil || cursor != 1 {
			t.Fatalf("unreviewed change: %v %v", cursor, err)
		}
	}
	state, err := ReadProgress(dir, first.Key)
	if err != nil || state.Cursor != 1 || len(state.Held) != 1 {
		t.Fatalf("review hold lost: %+v %v", state, err)
	}
	if _, err := os.Stat(filepath.Join(dir, nextRecord)); !os.IsNotExist(err) {
		t.Fatal("unexpected replacement")
	}
	place(t, dir, "reviews/replacements.json", []byte(valid))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = AppendRelease(ctx, dir, change); !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupted write: %v", err)
	}
	state, err = ReadProgress(dir, first.Key)
	if err != nil || state.Cursor != 1 || len(state.Pending) != 1 {
		t.Fatalf("pending work lost: %+v %v", state, err)
	}
	prior, err := ReadSnapshot(dir)
	if err != nil || len(prior.Releases[first.Key]) != 1 ||
		!bytes.Equal(stored(t, dir, original), before) {
		t.Fatal("partial revision")
	}
	if n, err := AppendRelease(t.Context(), dir, change); err != nil || n != 2 {
		t.Fatalf("approved revision = %d, %v", n, err)
	}
	if _, err = AppendRelease(t.Context(), dir, first); err != nil {
		t.Fatal(err)
	}
	state, err = ReadProgress(dir, first.Key)
	if err != nil || state.Cursor != 2 || len(state.Pending)+len(state.Held) != 0 {
		t.Fatalf("stale work: %+v %v", state, err)
	}
	s, err := ReadSnapshot(dir)
	if err != nil {
		t.Fatal(err)
	}
	chain := s.Releases[first.Key]
	if len(chain) != 2 || chain[1].Revision.Reason != "artifact_replaced" ||
		chain[1].Artifacts[0].Digests.SHA256 != fresh ||
		chain[1].Artifacts[0].FirstSeen != january ||
		!bytes.Equal(before, stored(t, dir, original)) {
		t.Fatal("incorrect replacement")
	}
	if a, ok := s.Resolve(first.Key, 1, "windows", "msi-x64", old); !ok || a.FirstSeen != december {
		t.Fatal("old pin unavailable")
	}
	if _, ok := s.Resolve(first.Key, 2, "windows", "msi-x64", old); ok {
		t.Fatal("wrong digest resolved")
	}
	if _, ok := s.Resolve(first.Key, 3, "windows", "msi-x64", fresh); ok {
		t.Fatal("incorrect revision resolved")
	}
	after := stored(t, dir, nextRecord)
	t.Run("broken link", func(t *testing.T) {
		bad := bytes.Replace(
			after,
			fmt.Appendf(nil, "%x", sha256.Sum256(before)),
			[]byte(strings.Repeat("d", 64)),
			1,
		)
		place(t, dir, nextRecord, bad)
		t.Cleanup(func() { place(t, dir, nextRecord, after) })
		if _, err := ReadSnapshot(dir); err == nil {
			t.Fatal("accepted wrong predecessor digest")
		}
	})
	t.Run("gap", func(t *testing.T) {
		if err := os.Remove(filepath.Join(dir, original)); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { place(t, dir, original, before) })
		if _, err := ReadSnapshot(dir); err == nil {
			t.Fatal("accepted missing r1")
		}
	})
	t.Run("fork", func(t *testing.T) {
		place(
			t,
			dir,
			strings.Replace(nextRecord, "2027", "2028", 1),
			bytes.ReplaceAll(after, []byte(january), []byte("2028-01-01T00:00:01Z")),
		)
		if _, err := ReadSnapshot(dir); err == nil {
			t.Fatal("accepted two successors")
		}
	})
}

func TestConcurrentAdmissions(t *testing.T) {
	dir := t.TempDir()
	x := sampleBatch(t, "x64", "a", december)
	arm := sampleBatch(t, "arm64", "b", december)
	errorsOut := make(chan error, 2)
	for _, b := range []Batch{x, arm} {
		go func() { _, err := AppendRelease(t.Context(), dir, b); errorsOut <- err }()
	}
	for range 2 {
		if err := <-errorsOut; err != nil {
			t.Error(err)
		}
	}
	s, err := ReadSnapshot(dir)
	chain := s.Releases[x.Key]
	if err != nil || len(chain) != 2 || len(chain[1].Artifacts) != 2 {
		t.Fatalf("lost concurrent arrival %v %v", chain, err)
	}
}

func TestAdmissionIntegrity(t *testing.T) {
	for name, change := range map[string]func(*Batch){
		"manifest":       func(b *Batch) { b.Manifest = bytes.ReplaceAll(b.Manifest, []byte("Editor"), []byte("Other")) },
		"feed":           func(b *Batch) { b.Items[0].Artifact.FeedID = "unknown" },
		"target":         func(b *Batch) { b.Items[0].Artifact.Arch = "arm64" },
		"duplicate":      func(b *Batch) { b.Items = append(b.Items, b.Items[0]) },
		"version":        func(b *Batch) { b.Key.Version = "v1" },
		"unknown status": func(b *Batch) { b.Items[0].Status = "accepted" },
		"future":         func(b *Batch) { b.Items[0].Artifact.FirstSeen = january },
	} {
		t.Run(name, func(t *testing.T) {
			b := sampleBatch(t, "x64", "a", december)
			change(&b)
			if _, err := AppendRelease(t.Context(), t.TempDir(), b); err == nil {
				t.Fatal("accepted inconsistent batch")
			}
		})
	}
	dir := t.TempDir()
	b := sampleBatch(t, "x64", "a", december)
	if _, err := AppendRelease(t.Context(), dir, b); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(
		filepath.Join(
			dir,
			"records/2026/manifests",
			string(b.Items[0].Artifact.ProductManifestSHA256)+".json",
		),
	); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadSnapshot(dir); err == nil {
		t.Fatal("missing manifest accepted")
	}
}

func TestRetainDigest(t *testing.T) {
	dir := t.TempDir()
	first := sampleBatch(t, "x64", "a", december)
	if _, err := AppendRelease(t.Context(), dir, first); err != nil {
		t.Fatal(err)
	}
	// v0 permits additional lowercase hexadecimal digests alongside sha256.
	raw := bytes.Replace(
		stored(t, dir, original),
		[]byte(`"digests":{`),
		[]byte(`"digests":{"sha512":"`+strings.Repeat("f", 128)+`",`),
		1,
	)
	canonical, err := Validate(raw)
	if err != nil {
		t.Fatal(err)
	}
	place(t, dir, original, canonical)
	if _, err = AppendRelease(t.Context(), dir, sampleBatch(t, "arm64", "b", january)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(stored(t, dir, nextRecord), []byte(strings.Repeat("f", 128))) {
		t.Fatal("lost historic digest")
	}
}
