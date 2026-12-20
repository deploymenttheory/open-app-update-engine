package registry

import (
	"encoding/json"
	"fmt"
	"reflect"
	"time"
)

func (b Batch) check(manifest []byte) error {
	if len(b.Items) == 0 {
		return errRecord
	}
	var p Product
	if json.Unmarshal(manifest, &p) != nil || p.Kind != "Product" || p.Platforms == nil ||
		checkChannels(p) != nil {
		return errRecord
	}
	digest := hashRecord(manifest)
	seen := map[string]bool{}
	for _, item := range b.Items {
		a := item.Artifact
		target := targetOf(a)
		if seen[target] || a.ProductManifestSHA256 != digest || !matchesSpec(p, b.Key, a, nil) {
			return fmt.Errorf("%w: duplicate or inconsistent target %s", errRecord, target)
		}
		seen[target] = true
		if item.Status != "bound" && item.Status != "pending" && item.Status != "hold" {
			return errRecord
		}
		if _, err := time.Parse(
			time.RFC3339,
			string(a.FirstSeen),
		); err != nil ||
			earlier(b.At, a.FirstSeen) {
			return errRecord
		}
	}
	return nil
}

func matchesSpec(p Product, k ReleaseKey, a Artifact, versionKey []int64) bool {
	if p.ID != k.Product || p.Kind != "Product" {
		return false
	}
	for _, ch := range p.Channels {
		if ch.ID != k.Channel ||
			CheckVersionKey(ch.VersionScheme, string(k.Version), versionKey) != nil {
			continue
		}
		for _, feed := range ch.Feeds {
			if feed.ID != a.FeedID || feed.Platform != a.Platform {
				continue
			}
			for _, spec := range feed.Artifacts {
				if spec.ID == a.ID {
					return spec.Arch == a.Arch && spec.Type == a.Type && spec.Scope == a.Scope &&
						reflect.DeepEqual(
							spec.Payload,
							a.Payload,
						) && reflect.DeepEqual(spec.Installer, a.Installer) &&
						reflect.DeepEqual(
							spec.Role,
							a.Role,
						) && reflect.DeepEqual(spec.URLKind, a.URLKind) && reflect.DeepEqual(spec.Obtain, a.Obtain)
				}
			}
		}
	}
	return false
}

// Check historical targets against their own manifests, including variants
// carried forward after the currently reviewed Product has changed.
func (s Snapshot) checkArtifacts(key ReleaseKey, r Release, chain []Release) error {
	prior := map[string]Artifact{}
	if len(chain) > 0 {
		for _, a := range chain[len(chain)-1].Artifacts {
			prior[targetOf(a)] = a
		}
	}
	seen := map[string]bool{}
	var first UTC
	for _, a := range r.Artifacts {
		id := targetOf(a)
		var p Product
		if seen[id] || earlier(r.Revision.At, a.FirstSeen) ||
			json.Unmarshal(s.Manifests[a.ProductManifestSHA256], &p) != nil ||
			!matchesSpec(p, key, a, r.VersionKey) {
			return fmt.Errorf("%w: invalid target or manifest for %s", errRecord, id)
		}
		seen[id] = true
		if first == "" || earlier(a.FirstSeen, first) {
			first = a.FirstSeen
		}
		if prev, ok := prior[id]; ok {
			if prev.Type != a.Type || prev.Arch != a.Arch || prev.Scope != a.Scope {
				return errRecord
			}
			if prev.Digests == a.Digests {
				if prev.FirstSeen != a.FirstSeen {
					return errRecord
				}
			} else if r.Revision.Reason != "artifact_replaced" {
				return errRecord
			}
			delete(prior, id)
		}
	}
	if len(prior) != 0 || len(chain) == 0 && first != r.FirstSeen {
		return errRecord
	}
	return nil
}
