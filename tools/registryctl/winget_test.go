package main

import (
	"strings"
	"testing"
)

const (
	treeURL    = "https://github.com/microsoft/winget-pkgs"
	windowsURL = "https://files.example.org/editor-x64.msi"
)

func winInstaller(arch, locale, address string) string {
	return "- Architecture: " + arch + "\n  InstallerLocale: " + locale + "\n  InstallerUrl: " + address + "\n  InstallerSha256: " + strings.Repeat(
		"aB",
		32,
	) + "\n"
}

func windowsReplay(t *testing.T, derived bool, installers string) replayJob {
	t.Helper()
	j := newReplay(t)
	j.product["external"] = map[string]any{"winget": []string{"Example.Editor"}}
	if derived {
		delete(j.file, "url")
		j.feed["discover"] = map[string]any{
			"strategy": "derived",
			"params":   map[string]string{"catalogue": "winget", "id": "Example.Editor"},
		}
	}
	j.profile["origins"].(map[string]any)["winget"] = []string{"https://github.com"}
	j.profile["limits"].(map[string]int)["bytes"] = 8192
	const dir = "manifests/e/Example/Editor/1.7/Example.Editor"
	const common = "PackageIdentifier: Example.Editor\nPackageVersion: '1.7'\n"
	j.pages = map[string]any{treeURL: map[string]any{
		"commit": strings.Repeat("c", 40),
		"files": map[string]string{
			dir + ".yaml":           common + "ManifestType: version\n",
			dir + ".installer.yaml": common + "ManifestType: installer\nScope: machine\nInstallerType: msi\nInstallers:\n" + installers,
		},
	}}
	return j
}

func TestWinGetVariant(t *testing.T) {
	rows := winInstaller("arm64", "en-US", "https://files.example.org/arm.msi") +
		winInstaller(
			"x64",
			"fr-FR",
			"https://files.example.org/fr.msi",
		) + winInstaller("x64", "en-US", windowsURL)
	for _, role := range []string{"derived", "comparison"} {
		t.Run(role, func(t *testing.T) {
			j := windowsReplay(t, role == "derived", rows)
			out, diag, err := j.run(t, "--source", "winget")
			if err != nil {
				t.Fatalf("WinGet variant: %v %s", err, diag)
			}
			for _, v := range []string{windowsURL, strings.Repeat("aB", 32), strings.Repeat("c", 40), `"role":"` + role + `"`, `"scope":"machine"`, `"locale":"en-US"`, `"version":"1.7"`, `"algorithm":"sha256"`} {
				if !strings.Contains(out, v) {
					t.Errorf("missing %q in %s", v, out)
				}
			}
			if strings.Contains(out, "fr.msi") || strings.Contains(out, "arm.msi") {
				t.Fatalf("wrong variant %s", out)
			}
		})
	}
}

func TestWinGetAmbiguity(t *testing.T) {
	good := winInstaller("x64", "en-US", windowsURL)
	other := winInstaller("x64", "en-US", "https://files.example.org/other.msi")
	for _, row := range []string{good + other, other + good, good + good} {
		j := windowsReplay(t, false, row)
		out, _, err := j.run(t, "--source", "winget")
		if err == nil || out != "" || !strings.Contains(err.Error(), "no unique matching") {
			t.Errorf("ambiguous rows produced %q, %v", out, err)
		}
	}
	j := windowsReplay(t, false, good)
	choice := j.profile["selections"].(map[string]any)[target].(map[string]any)
	choice["exact_version"] = "2.0"
	out, _, err := j.run(t, "--source", "winget")
	if err == nil || out != "" || !strings.Contains(err.Error(), "current 1.7") {
		t.Errorf("missing exact version must report current 1.7, got %q %v", out, err)
	}
	choice["exact_version"] = "1.7"
	if out, _, err = j.run(
		t,
		"--source",
		"winget",
	); err != nil ||
		!strings.Contains(out, windowsURL) {
		t.Errorf("exact version: %q %v", out, err)
	}
}
