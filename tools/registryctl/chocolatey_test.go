package main

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const community = "https://community.chocolatey.org/api/v2"

func chocoRun(t *testing.T, mode, arch string) (string, error) {
	t.Helper()
	j := newReplay(t)
	j.product["external"] = map[string]any{"chocolatey": []string{"example"}}
	j.file["arch"] = arch
	j.profile["origins"].(map[string]any)["chocolatey"] = []string{
		"https://community.chocolatey.org",
	}
	j.profile["limits"].(map[string]int)["fetches"] = 10
	j.profile["limits"].(map[string]int)["bytes"] = 65536
	bounds := map[string]int{"compressed": 4096, "expanded": 8192, "hops": 3}
	if mode == "expanded" {
		bounds["expanded"] = 32
	}
	if mode == "compressed" {
		bounds["compressed"] = 20
	}
	if mode == "disabled" {
		bounds["compressed"] = 0
	}
	j.profile["archives"] = bounds
	j.pages = map[string]any{}
	sentinel := filepath.Join(j.root, "sentinel.txt")
	add := func(id, dep string) {
		path := community + "/package/" + id + "/1.0"
		feed := fmt.Sprintf(
			`<feed xmlns="http://www.w3.org/2005/Atom" xmlns:m="http://schemas.microsoft.com/ado/2007/08/dataservices/metadata" xmlns:d="http://schemas.microsoft.com/ado/2007/08/dataservices"><entry><title>%s</title><content src="%s"/><m:properties><d:Version>1.0</d:Version></m:properties></entry></feed>`,
			id,
			path,
		)
		j.pages[community+"/metadata/"+id+"/latest"] = map[string]string{"text": feed}
		var data bytes.Buffer
		z := zip.NewWriter(&data)
		put := func(file, raw string) {
			w, err := z.Create(file)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = w.Write([]byte(raw)); err != nil {
				t.Fatal(err)
			}
		}
		links := ""
		if dep != "" {
			links = `<dependencies><dependency id="` + dep + `"/></dependencies>`
		}
		put(
			id+".nuspec",
			"<package><metadata><id>"+id+"</id><version>1.0</version>"+links+"</metadata></package>",
		)
		if dep == "" {
			script := "Set-Content -Path '" + sentinel + "' -Value 'unsafe'\n"
			switch mode {
			case "bundled", "missing":
				script += "file64 = 'local.msi'\n"
				if mode == "bundled" {
					put(
						"legal/VERIFICATION.txt",
						"64-bit: https://files.example.org/64.msi\nchecksum type: sha256\nchecksum64: "+strings.Repeat(
							"B",
							64,
						),
					)
				}
			case "script":
				script += "url64 = $unknown\n"
			default:
				script += "url = 'https://files.example.org/32.msi'\nurl64bit = 'https://files.example.org/64.msi'\nchecksum = '" + strings.Repeat(
					"A",
					64,
				) + "'\nchecksum64 = '" + strings.Repeat(
					"B",
					64,
				) + "'\nchecksumType = 'sha256'\nchecksumType64 = 'sha256'\n"
			}
			put("tools/chocolateyInstall.ps1", script)
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		j.pages[path] = map[string]string{
			"archive": base64.StdEncoding.EncodeToString(data.Bytes()),
		}
	}
	switch mode {
	case "meta":
		add("example", "real")
		add("real", "")
	case "depth":
		add("example", "one")
		add("one", "two")
		add("two", "three")
		add("three", "four")
		add("four", "")
	default:
		add("example", "")
	}
	if mode == "primary" {
		j.feed["discover"] = map[string]any{
			"strategy": "derived",
			"params":   map[string]string{"catalogue": "chocolatey", "id": "example"},
		}
		delete(j.file, "url")
	}
	out, _, err := j.run(t, "--source", "chocolatey")
	if _, stat := os.Stat(sentinel); !os.IsNotExist(stat) {
		t.Fatal("installer script ran")
	}
	return out, err
}

func TestChocolateyResolution(t *testing.T) {
	for _, mode := range []string{"direct", "bundled", "meta", "x86"} {
		t.Run(mode, func(t *testing.T) {
			arch, bits, pin := "x64", "64", "B"
			if mode == "x86" {
				arch, bits, pin = "x86", "32", "A"
			}
			out, err := chocoRun(t, mode, arch)
			if err != nil {
				t.Fatal(err)
			}
			id := "example"
			if mode == "meta" {
				id = "real"
			}
			for _, want := range []string{"https://files.example.org/" + bits + ".msi", strings.Repeat(pin, 64), "sha256", "example", community + "/package/" + id + "/1.0", `"version":"1.0"`, `"role":"comparison"`} {
				if !strings.Contains(out, want) {
					t.Fatalf("missing %s: %s", want, out)
				}
			}
		})
	}
}

func TestChocolateyUnresolved(t *testing.T) {
	cleanConfigEnv(t)
	var out bytes.Buffer
	if err := run(
		[]string{"sources", "--source", "chocolatey"},
		&out,
		&bytes.Buffer{},
	); err != nil ||
		!strings.Contains(out.String(), `"mode":"comparison"`) {
		t.Fatalf("comparison role missing: %v %s", err, &out)
	}
	for _, mode := range []string{"script", "missing", "depth", "compressed", "expanded", "disabled", "primary"} {
		t.Run(mode, func(t *testing.T) {
			result, err := chocoRun(t, mode, "x64")
			if err == nil || result != "" {
				t.Fatalf("guessed installer for %s: %s %v", mode, result, err)
			}
		})
	}
}

func TestChocolateySourceModes(t *testing.T) {
	cleanConfigEnv(t)
	var all, diagnostic bytes.Buffer
	if err := run([]string{"sources", "--format", "table"}, &all, &diagnostic); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ source, want string }{
		{"json", "json\tfixture\njson\tlive\n"},
		{"chocolatey", "chocolatey\tcomparison\n"},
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
