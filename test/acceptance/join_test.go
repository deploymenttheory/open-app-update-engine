package acceptance_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func (p *pilot) dispatch(flags ...string) string {
	args := append([]string{"dispatch", "--offline", "--output", p.path("control")}, identity()...)
	if err := p.must(append(args, flags...)...); err != nil {
		p.t.Fatal(err)
	}
	return p.path("control/dispatch.json")
}

func (p *pilot) collectJobs(plan string, platforms ...string) {
	for _, platform := range platforms {
		if err := p.must(p.worker(platform, "--expected", plan, "--job-only")...); err != nil {
			p.t.Fatal(err)
		}
	}
}

func (p *pilot) join(plan, root string) (string, error) {
	return p.command(
		"build",
		"--input",
		p.path("out/jobs"),
		"--expected",
		plan,
		"--output",
		p.path(root+"/preview/registry"),
	)
}

func TestJoinJobs(t *testing.T) {
	p := &pilot{t: t, binary: compile(t), dir: t.TempDir()}
	p.prepare()
	plan := p.dispatch()
	p.collectJobs(plan, "windows", "macos")
	out, err := p.join(plan, "complete")
	if err != nil {
		t.Fatalf("complete pair: %v %s", err, out)
	}
	summary := string(p.read("complete/preview/reports/summary.json"))
	for _, want := range []string{correlation, "winget", "chocolatey", "cask", macKey, psKey, "mozilla/firefox/stable/windows/msi-x64", "microsoft/powershell/stable/windows/msi-x64"} {
		if !strings.Contains(summary, want) {
			t.Errorf("missing %s in %s", want, summary)
		}
	}
	if strings.Count(summary, `"status":"bound"`) != 4 ||
		!bytes.Contains(
			p.read("complete/preview/reports/verification.json"),
			[]byte(`"trusted":false`),
		) {
		t.Fatal(summary)
	}
	const file = "out/jobs/macos/observations.json"
	original := p.read(file)
	for name, pair := range map[string][2]string{
		"run":        {`"run":"42"`, `"run":"43"`},
		"inside":     {`"commit":"aaaa`, `"commit":"cccc`},
		"products":   {strings.Repeat("a", 40), strings.Repeat("d", 40)},
		"engine":     {strings.Repeat("b", 40), strings.Repeat("c", 40)},
		"profile":    {`"profile":"sha256:`, `"profile":"sha256:0`},
		"unexpected": {`"target":"` + macKey, `"target":"` + psKey},
		"credential": {"https://archive.mozilla.org/current.pkg", "https://archive.mozilla.org/current.pkg?X-Amz-Signature=credential-sentinel"},
		"concealed":  {`"field":"pkg.version"`, `"field":"credential-sentinel"`},
		"unknown":    {`"run":"42"`, `"run":"42","authorization":"credential-sentinel"`},
	} {
		t.Run(name, func(t *testing.T) {
			altered := bytes.ReplaceAll(original, []byte(pair[0]), []byte(pair[1]))
			if bytes.Equal(original, altered) {
				t.Fatal("mutation did not apply")
			}
			p.write(file, altered)
			defer p.write(file, original)
			p.reject(t, plan, name)
		})
	}
	installer := "out/jobs/windows/app.msi"
	p.write(installer, []byte("credential-sentinel"))
	p.reject(t, plan, "extra")
	if err = os.Remove(p.path(installer)); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(p.path("out/jobs/windows"), p.path("windows")); err != nil {
		t.Fatal(err)
	}
	p.reject(t, plan, "missing")
	plan = p.dispatch("--platform", "macos", "--product", "mozilla/firefox", "--source", "json")
	p.reject(t, plan, "wrongsubset")
	p.collectJobs(plan, "macos")
	out, err = p.join(plan, "filtered")
	if err != nil {
		t.Fatalf("filtered %s %v", out, err)
	}
	if bytes.Contains(
		p.read("filtered/preview/registry/v0/index.json"),
		[]byte("microsoft/powershell"),
	) {
		t.Fatal("unselected PowerShell view in Firefox preview")
	}
	data := string(p.read("filtered/preview/reports/summary.json"))
	if strings.Count(data, `"status":"bound"`) != 1 || strings.Contains(data, "cask") ||
		!strings.Contains(data, macKey) {
		t.Fatal(data)
	}
}

func (p *pilot) reject(t *testing.T, plan, name string) {
	t.Helper()
	name = "rejections/" + name
	out, err := p.join(plan, name)
	if err == nil {
		t.Fatalf("%s accepted", name)
	}
	if _, err = os.Stat(p.path(name + "/preview")); !os.IsNotExist(err) {
		t.Fatalf("%s left a preview", name)
	}
	data, err := os.ReadFile(filepath.Join(p.dir, name, "reports", "summary.json"))
	if err != nil || !bytes.Contains(data, []byte("failed")) ||
		strings.Contains(out+string(data), "credential-sentinel") ||
		strings.Contains(out+string(data), "X-Amz-") {
		t.Fatalf("%s missing or unsafe diagnostic %v %s %s", name, err, out, data)
	}
}

func TestDispatchInputs(t *testing.T) {
	p := &pilot{t: t, binary: compile(t), dir: t.TempDir()}
	p.prepare()
	for _, args := range [][]string{{"--product", "unlisted/app"}, {"--correlation", "not-uuid"}, {"--products-commit", "main"}, {"--engine-commit", "abcd"}, {"--run-id", "123\nunsafe"}, {"--platform", "macos", "--source", "winget"}, {"--product", "microsoft/powershell", "--source", "cask"}} {
		flags := append(
			[]string{"dispatch", "--offline", "--output", p.path("control")},
			identity()...)
		if out, err := p.command(append(flags, args...)...); err == nil {
			t.Fatalf("accepted %v: %s", args, out)
		}
	}
}

func exampleJobs(t *testing.T) (*pilot, string) {
	p := &pilot{t: t, binary: compile(t), dir: t.TempDir()}
	for _, name := range []string{"firefox/mozilla/firefox.yaml", "powershell/microsoft/powershell.yaml"} {
		data, err := os.ReadFile("../../tools/registryctl/testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		_, path, _ := strings.Cut(name, "/")
		p.write("products/"+path, data)
	}
	plan := p.dispatch()
	for _, platform := range []string{"windows", "macos"} {
		if err := p.must(
			"run",
			"--expected",
			plan,
			"--fixture",
			"../../examples/pilot",
			"--output",
			p.path("out"),
			"--job-only",
			"--platform",
			platform,
		); err != nil {
			t.Fatal(err)
		}
	}
	return p, plan
}

func TestPilotExample(t *testing.T) {
	p, plan := exampleJobs(t)
	if out, err := p.join(plan, "example"); err != nil {
		t.Fatalf("example %s %v", out, err)
	}
	summary := string(p.read("example/preview/reports/summary.json"))
	for _, text := range []string{`"cask":"lag"`, `"winget":"agree"`, `"chocolatey":"unavailable"`, `"fixture":true`} {
		if !strings.Contains(summary, text) {
			t.Fatalf("missing %s in %s", text, summary)
		}
	}
}
