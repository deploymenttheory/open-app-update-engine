package discovery

import (
	"context"
	jsonv2 "encoding/json/v2"
	"fmt"
	"net/http"
	"slices"

	"github.com/deploymenttheory/open-app-update-engine/internal/discovery/adapters/github"
)

// Both platform selectors must observe the same complete release history.
// A failed fetch is final for this invocation, including for the second feed.
type releaseHistory struct {
	transport http.RoundTripper
	pages     map[string]page
	err       error
}

func (r *Replay) loadReleases(ctx context.Context) error {
	h := &r.releases
	if h.pages == nil && h.err == nil {
		if r.liveSource == "github" && h.transport == nil {
			h.transport = github.Transport()
		}
		h.pages, h.err = r.readHistory(ctx)
	}
	return h.err
}

func (r *Replay) readHistory(ctx context.Context) (map[string]page, error) {
	if !slices.Contains(r.profile.Origins["github"], "https://api.github.com") {
		return nil, errDestination
	}
	bounds := r.profile.Limits
	remaining := bounds.GitHubBytes
	if remaining == 0 {
		remaining = bounds.Bytes
	}
	pages := make(map[string]page)
	for addr := github.Releases; addr != ""; {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("read history: %w", err)
		}
		if len(pages) >= min(bounds.Pages, bounds.Fetches) || remaining <= 0 {
			return nil, errBudget
		}
		limit := min(bounds.Bytes, remaining)
		p, err := r.releasePage(ctx, addr, limit)
		if err != nil {
			return nil, fmt.Errorf("release page: %w", err)
		}
		if len(p.Body) > limit {
			return nil, errBudget
		}
		if len(p.Body) == 0 || p.Redirect != "" || !github.ValidNext(addr, p.Next) {
			return nil, errRecording
		}
		remaining -= len(p.Body)
		pages[addr] = p
		addr = p.Next
	}
	return pages, nil
}

func (r *Replay) releasePage(ctx context.Context, addr string, limit int) (page, error) {
	if r.liveSource == "github" {
		body, next, err := github.Fetch(ctx, r.releases.transport, addr, limit)
		if err != nil {
			return page{}, fmt.Errorf("fetch: %w", err)
		}
		return page{Body: body, Next: next}, nil
	}
	var p page
	raw, ok := r.fixture.Pages[addr]
	if !ok || jsonv2.Unmarshal(raw, &p, jsonv2.RejectUnknownMembers(true)) != nil {
		return p, errRecording
	}
	return p, nil
}
