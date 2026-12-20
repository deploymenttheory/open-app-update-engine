package collection

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

type Handoff struct {
	Observation Observation `json:"observation"`
	Ticket      string      `json:"ticket"`
	Expires     time.Time   `json:"expires"`
}

var (
	ErrDatabase  = errors.New("MSI database read failed")
	ErrSignature = errors.New("native Authenticode check failed")
	ErrMetadata  = errors.New("invalid inspection metadata")
	ErrTimeout   = errors.New("inspection timeout")
)

type Metadata struct {
	ProductCode    string            `json:"product_code,omitempty"` //nolint:tagliatelle // Registry v0 uses snake_case.
	UpgradeCode    string            `json:"upgrade_code,omitempty"` //nolint:tagliatelle // Registry v0 uses snake_case.
	Publisher      string            `json:"publisher,omitempty"`
	Pending        bool              `json:"-"`
	PackageVersion string            `json:"package_version,omitempty"` //nolint:tagliatelle // Registry v0 uses snake_case.
	Identifier     string            `json:"identifier,omitempty"`
	Evidence       []json.RawMessage `json:"evidence,omitempty"`
	Hold           bool              `json:"-"`
	Version        string            `json:"version"`
	Field          string            `json:"field"`
}
type Inspector func(context.Context, string) (Metadata, error)

func jobDir() string {
	path := os.Getenv("RUNNER_TEMP")
	if !filepath.IsAbs(path) || filepath.Clean(path) == filepath.Dir(filepath.Clean(path)) {
		return ""
	}
	parent, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return ""
	}
	defer parent.Close()
	info, err := parent.Lstat(filepath.Base(path))
	if err != nil || !info.IsDir() {
		return ""
	}
	return path
}

var ticket = regexp.MustCompile(`^registryctl-[A-Z2-7]{26}$`)

func (h Handoff) Discard() {
	if !ticket.MatchString(h.Ticket) {
		return
	}
	root, err := os.OpenRoot(jobDir())
	if err == nil {
		defer root.Close()
		_ = root.Remove(h.Ticket)
	}
}

func Inspect(ctx context.Context, h Handoff, p Policy, inspect Inspector) (Observation, error) {
	var empty Observation
	if jobDir() == "" || !ticket.MatchString(h.Ticket) || len(h.Observation.Job.Claims) == 0 {
		return empty, ErrInspection
	}
	dir := jobDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return empty, ErrInspection
	}
	defer root.Close()
	file := "inspect-" + rand.Text()
	switch p.Spec.Type {
	case "pkg", "msi":
		file += "." + p.Spec.Type
	}
	if root.Rename(h.Ticket, file) != nil {
		return empty, ErrInspection
	}
	defer func() { _ = root.Remove(file) }()
	info, err := root.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() != h.Observation.Size ||
		!time.Now().Before(h.Expires) || h.Observation.Manifest != p.Manifest ||
		inspect == nil ||
		ctx.Err() != nil {
		return empty, ErrInspection
	}
	f, err := root.Open(file)
	if err != nil {
		return empty, ErrInspection
	}
	sum := sha256.New()
	_, err = io.Copy(sum, io.LimitReader(f, info.Size()))
	_ = f.Close()
	if err != nil || hex.EncodeToString(sum.Sum(nil)) != h.Observation.SHA256 {
		return empty, ErrInspection
	}
	metadata, err := inspect(ctx, filepath.Join(dir, file))
	for _, reason := range []error{ErrTimeout, ErrMetadata, ErrDatabase, ErrSignature} {
		if errors.Is(err, reason) {
			return empty, reason
		}
	}
	if err != nil || ctx.Err() != nil {
		return empty, ErrInspection
	}
	o := h.Observation
	o.bind(p, &metadata)
	return o, nil
}

// Match only explicitly identified vendor claims. A service-generated
// digest can disagree with a file but cannot establish its version.
func (o Observation) vendorVersion(p Policy) (string, bool) {
	var version string
	for _, c := range o.Job.Claims {
		if c.Digest == nil {
			continue
		}
		if !matches(o, *c.Digest) {
			if c.URLKind == "versioned" {
				return "", false
			}
			continue
		}
		if o.Job.Checksum == "" || (o.Job.Checksum != c.Ref && p.Checksum != o.Job.Checksum) {
			continue
		}
		if version != "" && version != c.Version {
			return "", false
		}
		version = c.Version
	}
	return version, true
}

func (o *Observation) bind(p Policy, m *Metadata) {
	c := o.Job.Claims[0]
	o.Status = "hold"
	o.Binding = ""
	o.Version = ""
	o.Metadata = m
	if o.Availability.At.IsZero() {
		o.Availability = Availability{
			URL:     c.URL,
			Subject: o.SHA256,
			Served:  o.SHA256,
			Result:  "pass",
			At:      time.Now().UTC(),
		}
	}
	if m != nil && m.Hold {
		return
	}
	vendor, ok := o.vendorVersion(p)
	if !ok || p.Unsigned && (vendor == "" || p.Checksum == "" || p.Checksum != o.Job.Checksum) {
		return
	}
	version, method := vendor, "vendor_digest"
	if version == "" && c.URLKind == "versioned" {
		version = c.Version
		method = "versioned_reference"
	}
	if m != nil && m.Version != "" {
		observed := m.Version
		if mapped, ok := p.Versions[observed]; ok {
			observed = mapped
		}
		if m.Field == "" || registry.CheckVersionKey(p.Scheme, observed, nil) != nil ||
			version != "" && observed != version {
			return
		}
		version = observed
		method = "package_metadata"
	}
	if version == "" {
		if m == nil || m.Pending {
			o.Status = "pending"
		}
		return
	}
	if prior := o.Job.Pins[version]; prior != "" && prior != o.SHA256 {
		o.Availability.Subject = prior
		o.Availability.Result = "fail"
		o.Availability.Reason = "digest_mismatch"
		return
	}
	o.Version = version
	o.Binding = method
	o.Status = "bound"
}
