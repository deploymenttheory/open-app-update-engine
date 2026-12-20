package publication

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

type notice struct {
	registry.Notice
	id  string
	raw json.RawMessage
}

type Notices struct {
	ordered     []notice
	cancelled   map[string]bool
	withdrawals map[string]notice
}

// ReviewNotices consumes the reviewed notice set in issue order. A cancellation
// refers to a specific earlier withdrawal, even when several cover one target.
func ReviewNotices(s registry.Snapshot, at registry.UTC, docs []json.RawMessage) (Notices, error) {
	out := Notices{cancelled: map[string]bool{}, withdrawals: map[string]notice{}}
	for _, doc := range docs {
		data, err := registry.Validate(doc)
		if err != nil {
			return Notices{}, fmt.Errorf("notice: %w", err)
		}
		var n registry.Notice
		if json.Unmarshal(data, &n) != nil || n.Kind != "Notice" ||
			instant(n.IssuedAt).After(instant(at)) ||
			strings.TrimSpace(string(n.Ref)) == "" ||
			strings.TrimSpace(string(n.IssuedBy)) == "" {
			return Notices{}, errPreview
		}
		out.ordered = append(out.ordered, notice{n, hash(data), data})
	}
	slices.SortFunc(out.ordered, func(a, b notice) int {
		if byTime := instant(a.IssuedAt).Compare(instant(b.IssuedAt)); byTime != 0 {
			return byTime
		}
		return strings.Compare(a.id, b.id)
	})
	for _, n := range out.ordered {
		if !out.accept(s, n) {
			return Notices{}, fmt.Errorf("%w: invalid %s notice %s", errPreview, n.Type, n.id)
		}
	}
	return out, nil
}

func (n Notices) accept(s registry.Snapshot, v notice) bool {
	switch v.Type {
	case "withdrawn":
		key := registry.ReleaseKey{Product: v.Product, Channel: *v.Channel, Version: *v.Version}
		chain := s.Releases[key]
		if len(chain) == 0 {
			return false
		}
		rev := int64(1)
		if v.Revision != nil {
			rev = *v.Revision
			if _, ok := s.Resolve(key, rev, *v.Platform, *v.ArtifactID, *v.SHA256); !ok {
				return false
			}
		}
		n.withdrawals[v.id] = v
		return !instant(v.IssuedAt).Before(instant(chain[rev-1].Revision.At))
	case "reinstated":
		ref := string(*v.WithdrawalSHA256)
		w, ok := n.withdrawals[ref]
		if !ok || n.cancelled[ref] || v.Product != w.Product ||
			!instant(v.IssuedAt).After(instant(w.IssuedAt)) {
			return false
		}
		n.cancelled[ref] = true
		return true
	case "signer_transition":
		prev := signer(s.Manifests[*v.PreviousManifestSHA256], v)
		next := signer(s.Manifests[*v.NextManifestSHA256], v)
		return len(prev) > 0 && len(next) > 0 && !bytes.Equal(prev, next)
	}
	return false
}

func signer(data []byte, n notice) json.RawMessage {
	var p registry.Product
	if json.Unmarshal(data, &p) != nil || p.ID != n.Product || p.Platforms == nil {
		return nil
	}
	if *n.Platform == "windows" && p.Platforms.Windows != nil {
		return p.Platforms.Windows.Signing
	}
	if *n.Platform == "macos" && p.Platforms.Macos != nil {
		return p.Platforms.Macos.Signing
	}
	return nil
}

func (v notice) applies(r registry.Release, a registry.Artifact) bool {
	if v.Product != r.Product {
		return false
	}
	if v.Type == "signer_transition" {
		return *v.Platform == a.Platform &&
			(a.ProductManifestSHA256 == *v.PreviousManifestSHA256 || a.ProductManifestSHA256 == *v.NextManifestSHA256)
	}
	return *v.Channel == r.Channel && *v.Version == r.Version && (v.Revision == nil ||
		(*v.Revision <= r.Revision.Number && *v.ArtifactID == a.ID && *v.Platform == a.Platform && *v.SHA256 == a.Digests.SHA256))
}

func (n Notices) Withdrawn(r registry.Release, a registry.Artifact) bool {
	for id, w := range n.withdrawals {
		if !n.cancelled[id] && w.applies(r, a) {
			return true
		}
	}
	return false
}

func (n Notices) For(r registry.Release) []json.RawMessage {
	out := []json.RawMessage{}
	for _, v := range n.ordered {
		subject := v
		if v.Type == "reinstated" {
			subject = n.withdrawals[string(*v.WithdrawalSHA256)]
		}
		for _, a := range r.Artifacts {
			if subject.applies(r, a) {
				out = append(out, v.raw)
				break
			}
		}
	}
	return out
}

// A current Product may have changed since the bytes were recorded. Follow
// issue-ordered reviews without rewriting the original manifest or evidence.
func (n Notices) signingChanges(s registry.Snapshot, products map[string][]byte) error {
	for key, chain := range s.Releases {
		for _, r := range chain {
			for _, a := range r.Artifacts {
				scope := notice{
					Notice: registry.Notice{Product: key.Product, Platform: &a.Platform},
				}
				original := s.Manifests[a.ProductManifestSHA256]
				current := products[string(key.Product)]
				if bytes.Equal(original, current) {
					continue
				}
				policy := signer(original, scope)
				expected := signer(current, scope)
				if bytes.Equal(policy, expected) {
					continue
				}
				for _, v := range n.ordered {
					if v.Type != "signer_transition" || v.Product != key.Product ||
						*v.Platform != a.Platform {
						continue
					}
					if bytes.Equal(policy, signer(s.Manifests[*v.PreviousManifestSHA256], v)) {
						policy = signer(s.Manifests[*v.NextManifestSHA256], v)
					}
				}
				if !bytes.Equal(policy, expected) {
					return fmt.Errorf(
						"%w: unreviewed signer change for %s %s",
						errPreview,
						key.Product,
						a.Platform,
					)
				}
			}
		}
	}
	return nil
}
