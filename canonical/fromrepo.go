package canonical

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/gitserver"
)

func CreateFromRepo(ctx context.Context, bare, work, pin, repo, branch string) (*Host, error) {
	if repo == "" || branch == "" {
		return nil, fmt.Errorf("seed from a repo needs the repo and the branch (got %q, %q)", repo, branch)
	}
	src, err := filepath.Abs(repo)
	if err != nil {
		return nil, err
	}
	h, err := at(bare, work, pin)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(h.Root, 0o755); err != nil {
		return nil, err
	}
	if err := sbGit.Run(ctx, "", "init", "--bare", h.Bare); err != nil {
		return nil, err
	}
	_ = sbGit.Run(ctx, h.Bare, "config", "http.receivepack", "true")
	_ = sbGit.Run(ctx, h.Bare, "config", "receive.denyCurrentBranch", "ignore")
	if err := sbGit.Run(ctx, h.Bare, "fetch", "--no-tags", "--quiet", src, "+refs/heads/"+branch+":refs/heads/main"); err != nil {
		return nil, fmt.Errorf("bring %s's history on %s into the session: %w", src, branch, err)
	}
	if err := sbGit.Run(ctx, h.Bare, "symbolic-ref", "HEAD", "refs/heads/main"); err != nil {
		return nil, err
	}
	if err := sbGit.Run(ctx, "", "clone", "--branch", "main", h.Bare, h.Work); err != nil {
		return nil, err
	}
	h.Srv = &gitserver.Server{Bare: h.Bare}
	return h, nil
}
