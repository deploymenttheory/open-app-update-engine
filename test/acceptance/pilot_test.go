package acceptance_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cucumber/godog"

	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

const (
	profile     = "../../profiles/pilot.json"
	firefox     = "https://product-details.mozilla.org/1.0/firefox_versions.json"
	releases    = "https://api.github.com/repos/PowerShell/PowerShell/releases?per_page=30&page=1"
	macKey      = "mozilla/firefox/stable/macos/pkg"
	psKey       = "microsoft/powershell/stable/macos/pkg-arm64"
	correlation = "fc498949-12d7-4b46-9c3b-3c4c19b93d66"
)

type (
	object = map[string]any
	pilot  struct {
		t           *testing.T
		binary, dir string
		pages       object
	}
)

func compile(t *testing.T) string {
	binary := filepath.Join(t.TempDir(), "registryctl.exe")
	out, err := exec.CommandContext(t.Context(), "go", "build", "-o", binary, "../../tools/registryctl").
		CombinedOutput()
	if err != nil {
		t.Fatalf("build %s %v", out, err)
	}
	return binary
}

func (p *pilot) path(name string) string { return filepath.Join(p.dir, filepath.FromSlash(name)) }
func (p *pilot) read(name string) []byte {
	data, err := os.ReadFile(p.path(name))
	if err != nil {
		p.t.Fatal(err)
	}
	return data
}

func (p *pilot) write(name string, value any) {
	data, ok := value.([]byte)
	if !ok {
		var err error
		data, err = json.Marshal(value)
		if err != nil {
			p.t.Fatal(err)
		}
	}
	file := p.path(name)
	if os.MkdirAll(filepath.Dir(file), 0o700) != nil || os.WriteFile(file, data, 0o600) != nil {
		p.t.Fatal(name)
	}
}

func (p *pilot) prepare() {
	for _, file := range []string{"firefox/mozilla/firefox.yaml", "powershell/microsoft/powershell.yaml"} {
		data, err := os.ReadFile("../../tools/registryctl/testdata/" + file)
		if err != nil {
			p.t.Fatal(err)
		}
		if strings.HasPrefix(file, "firefox") {
			start := bytes.Index(data, []byte("select: >-"))
			end := bytes.Index(data, []byte("        artifacts:"))
			data = []byte(string(data[:start]) + `select: >-
            [{"version": doc.LATEST_FIREFOX_VERSION, "artifacts": {"pkg": {"url": "https://archive.mozilla.org/current.pkg",
            "digest": {"algorithm": "sha256", "encoding": "hex", "value": "` + strings.Repeat("a", 64) + `"}}}}]
` + strings.Replace(string(data[end:]), "url_kind: versioned", "url_kind: rolling", 1))
		}
		_, name, _ := strings.Cut(file, "/")
		p.write("products/"+name, data)
	}
	assets := make([]object, 0, 2)
	for _, name := range []string{"powershell-7.6.0-osx-arm64.pkg", "PowerShell-7.6.0-win-x64.msi"} {
		assets = append(
			assets,
			object{
				"name":                 name,
				"browser_download_url": "https://github.com/PowerShell/PowerShell/releases/download/v7.6.0/" + name,
			},
		)
	}
	p.pages = object{
		firefox: object{
			"body":   object{"LATEST_FIREFOX_VERSION": "120.0"},
			"served": object{"pkg": "121.0"},
		},
		releases: object{
			"body": []object{
				{
					"id":         42,
					"tag_name":   "v7.6.0",
					"draft":      false,
					"prerelease": false,
					"body":       "notes",
					"assets":     assets,
				},
			},
		},
	}
	p.write("data/artifacts.json", object{
		macKey: object{
			"content": "firefox pkg",
			"version": "121.0",
		},
		psKey: object{
			"content": "powershell pkg",
			"version": "7.6.0",
		},
		"mozilla/firefox/stable/windows/msi-x64": object{
			"content": "firefox msi",
			"version": "120.0",
		},
		"microsoft/powershell/stable/windows/msi-x64": object{
			"content": "powershell msi",
			"version": "7.6.0",
		},
	})
}

func (p *pilot) command(args ...string) (string, error) {
	cmd := exec.CommandContext(
		p.t.Context(),
		p.binary,
		append(args, "--products", p.path("products"), "--profile", profile)...)
	cmd.Env = append(os.Environ(), "RUNNER_TEMP="+p.dir)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (p *pilot) must(args ...string) error {
	out, err := p.command(args...)
	if err != nil {
		return fmt.Errorf("%s: %w %s", args[0], err, out)
	}
	return nil
}

func (p *pilot) worker(platform string, extra ...string) []string {
	p.write("data/feeds.json", object{"seen_at": "2026-01-02T03:04:05Z", "pages": p.pages})
	return append(
		[]string{
			"run",
			"--fixture",
			p.path("data"),
			"--platform",
			platform,
			"--output",
			p.path("out"),
		},
		extra...)
}

func identity() []string {
	return []string{
		"--run-id",
		"42",
		"--products-commit",
		strings.Repeat("a", 40),
		"--engine-commit",
		strings.Repeat("b", 40),
		"--correlation",
		correlation,
	}
}

func (p *pilot) release(product, version string) (registry.Release, error) {
	var result registry.Release
	paths, _ := filepath.Glob(
		p.path("out/preview/registry/records/*/releases/" + product + "/stable/*/r1.json"),
	)
	if len(paths) != 1 {
		return result, fmt.Errorf("expected one release for %s, got %v", product, paths)
	}
	raw, err := os.ReadFile(paths[0])
	if err != nil || json.Unmarshal(raw, &result) != nil || string(result.Version) != version ||
		len(result.Artifacts) != 1 {
		return result, fmt.Errorf("unexpected release %s", raw)
	}
	return result, nil
}

func (p *pilot) pins() error {
	for product, values := range map[string][2]string{"mozilla/firefox": {"121.0", "firefox pkg"}, "microsoft/powershell": {"7.6.0", "powershell pkg"}} {
		r, err := p.release(product, values[0])
		if err != nil {
			return err
		}
		if string(
			r.Artifacts[0].Digests.SHA256,
		) != fmt.Sprintf(
			"%x",
			sha256.Sum256([]byte(values[1])),
		) {
			return fmt.Errorf("wrong pin for %s", product)
		}
	}
	out, err := exec.CommandContext(p.t.Context(), p.binary, "verify", "--preview", "--input", p.path("out/preview/registry")).
		CombinedOutput()
	if err != nil {
		return fmt.Errorf("verify: %w %s", err, out)
	}
	if !bytes.Contains(out, []byte(`"trusted":false`)) {
		return fmt.Errorf("unexpected verification %s", out)
	}
	return nil
}

func (p *pilot) conflict() error {
	r, err := p.release("mozilla/firefox", "121.0")
	if err != nil {
		return err
	}
	claims := r.Artifacts[0].Sources
	if len(claims) == 0 || claims[0].Version == nil || *claims[0].Version != "120.0" ||
		claims[0].Digest != nil {
		return fmt.Errorf("wrong statements %v", claims)
	}
	if bytes.Contains(
		p.read("out/discovery/mozilla/firefox/stable/macos/firefox-macos-en-us.json"),
		[]byte(`"version":"120.0"`),
	) {
		return fmt.Errorf("advertised version queued")
	}
	return nil
}

func TestWorkerFeatures(t *testing.T) {
	binary := compile(t)
	suite := godog.TestSuite{
		Name: "pilot",
		Options: &godog.Options{
			Strict:   true,
			TestingT: t,
			Paths:    []string{"features"},
			Format:   "pretty",
			NoColors: true,
		},
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			p := &pilot{t: t, binary: binary, dir: t.TempDir()}
			sc.Step(
				"^a healthy PowerShell feed and Firefox advertising 120[.]0 but serving 121[.]0$",
				p.prepare,
			)
			sc.Step(
				"^I run the macOS worker offline$",
				func() error { return p.must(p.worker("macos", identity()...)...) },
			)
			sc.Step("^the verified preview pins both files at their served versions$", p.pins)
			sc.Step("^I rerun with malformed Firefox data$", func() error {
				const cursor = "out/discovery/mozilla/firefox/stable/macos/firefox-macos-en-us.json"
				before := p.read(cursor)
				p.pages[firefox] = object{
					"body": object{"incorrect": "https://bad.invalid/?sig=credential-sentinel"},
				}
				out, err := p.command(p.worker("macos", identity()...)...)
				if err == nil || strings.Contains(out, "credential-sentinel") ||
					!bytes.Equal(before, p.read(cursor)) {
					return fmt.Errorf("malformed input accepted, leaked or moved cursor: %s", out)
				}
				return nil
			})
			sc.Step("^the Firefox cursor is unchanged and PowerShell still has a pin$", p.pins)
			sc.Step("^inspection cannot establish the rolling version$", func() error {
				p.write(
					"data/artifacts.json",
					object{
						macKey: object{"content": "firefox pkg"},
						psKey:  object{"content": "powershell pkg", "version": "7.6.0"},
					},
				)
				if _, err := p.command(p.worker("macos", identity()...)...); err == nil {
					return fmt.Errorf("incomplete preview accepted")
				}
				return nil
			})
			sc.Step(
				"^the worker reports (failed|pending) and bound targets separately$",
				func(status string) error {
					for _, name := range []string{"summary.md", "summary.json"} {
						data, err := os.ReadFile(p.path("out/reports/" + name))
						if err != nil {
							return err
						}
						stage := map[string]string{"failed": "discover", "pending": "inspect"}[status]
						for _, v := range []string{macKey, psKey, status, "bound", stage} {
							if !bytes.Contains(data, []byte(v)) ||
								bytes.Contains(data, []byte("credential-sentinel")) {
								return fmt.Errorf("unexpected summary %s", data)
							}
						}
					}
					return nil
				},
			)
			sc.Step(
				"^the conflicting Firefox statement has no digest or outstanding advertised version$",
				p.conflict,
			)
		},
	}
	if suite.Run() != 0 {
		t.Fatal("worker feature failed")
	}
}
