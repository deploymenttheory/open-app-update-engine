package publication

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/deploymenttheory/open-app-update-engine/internal/collection"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

func evidencePath(e registry.Evidence, digest string) string {
	return fmt.Sprintf(
		"records/%s/evidence/%s/%s-%s.json",
		e.CheckedAt[:4],
		e.Subject.SHA256,
		e.Check,
		digest,
	)
}

func noticePath(n registry.Notice, digest string) string {
	return fmt.Sprintf("records/%s/notices/%s/%s.json", n.IssuedAt[:4], n.Product, digest)
}

type previous struct {
	checks, notices []json.RawMessage
	freshness       registry.FreshnessMap
}

func (g *generation) history() (previous, error) {
	var prior previous
	workspace, err := os.OpenRoot(g.job.Workspace)
	if err != nil {
		return prior, fmt.Errorf("open history: %w", err)
	}
	defer workspace.Close()
	root := workspace.FS()
	if err := fs.WalkDir(root, "records", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		parts := strings.Split(name, "/")
		if d.IsDir() || len(parts) < 4 || (parts[2] != "evidence" && parts[2] != "notices") ||
			!strings.HasSuffix(name, ".json") {
			return nil
		}
		data, err := fs.ReadFile(root, name)
		if err != nil {
			return fmt.Errorf("read %s: %w", name, err)
		}
		return prior.add(name, parts[2], data)
	}); err != nil && !os.IsNotExist(err) {
		return prior, fmt.Errorf("read retained records: %w", err)
	}
	return g.confirmations(root, prior)
}

func (g *generation) confirmations(root fs.FS, prior previous) (previous, error) {
	data, err := fs.ReadFile(root, "v0/index.json")
	if os.IsNotExist(err) {
		return prior, nil
	}
	var idx registry.Index
	canonical, validation := registry.Validate(data)
	if err != nil || validation != nil || !bytes.Equal(data, canonical) ||
		json.Unmarshal(data, &idx) != nil ||
		idx.Kind != "Index" ||
		idx.Sequence >= g.job.Sequence ||
		instant(idx.GeneratedAt).After(instant(g.job.Generated)) {
		return prior, fmt.Errorf("%w: invalid prior index or sequence", errPreview)
	}
	g.closed = map[int]registry.SHA256{}
	for _, year := range idx.Archives {
		g.closed[int(year.Year)] = year.TreeDigest
	}
	if idx.Current.Year < int64(instant(g.job.Generated).Year()) {
		g.closed[int(idx.Current.Year)] = idx.Current.TreeDigest
	}
	data, err = fs.ReadFile(root, fmt.Sprintf("v0/builds/%d/freshness.json", idx.Sequence))
	fresh, validation := registry.ValidateFreshness(data)
	if err != nil || validation != nil || !bytes.Equal(data, fresh) ||
		hash(data) != string(idx.Freshness.SHA256) ||
		json.Unmarshal(data, &prior.freshness) != nil {
		return prior, fmt.Errorf("%w: retained freshness", errPreview)
	}
	for _, at := range prior.freshness {
		if instant(at).After(instant(idx.GeneratedAt)) {
			return prior, errPreview
		}
	}
	return prior, nil
}

func (g *generation) records(products map[string][]byte) error {
	s := g.snapshot
	for key, chain := range s.Releases {
		if products[string(key.Product)] == nil ||
			instant(chain[len(chain)-1].Revision.At).After(instant(g.job.Generated)) {
			return fmt.Errorf("%w: unmatched release %v", errPreview, key)
		}
	}
	for name, data := range s.Records {
		g.files[name] = data
	}
	for _, data := range products {
		id := registry.SHA256(hash(data))
		if s.Manifests[id] == nil {
			s.Manifests[id] = data
			g.files[fmt.Sprintf("records/%s/manifests/%s.json", g.job.Generated[:4], id)] = data
		}
	}
	prior, err := g.history()
	if err != nil {
		return err
	}
	if err = g.checks(prior.checks, prior.freshness); err != nil {
		return err
	}
	for _, raw := range g.job.Notices {
		data, err := registry.Validate(raw)
		var n registry.Notice
		if err != nil || json.Unmarshal(data, &n) != nil ||
			g.job.Reviews[hash(data)] != string(n.IssuedBy) {
			return fmt.Errorf("%w: unreviewed notice", errPreview)
		}
	}
	g.notices, err = ReviewNotices(s, g.job.Generated, append(prior.notices, g.job.Notices...))
	if err != nil {
		return err
	}
	if err = g.notices.signingChanges(s, products); err != nil {
		return err
	}
	for _, v := range g.notices.ordered {
		g.files[noticePath(v.Notice, v.id)] = v.raw
	}
	return nil
}

type subject struct {
	key      registry.ReleaseKey
	artifact registry.Artifact
}

func (g *generation) subjects() map[registry.SHA256][]subject {
	targets := map[registry.SHA256][]subject{}
	for k, chain := range g.snapshot.Releases {
		for _, r := range chain {
			for _, a := range r.Artifacts {
				id := a.Digests.SHA256
				targets[id] = append(targets[id], subject{k, a})
			}
		}
	}
	return targets
}

func (s subject) accepts(obs collection.Observation, e registry.Evidence) bool {
	a, k := s.artifact, s.key
	if !matches(a, e) || obs.Version != "" && obs.Version != string(k.Version) {
		return false
	}
	expected := fmt.Sprintf("%s/%s/%s/%s", k.Product, k.Channel, a.Platform, a.ID)
	for _, c := range obs.Job.Claims {
		if c.Target != expected || c.Arch != "" && c.Arch != a.Arch ||
			c.URL != "" && (a.URL == nil || c.URL != string(*a.URL)) {
			return false
		}
	}
	return true
}

func (g *generation) checks(records []json.RawMessage, fresh registry.FreshnessMap) error {
	subjects := g.subjects()
	checks := slices.Clone(g.job.Evidence)
	for _, obs := range g.job.Observations {
		if obs.Metadata == nil {
			continue
		}
		for _, raw := range obs.Metadata.Evidence {
			var e registry.Evidence
			if json.Unmarshal(raw, &e) != nil || string(e.Subject.SHA256) != obs.SHA256 ||
				!equalString(e.Context["product_manifest_sha256"], obs.Manifest) ||
				!slices.ContainsFunc(
					subjects[e.Subject.SHA256],
					func(s subject) bool { return s.accepts(obs, e) },
				) {
				return fmt.Errorf("%w: unrelated native evidence", errPreview)
			}
			checks = append(checks, raw)
		}
	}
	var err error
	g.ledger, err = Recheck(g.job.Generated, records, fresh, checks)
	if err != nil {
		return err
	}
	for digest, data := range g.ledger.Records {
		var e registry.Evidence
		if json.Unmarshal(data, &e) != nil ||
			!slices.ContainsFunc(
				subjects[e.Subject.SHA256],
				func(s subject) bool { return matches(s.artifact, e) },
			) {
			return fmt.Errorf("%w: unrelated evidence %s", errPreview, digest)
		}
		g.files[evidencePath(e, digest)] = data
	}
	return nil
}

func (prior *previous) add(name, category string, data []byte) error {
	raw, err := registry.Validate(data)
	if err != nil || !bytes.Equal(data, raw) {
		return fmt.Errorf("%w: noncanonical %s", errPreview, name)
	}
	if category == "evidence" {
		var e registry.Evidence
		if json.Unmarshal(raw, &e) != nil || e.Kind != "Evidence" ||
			evidencePath(e, hash(data)) != name {
			return fmt.Errorf("%w: invalid record path %s", errPreview, name)
		}
		prior.checks = append(prior.checks, raw)
	} else {
		var n registry.Notice
		if json.Unmarshal(raw, &n) != nil || n.Kind != "Notice" ||
			noticePath(n, hash(data)) != name {
			return fmt.Errorf("%w: invalid record path %s", errPreview, name)
		}
		prior.notices = append(prior.notices, raw)
	}
	return nil
}
