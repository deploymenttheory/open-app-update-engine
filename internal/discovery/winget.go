package discovery

import (
	"context"
	"fmt"
	"slices"

	"github.com/deploymenttheory/open-app-update-engine/internal/discovery/adapters/winget"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

func init() {
	catalogues["winget"] = catalogue{
		platform: "windows",
		derived:  true,
		external: func(e *registry.External) []registry.Text { return e.Winget },
		lookup:   lookupWinGet,
	}
}

func (r *Replay) Close() error {
	if r.win != nil {
		if err := r.win.Close(); err != nil {
			return fmt.Errorf("close session: %w", err)
		}
	}
	return nil
}

func lookupWinGet(
	ctx context.Context,
	r *Replay,
	id, role string,
	a registry.ArtifactSpec,
	s selection,
) (Result, error) {
	if !slices.Contains(r.profile.Origins["winget"], "https://github.com") {
		return Result{}, errDestination
	}
	if role == "derived" && s.Exact != "" || s.Locale == "" {
		return Result{}, errProfile
	}
	if r.win == nil {
		var session *winget.Session
		var err error
		if r.liveSource == "winget" {
			session, err = winget.Open(ctx, r.profile.Limits.Bytes)
		} else {
			session, err = winget.Replay(r.fixture.Pages[winget.Repository], r.profile.Limits.Bytes)
		}
		if err != nil {
			return Result{}, fmt.Errorf("open index: %w", err)
		}
		r.win = session
	}

	c, err := r.win.Lookup(
		ctx,
		winget.Query{
			ID:     id,
			Exact:  s.Exact,
			Type:   a.Type,
			Arch:   string(a.Arch),
			Scope:  a.Scope,
			Locale: s.Locale,
		},
	)
	if err != nil {
		return Result{}, fmt.Errorf("resolve variant: %w", err)
	}
	digest := &Digest{Algorithm: "sha256", Encoding: "hex", Value: c.SHA256}
	if !validDigest(digest) || c.URL == "" {
		return Result{}, errCandidate
	}
	return Result{
		Source:  winget.Repository,
		Ref:     c.Commit,
		Version: c.Version,
		URL:     c.URL,
		Digest:  digest,
		Provenance: map[string]string{
			"id":              id,
			"current_version": c.Current,
			"type":            a.Type,
			"scope":           a.Scope,
			"locale":          s.Locale,
		},
	}, nil
}
