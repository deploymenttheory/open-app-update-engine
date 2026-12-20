package registry

import (
	"context"
	"crypto/rand"
	"encoding/json"
	jsonv2 "encoding/json/v2"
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

var errRecord = errors.New("invalid release record")

type ReleaseKey struct {
	Product ProductID `json:"product"`
	Channel Slug      `json:"channel"`
	Version Text      `json:"version"`
}

type Admission struct {
	Prior    SHA256   `json:"prior,omitempty"`
	Status   string   `json:"status"`
	Artifact Artifact `json:"artifact"`
}

type Batch struct {
	Key      ReleaseKey  `json:"key"`
	At       UTC         `json:"at"`
	Manifest []byte      `json:"manifest"`
	Items    []Admission `json:"items"`
}

// AppendRelease accepts one raw version. A public record is installed last,
// after all referenced manifest bytes have been saved.
func AppendRelease(ctx context.Context, dir string, b Batch) (int64, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return 0, fmt.Errorf("create workspace: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return 0, fmt.Errorf("open workspace: %w", err)
	}
	defer root.Close()
	if err = root.MkdirAll("private", 0o700); err != nil {
		return 0, fmt.Errorf("create staging directory: %w", err)
	}
	// Keep the descriptor open through the cursor update. Closing it (including
	// on process exit) releases the OS lock without leaving a stale lease.
	name := filepath.Join("private", "writer.lock")
	lock, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if errors.Is(err, fs.ErrExist) {
		lock, err = root.OpenFile(name, os.O_RDWR, 0)
	}
	if err != nil {
		return 0, fmt.Errorf("open writer lock: %w", err)
	}
	defer lock.Close()
	if err = lockWriter(lock); err != nil {
		return 0, err
	}
	s, err := readSnapshot(root)
	if err != nil {
		return 0, err
	}
	manifest, err := Validate(b.Manifest)
	if err != nil {
		return 0, err
	}
	digest := hashRecord(manifest)
	if _, err = time.Parse(
		time.RFC3339,
		string(b.At),
	); err != nil ||
		!strings.HasSuffix(string(b.At), "Z") {
		return 0, errRecord
	}
	if err = b.check(manifest); err != nil {
		return 0, err
	}
	reviews, err := readReviews(root)
	if err != nil {
		return 0, err
	}
	progress, err := readProgress(root, b.Key)
	if err != nil {
		return 0, err
	}
	chain := s.Releases[b.Key]
	if progress.Cursor > int64(len(chain)) {
		return 0, fmt.Errorf("%w: release behind cursor", errRecord)
	}
	for _, prior := range chain[progress.Cursor:] {
		progress.complete(prior)
	}
	r := s.advance(b, reviews, &progress)
	if r.Revision.Number == int64(len(s.Releases[b.Key])) {
		return r.Revision.Number, progress.save(root)
	}
	data, err := s.encode(b.Key, r)
	if err != nil {
		return 0, fmt.Errorf("encode release: %w", err)
	}
	canonical, err := Validate(data)
	if err != nil {
		return 0, err
	}
	year := string(b.At[:4])
	if year < s.year {
		return 0, errRecord
	}
	_, saved := s.Manifests[digest]
	s.Manifests[digest] = manifest
	if err = s.accept(r, canonical); err != nil {
		return 0, err
	}
	if err = progress.save(root); err != nil {
		return 0, err
	}
	if !saved {
		if err = install(
			ctx,
			root,
			path.Join("records", year, "manifests", string(digest)+".json"),
			manifest,
		); err != nil {
			return 0, err
		}
	}
	if err = install(ctx, root, RecordPath(r), canonical); err != nil {
		return 0, err
	}
	progress.complete(r)
	return r.Revision.Number, progress.save(root)
}

type replacement struct {
	ReleaseKey
	Target    string `json:"target"`
	Reviewer  string `json:"reviewer"`
	Reference string `json:"reference"`
	Old       SHA256 `json:"old_sha256"` //nolint:tagliatelle // Registry v0 uses snake_case.
	New       SHA256 `json:"new_sha256"` //nolint:tagliatelle // Registry v0 uses snake_case.
}

func readReviews(root *os.Root) ([]replacement, error) {
	data, err := root.ReadFile(filepath.Join("reviews", "replacements.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return []replacement{}, nil
	}
	var reviews []replacement
	if err != nil || jsonv2.Unmarshal(data, &reviews, jsonv2.RejectUnknownMembers(true)) != nil ||
		reviews == nil {
		return nil, fmt.Errorf("%w: malformed replacement reviews", errRecord)
	}
	return reviews, nil
}

func approved(reviews []replacement, key ReleaseKey, old SHA256, a Artifact) bool {
	target := string(key.Product) + "/" + string(key.Channel) + "/" + targetOf(a)
	for _, review := range reviews {
		if review.ReleaseKey == key && review.Target == target &&
			review.Old == old &&
			review.New == a.Digests.SHA256 &&
			strings.TrimSpace(review.Reviewer) != "" &&
			strings.TrimSpace(review.Reference) != "" {
			return true
		}
	}
	return false
}

func (s Snapshot) advance(b Batch, reviews []replacement, p *Progress) Release {
	r := Release{
		Schema:  "appupdateregistry/v0",
		Kind:    "Release",
		Product: b.Key.Product,
		Channel: b.Key.Channel,
		Version: b.Key.Version,
	}
	chain := s.Releases[b.Key]
	if len(chain) > 0 {
		r = chain[len(chain)-1]
		r.Artifacts = slices.Clone(r.Artifacts)
	}
	targets := map[string]int{}
	for i, a := range r.Artifacts {
		targets[targetOf(a)] = i
	}
	reason := ""
	for _, item := range b.Items {
		a := item.Artifact
		id := workID(a)
		if item.Status == "bound" && alreadyRecorded(chain, a) {
			continue
		}
		delete(p.Pending, id)
		delete(p.Held, id)
		index, exists := targets[targetOf(a)]
		stalePin := item.Prior != "" && (!exists || r.Artifacts[index].Digests.SHA256 != item.Prior)
		if item.Status == "hold" || stalePin {
			p.Held[id] = item
			continue
		}
		p.Pending[id] = item
		if item.Status != "bound" {
			continue
		}
		if exists {
			old := r.Artifacts[index].Digests.SHA256
			if old == a.Digests.SHA256 {
				delete(p.Pending, id)
				continue
			}
			if approved(reviews, b.Key, old, a) {
				r.Artifacts[index] = a
				reason = "artifact_replaced"
			} else {
				delete(p.Pending, id)
				p.Held[id] = item
			}
			continue
		}
		r.Artifacts = append(r.Artifacts, a)
		if reason == "" {
			reason = "artifact_added"
		}
		if len(chain) == 0 && (r.FirstSeen == "" || earlier(a.FirstSeen, r.FirstSeen)) {
			r.FirstSeen = a.FirstSeen
		}
	}
	if reason != "" {
		rev := Revision{Number: r.Revision.Number + 1, At: b.At, Reason: reason}
		if len(chain) == 0 {
			rev.Reason = "initial"
		} else {
			prev := hashRecord(s.heads[b.Key])
			rev.PreviousSHA256 = &prev
		}
		r.Revision = rev
	}
	return r
}

func targetOf(a Artifact) string { return string(a.Platform) + "/" + string(a.ID) }

// Hard-link a complete staged file without overwriting an existing revision.
func install(ctx context.Context, root *os.Root, name string, data []byte) error {
	dest := filepath.FromSlash(name)
	if err := root.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return fmt.Errorf("create destination: %w", err)
	}
	tmp := filepath.Join("private", rand.Text())
	if err := root.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("stage file: %w", err)
	}
	defer func() { _ = root.Remove(tmp) }()
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("stage cancelled: %w", err)
	}
	if err := root.Link(tmp, dest); err != nil {
		return fmt.Errorf("commit file: %w", err)
	}
	return nil
}

// Keep exact unchanged artifacts, including additional digest algorithms
// permitted by v0 that have no named field in the generated Go model.
func (s Snapshot) encode(key ReleaseKey, r Release) ([]byte, error) {
	var prior struct {
		Artifacts []json.RawMessage `json:"artifacts"`
	}
	chain := s.Releases[key]
	if len(chain) > 0 {
		if err := json.Unmarshal(s.heads[key], &prior); err != nil {
			return nil, fmt.Errorf("decode predecessor: %w", err)
		}
	}
	doc := struct {
		Release
		Artifacts []json.RawMessage `json:"artifacts"`
	}{Release: r, Artifacts: make([]json.RawMessage, len(r.Artifacts))}
	for i, a := range r.Artifacts {
		if i < len(prior.Artifacts) && chain[len(chain)-1].Artifacts[i].Digests == a.Digests {
			doc.Artifacts[i] = prior.Artifacts[i]
			continue
		}
		data, err := jsonv2.Marshal(a, jsonv2.OmitZeroStructFields(true))
		if err != nil {
			return nil, fmt.Errorf("encode artifact: %w", err)
		}
		doc.Artifacts[i] = data
	}
	data, err := jsonv2.Marshal(doc, jsonv2.OmitZeroStructFields(true))
	if err != nil {
		return nil, fmt.Errorf("encode revision: %w", err)
	}
	return data, nil
}
