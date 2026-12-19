package registry

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
)

type examples struct {
	Valid   map[string]json.RawMessage `json:"valid"`
	Invalid []struct {
		Case  string          `json:"case"`
		Path  []string        `json:"path"`
		Value json.RawMessage `json:"value"`
	} `json:"invalid"`
	Auxiliary struct {
		Freshness json.RawMessage `json:"freshness"`
	} `json:"auxiliary"`
}

func fixtures(t *testing.T) examples {
	t.Helper()
	data, err := os.ReadFile("testdata/v0/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var ex examples
	if err := json.Unmarshal(data, &ex); err != nil {
		t.Fatal(err)
	}
	return ex
}

func TestSchemaExamples(t *testing.T) {
	ex := fixtures(t)
	if len(ex.Valid) != 27 || len(ex.Invalid) != 59 {
		t.Fatal("unexpected fixture counts")
	}
	for name, raw := range ex.Valid {
		canonical, err := Validate(raw)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		var header struct {
			Kind string `json:"kind"`
		}
		if err := json.Unmarshal(canonical, &header); err != nil {
			t.Fatal(err)
		}
		models := map[string]any{
			"Product":     new(Product),
			"Release":     new(Release),
			"Evidence":    new(Evidence),
			"Notice":      new(Notice),
			"ProductView": new(ProductView),
			"ReleaseView": new(ReleaseView),
			"Index":       new(Index),
		}
		if err := json.Unmarshal(canonical, models[header.Kind]); err != nil {
			t.Errorf("decode %s: %v", name, err)
		}
	}
	for _, mutation := range ex.Invalid {
		var node any
		if err := json.Unmarshal(ex.Valid[mutation.Case], &node); err != nil {
			t.Fatal(err)
		}
		doc := node
		for _, part := range mutation.Path[:len(mutation.Path)-1] {
			switch v := node.(type) {
			case []any:
				i, err := strconv.Atoi(part)
				if err != nil {
					t.Fatal(err)
				}
				node = v[i]
			case map[string]any:
				node = v[part]
			default:
				t.Fatalf("missing parent %v", mutation.Path)
			}
		}
		parent := node.(map[string]any)
		field := mutation.Path[len(mutation.Path)-1]
		if mutation.Value != nil {
			parent[field] = mutation.Value
		} else {
			if _, ok := parent[field]; !ok {
				t.Fatal(mutation.Path)
			}
			delete(parent, field)
		}
		data, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Validate(data); err == nil {
			t.Errorf("accepted %s %v", mutation.Case, mutation.Path)
		}
	}
}

func TestCanonical(t *testing.T) {
	ex := fixtures(t)
	const small = `{"schema":"appupdateregistry/v0","kind":"Product","id":"vendor/old","lifecycle":"moved","moved_to":"vendor/new","ext":{"org.example":{"z":0,"a":false}}}`
	const want = `{"ext":{"org.example":{"a":false,"z":0}},"id":"vendor/old","kind":"Product","lifecycle":"moved","moved_to":"vendor/new","schema":"appupdateregistry/v0"}`
	got, err := Validate([]byte(small))
	if err != nil || string(got) != want {
		t.Errorf("complete document: %s %v", got, err)
	}
	zero, err := Validate(ex.Valid["zero_reputation"])
	if err != nil || !bytes.Contains(zero, []byte(`"reputation":0`)) {
		t.Errorf("lost zero: %v", err)
	}
	for _, item := range []struct{ view, parent string }{
		{"product_view", "index"}, {"release_view", "product_view"},
	} {
		raw, err := Validate(ex.Valid[item.view])
		if err != nil {
			t.Fatal(err)
		}
		hash := fmt.Sprintf("%x", sha256.Sum256(raw))
		if !strings.Contains(string(ex.Valid[item.parent]), hash) {
			t.Errorf("missing %s digest %s", item.view, hash)
		}
	}
}

func TestIngress(t *testing.T) {
	const head = "schema: appupdateregistry/v0\nkind: Product\nid: vendor/app\nlifecycle: moved\nmoved_to: vendor/new\n"
	for _, value := range []string{"1.0", "1.2.3", "012", "yes", "2026-01-01", ".nan", "9007199254740992", "!!str 123", "&x text"} {
		if _, err := Validate([]byte(head + "ext:\n  org.example: " + value + "\n")); err == nil {
			t.Errorf("accepted %s", value)
		}
	}
	if _, err := Validate([]byte(head + "ext:\n  org.example: '1.2.3'\n")); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"kind: Product", "---\nkind: Product", "ext: {org.example: {0: false}}"} {
		if _, err := Validate([]byte(head + suffix)); err == nil {
			t.Errorf("accepted %s", suffix)
		}
	}
	for _, ext := range []string{`"org.example":1,"org.example":2`, `"org.example":9007199254740992`, `"org.example":"\ud800"`} {
		if _, err := Validate(
			[]byte(
				`{"kind":"Product","schema":"appupdateregistry/v0","id":"vendor/app","lifecycle":"moved","moved_to":"vendor/new","ext":{` + ext + `}}`,
			),
		); err == nil {
			t.Errorf("accepted %s", ext)
		}
	}
	for _, utc := range []string{"2026-02-30T13:00:00Z", "2026-12-15T13:00:00+00:00"} {
		bad := bytes.Replace(
			fixtures(t).Valid["index"],
			[]byte("2026-12-15T13:00:00Z"),
			[]byte(utc),
			1,
		)
		if _, err := Validate(bad); err == nil {
			t.Errorf("accepted %s", utc)
		}
	}
}

func TestFreshnessMap(t *testing.T) {
	ex := fixtures(t)
	raw, err := ValidateFreshness(ex.Auxiliary.Freshness)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(ex.Valid["index"], fmt.Appendf(nil, "%x", sha256.Sum256(raw))) {
		t.Fatal("freshness digest")
	}
	if _, err := ValidateFreshness([]byte(`{"bad":"2026-12-15T13:00:00Z"}`)); err == nil {
		t.Fatal("invalid digest key")
	}
	if _, err := Validate(ex.Auxiliary.Freshness); err == nil {
		t.Fatal("freshness is not a document")
	}
}

func TestCanonicalEscaping(t *testing.T) {
	const raw = `{"kind":"Product","schema":"appupdateregistry/v0","id":"vendor/app","lifecycle":"moved","moved_to":"vendor/new","ext":{"org.example":"<&>"}}`
	got, err := Validate([]byte(raw))
	if err != nil || !bytes.Contains(got, []byte("<&>")) {
		t.Fatalf("expected JCS literal: %s %v", got, err)
	}
}

func TestGeneratedModels(t *testing.T) {
	data, err := os.ReadFile("models_gen.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"Product", "Release", "Evidence", "Notice", "ProductView", "ReleaseView", "Index"} {
		if !bytes.Contains(data, []byte("type "+kind+" struct")) {
			t.Errorf("missing %s", kind)
		}
	}
}
