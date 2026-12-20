// Package macos inspects local flat packages without installing their contents.
package macos

import (
	"errors"
	"io"
	"os"
	"strings"

	"github.com/deploymenttheory/go-macos-pkg/pkg/flatpkg"
	"github.com/deploymenttheory/go-macos-pkg/pkg/staple"
	"github.com/deploymenttheory/go-macos-pkg/pkg/xar"
)

const metadataLimit = 2 << 20

var errPackage = errors.New("invalid or ambiguous package metadata")

type packageInfo struct {
	ID, Version string
	Stapled     bool
}

func readPackage(path string) (packageInfo, error) {
	var empty packageInfo
	f, err := os.Open(path)
	if err != nil {
		return empty, errPackage
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return empty, errPackage
	}
	header, err := xar.ReadHeader(f)
	if err != nil || header.TOCCompressed > metadataLimit ||
		header.TOCUncompressed > metadataLimit {
		return empty, errPackage
	}
	archive, err := xar.Open(f, stat.Size())
	if err != nil || !archive.TOCDigestValid() {
		return empty, errPackage
	}
	m, err := packageIdentity(archive)
	if err != nil {
		return empty, err
	}
	// Limit the trailer window before the SDK allocates memory for the ticket.
	size := min(stat.Size(), 1<<20)
	_, err = staple.Read(io.NewSectionReader(f, stat.Size()-size, size), size)
	if err != nil && !errors.Is(err, staple.ErrNoTicket) {
		return empty, errPackage
	}
	m.Stapled = err == nil
	return m, nil
}

func packageIdentity(archive *xar.Reader) (packageInfo, error) {
	var dist, component *xar.File
	components := 0
	for _, entry := range archive.Files() {
		name := entry.Path()
		dir, nested := strings.CutSuffix(name, ".pkg/PackageInfo")
		switch {
		case name == "Distribution":
			if dist != nil {
				return packageInfo{}, errPackage
			}
			dist = entry
		case name == "PackageInfo" || nested && dir != "" && !strings.Contains(dir, "/"):
			components++
			component = entry
		}
	}
	if dist != nil {
		raw, err := readXML(archive, dist)
		if err != nil {
			return packageInfo{}, err
		}
		d, err := flatpkg.ParseDistribution(raw)
		if err != nil {
			return packageInfo{}, errPackage
		}
		if p := d.Product; p != nil && p.Version != "" {
			return packageInfo{ID: p.ID, Version: p.Version}, nil
		}
	}
	if components != 1 {
		return packageInfo{}, errPackage
	}
	raw, err := readXML(archive, component)
	if err != nil {
		return packageInfo{}, err
	}
	p, err := flatpkg.ParsePackageInfo(raw)
	if err != nil || p.Identifier == "" || p.Version == "" {
		return packageInfo{}, errPackage
	}
	return packageInfo{ID: p.Identifier, Version: p.Version}, nil
}

func readXML(archive *xar.Reader, entry *xar.File) ([]byte, error) {
	if entry.Data == nil || entry.Data.Size > metadataLimit || entry.Data.Length > metadataLimit {
		return nil, errPackage
	}
	reader, err := archive.OpenVerified(entry)
	if err != nil {
		return nil, errPackage
	}
	defer reader.Close()
	raw, err := io.ReadAll(io.LimitReader(reader, metadataLimit+1))
	if err != nil || len(raw) > metadataLimit {
		return nil, errPackage
	}
	return raw, nil
}
