package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/deploymenttheory/open-app-update-engine/internal/collection"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

func TestWindowsNative(t *testing.T) {
	j, job := inspectionFixture(t, "windows")
	name := filepath.Join(t.TempDir(), "empty package.msi")
	const create = `
$ErrorActionPreference='Stop'
$installer=New-Object -ComObject WindowsInstaller.Installer
$db=$installer.OpenDatabase($env:FIXTURE_MSI,3)
function Query([string]$sql) {
 $view=$db.OpenView($sql.Replace([char]64,[char]96))
 $view.Execute()
 $view.Close()
}
Query "CREATE TABLE @Property@ (@Property@ CHAR(72) NOT NULL, @Value@ CHAR(0) NOT NULL LOCALIZABLE PRIMARY KEY @Property@)"
Query "INSERT INTO @Property@ (@Property@,@Value@) VALUES ('ProductVersion','1.7.0')"
Query "INSERT INTO @Property@ (@Property@,@Value@) VALUES ('ProductCode','{01234567-1234-1234-1234-123456789ABC}')"
Query "INSERT INTO @Property@ (@Property@,@Value@) VALUES ('UpgradeCode','{98765432-1234-1234-1234-ABCDEF123456}')"
Query "INSERT INTO @Property@ (@Property@,@Value@) VALUES ('Manufacturer','Example')"
$db.Commit()
`
	cmd := exec.CommandContext(
		t.Context(),
		"powershell.exe",
		"-NoProfile",
		"-NonInteractive",
		"-Command",
		create,
	)
	cmd.Env = append(os.Environ(), "FIXTURE_MSI="+name)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create inert MSI: %v %s", err, out)
	}
	// Check the synthetic fixture independently, after the writer has exited.
	verify := exec.CommandContext(
		t.Context(),
		"powershell.exe",
		"-NoProfile",
		"-NonInteractive",
		"-Command",
		`
$ErrorActionPreference='Stop'
$env:PSModulePath = Join-Path $PSHOME 'Modules'
$status = (Get-AuthenticodeSignature -LiteralPath $env:FIXTURE_MSI).Status
if ($status -ne 'NotSigned') { throw "expected NotSigned for fixture, got $status" }
`,
	)
	verify.Env = cmd.Env
	if diag, err := verify.CombinedOutput(); err != nil {
		t.Fatalf("unsigned fixture check: %v %s", err, diag)
	}
	body, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	prepareInspection(t, j, job, body)
	// Keep native diagnostics confined to this generated test fixture.
	native := readMSI
	t.Cleanup(func() { readMSI = native })
	readMSI = func(ctx context.Context, path string) ([]byte, error) {
		data, err := native(ctx, path)
		if err != nil {
			t.Fatalf("read fixture: %v", err)
		}
		var fields map[string]string
		if json.Unmarshal(data, &fields) != nil || fields["version"] != "1.7.0" ||
			fields["product"] != productGUID ||
			fields["upgrade"] != upgradeGUID ||
			fields["publisher"] != "Example" ||
			fields["status"] != "NotSigned" {
			t.Fatalf("unexpected synthetic MSI response: %.500q", data)
		}
		return data, nil
	}
	out, err := stage(t, j, job, nil, "inspect")
	assertClean(t)
	var got collection.Observation
	if err != nil || json.Unmarshal([]byte(out), &got) != nil || got.Metadata == nil ||
		got.Metadata.PackageVersion != "1.7.0" ||
		got.Status != "hold" ||
		len(got.Metadata.Evidence) != 1 {
		t.Fatal(out, err)
	}
	var ev registry.Evidence
	if json.Unmarshal(got.Metadata.Evidence[0], &ev) != nil || ev.Result != "fail" ||
		ev.Signature == nil ||
		ev.Signature.Valid {
		t.Fatal(out)
	}
}
