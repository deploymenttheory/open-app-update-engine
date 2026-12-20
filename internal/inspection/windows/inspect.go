// Package windows reads MSI identity and Authenticode evidence without installing the file.
package windows

import (
	"context"
	"crypto/x509"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/deploymenttheory/open-app-update-engine/internal/collection"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

type Read func(context.Context, string) ([]byte, error)

var (
	errNative = errors.New("MSI tooling unavailable")
	guid      = regexp.MustCompile(`(?i)^[{][0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}[}]$`)
)

type properties struct {
	Version     string `json:"version"`
	Product     string `json:"product"`
	Upgrade     string `json:"upgrade"`
	Publisher   string `json:"publisher"`
	Comments    string `json:"comments"`
	Status      string `json:"status"`
	Certificate []byte `json:"certificate"`
	Build       string `json:"build"`
}

func Inspect(
	ctx context.Context,
	path string,
	p collection.Policy,
	digest, version string,
	read Read,
) (collection.Metadata, error) {
	var m collection.Metadata
	if p.Spec.Type != "msi" || p.Unsigned {
		return m, collection.ErrInspection
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	raw, err := read(ctx, path)
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return m, collection.ErrTimeout
	}
	if errors.Is(err, collection.ErrDatabase) {
		return m, collection.ErrDatabase
	}
	if errors.Is(err, collection.ErrSignature) {
		return m, collection.ErrSignature
	}
	if err != nil || ctx.Err() != nil {
		return m, collection.ErrInspection
	}
	var fields properties
	if jsonv2.Unmarshal(raw, &fields, jsonv2.RejectUnknownMembers(true)) != nil ||
		!guid.MatchString(
			fields.Product,
		) || fields.Upgrade != "" && !guid.MatchString(fields.Upgrade) ||
		strings.TrimSpace(
			fields.Version,
		) == "" || strings.TrimSpace(fields.Publisher) == "" || fields.Build == "" {
		return m, collection.ErrMetadata
	}
	m.PackageVersion = fields.Version
	m.ProductCode = fields.Product
	m.UpgradeCode = fields.Upgrade
	m.Publisher = fields.Publisher
	if err := fields.resolveVersion(&m, p.Spec.VersionFrom, p.Versions); err != nil {
		return m, err
	}
	detail, valid, err := fields.signer(p.Signing)
	if err != nil {
		return m, err
	}
	result := "pass"
	if !valid {
		m.Hold = true
		result = "fail"
	}
	data, err := json.Marshal(map[string]any{
		"schema":  "appupdateregistry/v0",
		"kind":    "Evidence",
		"subject": map[string]string{"sha256": digest},
		"check":   "signature",
		"context": map[string]string{
			"target":                  "container",
			"product_manifest_sha256": p.Manifest,
		},
		"result":     result,
		"checked_at": time.Now().UTC(),
		"signature":  detail,
		"checker": map[string]string{
			"name":     "registryctl/Get-AuthenticodeSignature",
			"version":  version,
			"runner":   "windows/" + runtime.GOARCH,
			"os_build": fields.Build,
		},
	})
	if err != nil {
		return m, collection.ErrMetadata
	}
	evidence, err := registry.Validate(data)
	if err != nil {
		return m, collection.ErrMetadata
	}
	m.Evidence = []json.RawMessage{evidence}
	return m, nil
}

func (f properties) resolveVersion(
	m *collection.Metadata,
	mapping *registry.VersionFrom,
	versions map[string]string,
) error {
	if mapping == nil {
		// A package build alone cannot identify an unversioned download.
		if _, ok := versions[f.Version]; !ok {
			m.Pending = true
			return nil
		}
		mapping = &registry.VersionFrom{Field: "msi.product_version"}
	}
	m.Field = mapping.Field
	switch mapping.Field {
	case "msi.comments":
		m.Version = f.Comments
	case "msi.product_version":
		m.Version = f.Version
	default:
		return collection.ErrMetadata
	}
	if mapping.Pattern != nil {
		re, err := regexp.Compile(string(*mapping.Pattern))
		if err != nil || re.NumSubexp() != 1 {
			return collection.ErrMetadata
		}
		matches := re.FindAllStringSubmatch(m.Version, 2)
		if len(matches) != 1 {
			return collection.ErrMetadata
		}
		m.Version = matches[0][1]
	}
	if strings.TrimSpace(m.Version) == "" {
		return collection.ErrMetadata
	}
	return nil
}

func (f properties) signer(policy []byte) (map[string]any, bool, error) {
	var expected struct {
		Method  string              `json:"method"`
		Signers []map[string]string `json:"signers"`
	}
	if json.Unmarshal(policy, &expected) != nil || expected.Method != "authenticode" {
		return nil, false, collection.ErrMetadata
	}
	valid := f.Status == "Valid"
	detail := map[string]any{"format": "authenticode", "valid": valid, "matches_manifest": false}
	switch f.Status {
	case "NotSigned":
		if len(f.Certificate) != 0 {
			return nil, false, collection.ErrMetadata
		}
		return detail, false, nil
	case "Valid", "HashMismatch", "NotTrusted":
	default:
		return nil, false, collection.ErrMetadata
	}
	cert, err := x509.ParseCertificate(f.Certificate)
	if err != nil || len(cert.Subject.Organization) != 1 {
		return nil, false, collection.ErrMetadata
	}
	org, subject, issuer := cert.Subject.Organization[0], cert.Subject.CommonName, cert.Issuer.CommonName
	detail["subject_o"] = org
	if subject != "" {
		detail["subject_cn"] = subject
	}
	if issuer != "" {
		detail["issuer_cn"] = issuer
	}
	for _, s := range expected.Signers {
		if org == s["subject_o"] && (s["subject_cn"] == "" || s["subject_cn"] == subject) &&
			(s["issuer_cn"] == "" || s["issuer_cn"] == issuer) {
			detail["matches_manifest"] = true
			return detail, valid, nil
		}
	}
	return detail, false, nil
}
