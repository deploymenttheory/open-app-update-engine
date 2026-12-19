package collection_test

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/deploymenttheory/open-app-update-engine/internal/collection"
	"github.com/deploymenttheory/open-app-update-engine/internal/discovery"
)

type server func(*http.Request) (*http.Response, error)

func (fn server) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

const pin = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"

func TestRollingBinding(t *testing.T) {
	for _, test := range []struct{ name, method, version string }{
		{"metadata", "package_metadata", "100"}, {"vendor", "vendor_digest", "101"}, {"unsigned", "", ""}, {"checksum", "vendor_digest", "101"}, {"ambiguous", "", ""}, {"unreadable", "", ""}, {"replacement", "", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("RUNNER_TEMP", root)
			calls := 0
			rt := server(func(*http.Request) (*http.Response, error) {
				calls++
				return &http.Response{
					StatusCode:    200,
					ContentLength: 3,
					Body:          io.NopCloser(strings.NewReader("abc")),
				}, nil
			})
			c := discovery.Result{
				Target:  "vendor/app/stable/windows/msi",
				URL:     "https://files.example.org/latest",
				URLKind: "rolling",
				Version: "101",
				Ref:     "release-101",
			}
			d := c
			d.Version = "102"
			d.Ref = "release-102"
			j := collection.Job{Claims: []discovery.Result{c, d}}
			p := collection.Policy{
				Hosts:    []string{"files.example.org"},
				Scheme:   "dotted",
				Versions: map[string]string{"build100": "100"},
			}
			switch test.name {
			case "unsigned", "checksum":
				p.Unsigned = true
				p.Checksum = "https://files.example.org/checksums.txt"
			case "replacement":
				j.Pins = map[string]string{"100": strings.Repeat("e", 64)}
			}
			if test.name == "vendor" || test.name == "checksum" || test.name == "unsigned" ||
				test.name == "ambiguous" {
				j.Claims[0].Digest = &discovery.Digest{
					Algorithm: "sha256",
					Encoding:  "hex",
					Value:     pin,
				}
				j.Checksum = "release-101"
				if test.name == "checksum" {
					j.Checksum = p.Checksum
				}
				if test.name == "ambiguous" {
					j.Claims[1].Digest = j.Claims[0].Digest
					j.Claims[1].Ref = j.Checksum
				}
			}
			h, err := collection.Collect(t.Context(), rt, j, p, 3, time.Second)
			if err != nil || calls != 1 {
				t.Fatalf("transfer: %d %v", calls, err)
			}
			o := h.Observation
			if o.Status == "pending" {
				inspector := func(context.Context, string) (collection.Metadata, error) {
					if test.name == "unreadable" {
						return collection.Metadata{}, nil
					}
					return collection.Metadata{Field: "msi.comments", Version: "build100"}, nil
				}
				o, err = collection.Inspect(t.Context(), h, p, inspector)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = collection.Inspect(t.Context(), h, p, inspector); err == nil {
					t.Fatal("ticket reused")
				}
			}
			defer h.Discard()
			if o.Binding != test.method || o.Version != test.version || len(o.Job.Claims) != 2 ||
				o.SHA256 != pin {
				t.Fatalf(
					"expected %s %s, got %s %s",
					test.method,
					test.version,
					o.Binding,
					o.Version,
				)
			}
			if test.method == "" && o.Status != "hold" {
				t.Fatal("ambiguous evidence must hold")
			}
			if test.name == "replacement" && o.Availability.Result != "fail" {
				t.Fatal("missing failed availability")
			}
			if h.Observation.Status == "pending" {
				if files, _ := os.ReadDir(root); len(files) != 0 {
					t.Fatal("staged file survived inspection")
				}
			}
		})
	}
}

func TestInspectionCustody(t *testing.T) {
	for _, mode := range []string{"tampered", "expired", "cancelled", "no job directory", "symlink"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("RUNNER_TEMP", root)
			if mode == "no job directory" {
				t.Setenv("RUNNER_TEMP", "")
			}
			j := collection.Job{
				Claims: []discovery.Result{
					{
						Target:  "vendor/app/stable/windows/msi",
						Version: "1",
						URLKind: "versioned",
						URL:     "https://files.example.org/1",
					},
				},
			}
			p := collection.Policy{Hosts: []string{"files.example.org"}, Scheme: "dotted"}
			rt := server(func(*http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode:    200,
					Body:          io.NopCloser(strings.NewReader("abc")),
					ContentLength: 3,
				}, nil
			})
			h, err := collection.Collect(t.Context(), rt, j, p, 3, time.Second)
			if mode == "no job directory" {
				if err == nil {
					h.Discard()
					t.Fatal("staged bytes outside job-owned storage")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(root, h.Ticket)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch mode {
			case "tampered":
				if err := os.WriteFile(file, []byte("abd"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "expired":
				h.Expires = time.Now().Add(-time.Minute)
			case "cancelled":
				cancel()
			case "symlink":
				other := filepath.Join(t.TempDir(), "unrelated")
				if err := os.Rename(file, other); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(other, file); err != nil {
					t.Skipf("host cannot create test symlink: %v", err)
				}
			}
			if _, err := collection.Inspect(
				ctx,
				h,
				p,
				func(context.Context, string) (collection.Metadata, error) {
					t.Fatal("inspected invalid reference")
					return collection.Metadata{}, nil
				},
			); err == nil {
				t.Fatal("reference accepted")
			}
			files, err := os.ReadDir(root)
			if err != nil || len(files) > 0 {
				t.Fatalf("temporary bytes left: %v %v", files, err)
			}
		})
	}
}
