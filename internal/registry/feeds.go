package registry

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/google/cel-go/common"
	"github.com/google/cel-go/common/ast"
	"github.com/google/cel-go/parser"
)

func checkChannels(p Product) error {
	channels := map[Slug]bool{}
	for _, ch := range p.Channels {
		if channels[ch.ID] {
			return invalid(p.ID, "duplicate channel "+string(ch.ID))
		}
		channels[ch.ID] = true
		feeds := map[Slug]bool{}
		targets := map[string]bool{}
		for _, f := range ch.Feeds {
			if feeds[f.ID] {
				return invalid(p.ID, "duplicate feed "+string(f.ID))
			}
			feeds[f.ID] = true
			if err := checkFeed(p, f, targets); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkFeed(p Product, f Feed, targets map[string]bool) error {
	var hosts []string
	switch {
	case f.Platform == "macos" && p.Platforms.Macos != nil:
		hosts = p.Platforms.Macos.DownloadHosts
	case f.Platform == "windows" && p.Platforms.Windows != nil:
		hosts = p.Platforms.Windows.DownloadHosts
	default:
		return invalid(p.ID, "undeclared platform for feed "+string(f.ID))
	}
	selected, err := selectedURLs(f.Discover)
	if err != nil {
		return fmt.Errorf("%s feed %s: %w", p.ID, f.ID, err)
	}
	for _, a := range f.Artifacts {
		key := string(f.Platform) + "/" + string(a.ID)
		if targets[key] {
			return invalid(p.ID, "duplicate artifact "+key)
		}
		targets[key] = true
		if a.Obtain != nil {
			continue
		}
		if a.URLKind == nil {
			return invalid(p.ID, key+" missing url_kind")
		}
		if a.URL != nil && selected[string(a.ID)] {
			return invalid(p.ID, key+" conflicting locator sources")
		}
		if len(hosts) == 0 {
			return invalid(p.ID, key+" missing download_hosts")
		}
		if a.URL != nil {
			u, err := url.Parse(strings.ReplaceAll(*a.URL, "{version}", "1"))
			if err != nil || u.Scheme != "https" || u.User != nil ||
				!slices.Contains(hosts, strings.ToLower(u.Hostname())) {
				return invalid(p.ID, key+" URL outside download_hosts")
			}
		}
		if a.VersionFrom != nil && a.VersionFrom.Pattern != nil {
			pattern, err := regexp.Compile(string(*a.VersionFrom.Pattern))
			if err != nil || pattern.NumSubexp() != 1 {
				return invalid(p.ID, key+" version_from.pattern must have one capture")
			}
		}
	}
	return nil
}

// Inspect explicit CEL map entries only. Dynamically selected URLs still
// require validation when a collector evaluates the feed.
func selectedURLs(raw Discover) (map[string]bool, error) {
	var source struct {
		Select string `json:"select"`
	}
	if err := json.Unmarshal(raw, &source); err != nil {
		return nil, fmt.Errorf("read discovery: %w", err)
	}
	if source.Select == "" {
		return map[string]bool{}, nil
	}
	p, err := parser.NewParser()
	if err != nil {
		return nil, fmt.Errorf("create selector parser: %w", err)
	}
	tree, issues := p.Parse(common.NewTextSource(source.Select))
	if len(issues.GetErrors()) > 0 {
		return nil, fmt.Errorf("%w: invalid discover.select", errCollection)
	}
	selected := map[string]bool{}
	ast.PostOrderVisit(tree.Expr(), ast.NewExprVisitor(func(expr ast.Expr) {
		artifacts := literalFields(expr)["artifacts"]
		for id, fields := range literalFields(artifacts) {
			if literalFields(fields)["url"] != nil {
				selected[id] = true
			}
		}
	}))
	return selected, nil
}

func literalFields(expr ast.Expr) map[string]ast.Expr {
	if expr == nil || expr.Kind() != ast.MapKind {
		return nil
	}
	fields := map[string]ast.Expr{}
	for _, entry := range expr.AsMap().Entries() {
		field := entry.AsMapEntry()
		if field.Key().Kind() == ast.LiteralKind {
			if key, ok := field.Key().AsLiteral().Value().(string); ok {
				fields[key] = field.Value()
			}
		}
	}
	return fields
}
