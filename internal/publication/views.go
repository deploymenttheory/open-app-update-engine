package publication

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

type document map[string]any

func canonical(value any) ([]byte, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("encode view: %w", err)
	}
	raw, err := registry.Validate(data)
	if err != nil {
		return nil, fmt.Errorf("validate view: %w", err)
	}
	return raw, nil
}

func (g *generation) product(data []byte) ([]byte, error) {
	var p registry.Product
	var facts document
	if json.Unmarshal(data, &p) != nil || json.Unmarshal(data, &facts) != nil ||
		p.Kind != "Product" {
		return nil, errPreview
	}
	for _, field := range []string{"kind", "schema", "channels"} {
		delete(facts, field)
	}
	channels := make([]document, 0, len(p.Channels))
	for _, ch := range p.Channels {
		channel, err := g.channel(p.ID, ch)
		if err != nil {
			return nil, err
		}
		channels = append(channels, channel)
	}
	return canonical(
		document{
			"schema":       p.Schema,
			"kind":         "ProductView",
			"generated_at": g.job.Generated,
			"product":      facts,
			"channels":     channels,
		},
	)
}

func (g *generation) channel(product registry.ProductID, ch registry.Channel) (document, error) {
	lines := []registry.VersionLine{}
	var options []Candidate
	for key, chain := range g.snapshot.Releases {
		if key.Product != product || key.Channel != ch.ID {
			continue
		}
		r := chain[len(chain)-1]
		if err := registry.CheckVersionKey(
			ch.VersionScheme,
			string(r.Version),
			r.VersionKey,
		); err != nil {
			return nil, fmt.Errorf("version: %w", err)
		}
		line, items, err := g.release(key, r)
		if err != nil {
			return nil, err
		}
		lines = append(lines, line)
		options = append(options, items...)
	}
	latest, err := Latest(ch.VersionScheme, options)
	if err != nil {
		return nil, err
	}
	var orderErr error
	slices.SortFunc(lines, func(a, b registry.VersionLine) int {
		left, right := string(a.Version), string(b.Version)
		if ch.VersionScheme != "opaque" {
			order, err := registry.CompareVersions(ch.VersionScheme, left, right)
			if err != nil {
				orderErr = err
			}
			if order != 0 {
				return -order
			}
		}
		return strings.Compare(left, right)
	})
	if orderErr != nil {
		return nil, fmt.Errorf("order versions: %w", orderErr)
	}
	return document{
		"id":                  ch.ID,
		"track":               ch.Track,
		"version_scheme":      ch.VersionScheme,
		"comparator_revision": g.job.Comparator,
		"versions":            lines,
		"latest":              latest,
	}, nil
}

func (g *generation) release(
	k registry.ReleaseKey,
	r registry.Release,
) (registry.VersionLine, []Candidate, error) {
	path := fmt.Sprintf(
		"%s/%s/%s.json",
		k.Product,
		k.Channel,
		registry.VersionPath(string(k.Version)),
	)
	line := registry.VersionLine{
		Version:   k.Version,
		FirstSeen: r.FirstSeen,
		Release:   registry.ViewPath(path),
		Flags:     registry.Flags{},
	}
	var view document
	if json.Unmarshal(g.snapshot.HeadBytes(k), &view) != nil {
		return line, nil, errPreview
	}
	view["kind"] = "ReleaseView"
	view["generated_at"] = g.job.Generated
	view["notices"] = g.notices.For(r)
	original := view["artifacts"].([]any)
	byTarget := map[string]any{}
	options := make([]Candidate, 0, len(r.Artifacts))
	for i, a := range r.Artifacts {
		id := string(
			k.Product,
		) + "/" + string(
			k.Channel,
		) + "/" + string(
			a.Platform,
		) + "/" + string(
			a.ID,
		)
		sel := g.ledger.selectContext(a, g.job.Contexts[id])
		for _, name := range sel.Ambiguous {
			g.report.Ambiguous = append(g.report.Ambiguous, path+" "+target(a)+" "+name)
		}
		flags := g.flags(r, a, sel.Flags)
		entry := original[i].(map[string]any)
		entry["flags"] = flags
		entry["checks"] = sel.Checks
		entry["last_checked_at"] = sel.Times
		byTarget[target(a)] = entry
		line.Flags = append(line.Flags, flags...)
		line.Platforms = append(line.Platforms, a.Platform)
		options = append(
			options,
			Candidate{
				Artifact: a,
				Version:  r.Version,
				Revision: r.Revision.Number,
				Release:  path,
				Flags:    flags,
				Checks:   sel.Results,
			},
		)
	}
	slices.SortFunc(
		options,
		func(a, b Candidate) int { return strings.Compare(target(a.Artifact), target(b.Artifact)) },
	)
	for i, c := range options {
		original[i] = byTarget[target(c.Artifact)]
	}
	slices.Sort(line.Platforms)
	line.Platforms = slices.Compact(line.Platforms)
	slices.Sort(line.Flags)
	line.Flags = slices.Compact(line.Flags)
	data, err := canonical(view)
	if err != nil {
		return line, nil, err
	}
	line.SHA256 = registry.SHA256(hash(data))
	g.files[g.prefix+path] = data
	return line, options, nil
}

func (g *generation) flags(r registry.Release, a registry.Artifact, flags []string) []string {
	if g.notices.Withdrawn(r, a) {
		flags = append(flags, "withdrawn")
	}
	if a.URLKind != nil && *a.URLKind == "rolling" {
		flags = append(flags, "rolling_url")
	}
	if a.DigestOrigin == "contributed" {
		flags = append(flags, "contributed_digest")
	}
	var p registry.Product
	_ = json.Unmarshal(g.snapshot.Manifests[a.ProductManifestSHA256], &p)
	var policy struct {
		Method string `json:"method"`
	}
	if a.Platform == "macos" && p.Platforms.Macos != nil {
		_ = json.Unmarshal(p.Platforms.Macos.Signing, &policy)
	}
	if a.Platform == "windows" && p.Platforms.Windows != nil {
		_ = json.Unmarshal(p.Platforms.Windows.Signing, &policy)
	}
	if policy.Method == "none" {
		flags = append(flags, "unsigned")
	}
	for _, ch := range p.Channels {
		if ch.ID != r.Channel {
			continue
		}
		for _, feed := range ch.Feeds {
			if feed.ID != a.FeedID {
				continue
			}
			var source struct {
				Strategy string `json:"strategy"`
			}
			if json.Unmarshal(feed.Discover, &source) == nil && source.Strategy == "derived" {
				flags = append(flags, "derived")
			}
		}
	}
	slices.Sort(flags)
	return slices.Compact(flags)
}
