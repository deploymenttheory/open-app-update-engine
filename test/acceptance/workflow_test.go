package acceptance_test

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestPilotWorkflow(t *testing.T) {
	raw, err := os.ReadFile("../../.github/workflows/pilot.yml")
	if err != nil {
		t.Fatal(err)
	}
	var wf struct {
		On          map[string]any    `yaml:"on"`
		Permissions map[string]string `yaml:"permissions"`
		Jobs        map[string]struct {
			If    string `yaml:"if"`
			Steps []struct {
				Run  string         `yaml:"run"`
				Uses string         `yaml:"uses"`
				With map[string]any `yaml:"with"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if yaml.Unmarshal(raw, &wf) != nil || len(wf.On) != 1 || wf.On["workflow_dispatch"] == nil ||
		len(wf.Permissions) != 1 ||
		wf.Permissions["contents"] != "read" {
		t.Fatal("expected a manual read-only workflow")
	}
	if !strings.Contains(wf.Jobs["dispatch"].If, "refs/heads/main") ||
		!strings.Contains(wf.Jobs["dispatch"].If, "repository.private") {
		t.Fatal("missing branch or visibility guard")
	}
	pin := regexp.MustCompile("@[0-9a-f]{40}$")
	found := map[string]bool{}
	for name, job := range wf.Jobs {
		for _, step := range job.Steps {
			if strings.Contains(step.Run, "${{") || step.Uses != "" && !pin.MatchString(step.Uses) {
				t.Errorf("unsafe step %s", name)
			}
			if strings.HasPrefix(step.Uses, "actions/checkout@") && step.With["repository"] != nil {
				t.Errorf("unexpected second repository checkout in %s", name)
			}
			if strings.HasPrefix(step.Uses, "actions/upload-artifact@") {
				path, _ := step.With["path"].(string)
				switch strings.TrimSpace(path) {
				case "preview/":
					if name != "aggregate" || step.With["name"] != "pilot-preview" {
						t.Fatal("unexpected preview upload")
					}
					found["preview"] = true
				case "jobs/${{ matrix.platform }}/observations.json":
					found["observations"] = true
				case "reports/summary.json\nreports/summary.md":
					found["reports"] = true
				default:
					t.Errorf("unapproved artifact path %q", path)
				}
			}
		}
	}
	if len(found) != 3 {
		t.Fatal(found)
	}
	for _, needle := range []string{"run --live", "--expected dispatch.json", "build --input jobs", "--output preview/registry", "verify --preview", "fail-fast: false", "macos-latest", "windows-latest", "products_commit", "correlation", "merge-base --is-ancestor", "products/mozilla/firefox.yaml", "products/microsoft/powershell.yaml"} {
		if !strings.Contains(string(raw), needle) {
			t.Errorf("missing %q", needle)
		}
	}
}

func TestNativeMode(t *testing.T) {
	p := &pilot{t: t, binary: compile(t), dir: t.TempDir()}
	p.prepare()
	out, err := p.command("run", "--help")
	if err != nil || !strings.Contains(out, "--live") {
		t.Fatal("missing explicit live mode")
	}
	plan := p.dispatch()
	for _, args := range [][]string{p.worker("macos", "--live", "--expected", plan), {"run", "--live", "--platform", "windows", "--expected", plan}, {"run", "--platform", "macos", "--expected", plan}} {
		if _, err = p.command(args...); err == nil {
			t.Fatal("accepted incompatible mode")
		}
	}
}
