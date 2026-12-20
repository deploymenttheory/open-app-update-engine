// Package collection binds downloaded bytes to one reviewed artifact target.
package collection

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/deploymenttheory/open-app-update-engine/internal/discovery"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

var (
	ErrInput      = errors.New("invalid artifact job")
	ErrTransfer   = errors.New("artifact transfer failed")
	ErrInspection = errors.New("inspection unavailable or expired")
)

type Job struct {
	Schema   string             `json:"schema"`
	Run      string             `json:"run"`
	Commit   string             `json:"commit"`
	Profile  string             `json:"profile"`
	Claims   []discovery.Result `json:"claims"`
	Pins     map[string]string  `json:"pins,omitempty"`
	Checksum string             `json:"checksum,omitempty"`
}

type Policy struct {
	FeedID    registry.Slug
	Name      string
	Catalogue string
	Manifest  string
	Spec      registry.ArtifactSpec
	Signing   json.RawMessage
	Hosts     []string
	Unsigned  bool
	Checksum  string
	Versions  map[string]string
	Scheme    string
}

type Availability struct {
	URL     string    `json:"url"`
	Result  string    `json:"result"`
	Reason  string    `json:"reason,omitempty"`
	Subject string    `json:"subject"`
	Served  string    `json:"served"`
	At      time.Time `json:"at"`
}
type Observation struct {
	Manifest     string       `json:"product_manifest_sha256,omitempty"` //nolint:tagliatelle // Registry v0 uses snake_case.
	Job          Job          `json:"job"`
	SHA256       string       `json:"sha256"`
	SHA512       string       `json:"sha512"`
	SHA384       string       `json:"sha384"`
	Size         int64        `json:"size"`
	Availability Availability `json:"availability"`
	Version      string       `json:"version,omitempty"`
	Metadata     *Metadata    `json:"metadata,omitempty"`
	Binding      string       `json:"binding,omitempty"`
	Status       string       `json:"status"`
}

func public(_ context.Context, _, address string, _ syscall.RawConn) error {
	peer, err := netip.ParseAddrPort(address)
	ip := peer.Addr().Unmap()
	if err != nil || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return ErrTransfer
	}
	for _, block := range []string{"100.64.0.0/10", "198.18.0.0/15", "192.0.0.0/24", "64:ff9b::/96", "2001::/32", "2002::/16"} {
		if netip.MustParsePrefix(block).Contains(ip) {
			return ErrTransfer
		}
	}
	return nil
}

func fetch(
	ctx context.Context,
	rt http.RoundTripper,
	raw string,
	hosts []string,
) (*http.Response, error) {
	if rt == nil {
		dial := net.Dialer{ControlContext: public, Timeout: 15 * time.Second}
		rt = &http.Transport{
			DialContext:            dial.DialContext,
			DisableCompression:     true,
			DisableKeepAlives:      true,
			MaxResponseHeaderBytes: 32768,
		}
	}
	for range 6 {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.User != nil || u.Host != u.Hostname() ||
			u.Fragment != "" ||
			!slices.Contains(hosts, u.Host) {
			return nil, ErrTransfer
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, ErrTransfer
		}
		res, err := rt.RoundTrip(req)
		if err != nil {
			return nil, ErrTransfer
		}
		if res.StatusCode == 200 && res.Header.Get("Content-Range") == "" {
			return res, nil
		}
		_ = res.Body.Close()
		if !slices.Contains([]int{301, 302, 303, 307, 308}, res.StatusCode) {
			return nil, ErrTransfer
		}
		loc := res.Header.Get("Location")
		next, err := u.Parse(loc)
		if loc == "" || err != nil {
			return nil, ErrTransfer
		}
		raw = next.String()
	}
	return nil, ErrTransfer
}

func matches(o Observation, d discovery.Digest) bool {
	digest := map[string]string{"sha256": o.SHA256, "sha384": o.SHA384, "sha512": o.SHA512}[strings.ReplaceAll(strings.ToLower(d.Algorithm), "-", "")]
	if digest == "" {
		return false
	}
	if d.Encoding == "base64" {
		data, err := base64.StdEncoding.Strict().DecodeString(d.Value)
		return err == nil && hex.EncodeToString(data) == digest
	}
	return d.Encoding == "hex" && strings.EqualFold(d.Value, digest)
}

func Collect(
	ctx context.Context,
	rt http.RoundTripper,
	job Job,
	policy Policy,
	limit int64,
	timeout time.Duration,
) (Handoff, error) {
	var empty Handoff
	dir := jobDir()
	if dir == "" || limit < 1 || limit > 16<<30 || timeout <= 0 || timeout > time.Hour ||
		len(job.Claims) == 0 {
		return empty, ErrInput
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	c := job.Claims[0]
	res, err := fetch(ctx, rt, c.URL, policy.Hosts)
	if err != nil {
		return empty, err
	}
	defer res.Body.Close()
	if res.ContentLength > limit {
		return empty, ErrTransfer
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return empty, ErrTransfer
	}
	defer root.Close()
	name := "registryctl-" + rand.Text()
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return empty, ErrTransfer
	}
	keep := false
	defer func() {
		if !keep {
			_ = root.Remove(name)
		}
	}()
	h, h384, h512 := sha256.New(), sha512.New384(), sha512.New()
	n, err := io.Copy(io.MultiWriter(f, h, h384, h512), io.LimitReader(res.Body, limit+1))
	closeErr := f.Close()
	if err != nil || closeErr != nil || ctx.Err() != nil || n < 1 || n > limit ||
		res.ContentLength >= 0 && n != res.ContentLength {
		return empty, ErrTransfer
	}
	o := Observation{
		Manifest: policy.Manifest,
		Job:      job,
		SHA256:   fmt.Sprintf("%x", h.Sum(nil)),
		SHA384:   fmt.Sprintf("%x", h384.Sum(nil)),
		SHA512:   fmt.Sprintf("%x", h512.Sum(nil)),
		Size:     n,
	}
	o.bind(policy, nil)
	result := Handoff{Observation: o}
	if o.Status != "hold" {
		result.Ticket = name
		result.Expires = time.Now().Add(30 * time.Minute)
		keep = true
	}
	return result, nil
}
