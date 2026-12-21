package acceptance_test

import (
	"encoding/json"
	"strings"
	"testing"
)

const matrixRoot = "matrix/preview"

func (p *pilot) qualify() (string, error) {
	return p.command(
		append([]string{"qualify", "--fixture", "--input", p.path(matrixRoot)}, identity()...)...)
}

func TestPilotMatrix(t *testing.T) {
	p, plan := exampleJobs(t)
	p.addSignatures()
	if out, err := p.join(plan, "matrix"); err != nil {
		t.Fatalf("join %s %v", out, err)
	}
	const name = matrixRoot + "/reports/summary.json"
	var report object
	if err := json.Unmarshal(p.read(name), &report); err != nil {
		t.Fatal(err)
	}
	rows := report["results"].([]any)
	// These are controlled comparison summaries. The public records are built
	// from the corresponding synthetic file pins, never from an external run.
	expected := map[string]object{
		"microsoft/powershell/stable/macos/pkg-arm64": {},
		"mozilla/firefox/stable/macos/pkg":            {"cask": "lag"},
		"microsoft/powershell/stable/windows/msi-x64": {"winget": "agree", "chocolatey": "lag"},
		"mozilla/firefox/stable/windows/msi-x64":      {"winget": "ahead", "chocolatey": "lag"},
	}
	for _, item := range rows {
		row := item.(object)
		target := row["target"].(string)
		sources, ok := expected[target]
		if !ok {
			t.Fatalf("unexpected or duplicate target %s", target)
		}
		row["sources"] = sources
		delete(expected, target)
	}
	if len(expected) != 0 {
		t.Fatal("incomplete control", expected)
	}
	p.write(name, report)
	complete := p.read(name)
	report["results"] = rows[:3]
	p.write(name, report)
	if out, err := p.qualify(); err == nil || !strings.Contains(out, "four stable targets") {
		t.Fatalf("expected missing target diagnosis, got %q (%v)", out, err)
	}

	p.write(name, complete)
	if out, err := p.qualify(); err != nil {
		t.Fatalf("complete: %s %v", out, err)
	}
	if out, err := p.command(
		append([]string{"qualify", "--input", p.path(matrixRoot)}, identity()...)...); err == nil {
		t.Fatalf("fixture accepted for live run %s", out)
	}
	t.Run("missing fixture marker", func(t *testing.T) {
		defer p.write(name, complete)
		delete(report["dispatch"].(object), "fixture")
		report["results"] = rows
		p.write(name, report)
		if out, err := p.command(
			append(
				[]string{"qualify", "--input", p.path(matrixRoot)},
				identity()...)...); err == nil {
			t.Fatalf("accepted unmarked fixture: %s", out)
		}
	})
	for _, flag := range []string{"--engine-commit", "--products-commit", "--run-id", "--correlation"} {
		replacement := strings.Repeat("c", 40)
		if flag == "--run-id" {
			replacement = "43"
		}
		if flag == "--correlation" {
			replacement = "bccff501-c4bb-4b55-8c0a-0d70c31c3c31"
		}
		args := append(
			[]string{"qualify", "--fixture", "--input", p.path(matrixRoot)},
			identity()...)
		if out, err := p.command(append(args, flag, replacement)...); err == nil {
			t.Fatalf("accepted mismatched %s: %s", flag, out)
		}
	}
	for nameCase, change := range map[string]func([]any){
		"missing comparison": func(r []any) { delete(r[1].(object), "sources") },
		"timeout":            func(r []any) { r[1].(object)["sources"] = object{"cask": "unavailable"} },
		"invented agreement": func(r []any) { r[1].(object)["sources"] = object{"cask": "agree"} },
		"duplicate":          func(r []any) { r[3] = r[1] },
		"swapped platform": func(r []any) {
			a, b := r[1].(object), r[3].(object)
			a["target"], b["target"] = b["target"], a["target"]
		},
		"wrong file digest": func(r []any) { r[0].(object)["sha256"] = strings.Repeat("d", 64) },
		"wrong version":     func(r []any) { r[0].(object)["version"] = "77.1.2" },
		"held":              func(r []any) { r[0].(object)["status"] = "hold" },
	} {
		t.Run(nameCase, func(t *testing.T) {
			var copyReport object
			if err := json.Unmarshal(complete, &copyReport); err != nil {
				t.Fatal(err)
			}
			change(copyReport["results"].([]any))
			p.write(name, copyReport)
			if out, err := p.qualify(); err == nil {
				t.Fatalf("accepted %s: %s", nameCase, out)
			}
		})
	}
	// Build valid new generations for each negative control so the check
	// cannot pass simply by rejecting a broken inventory or stale view pin.
	for _, tc := range []struct {
		name, platform string
		change         func(object)
	}{
		{"team", "macos", func(m object) { m["evidence"].([]any)[0].(object)["signature"].(object)["team_id"] = "XXXXXXXXXX" }},
		{"organization", "windows", func(m object) {
			m["evidence"].([]any)[0].(object)["signature"].(object)["subject_o"] = "Wrong organization"
		}},
		{"assessment", "macos", func(m object) { m["evidence"] = m["evidence"].([]any)[:1] }},
		{"signature", "windows", func(m object) { delete(m, "evidence") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := "out/jobs/" + tc.platform + "/observations.json"
			original := p.read(file)
			defer p.write(file, original)
			var data object
			if err := json.Unmarshal(original, &data); err != nil {
				t.Fatal(err)
			}
			tc.change(
				data["items"].([]any)[0].(object)["observation"].(object)["metadata"].(object),
			)
			p.write(file, data)
			if out, err := p.join(plan, tc.name); err != nil {
				t.Fatalf("control should be internally consistent: %s %v", out, err)
			}
			p.write(tc.name+"/preview/reports/summary.json", complete)
			out, err := p.command(
				append(
					[]string{"qualify", "--fixture", "--input", p.path(tc.name + "/preview")},
					identity()...)...)
			if err == nil || !strings.Contains(out, "native evidence") {
				t.Fatalf("expected scoped native evidence failure, got %s (%v)", out, err)
			}
		})
	}
}

func (p *pilot) addSignatures() {
	signers := map[string]string{
		psKey:                                    "UBF8T346G9",
		macKey:                                   "43AQ936H96",
		"mozilla/firefox/stable/windows/msi-x64": "Mozilla Corporation",
		"microsoft/powershell/stable/windows/msi-x64": "Microsoft Corporation",
	}
	for _, platform := range []string{"macos", "windows"} {
		file := "out/jobs/" + platform + "/observations.json"
		var job object
		if err := json.Unmarshal(p.read(file), &job); err != nil {
			p.t.Fatal(err)
		}
		for _, entry := range job["items"].([]any) {
			obs := entry.(object)["observation"].(object)
			key := obs["job"].(object)["claims"].([]any)[0].(object)["target"].(string)
			sig := object{"valid": true, "matches_manifest": true}
			tool := "registryctl/pkgutil"
			if platform == "macos" {
				sig["format"] = "apple_pkg"
				sig["team_id"] = signers[key]
			} else {
				tool = "registryctl/Get-AuthenticodeSignature"
				sig["format"] = "authenticode"
				sig["subject_o"] = signers[key]
			}
			evidence := object{
				"schema":     "appupdateregistry/v0",
				"kind":       "Evidence",
				"check":      "signature",
				"result":     "pass",
				"checked_at": obs["availability"].(object)["at"],
				"subject":    object{"sha256": obs["sha256"]},
				"context": object{
					"target":                  "container",
					"product_manifest_sha256": obs["product_manifest_sha256"],
				},
				"checker": object{
					"runner":   platform + "/amd64",
					"name":     tool,
					"version":  "synthetic",
					"os_build": "fixture",
				},
				"signature": sig,
			}
			checks := []object{evidence}
			if platform == "macos" {
				for _, tool := range []string{"spctl", "stapler"} {
					checks = append(checks, object{
						"schema":     "appupdateregistry/v0",
						"kind":       "Evidence",
						"check":      "notarization",
						"result":     "recorded",
						"checked_at": obs["availability"].(object)["at"],
						"subject":    evidence["subject"],
						"context": object{
							"target":                  "container",
							"product_manifest_sha256": obs["product_manifest_sha256"],
							"tool":                    tool,
						},
						"checker": object{
							"runner":   "macos/arm64",
							"name":     "registryctl/" + tool,
							"version":  "synthetic",
							"os_build": "fixture",
						},
						"notarization": object{"assessment": "accepted"},
					})
				}
			}
			obs["metadata"].(object)["evidence"] = checks
		}
		p.write(file, job)
	}
}
