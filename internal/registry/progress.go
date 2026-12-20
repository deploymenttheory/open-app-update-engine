package registry

import (
	"crypto/rand"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Progress is private to a single raw release key. Bound items stay pending
// until their complete release is visible. Replaying repairs a lagging cursor.
type Progress struct {
	Key     ReleaseKey           `json:"key"`
	Cursor  int64                `json:"cursor"`
	Pending map[string]Admission `json:"pending"`
	Held    map[string]Admission `json:"held"`
}

func statePath(key ReleaseKey) string {
	data, _ := json.Marshal(key)
	return filepath.Join("private", string(hashRecord(data))+".json")
}

func ReadProgress(dir string, key ReleaseKey) (Progress, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Progress{}, fmt.Errorf("open workspace: %w", err)
	}
	defer root.Close()
	return readProgress(root, key)
}

func readProgress(root *os.Root, key ReleaseKey) (Progress, error) {
	var p Progress
	data, err := root.ReadFile(statePath(key))
	if errors.Is(err, fs.ErrNotExist) {
		return Progress{
			Key:     key,
			Pending: map[string]Admission{},
			Held:    map[string]Admission{},
		}, nil
	}
	if err != nil || jsonv2.Unmarshal(data, &p, jsonv2.RejectUnknownMembers(true)) != nil ||
		p.Key != key ||
		p.Cursor < 0 ||
		p.Pending == nil ||
		p.Held == nil {
		return Progress{}, fmt.Errorf("%w: invalid private state", errRecord)
	}
	return p, nil
}

func (p Progress) save(root *os.Root) error {
	data, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("encode progress: %w", err)
	}
	tmp := filepath.Join("private", rand.Text())
	if err = root.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("stage progress: %w", err)
	}
	defer func() { _ = root.Remove(tmp) }()
	if err = root.Rename(tmp, statePath(p.Key)); err != nil {
		return fmt.Errorf("commit progress: %w", err)
	}
	return nil
}

func workID(a Artifact) string { return targetOf(a) + "/" + string(a.Digests.SHA256) }

func (p *Progress) complete(r Release) {
	p.Cursor = r.Revision.Number
	for _, a := range r.Artifacts {
		id := workID(a)
		if p.Pending[id].Status == "bound" {
			delete(p.Pending, id)
		}
	}
}

func alreadyRecorded(chain []Release, a Artifact) bool {
	for _, r := range chain {
		for _, prior := range r.Artifacts {
			if workID(prior) == workID(a) && prior.FirstSeen == a.FirstSeen {
				return true
			}
		}
	}
	return false
}
