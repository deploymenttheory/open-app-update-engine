package publication

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

type archive struct {
	previous
	records map[string][]byte
}

func (f tree) history(index registry.Index, base string) (archive, error) {
	history := archive{records: map[string][]byte{}}
	var last int64
	for _, year := range append(slices.Clone(index.Archives), index.Current) {
		dir := fmt.Sprintf("records/%d/", year.Year)
		if year.Year <= last || !equalString(year.BaseURL, base+dir) {
			return archive{}, fmt.Errorf("%w: %s year or base for %s", errPreview, indexPath, dir)
		}
		if err := history.inventory(f, dir, year.TreeDigest); err != nil {
			return archive{}, err
		}
		last = year.Year
	}
	if last != int64(instant(index.GeneratedAt).Year()) {
		return archive{}, fmt.Errorf("%w: %s current year", errPreview, indexPath)
	}
	return history, nil
}

func (h *archive) inventory(files tree, dir string, want registry.SHA256) error {
	name := dir + "inventory.json"
	data := files[name]
	delete(files, name)
	if hash(data) != string(want) {
		return fmt.Errorf("%w: %s digest mismatch", errPreview, name)
	}
	var list []pin
	if json.Unmarshal(data, &list) != nil || list == nil {
		return fmt.Errorf("%w: %s entries", errPreview, name)
	}
	// v0 inventory entries contain only sorted ASCII record paths and digests.
	canonical, err := json.Marshal(list)
	if err != nil || !bytes.Equal(data, canonical) {
		return fmt.Errorf("%w: noncanonical %s", errPreview, name)
	}
	last := ""
	for _, item := range list {
		category, _, ok := strings.Cut(item.Path, "/")
		if !ok || !fs.ValidPath(item.Path) || item.Path <= last ||
			strings.ContainsAny(item.Path, "\\:%") {
			return fmt.Errorf("%w: %s unsafe or duplicate path %q", errPreview, name, item.Path)
		}
		last = item.Path
		path := dir + item.Path
		data, ok := files[path]
		if !ok || hash(data) != item.SHA {
			return fmt.Errorf("%w: %s missing or changed %s", errPreview, name, path)
		}
		delete(files, path)
		switch category {
		case "releases", "manifests":
			h.records[path] = data
		case "evidence", "notices":
			if err := h.add(path, category, data); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%w: %s unknown record %s", errPreview, name, path)
		}
	}
	return nil
}

func (h archive) project(
	index registry.Index,
	prefix string,
	fresh registry.FreshnessMap,
) (*generation, error) {
	snapshot, err := registry.SnapshotFromRecords(h.records)
	if err != nil {
		return nil, fmt.Errorf("records: %w", err)
	}
	if err = checkObservationTimes(snapshot, index.GeneratedAt); err != nil {
		return nil, err
	}
	g := &generation{
		job: Job{
			Generated:  index.GeneratedAt,
			Comparator: 1,
			Contexts:   map[string]map[string]json.RawMessage{},
		},
		prefix:   prefix,
		snapshot: snapshot,
		files:    map[string][]byte{},
	}
	if err = g.checks(h.checks, fresh); err != nil {
		return nil, fmt.Errorf("%sfreshness.json or evidence: %w", prefix, err)
	}
	g.notices, err = ReviewNotices(snapshot, index.GeneratedAt, h.notices)
	if err != nil {
		return nil, fmt.Errorf("records/notices: %w", err)
	}
	return g, nil
}

// Check the complete chain, including archived source claims no longer
// present on the latest revision.
func checkObservationTimes(s registry.Snapshot, at registry.UTC) error {
	cutoff := instant(at)
	for _, chain := range s.Releases {
		for _, r := range chain {
			if instant(r.Revision.At).After(cutoff) {
				return fmt.Errorf("%w: %s issued after build", errPreview, registry.RecordPath(r))
			}
			for _, a := range r.Artifacts {
				for _, source := range a.Sources {
					if instant(source.SeenAt).After(cutoff) {
						return fmt.Errorf(
							"%w: %s source seen_at after build for %s",
							errPreview,
							registry.RecordPath(r),
							a.ID,
						)
					}
				}
			}
		}
	}
	return nil
}
