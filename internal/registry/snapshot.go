package registry

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Snapshot holds complete revisions in ascending order, across all issue years.
type Snapshot struct {
	Records   map[string][]byte
	Releases  map[ReleaseKey][]Release
	Manifests map[SHA256][]byte
	heads     map[ReleaseKey][]byte
	year      string
}

func hashRecord(data []byte) SHA256 { return SHA256(fmt.Sprintf("%x", sha256.Sum256(data))) }

// RecordPath is the canonical issue-year path of a validated release.
func RecordPath(r Release) string {
	return path.Join(
		"records",
		string(r.Revision.At[:4]),
		"releases",
		string(r.Product),
		string(r.Channel),
		VersionPath(string(r.Version)),
		fmt.Sprintf("r%d.json", r.Revision.Number),
	)
}

func ReadSnapshot(dir string) (Snapshot, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Snapshot{}, fmt.Errorf("open workspace: %w", err)
	}
	defer root.Close()
	return readSnapshot(root)
}

func readSnapshot(root *os.Root) (Snapshot, error) {
	files := map[string][]byte{}
	var newest string
	if _, err := root.Stat("records"); errors.Is(err, fs.ErrNotExist) {
		return SnapshotFromRecords(files)
	}
	err := fs.WalkDir(root.FS(), "records", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return errRecord
		}
		parts := strings.Split(name, "/")
		if len(parts) == 2 && d.IsDir() && len(parts[1]) == 4 {
			newest = max(newest, parts[1])
		}
		if d.IsDir() || len(parts) < 4 || (parts[2] != "releases" && parts[2] != "manifests") ||
			!strings.HasSuffix(name, ".json") {
			return nil
		}
		data, err := root.ReadFile(filepath.FromSlash(name))
		if err != nil {
			return fmt.Errorf("read record: %w", err)
		}
		files[name] = data
		return nil
	})
	if err != nil {
		return Snapshot{}, fmt.Errorf("read snapshot: %w", err)
	}
	s, err := SnapshotFromRecords(files)
	s.year = newest
	return s, err
}

// SnapshotFromRecords checks the exact bytes selected by the annual inventories.
// It accepts only Release and Product files in their record paths.
func SnapshotFromRecords(files map[string][]byte) (Snapshot, error) {
	s := Snapshot{
		Records:   map[string][]byte{},
		Releases:  map[ReleaseKey][]Release{},
		Manifests: map[SHA256][]byte{},
		heads:     map[ReleaseKey][]byte{},
	}
	records := make([]record, 0, len(files))
	for name, data := range files {
		parts := strings.Split(name, "/")
		canonical, err := Validate(data)
		if len(parts) < 4 || parts[0] != "records" || err != nil || !bytes.Equal(canonical, data) {
			return Snapshot{}, fmt.Errorf("%w: noncanonical or invalid %s", errRecord, name)
		}
		s.Records[name] = data
		if parts[2] == "manifests" {
			digest := hashRecord(data)
			var p Product
			if json.Unmarshal(data, &p) != nil || p.Kind != "Product" || len(parts) != 4 ||
				parts[3] != string(digest)+".json" {
				return Snapshot{}, fmt.Errorf("%w: manifest %s", errRecord, name)
			}
			s.Manifests[digest] = data
			continue
		}
		var r Release
		if json.Unmarshal(data, &r) != nil || r.Kind != "Release" || RecordPath(r) != name {
			return Snapshot{}, fmt.Errorf("%w: release %s", errRecord, name)
		}
		records = append(records, record{r, data})
	}
	slices.SortFunc(
		records,
		func(a, b record) int { return cmp.Compare(a.release.Revision.Number, b.release.Revision.Number) },
	)
	for _, rec := range records {
		if err := s.accept(rec.release, rec.data); err != nil {
			return Snapshot{}, fmt.Errorf("%s: %w", RecordPath(rec.release), err)
		}
	}
	return s, nil
}

type record struct {
	release Release
	data    []byte
}

func (s Snapshot) accept(r Release, data []byte) error {
	key := ReleaseKey{r.Product, r.Channel, r.Version}
	chain := s.Releases[key]
	rev := r.Revision
	if rev.Number != int64(len(chain))+1 {
		return fmt.Errorf("%w: fork or gap for %v at r%d", errRecord, key, rev.Number)
	}
	if len(chain) > 0 {
		prev := chain[len(chain)-1]
		if rev.PreviousSHA256 == nil || *rev.PreviousSHA256 != hashRecord(s.heads[key]) ||
			r.FirstSeen != prev.FirstSeen ||
			earlier(rev.At, prev.Revision.At) {
			return fmt.Errorf("%w: broken predecessor for %v", errRecord, key)
		}
	}
	if err := s.checkArtifacts(key, r, chain); err != nil {
		return err
	}
	s.Releases[key] = append(chain, r)
	s.heads[key] = data
	return nil
}

func earlier(a, b UTC) bool {
	x, _ := time.Parse(time.RFC3339, string(a))
	y, _ := time.Parse(time.RFC3339, string(b))
	return x.Before(y)
}

// Resolve returns only the requested revision and exact digest.
func (s Snapshot) Resolve(
	key ReleaseKey,
	n int64,
	platform Platform,
	id Slug,
	digest SHA256,
) (Artifact, bool) {
	chain := s.Releases[key]
	if n >= 1 && n <= int64(len(chain)) {
		for _, a := range chain[n-1].Artifacts {
			if a.Platform == platform && a.ID == id && a.Digests.SHA256 == digest {
				return a, true
			}
		}
	}
	return Artifact{}, false
}

// HeadBytes returns the canonical highest revision for projection, including
// optional digest algorithms beyond the named model fields.
func (s Snapshot) HeadBytes(key ReleaseKey) []byte { return bytes.Clone(s.heads[key]) }
