package publication

import (
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/deploymenttheory/open-app-update-engine/internal/collection"
	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

type Job struct {
	Contexts     map[string]map[string]json.RawMessage `json:"-"`
	Reviews      map[string]string                     `json:"-"`
	Schema       string                                `json:"schema"`
	Workspace    string                                `json:"workspace"`
	Base         string                                `json:"base_url"` //nolint:tagliatelle // Registry v0 uses snake_case.
	Sequence     int64                                 `json:"sequence"`
	Generated    registry.UTC                          `json:"generated_at"`        //nolint:tagliatelle // Registry v0 uses snake_case.
	Expires      registry.UTC                          `json:"expires_at"`          //nolint:tagliatelle // Registry v0 uses snake_case.
	Commit       string                                `json:"products_commit"`     //nolint:tagliatelle // Registry v0 uses snake_case.
	Comparator   int                                   `json:"comparator_revision"` //nolint:tagliatelle // Registry v0 uses snake_case.
	Observations []collection.Observation              `json:"observations"`
	Evidence     []json.RawMessage                     `json:"evidence"`
	Notices      []json.RawMessage                     `json:"notices"`
}

type Report struct {
	Trusted   bool     `json:"trusted"`
	Sequence  int64    `json:"sequence"`
	Ambiguous []string `json:"ambiguous"`
}

type generation struct {
	closed   map[int]registry.SHA256
	job      Job
	report   Report
	files    map[string][]byte
	prefix   string
	snapshot registry.Snapshot
	ledger   *Ledger
	notices  Notices
}

func (j Job) valid() bool {
	u, err := url.Parse(j.Base)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" ||
		u.Fragment != "" ||
		!strings.HasSuffix(j.Base, "/") {
		return false
	}
	return j.Schema == "build/v1" && j.Comparator == 1 && j.Sequence > 0 &&
		j.Workspace != "" &&
		!instant(j.Generated).IsZero() &&
		instant(j.Expires).After(instant(j.Generated))
}

// Build creates a standalone tree in a new output directory. It never edits
// the source workspace. Only the caller receives the untrusted build report.
func Build(
	ctx context.Context,
	job Job,
	products map[string][]byte,
	output string,
) (Report, error) {
	if !job.valid() || len(products) == 0 {
		return Report{}, errPreview
	}
	snapshot, err := registry.ReadSnapshot(job.Workspace)
	if err != nil {
		return Report{}, fmt.Errorf("release history: %w", err)
	}
	g := generation{
		job:      job,
		report:   Report{Sequence: job.Sequence, Ambiguous: []string{}},
		files:    map[string][]byte{},
		snapshot: snapshot,
		prefix:   fmt.Sprintf("v0/builds/%d/", job.Sequence),
	}
	if err = g.records(products); err != nil {
		return Report{}, err
	}
	if err = g.index(products); err != nil {
		return Report{}, err
	}
	if err = writeTree(ctx, output, g.files); err != nil {
		return Report{}, err
	}
	slices.Sort(g.report.Ambiguous)
	return g.report, nil
}

type pin struct {
	Path string `json:"path"`
	SHA  string `json:"sha256"`
}

func (g *generation) index(products map[string][]byte) error {
	job := g.job
	fresh, err := json.Marshal(g.ledger.Freshness)
	if err != nil {
		return fmt.Errorf("encode freshness: %w", err)
	}
	fresh, err = registry.ValidateFreshness(fresh)
	if err != nil {
		return fmt.Errorf("validate freshness: %w", err)
	}
	g.files[g.prefix+"freshness.json"] = fresh
	views := make([]pin, 0, len(products))
	for id := range products {
		data, err := g.product(products[id])
		if err != nil {
			return fmt.Errorf("product %s: %w", id, err)
		}
		path := id + ".json"
		views = append(views, pin{path, hash(data)})
		g.files[g.prefix+path] = data
	}
	slices.SortFunc(views, func(a, b pin) int { return strings.Compare(a.Path, b.Path) })
	inventories, err := g.inventories()
	if err != nil {
		return err
	}
	last := len(inventories) - 1
	index, err := canonical(
		document{
			"schema":          "appupdateregistry/v0",
			"kind":            "Index",
			"sequence":        job.Sequence,
			"generated_at":    job.Generated,
			"expires_at":      job.Expires,
			"base_url":        job.Base + g.prefix,
			"products_commit": job.Commit,
			"current":         inventories[last],
			"archives":        inventories[:last],
			"freshness":       pin{"freshness.json", hash(fresh)},
			"views":           views,
		},
	)
	if err != nil {
		return err
	}
	g.files["v0/index.json"] = index
	return nil
}

func (g *generation) inventories() ([]document, error) {
	current := instant(g.job.Generated).Year()
	years := map[int][]pin{current: {}}
	for _, name := range slices.Sorted(maps.Keys(g.files)) {
		path, ok := strings.CutPrefix(name, "records/")
		if !ok {
			continue
		}
		prefix, rel, _ := strings.Cut(path, "/")
		year, err := strconv.Atoi(prefix)
		if err != nil || len(prefix) != 4 || year > current || year < 2000 {
			return nil, errPreview
		}
		years[year] = append(years[year], pin{rel, hash(g.files[name])})
	}
	for year := range g.closed {
		if years[year] == nil {
			years[year] = []pin{}
		}
	}
	out := make([]document, 0, len(years))
	for _, year := range slices.Sorted(maps.Keys(years)) {
		data, err := json.Marshal(years[year])
		if err != nil {
			return nil, fmt.Errorf("inventory: %w", err)
		}
		canonical := jsontext.Value(data)
		if err = canonical.Canonicalize(); err != nil {
			return nil, fmt.Errorf("canonical inventory: %w", err)
		}
		if pinned, ok := g.closed[year]; ok && string(pinned) != hash(canonical) {
			return nil, fmt.Errorf("%w: would change closed year %d", errPreview, year)
		}
		path := fmt.Sprintf("records/%d/", year)
		g.files[path+"inventory.json"] = canonical
		out = append(
			out,
			document{"year": year, "base_url": g.job.Base + path, "tree_digest": hash(canonical)},
		)
	}
	return out, nil
}

func writeTree(ctx context.Context, output string, files map[string][]byte) error {
	output = filepath.Clean(output)
	if _, err := os.Lstat(output); !os.IsNotExist(err) {
		return fmt.Errorf("%w: choose a new output directory", errPreview)
	}
	parent := filepath.Dir(output)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return fmt.Errorf("create output parent: %w", err)
	}
	stage, err := os.MkdirTemp(parent, ".preview-*")
	if err != nil {
		return fmt.Errorf("stage generation: %w", err)
	}
	defer func() { _ = os.RemoveAll(stage) }()
	for name, data := range files {
		if !filepath.IsLocal(name) {
			return errPreview
		}
		path := filepath.Join(stage, filepath.FromSlash(name))
		if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return fmt.Errorf("stage directory: %w", err)
		}
		if err = os.WriteFile(path, data, 0o600); err != nil {
			return fmt.Errorf("write generation: %w", err)
		}
	}
	if err = ctx.Err(); err != nil {
		return fmt.Errorf("cancelled generation: %w", err)
	}
	if err = os.Rename(stage, output); err != nil {
		return fmt.Errorf("commit generation: %w", err)
	}
	return nil
}
