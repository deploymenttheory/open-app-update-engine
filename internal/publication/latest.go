package publication

import (
	"fmt"
	"maps"
	"slices"

	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

// Candidate is one artifact on a channel's highest valid release revision.
type Candidate struct {
	Artifact registry.Artifact
	Version  registry.Text
	Revision int64
	Release  string
	Flags    []string
	Checks   map[string]registry.Result
}

type Entry struct {
	Platform registry.Platform          `json:"platform"`
	Arch     registry.Arch              `json:"arch"`
	Artifact registry.Slug              `json:"artifact"`
	Version  registry.Text              `json:"version"`
	Revision int64                      `json:"revision"`
	URL      *registry.HTTPS            `json:"url,omitempty"`
	Obtain   *string                    `json:"obtain,omitempty"`
	SHA256   registry.SHA256            `json:"sha256"`
	Checks   map[string]registry.Result `json:"checks"`
	Flags    []string                   `json:"flags"`
	Basis    string                     `json:"basis"`
	Release  string                     `json:"release"`
}

func target(a registry.Artifact) string {
	return string(a.Platform) + "/" + string(a.Arch) + "/" + string(a.ID)
}

func Latest(scheme string, values []Candidate) ([]Entry, error) {
	groups := map[string][]Candidate{}
	for _, v := range values {
		key := target(v.Artifact)
		groups[key] = append(groups[key], v)
	}
	out := make([]Entry, 0, len(groups))
	for _, key := range slices.Sorted(maps.Keys(groups)) {
		group := groups[key]
		versions := make([]registry.VersionCandidate, 0, len(group))
		for _, v := range group {
			c := registry.VersionCandidate{
				Raw:       string(v.Version),
				Withdrawn: slices.Contains(v.Flags, "withdrawn"),
			}
			for _, s := range v.Artifact.Sources {
				if s.Source == "feed" && string(s.Current) == "true" &&
					instant(s.SeenAt).After(c.CurrentAt) {
					c.CurrentAt = instant(s.SeenAt)
				}
			}
			versions = append(versions, c)
		}
		raw, basis, err := registry.LatestVersion(scheme, versions)
		if err != nil {
			return nil, fmt.Errorf("select %s: %w", key, err)
		}
		for _, v := range group {
			if string(v.Version) != raw {
				continue
			}
			a := v.Artifact
			out = append(
				out,
				Entry{
					Platform: a.Platform,
					Arch:     a.Arch,
					Artifact: a.ID,
					Version:  v.Version,
					Revision: v.Revision,
					URL:      a.URL,
					Obtain:   a.Obtain,
					SHA256:   a.Digests.SHA256,
					Checks:   v.Checks,
					Flags:    v.Flags,
					Basis:    basis,
					Release:  v.Release,
				},
			)
			break
		}
	}
	return out, nil
}
