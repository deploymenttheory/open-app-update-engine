package collection_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/deploymenttheory/open-app-update-engine/internal/collection"
	"github.com/deploymenttheory/open-app-update-engine/internal/discovery"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

func TestRollingAdmission(t *testing.T) {
	c := discovery.Result{
		Target:   "vendor/app/stable/windows/msi",
		URL:      "https://files.example.org/latest",
		URLKind:  "rolling",
		Version:  "100",
		Reported: []string{"101", "102"},
		Ref:      "feed",
		SeenAt:   time.Unix(1, 0),
	}
	p := collection.Policy{
		Scheme:   "dotted",
		Manifest: pin,
		Name:     "Editor",
		Spec:     registry.ArtifactSpec{ID: "msi", Type: "msi", URLKind: &c.URLKind},
		Versions: map[string]string{"build100": "100"},
	}
	key := registry.ReleaseKey{Product: "vendor/app", Channel: "stable", Version: "100"}
	o := collection.Observation{
		Manifest: pin,
		Job:      collection.Job{Claims: []discovery.Result{c}},
		SHA256:   pin,
		Size:     3,
		Availability: collection.Availability{
			Subject: pin,
			Served:  pin,
			Result:  "pass",
			URL:     c.URL,
			At:      c.SeenAt,
		},
		Status:  "bound",
		Version: "100",
		Binding: "package_metadata",
		Metadata: &collection.Metadata{
			Field:          "msi.comments",
			Version:        "build100",
			PackageVersion: "7.8",
			ProductCode:    "code",
			Publisher:      "Vendor",
		},
	}
	item, err := o.Admission(p, key, discovery.Comparison{Selected: c})
	if err != nil {
		t.Fatal(err)
	}
	a := item.Artifact
	if len(a.Sources) != 2 || *a.Sources[0].Version != "101" || *a.Sources[1].Version != "102" ||
		a.VersionBinding.ObservedVersion == nil ||
		*a.VersionBinding.ObservedVersion != "build100" {
		t.Fatalf("wrong bindings: %+v", a)
	}
	if len(a.Installs) != 1 || !bytes.Contains(a.Installs[0], []byte(`"display_version":"7.8"`)) {
		t.Fatal("lost wrapper build")
	}
	key.Version = "101"
	if _, err = o.Admission(p, key, discovery.Comparison{Selected: c}); err == nil {
		t.Fatal("attached rolling bytes to the trigger version")
	}
}
