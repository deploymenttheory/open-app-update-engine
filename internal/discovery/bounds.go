package discovery

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/deploymenttheory/open-app-update-engine/internal/discovery/adapters/github"
	"github.com/deploymenttheory/open-app-update-engine/internal/discovery/adapters/vendorjson"
)

var (
	errDestination = errors.New("unapproved destination")
	errBudget      = errors.New("discovery limit exceeded")
	hostname       = regexp.MustCompile(`^([a-z0-9][a-z0-9-]*\.)+[a-z][a-z0-9-]*$`)
)

// Replay never resolves a name or opens a socket. Live transports must
// additionally check the resolved address at dial time.
func safeURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Host != u.Hostname() ||
		!hostname.MatchString(u.Host) ||
		net.ParseIP(u.Host) != nil ||
		strings.ContainsAny(raw, "{}\\ \r\n\t#") ||
		strings.ContainsAny(u.Path, "\\\r\n\x00") {
		return nil, errDestination
	}
	for _, suffix := range []string{".local", ".localhost", ".internal", ".home.arpa"} {
		if strings.HasSuffix(u.Host, suffix) {
			return nil, errDestination
		}
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, errDestination
	}
	for k := range q {
		if !slices.Contains([]string{"page", "per_page", "version", "locale", "arch", "os"}, k) {
			return nil, errDestination
		}
	}
	return u, nil
}

// ApproveArtifact checks the original public locator before collection.
func ApproveArtifact(address string, hosts []string) error { return checkDownload(address, hosts) }

func checkDownload(address string, hosts []string) error {
	u, err := safeURL(address)
	if err != nil || !slices.Contains(hosts, u.Host) {
		return errDestination
	}
	return nil
}

func (l limits) valid() bool {
	return l.Fetches > 0 && l.Fetches <= 64 && l.Pages > 0 && l.Pages <= 32 && l.Bytes > 0 &&
		l.Bytes <= 8<<20 &&
		l.Candidates > 0 &&
		l.Candidates <= 4096 &&
		l.Cost > 0 &&
		l.Cost <= 1000000
}

type batch struct {
	rows   []candidate
	served map[string]string
	ref    string
}

func (r *Replay) collect(ctx context.Context, s selector) (batch, error) {
	left := r.profile.Limits
	var b batch
	b.served = map[string]string{}
	var evidence strings.Builder
	encode := json.NewEncoder(&evidence)
	if err := encode.Encode(s); err != nil {
		return b, fmt.Errorf("record selector: %w", err)
	}
	for address := s.URL; address != ""; {
		if err := ctx.Err(); err != nil {
			return b, fmt.Errorf("collect: %w", err)
		}
		u, err := safeURL(address)
		if err != nil || !slices.Contains(r.profile.Origins[s.Strategy], "https://"+u.Host) {
			return b, errDestination
		}
		if left.Fetches <= 0 {
			return b, errBudget
		}
		left.Fetches--
		page, err := r.response(ctx, address, &left)
		if err != nil {
			return b, err
		}
		// Hash the exact input, including the observed version for a rolling
		// locator. Credentials and other private headers never enter this record.
		if err := encode.Encode([]any{address, reference(page.Body), page.Served}); err != nil {
			return b, fmt.Errorf("record observation: %w", err)
		}
		if page.Redirect != "" {
			if page.Next != "" || len(page.Body) > 0 {
				return b, errRecording
			}
			address = page.Redirect
			continue
		}
		if err := b.add(ctx, s, address, page, &left); err != nil {
			return b, err
		}
		address = page.Next
	}
	b.ref = reference([]byte(evidence.String()))
	return b, nil
}

func (b *batch) add(ctx context.Context, s selector, address string, p page, left *limits) error {
	if len(p.Body) == 0 || !json.Valid(p.Body) {
		return errRecording
	}
	if left.Pages <= 0 {
		return errBudget
	}
	left.Pages--

	rows, err := evaluate(ctx, s, address, p, left)
	if err != nil {
		return err
	}
	if len(rows) > left.Candidates {
		return errBudget
	}
	if s.Strategy == "github" {
		parsed, err := github.Parse(p.Body)
		if err != nil {
			return fmt.Errorf("parse releases: %w", err)
		}
		for i, row := range rows {
			if len(row.Artifacts) != 1 {
				return errCandidate
			}
			for id, c := range row.Artifacts {
				proof, pin, err := parsed.Verify(row.Version, id, c.URL)
				if err != nil || c.Digest != nil {
					return errCandidate
				}
				rows[i].Evidence = proof
				if pin != "" {
					c.Digest = &Digest{Algorithm: "sha256", Encoding: "hex", Value: pin}
					rows[i].Artifacts[id] = c
				}
			}
		}
	}
	left.Candidates -= len(rows)
	b.rows = append(b.rows, rows...)
	for id, v := range p.Served {
		if old, ok := b.served[id]; ok && old != v {
			return errCandidate
		}
		b.served[id] = v
	}
	return nil
}

func (r *Replay) response(ctx context.Context, address string, left *limits) (page, error) {
	if r.liveSource == "json" {
		body, err := vendorjson.Fetch(ctx, vendorjson.Transport(), address, left.Bytes)
		if err != nil {
			return page{}, fmt.Errorf("fetch vendor feed: %w", err)
		}
		left.Bytes -= len(body)
		return page{Body: body}, nil
	}
	raw, ok := r.fixture.Pages[address]
	if len(raw) > left.Bytes {
		return page{}, errBudget
	}
	left.Bytes -= len(raw)
	var p page
	if !ok || jsonv2.Unmarshal(raw, &p, jsonv2.RejectUnknownMembers(true)) != nil {
		return p, errRecording
	}
	return p, nil
}

// Load once for the two platform selectors. Expose no incomplete recording.
func (r *Replay) loadReleases(ctx context.Context) error {
	if !slices.Contains(r.profile.Origins["github"], "https://api.github.com") {
		return errDestination
	}
	limits := r.profile.Limits
	pages := map[string]json.RawMessage{}
	transport := github.Transport()
	for addr := github.Releases; addr != ""; {
		if _, seen := pages[addr]; seen || len(pages) >= limits.Fetches ||
			len(pages) >= limits.Pages {
			return errBudget
		}
		raw, next, err := github.Fetch(ctx, transport, addr, limits.Bytes)
		if err != nil {
			return fmt.Errorf("release page: %w", err)
		}
		encoded, err := json.Marshal(page{Body: raw, Next: next})
		if err != nil {
			return errRecording
		}
		limits.Bytes -= max(len(raw), len(encoded))
		if limits.Bytes < 0 {
			return errBudget
		}
		pages[addr] = encoded
		addr = next
	}
	r.fixture = recording{Pages: pages, SeenAt: time.Now().UTC()}
	return nil
}
