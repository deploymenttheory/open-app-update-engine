package winget

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/go-git/go-git/v5"
	"go.uber.org/zap"

	"github.com/deploymenttheory/go-lib-winget-pkgs/winget"
	"github.com/deploymenttheory/go-lib-winget-pkgs/winget/config"
	"github.com/deploymenttheory/go-lib-winget-pkgs/winget/executor"
)

// Open only accepts the reviewed public repository. The test seam uses local Git.
func Open(ctx context.Context, limit int) (*Session, error) {
	return checkout(ctx, Repository, limit)
}

func checkout(ctx context.Context, source string, limit int) (*Session, error) {
	dir, err := os.MkdirTemp("", "registryctl-winget-")
	if err != nil {
		return nil, errIndex
	}
	s := &Session{dir: dir}
	defer func() {
		if s.client == nil {
			_ = s.Close()
		}
	}()
	cfg := &config.Config{
		RepoURL:     source,
		CacheDir:    dir,
		CloneDepth:  1,
		AutoRefresh: 0,
		Logger:      zap.NewNop(),
	}
	if cfg.Validate() != nil {
		return nil, errIndex
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	ex := executor.NewGoGitExecutor(cfg)
	if ex.EnsureRepo(ctx) != nil {
		return nil, errIndex
	}
	repo, err := git.PlainOpen(ex.RepoRoot())
	if err != nil {
		return nil, errIndex
	}
	head, err := repo.Head()
	if err != nil {
		return nil, errIndex
	}
	s.commit = head.Hash().String()
	root, err := os.OpenRoot(ex.RepoRoot())
	if err != nil {
		return nil, errIndex
	}
	s.root = root
	client, err := winget.NewClientWithExecutor(
		cfg,
		&pinned{Executor: ex, root: root, limit: limit, build: ctx},
	)
	if err != nil {
		return nil, errIndex
	}
	if ctx.Err() != nil {
		_ = client.Close()
		return nil, errIndex
	}
	s.client = client
	return s, nil
}

type pinned struct {
	executor.Executor
	root  *os.Root
	limit int
	build context.Context
}

func (p *pinned) WalkManifests(ctx context.Context, fn func(string) error) error {
	// The SDK builds its index with its own context. Honour both deadlines.
	if err := p.Executor.WalkManifests(ctx, func(dir string) error {
		if p.build.Err() != nil {
			return errIndex
		}
		return fn(dir)
	}); err != nil {
		return errIndex
	}
	return nil
}

func (p *pinned) ReadFile(ctx context.Context, path string) ([]byte, error) {
	if ctx.Err() != nil || p.limit < 1 || p.limit > 8<<20 {
		return nil, errIndex
	}
	f, err := p.root.Open(filepath.FromSlash(path))
	if err != nil {
		return nil, errIndex
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, int64(p.limit)+1))
	if err != nil || len(b) > p.limit {
		return nil, errIndex
	}
	return b, nil
}

func (s *Session) Close() error {
	var err error
	if s.client != nil {
		err = s.client.Close()
		s.client = nil
	}
	if s.root != nil {
		err = errors.Join(err, s.root.Close())
		s.root = nil
	}
	if s.dir != "" {
		err = errors.Join(err, os.RemoveAll(s.dir))
		s.dir = ""
	}
	if err != nil {
		return errIndex
	}
	return nil
}
