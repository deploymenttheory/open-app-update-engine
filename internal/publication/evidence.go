// Package publication builds an offline, unsigned registry generation.
package publication

import (
	"crypto/sha256"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

var errPreview = errors.New("invalid preview input")

func hash(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }
func instant(at registry.UTC) time.Time {
	t, _ := time.Parse(time.RFC3339, string(at))
	return t
}

type scope struct {
	subject        registry.SHA256
	check, context string
}
type attempt struct {
	registry.Evidence
	key   scope
	raw   json.RawMessage
	id    string
	facts string
}

func observation(data []byte, at registry.UTC) (attempt, error) {
	raw, err := registry.Validate(data)
	if err != nil {
		return attempt{}, fmt.Errorf("evidence: %w", err)
	}
	var e registry.Evidence
	if json.Unmarshal(raw, &e) != nil || e.Kind != "Evidence" ||
		instant(e.CheckedAt).After(instant(at)) {
		return attempt{}, errPreview
	}
	if e.Check == "availability" && e.Result == "pass" &&
		(e.Availability == nil || e.Availability.ServedSHA256 == nil || *e.Availability.ServedSHA256 != e.Subject.SHA256) {
		return attempt{}, fmt.Errorf("%w: availability digest mismatch", errPreview)
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return attempt{}, errPreview
	}
	key := scope{e.Subject.SHA256, e.Check, string(fields["context"])}
	delete(fields, "checked_at")
	facts, _ := json.Marshal(fields)
	return attempt{Evidence: e, key: key, raw: raw, id: hash(raw), facts: hash(facts)}, nil
}

type history struct {
	newest     attempt
	conclusive registry.Result
	passed     bool
}

type Ledger struct {
	byDigest  map[registry.SHA256][]history
	Records   map[string]json.RawMessage
	Freshness registry.FreshnessMap
	byScope   map[scope]history
}

// Recheck validates retained statements before applying confirmations and
// incoming checks. A confirmation can only advance the current statement.
func Recheck(
	at registry.UTC,
	records []json.RawMessage,
	previous registry.FreshnessMap,
	updates []json.RawMessage,
) (*Ledger, error) {
	l := &Ledger{
		Records:   map[string]json.RawMessage{},
		Freshness: registry.FreshnessMap{},
		byScope:   map[scope]history{},
	}
	if err := l.apply(at, records, true); err != nil {
		return nil, err
	}
	for _, h := range l.byScope {
		a := h.newest
		if t, ok := previous[a.id]; ok {
			if instant(t).Before(instant(a.CheckedAt)) || instant(t).After(instant(at)) {
				return nil, errPreview
			}
			l.Freshness[a.id] = t
		}
	}
	if len(l.Freshness) != len(previous) {
		return nil, fmt.Errorf("%w: unknown or superseded confirmation", errPreview)
	}
	if err := l.apply(at, updates, false); err != nil {
		return nil, err
	}
	l.byDigest = map[registry.SHA256][]history{}
	for k, h := range l.byScope {
		l.byDigest[k.subject] = append(l.byDigest[k.subject], h)
	}
	return l, nil
}

func (l *Ledger) apply(at registry.UTC, raw []json.RawMessage, stored bool) error {
	entries := make([]attempt, 0, len(raw))
	for _, data := range raw {
		a, err := observation(data, at)
		if err != nil {
			return err
		}
		entries = append(entries, a)
	}
	slices.SortFunc(
		entries,
		func(a, b attempt) int { return instant(a.CheckedAt).Compare(instant(b.CheckedAt)) },
	)
	for _, a := range entries {
		if _, ok := l.Records[a.id]; ok {
			continue
		}
		h := l.byScope[a.key]
		last := h.newest
		if last.id != "" {
			cmp := instant(a.CheckedAt).Compare(instant(l.lastTime(last)))
			if cmp < 0 || cmp == 0 && a.facts != last.facts {
				return fmt.Errorf("%w: conflicting or regressing %s check", errPreview, a.Check)
			}
			if a.facts == last.facts && !stored {
				if cmp > 0 {
					l.Freshness[last.id] = a.CheckedAt
				}
				continue
			}
			delete(l.Freshness, last.id)
		}
		if a.Result == "pass" || a.Result == "fail" {
			h.passed = h.passed || a.Result == "pass"
			h.conclusive = a.Result
		}
		h.newest = a
		l.byScope[a.key] = h
		l.Records[a.id] = a.raw
	}
	return nil
}

func (l *Ledger) lastTime(a attempt) registry.UTC {
	if t, ok := l.Freshness[a.id]; ok {
		return t
	}
	return a.CheckedAt
}

type Selection struct {
	Checks    map[string]json.RawMessage
	Times     map[string]registry.UTC
	Results   map[string]registry.Result
	Flags     []string
	Ambiguous []string
}

func matches(a registry.Artifact, e registry.Evidence) bool {
	if e.Subject.SHA256 != a.Digests.SHA256 {
		return false
	}
	switch e.Check {
	case "availability":
		return a.URL != nil && equalString(e.Context["url"], string(*a.URL))
	case "signature", "notarization":
		if !equalString(e.Context["product_manifest_sha256"], string(a.ProductManifestSHA256)) {
			return false
		}
		if e.Check == "notarization" {
			return a.Platform == "macos"
		}
		if e.Signature != nil {
			switch e.Signature.Format {
			case "apple_pkg", "apple_code":
				return a.Platform == "macos"
			case "authenticode", "msix":
				return a.Platform == "windows"
			}
		}
		return strings.HasPrefix(string(e.Checker.Runner), string(a.Platform)+"/")
	default:
		return true
	}
}

func equalString(data json.RawMessage, s string) bool {
	var value string
	return json.Unmarshal(data, &value) == nil && value == s
}

// Select omits ambiguous contexts and keeps the last conclusive failure
// independent of the most recent attempt.
func (l *Ledger) Select(a registry.Artifact) Selection { return l.selectContext(a, nil) }

func (l *Ledger) selectContext(a registry.Artifact, contexts map[string]json.RawMessage) Selection {
	s := Selection{
		Checks:  map[string]json.RawMessage{},
		Times:   map[string]registry.UTC{},
		Results: map[string]registry.Result{},
		Flags:   []string{},
	}
	applicable := map[string][]history{}
	for _, h := range l.byDigest[a.Digests.SHA256] {
		if matches(a, h.newest.Evidence) {
			applicable[h.newest.Check] = append(applicable[h.newest.Check], h)
		}
	}
	for check, options := range applicable {
		if raw, ok := contexts[check]; ok {
			exact := jsontext.Value(raw).Clone()
			if exact.Canonicalize() != nil {
				options = nil
			} else {
				options = slices.DeleteFunc(
					options,
					func(h history) bool { return h.newest.key.context != string(exact) },
				)
			}
		}
		if len(options) != 1 {
			s.Ambiguous = append(s.Ambiguous, check)
			continue
		}
		h := options[0]
		s.Checks[check] = h.newest.raw
		s.Times[check] = l.lastTime(h.newest)
		s.Results[check] = h.newest.Result
		if h.conclusive == "fail" {
			if h.passed {
				s.Flags = append(s.Flags, "check_failed")
			}
			if check == "availability" {
				s.Flags = append(s.Flags, "unavailable")
			}
		}
	}
	slices.Sort(s.Flags)
	s.Flags = slices.Compact(s.Flags)
	slices.Sort(s.Ambiguous)
	return s
}
