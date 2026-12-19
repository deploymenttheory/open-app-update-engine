package discovery

import (
	"context"
	"crypto/rand"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

var (
	errState    = errors.New("invalid discovery state")
	errBaseline = errors.New("no unique baseline for target")
)

// A single replacement commits the result and its cursor together.
type snapshot struct {
	Key        string            `json:"key"`
	Cursor     map[string]string `json:"cursor"`
	Candidates []Result          `json:"candidates"`
	Pending    []Result          `json:"pending"`
}

func commit(ctx context.Context, output, scheme string, feed FeedResult) (FeedResult, error) {
	if len(feed.Candidates) == 0 {
		return feed, nil
	}
	if err := os.MkdirAll(output, 0o700); err != nil {
		return feed, fmt.Errorf("create output: %w", err)
	}
	root, err := os.OpenRoot(output)
	if err != nil {
		return feed, fmt.Errorf("open output: %w", err)
	}
	defer root.Close()
	path := filepath.Join("discovery", feed.Key+".json")
	if err := root.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return feed, fmt.Errorf("create state directory: %w", err)
	}
	var state snapshot
	previous, err := root.ReadFile(path)
	if err == nil {
		if jsonv2.Unmarshal(previous, &state, jsonv2.RejectUnknownMembers(true)) != nil ||
			state.Key != feed.Key ||
			state.Cursor == nil {
			return feed, errState
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return feed, fmt.Errorf("read cursor: %w", err)
	}
	if errors.Is(err, fs.ErrNotExist) {
		state = snapshot{Key: feed.Key, Cursor: map[string]string{}, Pending: []Result{}}
	}
	if err := state.advance(scheme, feed.Candidates); err != nil {
		return feed, err
	}
	feed.Candidates = state.Candidates
	if err := save(ctx, root, path, state); err != nil {
		return feed, err
	}
	return feed, nil
}

func save(ctx context.Context, root *os.Root, path string, state snapshot) error {
	data, err := json.Marshal(state)
	if err != nil {
		return fmt.Errorf("encode state: %w", err)
	}
	temp := path + "." + rand.Text()
	if err := root.WriteFile(temp, data, 0o600); err != nil {
		return fmt.Errorf("stage state: %w", err)
	}
	defer func() { _ = root.Remove(temp) }()
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("cancelled: %w", err)
	}
	if err := root.Rename(temp, path); err != nil {
		return fmt.Errorf("commit state: %w", err)
	}
	return nil
}

func (s *snapshot) advance(scheme string, all []Result) error {
	targets := map[string][]Result{}
	for _, r := range all {
		targets[r.Target] = append(targets[r.Target], r)
	}
	// Pending work survives a restart while the same target, version and
	// locator remain listed. A rolling locator only retains its served version.
	listed := map[[3]string]bool{}
	for _, r := range all {
		listed[[3]string{r.Target, r.Version, r.URL}] = true
	}
	s.Pending = slices.DeleteFunc(
		s.Pending,
		func(r Result) bool { return !listed[[3]string{r.Target, r.Version, r.URL}] },
	)
	s.Candidates = []Result{}
	for _, target := range slices.Sorted(maps.Keys(targets)) {
		rows := targets[target]
		versions := make([]registry.VersionCandidate, len(rows))
		for i, r := range rows {
			versions[i].Raw = r.Version
			if r.Current {
				versions[i].CurrentAt = r.SeenAt
			}
		}
		latest, _, err := registry.LatestVersion(scheme, versions)
		if err != nil || latest == "" {
			return errBaseline
		}
		before := s.Cursor[target]
		for _, r := range rows {
			take := r.Version == latest && before != latest
			if before != "" && scheme != "opaque" {
				order, err := registry.CompareVersions(scheme, r.Version, before)
				if err != nil {
					return errState
				}
				take = order > 0
			}
			if take {
				s.Candidates = append(s.Candidates, r)
				s.Pending = append(s.Pending, r)
				s.Cursor[target] = latest
			}
		}
	}
	return nil
}
