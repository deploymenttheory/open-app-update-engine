// Package chocolatey resolves only statically declared installer claims.
package chocolatey

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"go.uber.org/zap"

	sdk "github.com/deploymenttheory/go-sdk-chocolatey/chocolatey"
)

const (
	Origin = "https://community.chocolatey.org"
	base   = Origin + "/api/v2"
)

var (
	errPackage = errors.New("missing, ambiguous or over-budget Chocolatey package")
	filter     = regexp.MustCompile(
		`^\(tolower\(Id\) eq '([A-Za-z0-9._-]+)'\) and (IsLatestVersion eq true|Version eq '([A-Za-z0-9._+-]+)')$`,
	)
	versionPattern = regexp.MustCompile("^[a-zA-Z0-9._+-]+$")
)

type Bounds struct {
	Compressed int `json:"compressed"`
	Expanded   int `json:"expanded"`
	Hops       int `json:"hops"`
}
type (
	Read      func(req *http.Request, key string, archive bool, limit int) ([]byte, error)
	transport struct {
		bounds          Bounds
		read            Read
		count           int
		expected, first string
	}
)

type Claim struct {
	URL, Digest, Algorithm, Version, Resolved, Package, Chain, Requested string
}

func Resolve(ctx context.Context, read Read, id, arch string, b Bounds) (Claim, error) {
	if b.Compressed < 1 || b.Expanded < 1 || b.Compressed > 64<<20 || b.Expanded > 256<<20 ||
		b.Hops < 1 ||
		b.Hops > 3 ||
		!versionPattern.MatchString(id) {
		return Claim{}, errPackage
	}
	t := &transport{bounds: b, read: read}
	c, err := sdk.NewClient(
		nil,
		sdk.WithTransport(t),
		sdk.WithLogger(zap.NewNop()),
		sdk.WithRetryCount(-1),
	)
	if err != nil {
		return Claim{}, errPackage
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	result, err := c.ResolveInstaller(ctx, id, "")
	if err != nil || result == nil || len(result.DependencyChain) > b.Hops ||
		result.ResolvedPackageVersion == "" {
		return Claim{}, errPackage
	}
	claim := Claim{
		Package:   result.NupkgURL,
		Resolved:  result.ResolvedPackageID,
		Version:   result.ResolvedPackageVersion,
		Requested: t.first,
		Chain:     strings.Join(append(result.DependencyChain, result.ResolvedPackageID), "/"),
	}
	switch arch {
	case "x64":
		claim.URL, claim.Digest, claim.Algorithm = result.URL64bit, result.Checksum64, result.ChecksumType64
	case "x86":
		claim.URL, claim.Digest, claim.Algorithm = result.URL, result.Checksum, result.ChecksumType
	default:
		return Claim{}, errPackage
	}
	if claim.URL == "" || claim.Digest == "" || claim.Algorithm == "" ||
		strings.ContainsAny(claim.URL, "$`") ||
		strings.HasPrefix(claim.URL, Origin+"/") {
		return Claim{}, errPackage
	}
	return claim, nil
}

func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != "GET" || req.URL.User != nil || req.URL.Scheme != "https" ||
		req.URL.Host != "community.chocolatey.org" {
		return nil, errPackage
	}
	var data []byte
	content := "application/atom+xml"
	if req.URL.Path == "/api/v2/Packages()" {
		if t.count > t.bounds.Hops {
			return nil, errPackage
		}
		raw, err := t.metadata(req)
		if err != nil {
			return nil, err
		}
		data = raw
	} else {
		if t.expected == "" || !strings.EqualFold(req.URL.String(), t.expected) {
			return nil, errPackage
		}
		raw, err := t.read(req, t.expected, true, t.bounds.Compressed)
		if err != nil || !t.checkArchive(raw) {
			return nil, errPackage
		}
		data = raw
		t.count++
		t.expected = ""
		content = "application/octet-stream"
	}
	return &http.Response{
		StatusCode:    200,
		Request:       req,
		Header:        http.Header{"Content-Type": {content}},
		ContentLength: int64(len(data)),
		Body:          io.NopCloser(bytes.NewReader(data)),
	}, nil
}

func (t *transport) metadata(req *http.Request) ([]byte, error) {
	m := filter.FindStringSubmatch(req.URL.Query().Get("$filter"))
	if m == nil {
		return nil, errPackage
	}
	id, version := m[1], m[3]
	if version == "" {
		version = "latest"
	}
	raw, err := t.read(req, base+"/metadata/"+id+"/"+version, false, 1<<20)
	if err != nil {
		return nil, errPackage
	}
	var feed struct {
		Entries []struct {
			Title   string `xml:"title"`
			Version string `xml:"properties>Version"`
		} `xml:"entry"`
	}
	if xml.Unmarshal(raw, &feed) != nil || len(feed.Entries) != 1 {
		return nil, errPackage
	}
	entry := feed.Entries[0]
	if !strings.EqualFold(entry.Title, id) || !versionPattern.MatchString(entry.Version) ||
		version != "latest" && version != entry.Version {
		return nil, errPackage
	}
	t.expected = base + "/package/" + entry.Title + "/" + entry.Version
	if t.count == 0 {
		t.first = entry.Version
	}
	return raw, nil
}

func (t *transport) checkArchive(data []byte) bool {
	if len(data) > t.bounds.Compressed {
		return false
	}
	t.bounds.Compressed -= len(data)
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(reader.File) > 4096 {
		return false
	}
	names := map[string]bool{}
	for _, file := range reader.File {
		name := strings.ToLower(file.Name)
		if names[name] || t.bounds.Expanded < 0 ||
			file.UncompressedSize64 > uint64(t.bounds.Expanded) {
			return false
		}
		names[name] = true
		f, err := file.Open()
		if err != nil {
			return false
		}
		n, err := io.Copy(io.Discard, io.LimitReader(f, int64(t.bounds.Expanded)+1))
		if f.Close() != nil || err != nil || n > int64(t.bounds.Expanded) {
			return false
		}
		t.bounds.Expanded -= int(n)
	}
	return true
}
