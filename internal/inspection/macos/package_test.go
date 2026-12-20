package macos

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/deploymenttheory/go-macos-pkg/pkg/staple"
	"github.com/deploymenttheory/go-macos-pkg/pkg/xar"
)

func testPackage(t *testing.T, entries map[string]string, trailer []byte) string {
	t.Helper()
	var buf bytes.Buffer
	w, err := xar.NewWriter(&buf, xar.WriterOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range entries {
		if err := w.AddFile(
			name,
			xar.FileHeader{Mode: 0o644},
			xar.EncodingGzip,
			strings.NewReader(body),
		); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(t.TempDir(), "example.pkg")
	if err := os.WriteFile(name, append(buf.Bytes(), trailer...), 0o600); err != nil {
		t.Fatal(err)
	}
	return name
}

func TestPackage(t *testing.T) {
	component := "<pkg-info identifier=\"org.example.app\" version=\"1.7\"/>"
	dist := "<installer-gui-script><product id=\"org.example.dist\" version=\"4.0\"/></installer-gui-script>"
	t.Run("standalone", func(t *testing.T) {
		name := testPackage(
			t,
			map[string]string{"PackageInfo": component, "Payload": "ignored", "Scripts": "ignored"},
			nil,
		)
		m, err := readPackage(name)
		if err != nil || m.ID != "org.example.app" || m.Version != "1.7" || m.Stapled {
			t.Fatalf("%+v %v", m, err)
		}
	})
	t.Run("distribution", func(t *testing.T) {
		name := testPackage(
			t,
			map[string]string{"Distribution": dist, "app.pkg/PackageInfo": component},
			staple.Encode([]byte("s8ch-fixture")),
		)
		m, err := readPackage(name)
		if err != nil || m.ID != "org.example.dist" || m.Version != "4.0" || !m.Stapled {
			t.Fatalf("%+v %v", m, err)
		}
	})
	for test, entries := range map[string]map[string]string{
		"ambiguous": {"one.pkg/PackageInfo": component, "two.pkg/PackageInfo": component},
		"missing":   {"Payload": component},
		"malformed": {"PackageInfo": "<pkg-info"},
		"oversized": {"PackageInfo": component + strings.Repeat(" ", 2<<20)},
		"unrelated": {"Resources/PackageInfo": component},
	} {
		t.Run(test, func(t *testing.T) {
			if _, err := readPackage(testPackage(t, entries, nil)); err == nil {
				t.Fatal("accepted invalid package")
			}
		})
	}
}
