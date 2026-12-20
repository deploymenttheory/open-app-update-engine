package collection

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/deploymenttheory/open-app-update-engine/internal/discovery"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

// Admission projects only public metadata. Recheck the version binding while
// preserving any holds made by native inspection or source comparison.
func (o Observation) Admission(
	p Policy,
	key registry.ReleaseKey,
	report discovery.Comparison,
) (registry.Admission, error) {
	var item registry.Admission
	if len(o.Job.Claims) == 0 || o.Manifest != p.Manifest || o.Size < 1 ||
		o.Availability.At.IsZero() ||
		o.Availability.Served != o.SHA256 {
		return item, ErrInput
	}
	c := o.Job.Claims[0]
	parts := strings.Split(c.Target, "/")
	if len(parts) != 5 || parts[0]+"/"+parts[1] != string(key.Product) ||
		parts[2] != string(key.Channel) ||
		o.Availability.URL != c.URL {
		return item, ErrInput
	}
	item.Status = o.Status
	if o.Status == "bound" {
		checked := o
		checked.bind(p, o.Metadata)
		if checked.Status != "bound" || o.Binding != checked.Binding ||
			checked.Version != o.Version ||
			o.Version != string(key.Version) ||
			o.Availability.Result != "pass" ||
			o.Availability.Subject != o.SHA256 {
			return item, ErrInput
		}
	}
	// Collect intentionally clears a changed pin's binding. Only that precise
	// failure is eligible for review. Re-establish its version independently,
	// then require the old pin to match the locked workspace and review.
	if o.Status == "hold" && o.Availability.Reason == "digest_mismatch" {
		prior := o.Job.Pins[string(key.Version)]
		if prior == "" || prior != o.Availability.Subject || prior == o.SHA256 ||
			o.Availability.Result != "fail" {
			return item, ErrInput
		}
		o.Job.Pins = nil
		o.bind(p, o.Metadata)
		if o.Status != "bound" || o.Version != string(key.Version) {
			return item, ErrInput
		}
		item.Status = "bound"
		item.Prior = registry.SHA256(prior)
	}
	if report.Hold {
		item.Status = "hold"
	}
	item.Artifact = o.artifact(p, registry.Platform(parts[3]), report)
	return item, nil
}

func (o Observation) artifact(
	p Policy,
	platform registry.Platform,
	report discovery.Comparison,
) registry.Artifact {
	c := o.Job.Claims[0]
	url := registry.HTTPS(c.URL)
	spec := p.Spec
	a := registry.Artifact{
		ID:        spec.ID,
		Arch:      spec.Arch,
		Type:      spec.Type,
		Scope:     spec.Scope,
		Payload:   spec.Payload,
		Installer: spec.Installer,
		Role:      spec.Role,
		URL:       &url,
		URLKind:   spec.URLKind,
		Platform:  platform,
		FeedID:    p.FeedID,
		ProductManifestSHA256: registry.SHA256(
			o.Manifest,
		),
		FirstSeen:    stamp(o.Availability.At),
		Size:         &o.Size,
		Digests:      registry.Digests{SHA256: registry.SHA256(o.SHA256)},
		DigestOrigin: "computed",
		VersionBinding: registry.VersionBinding{
			Method: o.Binding,
			Ref:    registry.Text(c.Ref),
		},
		Installs: installs(p, o.Metadata),
	}
	if c.ReleasedAt != nil {
		date := registry.Date(c.ReleasedAt.UTC().Format(time.DateOnly))
		a.ReleasedAt = &date
	}
	if o.Binding == "vendor_digest" {
		a.VersionBinding.Ref = registry.Text(o.Job.Checksum)
	}
	if o.Binding == "package_metadata" && o.Metadata != nil {
		v := registry.Text(o.Metadata.Version)
		a.VersionBinding.Ref = registry.Text(o.Metadata.Field)
		a.VersionBinding.ObservedVersion = &v
	}
	source := "feed"
	if c.Role == "derived" {
		source = p.Catalogue
	}
	for _, claim := range o.Job.Claims {
		a.Sources = append(a.Sources, statements(source, claim)...)
	}
	for _, finding := range report.Assertions {
		if finding.Verdict == "agree" && finding.Claim != nil {
			a.Sources = append(a.Sources, statements(finding.Catalogue, *finding.Claim)...)
		}
	}
	return a
}

func stamp(t time.Time) registry.UTC { return registry.UTC(t.UTC().Format(time.RFC3339Nano)) }

func statement(source string, c discovery.Result) registry.SourceStatement {
	v, url := registry.Text(c.Version), registry.HTTPS(c.URL)
	s := registry.SourceStatement{
		Source:  source,
		Ref:     registry.Text(c.Ref),
		SeenAt:  stamp(c.SeenAt),
		Version: &v,
		URL:     &url,
	}
	if c.Current && source == "feed" {
		s.Current = json.RawMessage("true")
	}
	if c.Digest != nil {
		s.Digest = &struct {
			Algorithm registry.Text `json:"algorithm"`
			Encoding  string        `json:"encoding"`
			Value     registry.Text `json:"value"`
		}{registry.Text(c.Digest.Algorithm), c.Digest.Encoding, registry.Text(c.Digest.Value)}
	}
	return s
}

func statements(source string, c discovery.Result) []registry.SourceStatement {
	if len(c.Reported) == 0 {
		return []registry.SourceStatement{statement(source, c)}
	}
	out := make([]registry.SourceStatement, 0, len(c.Reported))
	for _, version := range c.Reported {
		copyClaim := c
		copyClaim.Version = version
		if c.URLKind == "rolling" && version != c.Version {
			copyClaim.Digest = nil
			copyClaim.Current = false
		}
		out = append(out, statement(source, copyClaim))
	}
	return out
}

func installs(p Policy, m *Metadata) []registry.Install {
	if m == nil || m.PackageVersion == "" {
		return []registry.Install{}
	}
	var fields map[string]string
	switch {
	case p.Spec.Type == "pkg" && m.Identifier != "":
		fields = map[string]string{
			"kind":        "pkg_receipt",
			"pkg_id":      m.Identifier,
			"pkg_version": m.PackageVersion,
		}
	case p.Spec.Type == "msi" && m.ProductCode != "" && p.Name != "":
		fields = map[string]string{
			"kind":            "arp",
			"name":            p.Name,
			"product_code":    m.ProductCode,
			"display_version": m.PackageVersion,
		}
		if m.Publisher != "" {
			fields["publisher"] = m.Publisher
		}
		if m.UpgradeCode != "" {
			fields["upgrade_code"] = m.UpgradeCode
		}
	default:
		return []registry.Install{}
	}
	data, _ := json.Marshal(fields)
	return []registry.Install{data}
}
