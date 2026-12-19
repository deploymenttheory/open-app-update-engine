package discovery

import (
	"context"

	"github.com/deploymenttheory/open-app-update-engine/internal/discovery/adapters/cask"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

func init() {
	catalogues["cask"] = catalogue{
		platform: "macos",
		derived:  true,
		external: func(e *registry.External) []registry.Text { return e.Cask },
		lookup:   lookupCask,
	}
}

func lookupCask(
	ctx context.Context,
	r *Replay,
	id, _ string,
	a registry.ArtifactSpec,
	s selection,
) (Result, error) {
	endpoint := "https://formulae.brew.sh/api/cask/" + id + ".json"
	rt := &catalogueTransport{r: r, source: "cask", address: endpoint, left: r.profile.Limits}
	claim, err := cask.Lookup(ctx, rt, id, string(a.Arch), s.OS, s.Locale)
	if err != nil {
		return Result{}, errCandidate
	}
	result := Result{
		Source:     endpoint,
		Version:    claim.Version,
		URL:        claim.URL,
		Ref:        rt.ref,
		Provenance: map[string]string{"token": id, "tap": claim.Tap, "variation": claim.Variation},
	}
	if claim.SHA256 != "" {
		result.Digest = &Digest{Algorithm: "sha256", Encoding: "hex", Value: claim.SHA256}
	}
	return result, nil
}
