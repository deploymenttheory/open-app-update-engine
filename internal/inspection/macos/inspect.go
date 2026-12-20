package macos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/deploymenttheory/open-app-update-engine/internal/collection"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

type Run func(context.Context, string, ...string) (string, int, error)

var errTool = errors.New("macOS assessment unavailable")

type limitedOutput struct{ strings.Builder }

func (b *limitedOutput) Write(p []byte) (int, error) {
	if len(p) > 65536-b.Len() {
		return 0, errTool
	}
	_, _ = b.Builder.Write(p)
	return len(p), nil
}

func Native(ctx context.Context, tool string, args ...string) (string, int, error) {
	if runtime.GOOS != "darwin" {
		return "", -1, errTool
	}
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/usr/sbin:/bin:/sbin"}
	var buf limitedOutput
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	var exit *exec.ExitError
	if ctx.Err() != nil || err != nil && !errors.As(err, &exit) {
		return "", -1, errTool
	}
	return buf.String(), cmd.ProcessState.ExitCode(), nil
}

type policy struct {
	Method    string   `json:"method"`
	Teams     []string `json:"team_ids"` //nolint:tagliatelle // Registry v0 uses snake_case.
	Notarized bool     `json:"notarized"`
}

type check struct {
	name, tool, result string
	detail             map[string]any
}

func Inspect(
	ctx context.Context,
	path string,
	p collection.Policy,
	sha, version string,
	run Run,
) (collection.Metadata, error) {
	var m collection.Metadata
	var expected policy
	if p.Spec.Type != "pkg" || json.Unmarshal(p.Signing, &expected) != nil ||
		expected.Method != "developer_id" {
		return m, errPackage
	}
	pkg, err := readPackage(path)
	if err != nil {
		return m, err
	}
	m.Identifier = pkg.ID
	m.PackageVersion = pkg.Version
	m.Version = pkg.Version
	m.Field = "pkg.version"
	if mapping := p.Spec.VersionFrom; mapping != nil {
		if mapping.Field != m.Field {
			return m, errPackage
		}
		if mapping.Pattern != nil {
			re, err := regexp.Compile(string(*mapping.Pattern))
			if err != nil || re.NumSubexp() != 1 {
				return m, errPackage
			}
			matches := re.FindAllStringSubmatch(m.Version, 2)
			if len(matches) != 1 || matches[0][1] == "" {
				return m, errPackage
			}
			m.Version = matches[0][1]
		}
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	build, code, err := run(ctx, "/usr/bin/sw_vers", "-buildVersion")
	build = strings.TrimSpace(build)
	if err != nil || code != 0 || build == "" {
		return m, errTool
	}
	sig, err := signature(ctx, path, expected, run)
	if err != nil {
		return m, err
	}
	assessment, err := assess(ctx, path, expected, run)
	if err != nil {
		return m, err
	}
	_, ticketCode, err := run(ctx, "/usr/bin/xcrun", "stapler", "validate", path)
	if err != nil || ticketCode < 0 {
		return m, errTool
	}
	label := "absent"
	if pkg.Stapled {
		label = "present"
	}
	ticket := check{
		"notarization",
		"stapler",
		"recorded",
		map[string]any{
			"assessment": fmt.Sprintf("ticket %s (stapler exit %d)", label, ticketCode),
			"stapled":    pkg.Stapled,
		},
	}
	for _, c := range []check{sig, assessment, ticket} {
		raw, err := c.evidence(p.Manifest, sha, build, version)
		if err != nil {
			return m, err
		}
		m.Evidence = append(m.Evidence, raw)
		m.Hold = m.Hold || c.result == "fail"
	}
	return m, nil
}

func (c check) evidence(manifest, sha, build, version string) ([]byte, error) {
	scope := map[string]any{"target": "container", "product_manifest_sha256": manifest}
	if c.tool != "" {
		scope["tool"] = c.tool
	}
	checker := "pkgutil"
	if c.tool == "spctl" {
		checker = "spctl"
	}
	if c.tool == "stapler" {
		checker = "stapler"
	}
	raw, err := json.Marshal(map[string]any{
		"schema":     "appupdateregistry/v0",
		"kind":       "Evidence",
		"check":      c.name,
		"subject":    map[string]string{"sha256": sha},
		"context":    scope,
		"checked_at": time.Now().UTC(),
		"result":     c.result,
		c.name:       c.detail,
		"checker": map[string]string{
			"name":     "registryctl/" + checker,
			"version":  version,
			"runner":   "macos/" + runtime.GOARCH,
			"os_build": build,
		},
	})
	if err != nil {
		return nil, errTool
	}
	canonical, err := registry.Validate(raw)
	if err != nil {
		return nil, errTool
	}
	return canonical, nil
}

var (
	chainLine = regexp.MustCompile(`(?m)^\s*[0-9]+\. ([^\r\n]+)$`)
	installer = regexp.MustCompile(`^Developer ID Installer: .+ \(([A-Z0-9]{10})\)$`)
)

func signature(ctx context.Context, path string, p policy, run Run) (check, error) {
	raw, code, err := run(ctx, "/usr/sbin/pkgutil", "--check-signature", path)
	if err != nil || code < 0 || code > 1 {
		return check{}, errTool
	}
	status := ""
	for line := range strings.SplitSeq(raw, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "Status: "); ok {
			if status != "" {
				return check{}, errTool
			}
			status = rest
		}
	}
	valid := code == 0 &&
		(status == "signed by a certificate trusted by Mac OS X" || status == "signed by a certificate trusted by macOS" || status == "signed by a developer certificate issued by Apple for distribution")
	if !valid &&
		(code == 0 || status != "no signature" && !strings.Contains(status, "revoked") && !strings.Contains(status, "untrusted") && !strings.Contains(status, "expired")) {
		return check{}, errTool
	}
	var chain []string
	for _, line := range chainLine.FindAllStringSubmatch(raw, -1) {
		chain = append(chain, strings.TrimSpace(line[1]))
	}
	detail := map[string]any{"format": "apple_pkg", "valid": valid, "matches_manifest": false}
	result := "fail"
	if len(chain) > 0 {
		detail["authority"] = chain
		if match := installer.FindStringSubmatch(chain[0]); match != nil {
			matches := slices.Contains(p.Teams, match[1])
			detail["team_id"] = match[1]
			detail["matches_manifest"] = matches
			if valid && matches {
				result = "pass"
			}
		}
	} else if valid {
		return check{}, errTool
	}
	return check{"signature", "", result, detail}, nil
}

func assess(ctx context.Context, path string, p policy, run Run) (check, error) {
	raw, code, err := run(
		ctx,
		"/usr/sbin/spctl",
		"--assess",
		"--type",
		"install",
		"--verbose=4",
		path,
	)
	if err != nil {
		return check{}, errTool
	}
	first, rest, _ := strings.Cut(strings.TrimSpace(raw), "\n")
	verdict, ok := strings.CutPrefix(first, path+": ")
	recognized := code == 0 && verdict == "accepted" || code == 3 && verdict == "rejected"
	if !ok || !recognized {
		return check{}, errTool
	}
	detail := map[string]any{"assessment": verdict}
	source := ""
	for line := range strings.SplitSeq(rest, "\n") {
		if value, ok := strings.CutPrefix(line, "source="); ok {
			if source != "" || value == "" {
				return check{}, errTool
			}
			source = value
			detail["source"] = source
		}
	}
	result := "recorded"
	if p.Notarized {
		matches := code == 0 && source == "Notarized Developer ID"
		detail["matches_manifest"] = matches
		result = "fail"
		if matches {
			result = "pass"
		}
	}
	return check{"notarization", "spctl", result, detail}, nil
}
