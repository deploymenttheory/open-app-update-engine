package main

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

var (
	errNative     = errors.New("missing or inconsistent native evidence")
	errComparison = errors.New("missing or inconclusive source comparison")
)

func comparisons(row outcome, file registry.ViewArtifact) bool {
	names := catalogues(row.Target, "")
	if len(names) != len(row.Sources) {
		return false
	}
	if !slices.ContainsFunc(file.Sources, func(s registry.SourceStatement) bool {
		return s.Source == "feed" && s.Version != nil && string(*s.Version) == row.Version &&
			s.URL != nil &&
			*s.URL == *file.URL
	}) {
		return false
	}
	for _, name := range names {
		// The writer admits secondary statements only on same-file agreement.
		linked := slices.ContainsFunc(file.Sources, func(s registry.SourceStatement) bool {
			return s.Source == name && s.URL != nil && *s.URL == *file.URL && s.Digest != nil
		})
		verdict := row.Sources[name]
		if linked != (verdict == "agree") ||
			!slices.Contains([]string{"agree", "lag", "ahead", "incomparable"}, verdict) {
			return false
		}
	}
	return true
}

func scoped(file registry.ViewArtifact, e registry.Evidence, tool string) bool {
	return e.Subject.SHA256 == file.Digests.SHA256 && e.Checker.OSBuild != nil &&
		strings.HasPrefix(string(e.Checker.Runner), string(file.Platform)+"/") &&
		string(e.Checker.Name) == "registryctl/"+tool &&
		string(e.Context["target"]) == `"container"` &&
		string(e.Context["product_manifest_sha256"]) == `"`+string(file.ProductManifestSHA256)+`"`
}

func signed(file registry.ViewArtifact, platforms *registry.Platforms) bool {
	var e registry.Evidence
	if platforms == nil || json.Unmarshal(file.Checks.Signature, &e) != nil || e.Result != "pass" ||
		e.Signature == nil ||
		!e.Signature.Valid ||
		!e.Signature.MatchesManifest {
		return false
	}
	sig := e.Signature
	if file.Platform == "macos" {
		var policy struct {
			Method string          `json:"method"`
			Teams  []registry.Text `json:"team_ids"` //nolint:tagliatelle // Registry v0.
		}
		return platforms.Macos != nil && scoped(file, e, "pkgutil") && sig.Format == "apple_pkg" &&
			sig.TeamID != nil &&
			json.Unmarshal(platforms.Macos.Signing, &policy) == nil &&
			policy.Method == "developer_id" &&
			slices.Contains(policy.Teams, *sig.TeamID)
	}
	var policy struct {
		Method  string              `json:"method"`
		Signers []map[string]string `json:"signers"`
	}
	if platforms.Windows == nil || !scoped(file, e, "Get-AuthenticodeSignature") ||
		sig.Format != "authenticode" ||
		sig.SubjectO == nil ||
		json.Unmarshal(platforms.Windows.Signing, &policy) != nil ||
		policy.Method != "authenticode" {
		return false
	}
	for _, s := range policy.Signers {
		if s["subject_o"] == string(*sig.SubjectO) &&
			(s["subject_cn"] == "" || sig.SubjectCn != nil && s["subject_cn"] == string(*sig.SubjectCn)) &&
			(s["issuer_cn"] == "" || sig.IssuerCn != nil && s["issuer_cn"] == string(*sig.IssuerCn)) {
			return true
		}
	}
	return false
}

// The two notarization tools have distinct contexts. The release summary
// may therefore omit both. Check the verified records for each context.
func assessed(file registry.ViewArtifact, checks []registry.Evidence) bool {
	var assessment, ticket bool
	for _, e := range checks {
		if e.Check != "notarization" || e.Notarization == nil {
			continue
		}
		switch string(e.Context["tool"]) {
		case `"spctl"`:
			if scoped(file, e, "spctl") {
				assessment = (e.Result == "recorded" || e.Result == "pass") &&
					e.Notarization.Assessment == "accepted"
			}
		case `"stapler"`:
			if scoped(file, e, "stapler") {
				ticket = e.Result == "recorded"
			}
		}
	}
	return assessment && ticket
}
