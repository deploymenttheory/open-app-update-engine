package publication_test

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/deploymenttheory/open-app-update-engine/internal/publication"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

func TestNoticeProjection(t *testing.T) {
	v := examples(t)
	original := decode[registry.Release](t, v["release"])
	later := original
	later.Revision.Number = 2
	key := registry.ReleaseKey{
		Product: original.Product,
		Channel: original.Channel,
		Version: original.Version,
	}
	s := registry.Snapshot{
		Releases:  map[registry.ReleaseKey][]registry.Release{key: {original, later}},
		Manifests: map[registry.SHA256][]byte{},
	}
	at := registry.UTC("2026-12-20T00:00:00Z")
	a := later.Artifacts[0]
	withdraw := v["withdrawal"]
	list, err := publication.ReviewNotices(s, at, []json.RawMessage{withdraw})
	if err != nil {
		t.Fatal(err)
	}
	other := later
	other.Product = "example/another"
	if !list.Withdrawn(later, a) || list.Withdrawn(later, later.Artifacts[1]) ||
		list.Withdrawn(other, a) {
		t.Fatal("withdrawal crossed variant or product")
	}
	replacement := a
	replacement.Digests.SHA256 = registry.SHA256(strings.Repeat("a", 64))
	if list.Withdrawn(later, replacement) {
		t.Fatal("withdrew different bytes")
	}
	active, err := publication.ReviewNotices(s, at, []json.RawMessage{v["reinstate"], withdraw})
	if err != nil || active.Withdrawn(later, a) || len(active.For(later)) != 2 {
		t.Fatal("lost reinstatement history", err)
	}
	version := decode[map[string]any](t, withdraw)
	for _, field := range []string{"revision", "platform", "artifact_id", "sha256"} {
		delete(version, field)
	}
	all, err := publication.ReviewNotices(
		s,
		at,
		[]json.RawMessage{raw(t, version), withdraw, v["reinstate"]},
	)
	if err != nil || !all.Withdrawn(later, replacement) ||
		!all.Withdrawn(later, later.Artifacts[1]) {
		t.Fatal("lost version withdrawal", err)
	}
	for _, cancel := range []json.RawMessage{v["reinstate"], bytes.ReplaceAll(v["reinstate"], []byte("google/chrome"), []byte("example/another")), bytes.ReplaceAll(v["reinstate"], []byte("review/57"), []byte("review/58"))} {
		if _, err = publication.ReviewNotices(
			s,
			at,
			[]json.RawMessage{withdraw, v["reinstate"], cancel},
		); err == nil {
			t.Fatal("accepted duplicate or invalid cancellation")
		}
	}
	old := canonical(t, v["product"])
	changed := canonical(t, bytes.ReplaceAll(old, []byte("EQHXZ8M8AV"), []byte("ABC1234567")))
	transition := bytes.ReplaceAll(
		v["transition"],
		[]byte(strings.Repeat("e", 64)),
		[]byte(digest(changed)),
	)
	s.Manifests[a.ProductManifestSHA256] = old
	if _, err = publication.ReviewNotices(s, at, []json.RawMessage{transition}); err == nil {
		t.Fatal("accepted missing signing manifest")
	}
	s.Manifests[registry.SHA256(digest(changed))] = changed
	list, err = publication.ReviewNotices(s, at, []json.RawMessage{transition})
	if err != nil || len(list.For(later)) != 1 || list.Withdrawn(later, a) ||
		!slices.Equal(old, s.Manifests[a.ProductManifestSHA256]) {
		t.Fatal("transition rewrote history", err)
	}
}

func TestNoticeProjectionLatest(t *testing.T) {
	v := examples(t)
	r := decode[registry.Release](t, v["release"])
	build := func(version registry.Text, a registry.Artifact, flags ...string) publication.Candidate {
		return publication.Candidate{
			Version:  version,
			Revision: 2,
			Artifact: a,
			Flags:    flags,
			Release:  "example/test/stable/" + registry.VersionPath(string(version)) + ".json",
		}
	}
	a := r.Artifacts[0]
	values := []publication.Candidate{
		build("1", a),
		build("2", a, "unavailable"),
		build("3", a, "withdrawn"),
		build("2", r.Artifacts[1]),
		build("2.0", r.Artifacts[1]),
	}
	latest, err := publication.Latest("dotted", values)
	if err != nil || len(latest) != 1 || latest[0].Artifact != "pkg" || latest[0].Version != "2" ||
		latest[0].Basis != "computed" ||
		!slices.Equal(latest[0].Flags, []string{"unavailable"}) {
		t.Fatalf("latest=%+v %v", latest, err)
	}
	opaque := decode[registry.Release](t, v["opaque_release"]).Artifacts[0]
	prior := build("a", opaque)
	opaque.Sources = slices.Clone(opaque.Sources)
	opaque.Sources[0].SeenAt = "2026-12-11T00:00:00Z"
	current := build("z", opaque)
	latest, err = publication.Latest("opaque", []publication.Candidate{prior, current})
	if err != nil || len(latest) != 1 || latest[0].Version != "z" ||
		latest[0].Basis != "vendor_stated" {
		t.Fatalf("opaque latest=%+v %v", latest, err)
	}
	current.Flags = []string{"withdrawn"}
	latest, err = publication.Latest("opaque", []publication.Candidate{prior, current})
	if err != nil || len(latest) != 0 {
		t.Fatal("fell back to older marker", err)
	}
}
