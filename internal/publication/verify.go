package publication

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/deploymenttheory/open-app-update-engine/internal/registry"
)

type Verification struct {
	Trusted  bool   `json:"trusted"`
	Sequence int64  `json:"sequence"`
	Expired  bool   `json:"expired"`
	Warning  string `json:"warning"`
}

const indexPath = "v0/index.json"

// Verify checks a standalone unsigned generation locally. No network access,
// trust store or mutable client checkpoint is involved.
func Verify(ctx context.Context, dir string, now time.Time) (Verification, error) {
	return verify(ctx, dir, now, nil)
}

// VerifiedViews holds the same bytes decoded and checked by the verifier.
// Readers never reopen a path supplied by a view.
type VerifiedViews struct {
	Evidence []registry.Evidence
	Index    registry.Index
	Products []registry.ProductView
	Releases map[registry.ViewPath]registry.ReleaseView
}

func ReadVerifiedViews(
	ctx context.Context,
	dir string,
	now time.Time,
) (VerifiedViews, Verification, error) {
	views := VerifiedViews{Releases: make(map[registry.ViewPath]registry.ReleaseView)}
	result, err := verify(ctx, dir, now, &views)
	if err != nil {
		return VerifiedViews{}, Verification{}, err
	}
	return views, result, nil
}

func verify(
	ctx context.Context,
	dir string,
	now time.Time,
	views *VerifiedViews,
) (Verification, error) {
	files, err := readTree(ctx, dir)
	if err != nil {
		return Verification{}, err
	}
	var index registry.Index
	if err = files.document(indexPath, "", &index); err != nil {
		return Verification{}, err
	}
	prefix := fmt.Sprintf("v0/builds/%d/", index.Sequence)
	var base string
	if index.Kind != "Index" || json.Unmarshal(index.BaseURL, &base) != nil ||
		!strings.HasSuffix(base, "/"+prefix) ||
		instant(index.GeneratedAt).After(now) ||
		!instant(index.ExpiresAt).After(instant(index.GeneratedAt)) {
		return Verification{}, fmt.Errorf("%w: %s generation or time", errPreview, indexPath)
	}
	delete(files, indexPath)
	site := strings.TrimSuffix(base, prefix)
	u, err := url.Parse(site)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		u.RawPath != "" ||
		path.Clean(u.Path)+"/" != u.Path && u.Path != "/" {
		return Verification{}, fmt.Errorf("%w: %s unsafe base", errPreview, indexPath)
	}
	history, err := files.history(index, site)
	if err != nil {
		return Verification{}, err
	}
	var fresh registry.FreshnessMap
	if err = files.document(prefix+"freshness.json", index.Freshness.SHA256, &fresh); err != nil {
		return Verification{}, err
	}
	delete(files, prefix+"freshness.json")
	g, err := history.project(index, prefix, fresh)
	if err != nil {
		return Verification{}, err
	}
	if err = g.verifyViews(files, index, views); err != nil {
		return Verification{}, err
	}
	for name := range files {
		return Verification{}, fmt.Errorf("%w: unreferenced file %s", errPreview, name)
	}
	if views != nil {
		views.Index = index
		for _, history := range g.ledger.byScope {
			views.Evidence = append(views.Evidence, history.newest.Evidence)
		}
	}
	result := Verification{
		Sequence: index.Sequence,
		Warning:  "unsigned preview is untrusted and has no authenticated origin",
	}
	if !now.Before(instant(index.ExpiresAt)) {
		result.Expired = true
		result.Warning = "expired preview for historical inspection only. " + result.Warning
	}
	return result, nil
}

type tree map[string][]byte

// Read each regular file once. A document reference never becomes an OS path.
func readTree(ctx context.Context, dir string) (tree, error) {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("%w: expected a local preview directory", errPreview)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open preview: %w", err)
	}
	defer root.Close()
	files := tree{}
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("cancelled: %w", err)
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() || !strings.HasSuffix(name, ".json") ||
			strings.Contains(name, "\\") {
			return fmt.Errorf("%w: unexpected file %s", errPreview, name)
		}
		data, err := root.ReadFile(filepath.FromSlash(name))
		if err != nil {
			return fmt.Errorf("read %s: %w", name, err)
		}
		files[name] = data
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read preview: %w", err)
	}
	return files, nil
}

func (f tree) document(name string, want registry.SHA256, out any) error {
	data, ok := f[name]
	if !ok || want != "" && hash(data) != string(want) {
		return fmt.Errorf("%w: missing file or digest mismatch at %s", errPreview, name)
	}
	validate := registry.Validate
	if _, ok := out.(*registry.FreshnessMap); ok {
		validate = registry.ValidateFreshness
	}
	canonical, err := validate(data)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if !bytes.Equal(canonical, data) || json.Unmarshal(data, out) != nil {
		return fmt.Errorf("%w: noncanonical or invalid %s", errPreview, name)
	}
	return nil
}
