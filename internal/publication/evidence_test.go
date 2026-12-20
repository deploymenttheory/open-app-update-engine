package publication_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/deploymenttheory/open-app-update-engine/internal/publication"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

func examples(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	data, err := os.ReadFile("../registry/testdata/v0/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Valid map[string]json.RawMessage `json:"valid"`
	}
	if err = json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Valid
}

func raw(t *testing.T, v any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func canonical(t *testing.T, data []byte) json.RawMessage {
	t.Helper()
	b, err := registry.Validate(data)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func decode[T any](t *testing.T, data []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func TestScopedRecheck(t *testing.T) {
	v := examples(t)
	a := decode[registry.Release](t, v["release"]).Artifacts[0]
	b := a
	second := registry.HTTPS("https://example.org/file.pkg")
	b.URL = &second
	first := canonical(t, v["availability"])
	other := bytes.ReplaceAll(first, []byte(*a.URL), []byte(second))
	const built = "2027-01-05T00:00:00Z"
	const checked = "2027-01-01T00:00:00Z"
	repeat := bytes.ReplaceAll(first, []byte("2026-12-10T18:08:00Z"), []byte(checked))
	records := []json.RawMessage{first, other}
	book, err := publication.Recheck(built, records, nil, []json.RawMessage{repeat})
	if err != nil {
		t.Fatal(err)
	}
	if len(book.Records) != 2 || !bytes.Equal(book.Records[digest(first)], first) ||
		book.Freshness[digest(first)] != checked {
		t.Fatal("failed to refresh original statement")
	}
	if got := book.Select(a); got.Times["availability"] != checked {
		t.Fatalf("lost confirmation %v", got)
	}
	failure := decode[map[string]any](t, first)
	failure["result"] = "fail"
	failure["availability"] = map[string]any{"status": 404}
	failure["reason"] = "confirmed_absent"
	failure["checked_at"] = "2027-01-02T00:00:00Z"
	timeout := bytes.ReplaceAll(
		v["timeout"],
		[]byte("2026-12-10T18:08:00Z"),
		[]byte("2027-01-03T00:00:00Z"),
	)
	next, err := publication.Recheck(
		built,
		records,
		book.Freshness,
		[]json.RawMessage{timeout, raw(t, failure)},
	)
	if err != nil {
		t.Fatal(err)
	}
	left, right := next.Select(a), next.Select(b)
	if left.Results["availability"] != "error" ||
		!slices.Equal(left.Flags, []string{"check_failed", "unavailable"}) ||
		right.Results["availability"] != "pass" ||
		len(right.Flags) != 0 ||
		len(next.Freshness) != 0 {
		t.Fatalf("crossed contexts or lost failure: %+v %+v", left, right)
	}
	if _, err = publication.Recheck(
		built,
		records,
		nil,
		[]json.RawMessage{
			raw(t, failure),
			bytes.ReplaceAll(timeout, []byte("01-03"), []byte("01-02")),
		},
	); err == nil {
		t.Fatal("accepted conflicting attempts")
	}
	changed := b
	changed.ProductManifestSHA256 = registry.SHA256(strings.Repeat("e", 64))
	updated := bytes.ReplaceAll(
		v["signature"],
		[]byte(a.ProductManifestSHA256),
		[]byte(changed.ProductManifestSHA256),
	)
	signatures, err := publication.Recheck(
		built,
		nil,
		nil,
		[]json.RawMessage{v["signature"], updated},
	)
	if err != nil || len(signatures.Records) != 2 ||
		bytes.Equal(
			signatures.Select(a).Checks["signature"],
			signatures.Select(changed).Checks["signature"],
		) {
		t.Fatal("lost signing context", err)
	}
}

func TestEvidenceContext(t *testing.T) {
	v := examples(t)
	r := decode[registry.Release](t, v["release"])
	a := r.Artifacts[0]
	at := registry.UTC("2027-01-02T00:00:00Z")
	data := canonical(t, v["signature"])
	payload := bytes.ReplaceAll(data, []byte("container"), []byte("payload"))
	b, err := publication.Recheck(at, nil, nil, []json.RawMessage{payload, data})
	if err != nil {
		t.Fatal(err)
	}
	ambiguous := b.Select(a)
	if len(ambiguous.Checks) != 0 || !slices.Equal(ambiguous.Ambiguous, []string{"signature"}) {
		t.Fatal("guessed signature target")
	}
	same := r.Artifacts[1]
	same.Digests = a.Digests
	if got := b.Select(same); len(got.Ambiguous)+len(got.Checks) != 0 {
		t.Fatal("projected macOS signature on Windows")
	}
	for _, fresh := range []registry.FreshnessMap{{digest(data): "2026-01-01T00:00:00Z"}, {digest(data): "2028-01-01T00:00:00Z"}, {strings.Repeat("c", 64): at}} {
		if _, err = publication.Recheck(at, []json.RawMessage{data}, fresh, nil); err == nil {
			t.Fatal("accepted invalid confirmation")
		}
	}
	availability := decode[map[string]any](t, v["availability"])
	availability["availability"].(map[string]any)["served_sha256"] = strings.Repeat("f", 64)
	if _, err = publication.Recheck(
		at,
		nil,
		nil,
		[]json.RawMessage{raw(t, availability)},
	); err == nil {
		t.Fatal("accepted non-matching pass")
	}
	aURL := registry.HTTPS("https://example.org/setup?os=mac&platform=arm64")
	a.URL = &aURL
	availability["availability"].(map[string]any)["served_sha256"] = a.Digests.SHA256
	availability["context"].(map[string]any)["url"] = aURL
	book, err := publication.Recheck(at, nil, nil, []json.RawMessage{raw(t, availability)})
	if err != nil || book.Select(a).Results["availability"] != "pass" {
		t.Fatalf("lost URL context: %v", err)
	}
}
