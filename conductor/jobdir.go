package conductor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwylynko/clubhouse-cli/canonical"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/session"
	"github.com/nwylynko/clubhouse-cli/syncengine"
)

const (
	maxExtraFiles = 10
	staleJobAge   = 24 * time.Hour
)

var (
	textTimeout = 2 * time.Minute
	sweepJobs   sync.Once
)

var errMainMoved = errors.New("main moved and the result no longer merges cleanly")

type refusal struct{ why string }

func (r *refusal) Error() string { return r.why }

func refused(format string, args ...any) error { return &refusal{why: fmt.Sprintf(format, args...)} }

type job struct {
	Dir    string
	root   string
	gitDir string
	push   string
	git    *sbGit.Cmd
	log    *logx.Logger
}

func newJob(ctx context.Context, host *canonical.Host, id sbGit.Identity, log *logx.Logger) (*job, error) {
	push, err := sbGit.Output(ctx, host.Work, "remote", "get-url", "origin")
	if err != nil {
		return nil, err
	}
	jobs := filepath.Join(session.Home(), "jobs")
	if err := os.MkdirAll(jobs, 0o700); err != nil {
		return nil, err
	}
	sweepJobs.Do(func() { removeStaleJobs(jobs, time.Now().Add(-staleJobAge)) })
	root, err := os.MkdirTemp("", "club-job-*")
	if err != nil {
		return nil, err
	}
	j := &job{root: root, Dir: filepath.Join(root, "work"), gitDir: filepath.Join(jobs, filepath.Base(root)+".git"), push: strings.TrimSpace(push), log: log}
	j.git = &sbGit.Cmd{Dir: j.Dir, Env: append(id.EnvVars(), "GIT_DIR="+j.gitDir, "GIT_WORK_TREE="+j.Dir)}
	if err := sbGit.Run(ctx, "", "clone", "--quiet", "--no-checkout", "--separate-git-dir="+j.gitDir, host.Work, j.Dir); err != nil {
		j.Close()
		return nil, err
	}
	if err := os.Remove(filepath.Join(j.Dir, ".git")); err != nil {
		j.Close()
		return nil, err
	}
	return j, nil
}

func (j *job) conflicted(ctx context.Context) []string {
	return j.lines(ctx, "diff", "--name-only", "--diff-filter=U", "-z")
}

func (j *job) strayGit() ([]string, error) {
	var found []string
	err := filepath.WalkDir(j.Dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.EqualFold(d.Name(), ".git") {
			rel, _ := filepath.Rel(j.Dir, p)
			found = append(found, filepath.ToSlash(rel))
			if d.IsDir() {
				return fs.SkipDir
			}
		}
		return nil
	})
	return found, err
}

func removeStaleJobs(jobs string, before time.Time) {
	entries, _ := os.ReadDir(jobs)
	for _, e := range entries {
		name := e.Name()
		info, err := e.Info()
		if err != nil || !strings.HasPrefix(name, "club-job-") || !strings.HasSuffix(name, ".git") || !info.ModTime().Before(before) {
			continue
		}
		_ = os.RemoveAll(filepath.Join(os.TempDir(), strings.TrimSuffix(name, ".git")))
		_ = os.RemoveAll(filepath.Join(jobs, name))
	}
}

func (j *job) Close() {
	_ = os.RemoveAll(j.root)
	_ = os.RemoveAll(j.gitDir)
}

func (j *job) checkout(ctx context.Context, rev string) error {
	return j.git.Run(ctx, "checkout", "--quiet", "--detach", rev)
}

func (j *job) fetchMain(ctx context.Context) (string, error) {
	if err := j.git.Run(ctx, "fetch", "--quiet", j.push, "main"); err != nil {
		return "", err
	}
	return j.rev(ctx, "FETCH_HEAD")
}

func (j *job) rev(ctx context.Context, ref string) (string, error) {
	out, err := j.git.Output(ctx, "rev-parse", ref)
	return strings.TrimSpace(out), err
}

func (j *job) lines(ctx context.Context, args ...string) []string {
	out, err := j.git.Output(ctx, args...)
	if err != nil {
		return nil
	}
	var paths []string
	for _, p := range strings.Split(out, "\x00") {
		if p = strings.TrimSpace(p); p != "" {
			paths = append(paths, p)
		}
	}
	return paths
}

func protected(p string) bool {
	return strings.HasPrefix(p, ".club/") || p == ".grok/sandbox.toml"
}

func (j *job) stage(ctx context.Context, expected []string) (extra []string, err error) {
	stray, err := j.strayGit()
	if err != nil {
		return nil, refused("club could not look through the checkout: %v", err)
	}
	if len(stray) > 0 {
		return nil, refused("it left a .git in the checkout (%s); club does all the git", strings.Join(stray, ", "))
	}
	changed := j.lines(ctx, "diff", "--name-only", "-z")
	untracked := j.lines(ctx, "ls-files", "--others", "--exclude-standard", "-z")
	deleted := j.lines(ctx, "diff", "--name-only", "--diff-filter=D", "-z")

	var touched []string
	for _, p := range append(changed, untracked...) {
		if slices.Contains(touched, p) {
			continue
		}
		if protected(p) && !slices.Contains(expected, p) {
			j.log.Infof("put back %s: club's own files are not the agent's to change", p)
			if slices.Contains(untracked, p) {
				err = errors.Join(err, os.Remove(filepath.Join(j.Dir, filepath.FromSlash(p))))
			} else {
				err = errors.Join(err, j.git.Run(ctx, "checkout", "--", p))
			}
			continue
		}
		touched = append(touched, p)
	}
	if err != nil {
		return nil, err
	}
	for _, p := range touched {
		if slices.Contains(expected, p) {
			continue
		}
		if slices.Contains(deleted, p) {
			return nil, refused("it deleted %s, which the merge kept", p)
		}
		extra = append(extra, p)
	}
	if len(extra) > maxExtraFiles {
		return nil, refused("it changed %d files beyond the ones it was asked to (at most %d)", len(extra), maxExtraFiles)
	}
	var size int64
	for _, p := range extra {
		if st, err := os.Lstat(filepath.Join(j.Dir, filepath.FromSlash(p))); err == nil {
			size += st.Size()
		}
	}
	if size > syncengine.MaxStagedBytes {
		return nil, refused("the files it changed beyond the ones it was asked to come to %d MiB (at most %d MiB)", size>>20, syncengine.MaxStagedBytes>>20)
	}
	if err := j.git.Run(ctx, "add", "-A"); err != nil {
		return nil, err
	}
	staged := j.lines(ctx, "diff", "--cached", "--name-only", "-z", "HEAD")
	var marked []string
	for _, p := range markerFilesIn(ctx, j.git) {
		if slices.Contains(staged, p) || slices.Contains(expected, p) {
			marked = append(marked, p)
		}
	}
	if len(marked) > 0 {
		return nil, refused("conflict markers are left in %s", strings.Join(marked, ", "))
	}
	return extra, nil
}

func (j *job) changed(ctx context.Context) bool {
	return j.git.Run(ctx, "diff", "--cached", "--quiet", "HEAD") != nil
}

func (j *job) commitAndPush(ctx context.Context, msg string) error {
	if err := j.git.Run(ctx, "commit", "--quiet", "-m", msg); err != nil {
		return err
	}
	perr := j.git.Run(ctx, "push", "--quiet", j.push, "HEAD:main")
	if perr == nil {
		return nil
	}
	main, err := j.fetchMain(ctx)
	if err != nil {
		return errors.Join(perr, err)
	}
	if j.git.Run(ctx, "merge-base", "--is-ancestor", main, "HEAD") == nil {
		return perr
	}
	if err := j.git.Run(ctx, "merge", "--quiet", "--no-edit", "-m", "merge main", main); err != nil {
		return errors.Join(errMainMoved, j.git.Run(ctx, "merge", "--abort"))
	}
	return j.git.Run(ctx, "push", "--quiet", j.push, "HEAD:main")
}

func textContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, textTimeout)
}
