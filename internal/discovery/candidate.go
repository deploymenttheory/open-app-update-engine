package discovery

import (
	"encoding/base64"
	"encoding/hex"
	"reflect"
	"strings"

	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

func validDigest(d *Digest) bool {
	if d == nil {
		return true
	}
	var data []byte
	var err error
	switch d.Encoding {
	case "hex":
		data, err = hex.DecodeString(d.Value)
	case "base64":
		data, err = base64.StdEncoding.Strict().DecodeString(d.Value)
	default:
		return false
	}
	size := map[string]int{"sha256": 32, "sha512": 64, "sha384": 48, "sha1": 20, "md5": 16}[strings.ToLower(strings.ReplaceAll(d.Algorithm, "-", ""))]
	return err == nil && size > 0 && len(data) == size
}

func validateRows(rows []candidate, f registry.Feed, limit int) ([]candidate, error) {
	if len(rows) > limit {
		return nil, errCandidate
	}
	declared := map[string]registry.ArtifactSpec{}
	for _, a := range f.Artifacts {
		declared[string(a.ID)] = a
	}
	distinct := make([]candidate, 0, len(rows))
	seen := map[string]candidate{}
	marked := false
	for _, row := range rows {
		if old, ok := seen[row.Version]; ok {
			if !reflect.DeepEqual(old, row) {
				return nil, errCandidate
			}
			continue
		}
		if row.Current && marked {
			return nil, errCandidate
		}
		marked = marked || row.Current
		if strings.TrimSpace(row.Version) == "" {
			return nil, errCandidate
		}
		for id, c := range row.Artifacts {
			a, ok := declared[id]
			if !ok || !validDigest(c.Digest) || (a.URL != nil && c.URL != "") {
				return nil, errCandidate
			}
		}
		seen[row.Version] = row
		distinct = append(distinct, row)
	}
	return distinct, nil
}

// A rolling locator is one observation. Keep triggers distinct from the
// served version and never transfer an unrelated candidate's digest.
func bindRolling(all []Result, served map[string]string, scheme string) ([]Result, error) {
	resolved := make([]Result, 0, len(all))
	positions := map[string]int{}
	for _, r := range all {
		if r.URLKind != "rolling" {
			resolved = append(resolved, r)
			continue
		}
		id := r.Target[strings.LastIndexByte(r.Target, '/')+1:]
		raw := served[id]
		if registry.CheckVersionKey(scheme, raw, nil) != nil {
			return nil, errCandidate
		}
		i, found := positions[r.Target]
		if !found {
			i = len(resolved)
			positions[r.Target] = i
			copyRow := r
			copyRow.Version = raw
			copyRow.Digest = nil
			copyRow.Current = false
			copyRow.ReleasedAt = nil
			copyRow.NotesURL = ""
			resolved = append(resolved, copyRow)
		}
		entry := &resolved[i]
		if entry.URL != r.URL {
			return nil, errCandidate
		}
		entry.Reported = append(entry.Reported, r.Version)
		if r.Version == raw {
			entry.Digest = r.Digest
			entry.Current = r.Current
			entry.ReleasedAt = r.ReleasedAt
			entry.NotesURL = r.NotesURL
		}
	}
	return resolved, nil
}

func (s selection) resolve(params map[string]string, raw, scheme string) (string, error) {
	if (params["locale"] != "" && s.Locale != params["locale"]) ||
		(params["os"] != "" && s.OS != params["os"]) {
		return "", errCandidate
	}
	version := raw
	if mapped, ok := s.Versions[raw]; ok {
		version = mapped
	}
	if registry.CheckVersionKey(scheme, version, nil) != nil {
		return "", errCandidate
	}
	return version, nil
}
