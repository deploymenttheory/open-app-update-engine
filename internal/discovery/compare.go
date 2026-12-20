package discovery

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"strings"

	"github.com/deploymenttheory/open-app-update-engine/internal/discovery/adapters/winget"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

// An assertion is either an original catalogue result or a failed lookup.
type Assertion struct {
	Catalogue string  `json:"catalogue"`
	Claim     *Result `json:"claim,omitempty"`
	Failure   string  `json:"failure,omitempty"`
}
type Finding struct {
	Assertion
	Verdict string `json:"verdict"`
	Shared  bool   `json:"shared,omitempty"`
}
type Comparison struct {
	Selected   Result    `json:"selected"`
	Assertions []Finding `json:"assertions"`
	Hold       bool      `json:"hold"`
}
type subject struct {
	product  registry.Product
	spec     registry.ArtifactSpec
	platform string
	scheme   string
	choice   selection
	feed     selector
}

// Compare checks one selected file. It never advances a discovery cursor or
// replaces the primary observation with a catalogue result.
func Compare(input, profilePath string, products []registry.Product) (Comparison, error) {
	var job struct {
		Selected   Result      `json:"selected"`
		Assertions []Assertion `json:"assertions"`
	}
	var report Comparison
	raw, err := readInput(input, 8<<20)
	if err != nil || jsonv2.Unmarshal(raw, &job, jsonv2.RejectUnknownMembers(true)) != nil {
		return report, errRecording
	}
	return Reconcile(job.Selected, job.Assertions, profilePath, products)
}

// Reconcile repeats the comparison before admission using the original assertions.
func Reconcile(
	selected Result,
	assertions []Assertion,
	profilePath string,
	products []registry.Product,
) (Comparison, error) {
	var report Comparison
	r, err := openProfile(profilePath)
	if err != nil {
		return report, err
	}
	if err := r.Validate(products); err != nil {
		return report, err
	}

	if selected.Profile != r.profileRef || len(assertions) > r.profile.Limits.Candidates {
		return report, errProfile
	}
	target, err := r.subject(products, selected)
	if err != nil {
		return report, err
	}
	report.Selected = selected
	report.Assertions = make([]Finding, 0, len(assertions))
	upstream := map[string]bool{}
	remember(upstream, selected)
	groups := map[string][]int{}
	for _, a := range assertions {
		hasFailure := strings.TrimSpace(a.Failure) != ""
		if !Supports(a.Catalogue) || (a.Claim != nil) == hasFailure {
			return Comparison{}, errRecording
		}
		finding := Finding{Assertion: a, Verdict: "unavailable"}
		if a.Claim != nil {
			finding.Verdict = target.compare(selected, a.Catalogue, *a.Claim)
			finding.Shared = remember(upstream, *a.Claim)
			if finding.Verdict == "same-file" {
				key := algorithm(a.Claim.Digest)
				groups[key] = append(groups[key], len(report.Assertions))
			}
		}
		report.Assertions = append(report.Assertions, finding)
	}
	for key, indexes := range groups {
		report.compareHashes(key, indexes)
	}
	return report, nil
}

// With no primary digest for this algorithm, conflicting catalogues still
// require review. Agreement between catalogues alone cannot confirm the vendor.
func (r *Comparison) compareHashes(key string, indexes []int) {
	baseline := r.Selected.Digest
	hasPrimary := baseline != nil && algorithm(baseline) == key
	if !hasPrimary {
		baseline = r.Assertions[indexes[0]].Claim.Digest
	}
	conflict := false
	for _, i := range indexes {
		finding := &r.Assertions[i]
		finding.Verdict = "incomparable"
		if !bytes.Equal(digestBytes(baseline), digestBytes(finding.Claim.Digest)) {
			finding.Verdict = "conflict"
			conflict = true
		} else if hasPrimary {
			finding.Verdict = "agree"
		}
	}
	if conflict {
		r.Hold = true
		if !hasPrimary {
			for _, i := range indexes {
				r.Assertions[i].Verdict = "conflict"
			}
		}
	}
}

// Shared references and explicit upstream identities are never extra votes.
func remember(seen map[string]bool, c Result) bool {
	shared := false
	for _, key := range []string{c.Ref, c.Provenance["upstream"], c.Source} {
		if key != "" {
			shared = shared || seen[key]
			seen[key] = true
		}
	}
	return shared
}

func (r *Replay) subject(products []registry.Product, c Result) (subject, error) {
	choice, ok := r.profile.Selections[c.Target]
	if !ok || c.Source == "" || c.Ref == "" || c.SeenAt.IsZero() || !validDigest(c.Digest) {
		return subject{}, errCandidate
	}
	for _, p := range products {
		for _, ch := range p.Channels {
			for _, f := range ch.Feeds {
				prefix := string(p.ID) + "/" + string(ch.ID) + "/" + string(f.Platform) + "/"
				for _, spec := range f.Artifacts {
					if c.Target != prefix+string(spec.ID) {
						continue
					}
					s := subject{
						product:  p,
						spec:     spec,
						platform: string(f.Platform),
						scheme:   ch.VersionScheme,
						choice:   choice,
					}
					if json.Unmarshal(f.Discover, &s.feed) != nil || !s.validSelection(c) {
						return subject{}, errCandidate
					}
					return s, nil
				}
			}
		}
	}
	return subject{}, errCandidate
}

func (s subject) validSelection(c Result) bool {
	if c.Arch != s.spec.Arch || s.spec.URLKind == nil || c.URLKind != *s.spec.URLKind ||
		registry.CheckVersionKey(s.scheme, c.Version, nil) != nil {
		return false
	}
	var hosts []string
	if s.platform == "macos" {
		hosts = s.product.Platforms.Macos.DownloadHosts
	} else {
		hosts = s.product.Platforms.Windows.DownloadHosts
	}
	if checkDownload(c.URL, hosts) != nil {
		return false
	}
	if s.feed.Strategy == "derived" {
		name := s.feed.Params["catalogue"]
		return c.Role == "derived" && catalogues[name].derived &&
			s.matches(name, s.feed.Params["id"], c)
	}
	if c.Role != "" || s.feed.URL != "" && s.feed.URL != c.Source {
		return false
	}
	return s.spec.URL == nil || strings.ReplaceAll(*s.spec.URL, "{version}", c.Version) == c.URL
}

func (s subject) matches(name, id string, c Result) bool {
	if !Platform(name, s.platform) || id == "" {
		return false
	}
	for key, want := range map[string]string{"type": s.spec.Type, "scope": s.spec.Scope, "locale": s.choice.Locale} {
		if got, ok := c.Provenance[key]; ok && got != want {
			return false
		}
	}
	switch name {
	case "winget":
		return c.Source == winget.Repository && c.Provenance["id"] == id &&
			s.choice.Locale != "" && c.Provenance["locale"] != "" && c.Provenance["type"] != "" &&
			c.Provenance["scope"] != ""
	case "cask":
		return c.Provenance["token"] == id &&
			c.Source == "https://formulae.brew.sh/api/cask/"+id+".json"
	case "chocolatey":
		return c.Provenance["requested"] == id &&
			strings.HasPrefix(c.Source, "https://community.chocolatey.org/api/v2/package/")
	}
	return false
}

func (s subject) compare(selected Result, name string, c Result) string {
	if c.Target != selected.Target || c.Arch != selected.Arch || c.Profile != selected.Profile ||
		c.Role != "comparison" ||
		s.product.External == nil {
		return "incomparable"
	}
	if c.Source == "" || c.Ref == "" || c.URL == "" || c.SeenAt.IsZero() {
		return "missing"
	}
	ids := catalogues[name].external(s.product.External)
	if len(ids) != 1 || !s.matches(name, string(ids[0]), c) {
		return "incomparable"
	}
	version, err := s.choice.resolve(nil, c.Version, s.scheme)
	if err != nil {
		return "incomparable"
	}
	if version != selected.Version {
		order, err := registry.CompareVersions(s.scheme, version, selected.Version)
		if err != nil || order == 0 {
			return "incomparable"
		}
		if order < 0 {
			return "lag"
		}
		return "ahead"
	}
	if c.URL != selected.URL || c.Digest == nil || !validDigest(c.Digest) {
		return "incomparable"
	}
	return "same-file"
}

func algorithm(
	d *Digest,
) string {
	return strings.ToLower(strings.ReplaceAll(d.Algorithm, "-", ""))
}

func digestBytes(d *Digest) []byte {
	if d.Encoding == "hex" {
		v, _ := hex.DecodeString(d.Value)
		return v
	}
	v, _ := base64.StdEncoding.Strict().DecodeString(d.Value)
	return v
}
