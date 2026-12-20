// Package winget selects a single static installer from a pinned WinGet index.
package winget

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"

	"go.uber.org/zap"

	"github.com/deploymenttheory/go-lib-winget-pkgs/winget"
	"github.com/deploymenttheory/go-lib-winget-pkgs/winget/config"
	"github.com/deploymenttheory/go-lib-winget-pkgs/winget/executor/mock"
	"github.com/deploymenttheory/go-lib-winget-pkgs/winget/services/manifests"
)

const Repository = "https://github.com/microsoft/winget-pkgs"

var (
	errIndex       = errors.New("invalid WinGet checkout")
	errMatch       = errors.New("no unique matching WinGet installer")
	commitPattern  = regexp.MustCompile("^[0-9a-f]{40}$")
	identifier     = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)+$`)
	versionPattern = regexp.MustCompile(`^[0-9a-zA-Z][0-9a-zA-Z._+-]*$`)
)

type Session struct {
	dir    string
	root   *os.Root
	client *winget.Client
	commit string
}
type (
	Query struct{ ID, Arch, Type, Scope, Locale, Exact string }
	Claim struct{ Version, Current, Commit, URL, SHA256 string }
)

func Replay(data []byte, limit int) (*Session, error) {
	var recording struct {
		Commit string            `json:"commit"`
		Files  map[string]string `json:"files"`
	}
	if len(data) > limit ||
		json.Unmarshal(data, &recording, json.RejectUnknownMembers(true)) != nil ||
		!commitPattern.MatchString(recording.Commit) ||
		len(recording.Files) == 0 {
		return nil, errIndex
	}
	exec := mock.New()
	for path, body := range recording.Files {
		exec.AddFile(path, []byte(body))
	}
	client, err := winget.NewClientWithExecutor(
		&config.Config{CacheDir: exec.RepoRoot(), Logger: zap.NewNop()},
		exec,
	)
	if err != nil {
		return nil, errIndex
	}
	return &Session{client: client, commit: recording.Commit}, nil
}

func (s *Session) Lookup(ctx context.Context, q Query) (Claim, error) {
	if !identifier.MatchString(q.ID) || q.Locale == "" || q.Scope == "" {
		return Claim{}, errMatch
	}
	list, err := s.client.Versions.ListByID(ctx, q.ID)
	if err != nil || list.PackageIdentifier != q.ID || len(list.Versions) == 0 {
		return Claim{}, errIndex
	}
	latest := list.Versions[0]
	version := latest
	if !versionPattern.MatchString(latest) {
		return Claim{}, errIndex
	}
	if q.Exact != "" {
		if !slices.Contains(list.Versions, q.Exact) || !versionPattern.MatchString(q.Exact) {
			return Claim{}, fmt.Errorf(
				"%w: exact version unavailable (current %s)",
				errMatch,
				latest,
			)
		}
		version = q.Exact
	}
	m, err := s.client.Manifests.GetInstallerManifest(ctx, q.ID, version)
	if err != nil || m.PackageIdentifier != q.ID || m.PackageVersion != version ||
		m.ManifestType != "installer" {
		return Claim{}, errIndex
	}
	var match Claim
	found := false
	for _, inst := range manifests.FlattenInstallers(m) {
		if inst.Architecture == q.Arch && inst.InstallerType == q.Type && inst.Scope == q.Scope &&
			inst.InstallerLocale == q.Locale {
			if found {
				return Claim{}, errMatch
			}
			found = true
			match = Claim{
				Version: version,
				Current: latest,
				Commit:  s.commit,
				URL:     inst.InstallerURL,
				SHA256:  inst.InstallerSha256,
			}
		}
	}
	if !found {
		return Claim{}, errMatch
	}
	return match, nil
}
