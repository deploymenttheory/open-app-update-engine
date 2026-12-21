// Package discovery evaluates reviewed selectors over offline JSON recordings.
package discovery

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/deploymenttheory/open-app-update-engine/internal/discovery/adapters/github"
	"github.com/deploymenttheory/open-app-update-engine/internal/discovery/adapters/winget"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

var (
	errUnavailable = errors.New("source unavailable")
	errProfile     = errors.New("invalid discovery profile")
	errRecording   = errors.New("invalid or missing recorded response")
	errCandidate   = errors.New("invalid candidate")
	errSelector    = errors.New("selector error")
)

type limits struct {
	GitHubBytes int    `json:"github_bytes"` //nolint:tagliatelle // Collector profile names use snake case.
	Fetches     int    `json:"fetches"`
	Pages       int    `json:"pages"`
	Bytes       int    `json:"bytes"`
	Candidates  int    `json:"candidates"`
	Cost        uint64 `json:"cost"`
}
type selection struct {
	Exact    string            `json:"exact_version"` //nolint:tagliatelle // Collector profiles use snake_case.
	Locale   string            `json:"locale"`
	OS       string            `json:"os"`
	Versions map[string]string `json:"versions"`
}
type profile struct {
	Archives   json.RawMessage      `json:"archives"`
	Policy     string               `json:"policy"`
	Grouping   map[string]string    `json:"grouping"`
	Origins    map[string][]string  `json:"origins"`
	Limits     limits               `json:"limits"`
	Selections map[string]selection `json:"selections"`
}
type recording struct {
	SeenAt time.Time                  `json:"seen_at"`
	Pages  map[string]json.RawMessage `json:"pages"`
}
type page struct {
	Body     json.RawMessage   `json:"body"`
	Headers  map[string]string `json:"headers"`
	Next     string            `json:"next"`
	Served   map[string]string `json:"served"`
	Redirect string            `json:"redirect"`
}
type Replay struct {
	releases   releaseHistory
	win        *winget.Session
	liveSource string
	profile    profile
	fixture    recording
	profileRef string
}
type selector struct {
	Strategy string            `json:"strategy"`
	URL      string            `json:"url"`
	Select   string            `json:"select"`
	Params   map[string]string `json:"params"`
}

func reference(data []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(data)) }

func Open(profilePath, fixturePath string) (*Replay, error) {
	return open(profilePath, fixturePath, "")
}

func OpenLive(profilePath, source string) (*Replay, error) {
	if source == "" {
		return nil, errUnavailable
	}
	return open(profilePath, "", source)
}

func openProfile(profilePath string) (*Replay, error) {
	var r Replay
	raw, err := readInput(profilePath, 1<<20)
	if err != nil || jsonv2.Unmarshal(raw, &r.profile, jsonv2.RejectUnknownMembers(true)) != nil ||
		r.profile.Policy != "json-v1" ||
		!r.profile.Limits.valid() {
		return nil, errProfile
	}
	r.profileRef = reference(raw)
	return &r, nil
}

func open(profilePath, fixturePath, source string) (*Replay, error) {
	r, err := openProfile(profilePath)
	if err != nil {
		return nil, err
	}
	if source != "" {
		r.liveSource = source
		r.fixture.SeenAt = time.Now().UTC()
		return r, nil
	}
	data, err := readInput(fixturePath, 32<<20)
	if err != nil || jsonv2.Unmarshal(data, &r.fixture, jsonv2.RejectUnknownMembers(true)) != nil ||
		r.fixture.SeenAt.IsZero() {
		return nil, errRecording
	}
	return r, nil
}

func (r *Replay) Validate(products []registry.Product) error {
	if err := registry.CheckCollection(products, nil, r.profile.Grouping); err != nil {
		return fmt.Errorf("product tree: %w", err)
	}
	return nil
}

type Digest struct {
	Algorithm string `json:"algorithm"`
	Encoding  string `json:"encoding"`
	Value     string `json:"value"`
}
type claim struct {
	URL    string  `json:"url"`
	Digest *Digest `json:"digest"`
}
type candidate struct {
	Evidence   map[string]string `json:"-"`
	Version    string            `json:"version"`
	Current    bool              `json:"current"`
	ReleasedAt *time.Time        `json:"released_at"`
	NotesURL   string            `json:"notes_url"`
	Artifacts  map[string]claim  `json:"artifacts"`
}
type Result struct {
	Evidence   map[string]string `json:"evidence,omitempty"`
	Role       string            `json:"role,omitempty"`
	Provenance map[string]string `json:"provenance,omitempty"`
	Reported   []string          `json:"reported_versions,omitempty"`
	Target     string            `json:"target"`
	Arch       registry.Arch     `json:"arch"`
	Version    string            `json:"version"`
	Current    bool              `json:"current"`
	SeenAt     time.Time         `json:"seen_at"`
	Source     string            `json:"source"`
	Ref        string            `json:"ref"`
	Profile    string            `json:"profile"`
	URL        string            `json:"url"`
	URLKind    string            `json:"url_kind"`
	Digest     *Digest           `json:"digest,omitempty"`
	ReleasedAt *time.Time        `json:"released_at,omitempty"`
	NotesURL   string            `json:"notes_url,omitempty"`
}
type FeedResult struct {
	Key        string   `json:"key"`
	Candidates []Result `json:"candidates"`
}

func (r *Replay) Discover(
	ctx context.Context,
	output string,
	p registry.Product,
	ch registry.Channel,
	f registry.Feed,
) (FeedResult, error) {
	result, err := r.resolveFeed(ctx, p, ch, f)
	if err != nil {
		return result, err
	}
	return commit(ctx, output, ch.VersionScheme, result)
}

// Observe rechecks the current baseline even when the incremental discovery
// cursor has not moved. A malformed response still commits nothing.
func (r *Replay) Observe(
	ctx context.Context,
	output string,
	p registry.Product,
	ch registry.Channel,
	f registry.Feed,
) (FeedResult, error) {
	result, err := r.resolveFeed(ctx, p, ch, f)
	if err != nil {
		return result, err
	}
	baseline := snapshot{Cursor: map[string]string{}}
	if err := baseline.advance(ch.VersionScheme, result.Candidates); err != nil {
		return result, err
	}
	if _, err := commit(ctx, output, ch.VersionScheme, result); err != nil {
		return result, err
	}
	result.Candidates = baseline.Candidates
	return result, nil
}

func (r *Replay) resolveFeed(
	ctx context.Context,
	p registry.Product,
	ch registry.Channel,
	f registry.Feed,
) (FeedResult, error) {
	prefix := string(p.ID) + "/" + string(ch.ID) + "/" + string(f.Platform) + "/"
	result := FeedResult{Key: prefix + string(f.ID), Candidates: []Result{}}
	var s selector
	if json.Unmarshal(f.Discover, &s) != nil {
		return result, errRecording
	}
	if s.Strategy == "github" && s.Params["repo"] == github.Repository && s.Select != "" {
		s.URL = github.Releases
		if err := r.loadReleases(ctx); err != nil {
			return result, err
		}
	} else if s.Strategy != "json" {
		return result, fmt.Errorf("%w: %s", errUnavailable, s.Strategy)
	}
	b, err := r.collect(ctx, s)
	if err != nil {
		return result, err
	}
	rows, err := validateRows(b.rows, f, r.profile.Limits.Candidates)
	if err != nil {
		return result, err
	}
	var hosts []string
	if f.Platform == "macos" {
		hosts = p.Platforms.Macos.DownloadHosts
	} else {
		hosts = p.Platforms.Windows.DownloadHosts
	}
	seenAt := r.fixture.SeenAt
	if r.liveSource == "json" {
		seenAt = time.Now().UTC()
	}
	resolved := map[[2]string]bool{}
	for _, row := range rows {
		if row.NotesURL != "" {
			if _, err := safeURL(row.NotesURL); err != nil {
				return result, err
			}
		}
		for _, a := range f.Artifacts {
			if a.URLKind == nil {
				return result, errCandidate
			}
			id := string(a.ID)
			c, selected := row.Artifacts[id]
			if len(row.Artifacts) > 0 && !selected {
				continue
			}
			key := prefix + id
			version, err := r.profile.Selections[key].resolve(
				s.Params,
				row.Version,
				ch.VersionScheme,
			)
			if err != nil {
				return result, err
			}
			pair := [2]string{key, version}
			if resolved[pair] {
				return result, errCandidate
			}
			resolved[pair] = true
			var reported []string
			if version != row.Version {
				reported = []string{row.Version}
			}
			address := c.URL
			if a.URL != nil {
				if strings.Contains(*a.URL, "{version}") && strings.ContainsAny(version, "/\\?#%") {
					return result, errDestination
				}
				address = strings.ReplaceAll(*a.URL, "{version}", version)
			}
			if err := checkDownload(address, hosts); err != nil {
				return result, err
			}
			result.Candidates = append(
				result.Candidates,
				Result{
					Target:     key,
					Evidence:   row.Evidence,
					Arch:       a.Arch,
					Version:    version,
					Reported:   reported,
					Current:    row.Current,
					SeenAt:     seenAt,
					Source:     s.URL,
					Ref:        b.ref,
					Profile:    r.profileRef,
					URL:        address,
					URLKind:    *a.URLKind,
					Digest:     c.Digest,
					ReleasedAt: row.ReleasedAt,
					NotesURL:   row.NotesURL,
				},
			)
		}
	}
	result.Candidates, err = bindRolling(result.Candidates, b.served, ch.VersionScheme)
	if err != nil {
		return result, err
	}
	return result, nil
}

// Cap local envelopes before decoding. Each feed also has its own lower
// response budget, including recorded headers and pagination metadata.
func readInput(path string, limit int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open input: %w", err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, errBudget
	}
	return data, nil
}
