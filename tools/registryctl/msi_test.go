package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/deploymenttheory/open-app-update-engine/internal/collection"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

const (
	productGUID = "{01234567-1234-1234-1234-123456789ABC}"
	upgradeGUID = "{98765432-1234-1234-1234-ABCDEF123456}"
)

func TestWindowsEvidence(t *testing.T) {
	server := httptest.NewTLSServer(nil)
	defer server.Close()
	cert := server.Certificate()
	for _, tc := range []struct {
		mode, status, result string
		match                bool
	}{
		{"valid", "bound", "pass", true}, {"other", "hold", "fail", false}, {"invalid", "hold", "fail", true}, {"pending", "pending", "pass", true}, {"conflict", "hold", "pass", true}, {"issuer", "hold", "fail", false},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			j, job := inspectionFixture(t, "windows")
			signer := map[string]string{"subject_o": cert.Subject.Organization[0]}
			if tc.mode == "other" {
				signer["subject_o"] = "Other"
			}
			if tc.mode == "issuer" {
				signer["issuer_cn"] = "Other"
			}
			j.product["platforms"].(map[string]any)["windows"].(map[string]any)["signing"] = map[string]any{
				"method":  "authenticode",
				"signers": []map[string]string{signer},
			}
			if tc.mode == "pending" {
				j.file["url_kind"] = "rolling"
				j.file["url"] = "https://files.example.org/latest.msi"
				claim := job["claims"].([]map[string]any)[0]
				claim["url_kind"] = "rolling"
				claim["url"] = j.file["url"]
			} else {
				j.file["version_from"] = map[string]string{
					"field":   "msi.comments",
					"pattern": "App ([0-9.]+)",
				}
			}
			digest := prepareInspection(t, j, job, []byte("abc"))
			status := "Valid"
			if tc.mode == "invalid" {
				status = "HashMismatch"
			}
			comments := "App 1.7"
			if tc.mode == "conflict" {
				comments = "App 1.8"
			}
			response, err := json.Marshal(map[string]any{
				"version":     "4.5.6",
				"product":     productGUID,
				"upgrade":     upgradeGUID,
				"publisher":   "Example Manufacturing",
				"comments":    comments,
				"status":      status,
				"certificate": cert.Raw,
				"build":       "10.0.26100",
			})
			if err != nil {
				t.Fatal(err)
			}
			fakeMSI(t, response, nil)
			out, err := stage(t, j, job, nil, "inspect")
			assertClean(t)
			var got collection.Observation
			if err != nil || json.Unmarshal([]byte(out), &got) != nil || got.Status != tc.status ||
				got.Metadata == nil {
				t.Fatalf("observation %s %v", out, err)
			}
			m := got.Metadata
			if m.ProductCode != productGUID || m.UpgradeCode != upgradeGUID ||
				m.Publisher != "Example Manufacturing" ||
				m.PackageVersion != "4.5.6" ||
				len(m.Evidence) != 1 {
				t.Fatal(out)
			}
			if tc.status == "bound" &&
				(got.Version != "1.7" || m.Field != "msi.comments" || got.Binding != "package_metadata") {
				t.Fatal(out)
			}
			if tc.status != "bound" && got.Binding != "" {
				t.Fatal(out)
			}
			if _, err := registry.Validate(m.Evidence[0]); err != nil {
				t.Fatal(err)
			}
			var ev registry.Evidence
			if json.Unmarshal(m.Evidence[0], &ev) != nil || ev.Signature == nil {
				t.Fatal(out)
			}
			if string(ev.Result) != tc.result ||
				string(ev.Subject.SHA256) != abc ||
				string(ev.Context["product_manifest_sha256"]) != `"`+digest+`"` ||
				ev.Signature.MatchesManifest != tc.match ||
				ev.Signature.Valid != (status == "Valid") ||
				ev.Signature.SubjectO == nil ||
				string(*ev.Signature.SubjectO) != cert.Subject.Organization[0] {
				t.Fatal(out)
			}
		})
	}
}

func fakeMSI(t *testing.T, raw []byte, err error) {
	t.Helper()
	saved := readMSI
	t.Cleanup(func() { readMSI = saved })
	readMSI = func(_ context.Context, path string) ([]byte, error) {
		if !strings.HasSuffix(path, ".msi") {
			t.Fatal("MSI suffix missing")
		}
		return raw, err
	}
}

func TestWindowsErrors(t *testing.T) {
	checkBadHandoff(t, "windows")
	for _, tc := range []struct {
		name, reason string
		err          error
	}{
		{"database", "MSI database", collection.ErrDatabase},
		{"signature", "Authenticode", collection.ErrSignature},
		{"incomplete", "metadata", nil},
		{"timeout", "timeout", context.DeadlineExceeded},
		{"tool", "unavailable", errors.New("sensitive tool output")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j, job := inspectionFixture(t, "windows")
			prepareInspection(t, j, job, []byte("abc"))
			fakeMSI(t, []byte(`{"version":"1.7","status":"Valid"}`), tc.err)
			out, err := stage(t, j, job, nil, "inspect")
			if err == nil || out != "" || strings.Contains(err.Error(), "sensitive") ||
				!strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("unexpected error %v %s", err, out)
			}
			assertClean(t)
		})
	}
}

func TestWindowsUnsigned(t *testing.T) {
	j, job := inspectionFixture(t, "windows")
	prepareInspection(t, j, job, []byte("abc"))
	raw := `{"version":"1.7.0","product":"{01234567-1234-1234-1234-123456789ABC}","upgrade":"{98765432-1234-1234-1234-ABCDEF123456}","publisher":"Example","comments":"","status":"NotSigned","certificate":"","build":"10.0.26100.0"}`
	fakeMSI(t, []byte(raw+"\r\n"), nil)
	out, err := stage(t, j, job, nil, "inspect")
	assertClean(t)
	var obs collection.Observation
	if err != nil || json.Unmarshal([]byte(out), &obs) != nil || obs.Status != "hold" ||
		obs.Metadata == nil ||
		obs.Metadata.PackageVersion != "1.7.0" {
		t.Fatal(out, err)
	}
}
