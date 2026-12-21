package publication

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

// A preview retains every historic Product. Find the one whose public facts
// and channel definitions match, without trusting the derived latest array.
func (g *generation) manifest(raw []byte, p registry.ProductView) ([]byte, error) {
	var view struct {
		Product document `json:"product"`
	}
	if json.Unmarshal(raw, &view) != nil {
		return nil, errPreview
	}
	for _, data := range g.snapshot.Manifests {
		var product registry.Product
		if json.Unmarshal(data, &product) != nil || product.ID != p.Product.ID ||
			len(product.Channels) != len(p.Channels) {
			continue
		}
		var facts document
		if json.Unmarshal(data, &facts) != nil {
			return nil, errPreview
		}
		for _, field := range []string{"kind", "schema", "channels"} {
			delete(facts, field)
		}
		if !reflect.DeepEqual(view.Product, facts) {
			continue
		}
		same := true
		for i, ch := range product.Channels {
			projected := p.Channels[i]
			if ch.ID != projected.ID || ch.Track != projected.Track ||
				ch.VersionScheme != projected.VersionScheme {
				same = false
				break
			}
		}
		if same {
			return data, nil
		}
	}
	return nil, fmt.Errorf("%w: no matching manifest", errPreview)
}

func (g *generation) verifyViews(files tree, index registry.Index, views *VerifiedViews) error {
	products := map[string][]byte{}
	last := ""
	for _, v := range index.Views {
		name := g.prefix + string(v.Path)
		if name <= last {
			return fmt.Errorf("%w: %s duplicate or unsorted view %s", errPreview, indexPath, name)
		}
		last = name
		var p registry.ProductView
		if err := files.document(name, v.SHA256, &p); err != nil {
			return err
		}
		id := string(p.Product.ID)
		if p.Kind != "ProductView" || p.GeneratedAt != index.GeneratedAt ||
			id+".json" != string(v.Path) {
			return fmt.Errorf("%w: %s identity or generated_at", errPreview, name)
		}
		manifest, err := g.manifest(files[name], p)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		products[id] = manifest
		if err = g.verifyProduct(files, name, p, manifest, views); err != nil {
			return err
		}
		if views != nil {
			views.Products = append(views.Products, p)
		}
		delete(files, name)
	}
	for key := range g.snapshot.Releases {
		if products[string(key.Product)] == nil {
			return fmt.Errorf("%w: %s missing %s.json", errPreview, indexPath, key.Product)
		}
	}
	if err := g.notices.signingChanges(g.snapshot, products); err != nil {
		return fmt.Errorf("records/notices: %w", err)
	}
	return nil
}

func (g *generation) verifyProduct(
	files tree,
	name string,
	p registry.ProductView,
	manifest []byte,
	views *VerifiedViews,
) error {
	paths := map[string]bool{}
	for _, ch := range p.Channels {
		for _, line := range ch.Versions {
			path := g.prefix + string(line.Release)
			expected := fmt.Sprintf(
				"%s%s/%s/%s.json",
				g.prefix,
				p.Product.ID,
				ch.ID,
				registry.VersionPath(string(line.Version)),
			)
			if path != expected || paths[path] {
				return fmt.Errorf("%w: %s duplicate or mismatched path %s", errPreview, name, path)
			}
			paths[path] = true
			var r registry.ReleaseView
			if err := files.document(path, line.SHA256, &r); err != nil {
				return err
			}
			if r.Kind != "ReleaseView" || r.GeneratedAt != p.GeneratedAt ||
				r.Product != p.Product.ID ||
				r.Channel != ch.ID ||
				r.Version != line.Version {
				return fmt.Errorf("%w: %s identity or generated_at", errPreview, path)
			}
			if views != nil {
				views.Releases[line.Release] = r
			}
			if err := g.contexts(r); err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
		}
	}
	// Rebuild directly from validated record bytes. Compare leaves first so a
	// changed ReleaseView is diagnosed before its parent's recomputed digest.
	projected, err := g.product(manifest)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	for path := range paths {
		if !bytes.Equal(files[path], g.files[path]) {
			return fmt.Errorf(
				"%w: %s differs from its release, notices or checks",
				errPreview,
				path,
			)
		}
		delete(files, path)
	}
	if !bytes.Equal(projected, files[name]) {
		return fmt.Errorf("%w: %s inconsistent versions or latest", errPreview, name)
	}
	return nil
}

// The private profile is absent from a portable preview. A published check
// can identify which of several applicable contexts was selected, but never
// supplies the evidence or result used to reconstruct that selection.
func (g *generation) contexts(view registry.ReleaseView) error {
	for _, a := range view.Artifacts {
		ref := registry.Artifact{
			Platform:              a.Platform,
			URL:                   a.URL,
			Digests:               a.Digests,
			ProductManifestSHA256: a.ProductManifestSHA256,
		}
		ambiguous := g.ledger.Select(ref).Ambiguous
		if len(ambiguous) == 0 {
			continue
		}
		checks := map[string]json.RawMessage{
			"signature":       a.Checks.Signature,
			"availability":    a.Checks.Availability,
			"notarization":    a.Checks.Notarization,
			"vendor_checksum": a.Checks.VendorChecksum,
			"hash_reputation": a.Checks.HashReputation,
		}
		id := fmt.Sprintf("%s/%s/%s/%s", view.Product, view.Channel, a.Platform, a.ID)
		for _, name := range ambiguous {
			data := checks[name]
			if len(data) == 0 {
				continue
			}
			record, ok := g.ledger.Records[hash(data)]
			var e registry.Evidence
			if !ok || json.Unmarshal(record, &e) != nil || e.Check != name || !matches(ref, e) {
				return fmt.Errorf("%w: unmatched %s", errPreview, name)
			}
			scope, err := json.Marshal(e.Context)
			if err != nil {
				return fmt.Errorf("context: %w", err)
			}
			if g.job.Contexts[id] == nil {
				g.job.Contexts[id] = map[string]json.RawMessage{}
			}
			if prev := g.job.Contexts[id][name]; prev != nil && !bytes.Equal(prev, scope) {
				return fmt.Errorf("%w: inconsistent %s context", errPreview, name)
			}
			g.job.Contexts[id][name] = scope
		}
	}
	return nil
}
