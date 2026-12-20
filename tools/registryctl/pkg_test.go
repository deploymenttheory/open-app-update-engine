package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/deploymenttheory/go-macos-pkg/pkg/xar"
	"github.com/deploymenttheory/open-app-update-engine/internal/collection"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

func TestMacErrors(t *testing.T) { checkBadHandoff(t, "macos") }

func fixturePKG(t *testing.T, version string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := xar.NewWriter(&buf, xar.WriterOptions{})
	if err != nil {
		t.Fatal(err)
	}
	body := strings.NewReader(`<pkg-info identifier="org.example.demo" version="` + version + `"/>`)
	if err := w.AddFile("PackageInfo", xar.FileHeader{}, xar.EncodingNone, body); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestMacEvidence(t *testing.T) {
	for _, tc := range []struct{ mode, status, sig, assessment string }{
		{"valid", "bound", "pass", "pass"},
		{"mismatch", "hold", "fail", "pass"},
		{"revoked", "hold", "fail", "fail"},
		{"unstated", "bound", "pass", "recorded"},
		{"timeout", "", "", ""},
		{"unexpected", "", "", ""},
		{"missing", "", "", ""},
		{"conflict", "hold", "pass", "pass"},
		{"invalid", "hold", "fail", "pass"},
		{"rejected", "bound", "pass", "recorded"},
		{"mapped", "bound", "pass", "pass"},
		{"wrong-field", "", "", ""},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			j, job := inspectionFixture(t, "macos")
			if tc.mode == "unstated" || tc.mode == "rejected" {
				block := j.product["platforms"].(map[string]any)["macos"].(map[string]any)
				delete(block["signing"].(map[string]any), "notarized")
			}
			version := "1.7"
			switch tc.mode {
			case "conflict":
				version = "1.8"
			case "mapped":
				version = "1.7-99"
				j.file["version_from"] = map[string]string{
					"field":   "pkg.version",
					"pattern": "^([0-9.]+)-[0-9]+$",
				}
			case "wrong-field":
				j.file["version_from"] = map[string]string{"field": "msi.comments"}
			}
			digest := prepareInspection(t, j, job, fixturePKG(t, version))
			original := nativeRun
			t.Cleanup(func() { nativeRun = original })
			nativeRun = func(_ context.Context, tool string, args ...string) (string, int, error) {
				switch tool {
				case "/usr/bin/xcrun":
					if len(args) != 3 || args[0] != "stapler" || args[1] != "validate" {
						t.Fatalf("unexpected validation: %v", args)
					}
					return "", 66, nil
				case "/usr/bin/sw_vers":
					return "26A999", 0, nil
				case "/usr/sbin/pkgutil":
					if tc.mode == "missing" {
						return "", -1, errors.New("missing tool")
					}
					team := "AB12345678"
					if tc.mode == "mismatch" {
						team = "ZZ12345678"
					}
					status, code := "signed by a certificate trusted by Mac OS X", 0
					if tc.mode == "revoked" || tc.mode == "invalid" {
						status, code = "signed by a revoked certificate", 1
					}
					return "   Status: " + status + "\n   Certificate Chain:\n    1. Developer ID Installer: Example (" + team + ")\n    2. Developer ID Certification Authority\n", code, nil
				case "/usr/sbin/spctl":
					switch tc.mode {
					case "unexpected":
						return "unexpected", 0, nil
					case "timeout":
						return "", -1, context.DeadlineExceeded
					case "revoked", "rejected":
						return args[len(args)-1] + ": rejected\nsource=revoked", 3, nil
					}
					return args[len(args)-1] + ": accepted\nsource=Notarized Developer ID", 0, nil
				}
				return "", -1, errors.New("unexpected tool")
			}
			out, err := stage(t, j, job, nil, "inspect")
			assertClean(t)
			if tc.status == "" {
				if err == nil || out != "" {
					t.Fatal("unexpected result", out, err)
				}
				return
			}
			var got collection.Observation
			if err != nil || json.Unmarshal([]byte(out), &got) != nil || got.Status != tc.status ||
				got.Metadata == nil || len(got.Metadata.Evidence) != 3 {
				t.Fatalf("%s %v", out, err)
			}
			if got.Metadata.PackageVersion != version ||
				got.Status == "bound" &&
					(got.Version != "1.7" || got.Binding != "package_metadata") ||
				got.Status == "hold" && got.Binding != "" {
				t.Fatal(out)
			}
			for i, want := range []string{tc.sig, tc.assessment, "recorded"} {
				raw := got.Metadata.Evidence[i]
				if _, err := registry.Validate(raw); err != nil {
					t.Fatal(err)
				}
				if i == 2 && !strings.Contains(string(raw), "stapler exit 66") {
					t.Fatal("missing native ticket observation", string(raw))
				}
				var ev registry.Evidence
				if json.Unmarshal(raw, &ev) != nil || string(ev.Result) != want ||
					string(ev.Context["product_manifest_sha256"]) != `"`+digest+`"` ||
					ev.Checker.OSBuild == nil || *ev.Checker.OSBuild != "26A999" ||
					strings.Contains(string(raw), "inspect-") {
					t.Fatal(string(raw))
				}
			}
		})
	}
}
