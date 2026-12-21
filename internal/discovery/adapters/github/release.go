// Package github verifies the selected file against a PowerShell release.
package github

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const (
	Repository = "PowerShell/PowerShell"
	Releases   = "https://api.github.com/repos/PowerShell/PowerShell/releases?per_page=30&page=1"
)

var (
	errRelease = errors.New("ambiguous or invalid PowerShell release")
	hash       = regexp.MustCompile("^[0-9a-fA-F]{64}$")
)

type asset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Digest string `json:"digest"`
}
type release struct {
	ID         int64   `json:"id"`
	Tag        string  `json:"tag_name"`
	Body       string  `json:"body"`
	Draft      bool    `json:"draft"`
	Prerelease bool    `json:"prerelease"`
	Assets     []asset `json:"assets"`
}

type Page struct{ releases map[string]release }

func Parse(raw []byte) (Page, error) {
	var list []release
	if json.Unmarshal(raw, &list) != nil || list == nil {
		return Page{}, errRelease
	}
	p := Page{releases: map[string]release{}}
	for _, r := range list {
		if r.Draft || r.Prerelease {
			continue
		}
		if _, ok := p.releases[r.Tag]; ok {
			return Page{}, errRelease
		}
		p.releases[r.Tag] = r
	}
	return p, nil
}

func (p Page) Verify(version, id, address string) (map[string]string, string, error) {
	r, ok := p.releases["v"+version]
	if !ok || r.ID <= 0 {
		return nil, "", errRelease
	}
	name := map[string]string{"msi-x64": "PowerShell-" + version + "-win-x64.msi", "pkg-arm64": "powershell-" + version + "-osx-arm64.pkg"}[id]
	if name == "" ||
		address != "https://github.com/"+Repository+"/releases/download/"+r.Tag+"/"+name {
		return nil, "", errRelease
	}
	var chosen *asset
	for i, a := range r.Assets {
		if a.Name == name {
			if chosen != nil || a.URL != address {
				return nil, "", errRelease
			}
			chosen = &r.Assets[i]
		}
	}
	if chosen == nil {
		return nil, "", errRelease
	}
	proof := map[string]string{
		"tag":     r.Tag,
		"release": strconv.FormatInt(r.ID, 10),
		"body":    fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(r.Body))),
		"asset":   name,
	}
	if chosen.Digest != "" {
		if !strings.HasPrefix(chosen.Digest, "sha256:") ||
			!hash.MatchString(strings.TrimPrefix(chosen.Digest, "sha256:")) {
			return nil, "", errRelease
		}
		proof["hosting"] = chosen.Digest
	}
	claim, err := checksum(r.Body, name)
	return proof, claim, err
}

// The release body gives each file its own bullet and an indented hash.
// Only the list directly under a recognised heading supplies claims.
// A new paragraph may introduce a separate list of withdrawn files.
func checksum(body, name string) (string, error) {
	active, pending := false, false
	value := ""
	for line := range strings.SplitSeq(body, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			heading := strings.TrimSpace(strings.TrimLeft(line, "#"))
			active = strings.EqualFold(heading, "SHA256 Hashes") ||
				strings.EqualFold(heading, "SHA256 Hashes of the release artifacts")
			pending = false
			continue
		}
		if !active || line == "" {
			continue
		}
		item := bullet(line)
		if item == "" {
			active, pending = false, false
			continue
		}
		if pending && hash.MatchString(item) {
			if value == "" {
				value = item
			} else if !strings.EqualFold(value, item) {
				return "", errRelease
			}
		}
		pending = item == name
	}
	return value, nil
}

func bullet(line string) string {
	if !strings.HasPrefix(line, "- ") && !strings.HasPrefix(line, "* ") {
		return ""
	}
	item := strings.TrimSpace(line[2:])
	if len(item) >= 2 && item[0] == '`' && item[len(item)-1] == '`' {
		return item[1 : len(item)-1]
	}
	return item
}
