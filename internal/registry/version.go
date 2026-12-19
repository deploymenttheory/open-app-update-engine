package registry

import (
	"cmp"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

var (
	errVersion     = errors.New("invalid version")
	errKeyMismatch = errors.New("version_key does not match version")
	dotted         = regexp.MustCompile(`^[0-9]+([.][0-9]+)*$`)
	fullSemver     = regexp.MustCompile(`^[0-9]+[.][0-9]+[.][0-9]+([-+]|$)`)
)

// VersionPath preserves decimal labels verbatim and encodes all other UTF-8 bytes.
func VersionPath(raw string) string {
	if dotted.MatchString(raw) {
		return raw
	}
	return "~" + base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func validLabel(scheme, raw string) bool {
	switch scheme {
	case "semver":
		return fullSemver.MatchString(raw) && semver.IsValid("v"+raw)
	case "dotted":
		return dotted.MatchString(raw)
	case "calver":
		layout := "2006.01"
		if len(raw) == 10 {
			layout += ".02"
		}
		t, err := time.Parse(layout, raw)
		return err == nil && t.Year() > 0 && t.Format(layout) == raw
	case "opaque":
		return raw != ""
	default:
		return false
	}
}

// CheckVersionKey verifies the optional optimisation without relying on it for precedence.
func CheckVersionKey(scheme, raw string, key []int64) error {
	if !validLabel(scheme, raw) {
		return fmt.Errorf("%w for %s: %q", errVersion, scheme, raw)
	}
	if key == nil {
		return nil
	}
	components := strings.Split(raw, ".")
	if (scheme != "dotted" && scheme != "calver") || len(key) != len(components) {
		return errKeyMismatch
	}
	for i, s := range components {
		n, err := strconv.ParseUint(s, 10, 53)
		if err != nil || key[i] != int64(n) {
			return errKeyMismatch
		}
	}
	return nil
}

// CompareVersions implements revision 1. A tie leaves both original labels intact.
func CompareVersions(scheme, a, b string) (int, error) {
	if !validLabel(scheme, a) || !validLabel(scheme, b) || scheme == "opaque" {
		return 0, fmt.Errorf("%w for ordered comparison under %s", errVersion, scheme)
	}
	switch scheme {
	case "semver":
		return semver.Compare("v"+a, "v"+b), nil
	case "calver":
		if len(a) != len(b) {
			return 0, fmt.Errorf("%w: mixed calendar precision", errVersion)
		}
		return strings.Compare(a, b), nil
	}
	left, right := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(left), len(right)) {
		x, y := component(left, i), component(right, i)
		if order := cmp.Compare(len(x), len(y)); order != 0 {
			return order, nil
		}
		if order := strings.Compare(x, y); order != 0 {
			return order, nil
		}
	}
	return 0, nil
}

// Comparing significant digit counts first avoids overflow for long vendor labels.
func component(parts []string, i int) string {
	if i >= len(parts) {
		return ""
	}
	return strings.TrimLeft(parts[i], "0")
}

// VersionCandidate describes one release of a single target. CurrentAt is the
// latest feed observation carrying current=true, or zero without a marker.
type VersionCandidate struct {
	Raw       string
	CurrentAt time.Time
	Withdrawn bool
}

// LatestVersion selects within one channel, platform, architecture and artifact.
// An empty version and basis indicate that the view must omit the entry.
func LatestVersion(scheme string, values []VersionCandidate) (string, string, error) {
	var best VersionCandidate
	tied := false
	for _, v := range values {
		if err := CheckVersionKey(scheme, v.Raw, nil); err != nil {
			return "", "", err
		}
		if scheme == "calver" && len(v.Raw) != len(values[0].Raw) {
			return "", "", fmt.Errorf("%w: mixed calendar precision", errVersion)
		}
		if (scheme == "opaque" && v.CurrentAt.IsZero()) || (scheme != "opaque" && v.Withdrawn) {
			continue
		}
		order := 1
		if best.Raw != "" {
			if scheme == "opaque" {
				order = v.CurrentAt.Compare(best.CurrentAt)
			} else {
				var err error
				order, err = CompareVersions(scheme, v.Raw, best.Raw)
				if err != nil {
					return "", "", err
				}
			}
		}
		if order > 0 {
			best, tied = v, false
		}
		if order == 0 && v.Raw != best.Raw {
			tied = true
		}
	}
	if best.Raw == "" || tied || best.Withdrawn {
		return "", "", nil
	}
	if scheme == "opaque" {
		return best.Raw, "vendor_stated", nil
	}
	return best.Raw, "computed", nil
}
