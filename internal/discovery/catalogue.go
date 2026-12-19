package discovery

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

type (
	lookup    func(context.Context, *Replay, string, string, registry.ArtifactSpec, selection) (Result, error)
	catalogue struct {
		platform string
		derived  bool
		external func(*registry.External) []registry.Text
		lookup   lookup
	}
)

var catalogues = map[string]catalogue{}

func Catalogues() []string      { return slices.Sorted(maps.Keys(catalogues)) }
func Supports(name string) bool { _, ok := catalogues[name]; return ok }
func Roles(name string) string {
	if catalogues[name].derived {
		return "derived,comparison"
	}
	return "comparison"
}

// Only an explicit derived feed advances a catalogue cursor. Comparing an
// external ID never changes the state of the primary vendor feed.
func (r *Replay) Catalogue(
	ctx context.Context,
	output, name string,
	p registry.Product,
	ch registry.Channel,
	f registry.Feed,
) (FeedResult, error) {
	adapter := catalogues[name]
	prefix := string(p.ID) + "/" + string(ch.ID) + "/" + string(f.Platform) + "/"
	result := FeedResult{Key: prefix + string(f.ID)}
	if adapter.platform != string(f.Platform) {
		return result, errUnavailable
	}
	var s selector
	if json.Unmarshal(f.Discover, &s) != nil {
		return result, errRecording
	}
	derived := s.Strategy == "derived" && s.Params["catalogue"] == name
	role, id := "comparison", ""
	if derived {
		if !adapter.derived {
			return result, errUnavailable
		}
		role, id = "derived", s.Params["id"]
	} else if p.External != nil {
		ids := adapter.external(p.External)
		if len(ids) == 1 {
			id = string(ids[0])
		}
	}
	if id == "" {
		return result, errUnavailable
	}
	for _, a := range f.Artifacts {
		key := prefix + string(a.ID)
		choice, ok := r.profile.Selections[key]
		if !ok {
			return result, errProfile
		}
		c, err := adapter.lookup(ctx, r, id, role, a, choice)
		if err != nil {
			return result, fmt.Errorf("%s lookup: %w", name, err)
		}
		c.Target = key
		c.Arch = a.Arch
		c.Profile = r.profileRef
		c.SeenAt = r.fixture.SeenAt
		c.Role = role
		if c.URL != "" {
			if _, err := safeURL(c.URL); err != nil {
				return result, err
			}
		}
		if derived {
			if a.URL != nil || a.URLKind == nil || a.Obtain != nil {
				return result, errCandidate
			}
			var hosts []string
			if f.Platform == "macos" {
				hosts = p.Platforms.Macos.DownloadHosts
			} else {
				hosts = p.Platforms.Windows.DownloadHosts
			}
			if err := checkDownload(c.URL, hosts); err != nil {
				return result, err
			}
			c.URLKind = *a.URLKind
			v, err := choice.resolve(nil, c.Version, ch.VersionScheme)
			if err != nil || strings.TrimSpace(v) == "" {
				return result, errCandidate
			}
			if v != c.Version {
				c.Reported = []string{c.Version}
				c.Version = v
			}
			if c.URLKind == "rolling" {
				return result, errCandidate
			}
		}
		result.Candidates = append(result.Candidates, c)
	}
	if !derived {
		return result, nil
	}
	return commit(ctx, output, ch.VersionScheme, result)
}
func Platform(name, platform string) bool { return catalogues[name].platform == platform }
