package discovery

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/deploymenttheory/open-app-update-engine/internal/discovery/adapters/chocolatey"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

func init() {
	catalogues["chocolatey"] = catalogue{
		platform: "windows",
		external: func(e *registry.External) []registry.Text { return e.Chocolatey },
		lookup:   lookupChocolatey,
	}
}

func lookupChocolatey(
	ctx context.Context,
	r *Replay,
	id, _ string,
	a registry.ArtifactSpec,
	_ selection,
) (Result, error) {
	var limits chocolatey.Bounds
	if !slices.Contains(r.profile.Origins["chocolatey"], chocolatey.Origin) ||
		json.Unmarshal(r.profile.Archives, &limits) != nil {
		return Result{}, errProfile
	}
	budget := r.profile.Limits
	refs := map[string]string{"requested": id}
	read := func(req *http.Request, key string, archive bool, limit int) ([]byte, error) {
		if budget.Fetches < 1 {
			return nil, errBudget
		}
		budget.Fetches--
		limit = min(limit, budget.Bytes)
		var data []byte
		var err error
		if r.liveSource == "chocolatey" {
			data, err = readRemote(req, limit)
		} else {
			var item struct {
				Text    string `json:"text"`
				Archive string `json:"archive"`
			}
			if json.Unmarshal(r.fixture.Pages[key], &item) != nil {
				return nil, errRecording
			}
			if archive {
				if len(item.Archive) > base64.StdEncoding.EncodedLen(limit) {
					return nil, errBudget
				}
				data, err = base64.StdEncoding.DecodeString(item.Archive)
			} else {
				data = []byte(item.Text)
			}
		}
		if err != nil || len(data) == 0 || len(data) > limit {
			return nil, errRecording
		}
		budget.Bytes -= len(data)
		refs[key] = reference(data)
		return data, nil
	}
	claim, err := chocolatey.Resolve(ctx, read, id, string(a.Arch), limits)
	if err != nil {
		return Result{}, errCandidate
	}
	d := &Digest{Algorithm: claim.Algorithm, Encoding: "hex", Value: claim.Digest}
	if !validDigest(d) {
		return Result{}, errCandidate
	}
	refs["chain"] = claim.Chain
	refs["requestedVersion"] = claim.Requested
	refs["resolved"] = claim.Resolved
	return Result{
		Source:     claim.Package,
		Ref:        refs[claim.Package],
		Provenance: refs,
		URL:        claim.URL,
		Version:    claim.Version,
		Digest:     d,
	}, nil
}
