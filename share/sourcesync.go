package share

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
)

const (
	IncomingRef = "refs/club/incoming"
	BaseRef     = "refs/club/base"
)

type Resolver func(ctx context.Context, dir string, conflicted []string) (map[string]string, error)

type Snapshot struct {
	Commit      string
	Head        string
	Uncommitted bool
	LeftOut     []string
}

type StopError struct{ Msg string }

func (e *StopError) Error() string { return e.Msg }

func stop(format string, a ...any) error { return &StopError{Msg: fmt.Sprintf(format, a...)} }

func srcCmd(dir string, extra ...string) *sbGit.Cmd {
	return &sbGit.Cmd{Dir: dir, Env: append(userConfigEnv(), extra...)}
}

func CheckBranch(ctx context.Context, src Source) error {
	cur, err := srcCmd(src.Dir).Output(ctx, "symbolic-ref", "--short", "-q", "HEAD")
	cur = strings.TrimSpace(cur)
	if err != nil || cur == "" {
		return stop("%s is not on a branch (detached HEAD). The session shares %s: run `git switch %s`, then `club sync` again.", src.Dir, src.Branch, src.Branch)
	}
	if cur != src.Branch {
		return stop("you're on %s, and this session shares %s. Nothing was synced. Run `git switch %s`, then `club sync` again.", cur, src.Branch, src.Branch)
	}
	if st, err := os.Stat(filepath.Join(src.Dir, ".git", "MERGE_HEAD")); err == nil && !st.IsDir() {
		return stop("%s is in the middle of a merge. Finish it (resolve and `git commit`) or `git merge --abort`, then `club sync` again.", src.Dir)
	}
	return nil
}

func TakeSnapshot(ctx context.Context, dir string) (Snapshot, error) {
	head, err := srcCmd(dir).Output(ctx, "rev-parse", "HEAD")
	if err != nil {
		return Snapshot{}, err
	}
	snap := Snapshot{Head: strings.TrimSpace(head)}
	idx, err := os.CreateTemp("", "clubhouse-snapshot-index-*")
	if err != nil {
		return snap, err
	}
	idxPath := idx.Name()
	idx.Close()
	os.Remove(idxPath)
	defer os.Remove(idxPath)
	c := func() *sbGit.Cmd { return srcCmd(dir, "GIT_INDEX_FILE="+idxPath) }
	if err := c().Run(ctx, "read-tree", "HEAD"); err != nil {
		return snap, err
	}
	if err := c().Run(ctx, "add", "-A"); err != nil {
		return snap, fmt.Errorf("read your uncommitted changes: %w", err)
	}
	ls, err := c().Output(ctx, "ls-files", "-z")
	if err != nil {
		return snap, err
	}
	left := map[string]bool{}
	var drop []string
	for _, f := range nulList(ls) {
		switch {
		case DependencyDir(f) != "":
			left[dirOf(f, DependencyDir(f))] = true
			drop = append(drop, f)
		case IsSecret(f):
			left[f] = true
			drop = append(drop, f)
		}
	}
	if len(drop) > 0 {
		rm := c()
		rm.Stdin = []byte(strings.Join(drop, "\x00"))
		if err := rm.Run(ctx, "rm", "-q", "--cached", "--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
			return snap, err
		}
	}
	snap.LeftOut = sortedKeys(left)
	tree, err := c().Output(ctx, "write-tree")
	if err != nil {
		return snap, err
	}
	tree = strings.TrimSpace(tree)
	headTree, _ := srcCmd(dir).Output(ctx, "rev-parse", "HEAD^{tree}")
	if tree == strings.TrimSpace(headTree) {
		snap.Commit = snap.Head
		return snap, nil
	}
	id, _ := userIdentity(ctx, dir)
	commit := srcCmd(dir, id.EnvVars()...)
	sha, err := commit.Output(ctx, "commit-tree", tree, "-p", "HEAD", "-m", "uncommitted work from "+filepath.Base(dir))
	if err != nil {
		return snap, err
	}
	snap.Commit, snap.Uncommitted = strings.TrimSpace(sha), true
	return snap, nil
}

func PushToWork(ctx context.Context, srcDir, work, commit, ref string) error {
	return srcCmd(srcDir).Run(ctx, "push", "--quiet", "--no-verify", "--force", work, commit+":"+ref)
}

func SecretsIncoming(ctx context.Context, work string) ([]string, error) {
	out, err := sbGit.Output(ctx, work, "log", "-m", "--format=", "--name-only", "-z", "--no-renames", IncomingRef, "--not", "--remotes=origin")
	if err != nil {
		return nil, err
	}
	found := map[string]bool{}
	for _, f := range strings.FieldsFunc(out, func(r rune) bool { return r == 0 || r == '\n' }) {
		if IsSecret(f) {
			found[f] = true
		}
	}
	return sortedKeys(found), nil
}

func MergeIncoming(ctx context.Context, work string, id sbGit.Identity) error {
	c := &sbGit.Cmd{Dir: work, Env: id.EnvVars()}
	if err := c.Run(ctx, "merge", "--ff", "--no-edit", "-m", "your work from your own folder", IncomingRef); err != nil {
		files := unmerged(ctx, work)
		_ = c.Run(ctx, "merge", "--abort")
		return stop("your folder's changes conflict with work already on your session branch (%s). Nothing was synced. "+
			"Resolve it in the session's work tree (`club open`), `club sync` there, then `club sync` here again.", strings.Join(files, ", "))
	}
	_ = c.Run(ctx, "update-ref", "-d", IncomingRef)
	return nil
}

func ApplyOneWay(ctx context.Context, srcDir, work string, src Source, snap Snapshot, id sbGit.Identity) (string, error) {
	if _, err := sbGit.Output(ctx, work, "rev-parse", "-q", "--verify", BaseRef); err != nil {
		if src.Base == "" {
			return "", errors.New("this session has no record of what your folder looked like when it started, so a one-way sync can't tell what changed")
		}
		if err := PushToWork(ctx, srcDir, work, src.Base, BaseRef); err != nil {
			return "", fmt.Errorf("bring the starting point over: %w", err)
		}
	}
	base, err := filteredTree(ctx, work, BaseRef)
	if err != nil {
		return "", err
	}
	next, err := filteredTree(ctx, work, IncomingRef)
	if err != nil {
		return "", err
	}
	if base == next {
		_ = sbGit.Run(ctx, work, "update-ref", "-d", IncomingRef)
		return "", nil
	}
	diff, err := sbGit.Output(ctx, work, "diff", "--binary", "--full-index", base, next)
	if err != nil {
		return "", err
	}
	apply := &sbGit.Cmd{Dir: work, Stdin: []byte(diff)}
	if err := apply.Run(ctx, "apply", "--3way", "--index", "--whitespace=nowarn"); err != nil {
		files := unmerged(ctx, work)
		return "", stop("your folder's changes conflict with the session's work in %s. They're applied with conflict markers in the session's work tree "+
			"(`club open`): resolve them there and `club sync` there. Your own folder was not touched.", strings.Join(files, ", "))
	}
	c := &sbGit.Cmd{Dir: work, Env: id.EnvVars()}
	if err := c.Run(ctx, "commit", "-q", "-m", "your work from "+filepath.Base(srcDir)); err != nil {
		return "", err
	}
	if err := c.Run(ctx, "update-ref", BaseRef, IncomingRef); err != nil {
		return "", err
	}
	_ = c.Run(ctx, "update-ref", "-d", IncomingRef)
	return next, nil
}

func filteredTree(ctx context.Context, work, ref string) (string, error) {
	idx, err := os.CreateTemp("", "clubhouse-filter-index-*")
	if err != nil {
		return "", err
	}
	p := idx.Name()
	idx.Close()
	os.Remove(p)
	defer os.Remove(p)
	c := func() *sbGit.Cmd { return &sbGit.Cmd{Dir: work, Env: []string{"GIT_INDEX_FILE=" + p}} }
	if err := c().Run(ctx, "read-tree", ref); err != nil {
		return "", err
	}
	ls, err := c().Output(ctx, "ls-files", "-z")
	if err != nil {
		return "", err
	}
	var drop []string
	for _, f := range nulList(ls) {
		if IsSecret(f) || DependencyDir(f) != "" {
			drop = append(drop, f)
		}
	}
	if len(drop) > 0 {
		rm := c()
		rm.Stdin = []byte(strings.Join(drop, "\x00"))
		if err := rm.Run(ctx, "rm", "-q", "--cached", "--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
			return "", err
		}
	}
	t, err := c().Output(ctx, "write-tree")
	return strings.TrimSpace(t), err
}

type Down struct {
	UpToDate   bool
	Merged     string
	Resolved   []string
	Conflicted []string
}

func MergeDown(ctx context.Context, srcDir, work, mainRef, pin string, resolve Resolver) (Down, error) {
	var d Down
	if err := srcCmd(srcDir).Run(ctx, "fetch", "--no-tags", "--quiet", work, mainRef); err != nil {
		return d, fmt.Errorf("read the session's main: %w", err)
	}
	theirs, err := srcCmd(srcDir).Output(ctx, "rev-parse", "FETCH_HEAD")
	if err != nil {
		return d, err
	}
	theirs = strings.TrimSpace(theirs)
	if err := srcCmd(srcDir).Run(ctx, "merge-base", "--is-ancestor", theirs, "HEAD"); err == nil {
		d.UpToDate = true
		return d, nil
	}
	base, err := srcCmd(srcDir).Output(ctx, "merge-base", "HEAD", theirs)
	if err != nil {
		return d, stop("this folder's history and the session's main have nothing in common, so teammates' work can't be merged in here.")
	}
	incoming, _ := srcCmd(srcDir).Output(ctx, "diff", "--name-only", "-z", strings.TrimSpace(base), theirs)
	dirty := dirtyPaths(ctx, srcDir)
	var touched []string
	for _, f := range nulList(incoming) {
		if dirty[f] {
			touched = append(touched, f)
		}
	}
	if len(touched) > 0 {
		sort.Strings(touched)
		return d, stop("teammates' work changes %s, which you have uncommitted edits in. Your changes were synced up; your folder was not updated. "+
			"Commit them (`git commit`), then `club sync` again to bring teammates' work in.", strings.Join(touched, ", "))
	}
	id, _ := userIdentity(ctx, srcDir)
	m := srcCmd(srcDir, id.EnvVars()...)
	msg := "Merge teammates' work from club session " + pin
	if err := m.Run(ctx, "merge", "--ff", "--no-edit", "-m", msg, theirs); err == nil {
		d.Merged = theirs
		return d, nil
	}
	conflicted := unmerged(ctx, srcDir)
	if len(conflicted) == 0 {
		return d, stop("git could not merge teammates' work into %s. Nothing was changed in your folder.", srcDir)
	}
	if resolve != nil {
		if files, err := resolve(ctx, srcDir, conflicted); err == nil && resolvedAll(files, conflicted) {
			for rel, body := range files {
				if err := os.WriteFile(filepath.Join(srcDir, filepath.FromSlash(rel)), []byte(body), 0o644); err != nil {
					return d, err
				}
			}
			add := srcCmd(srcDir)
			add.Stdin = []byte(strings.Join(conflicted, "\x00"))
			if err := add.Run(ctx, "add", "--pathspec-from-file=-", "--pathspec-file-nul"); err == nil {
				if err := srcCmd(srcDir, id.EnvVars()...).Run(ctx, "commit", "-q", "--no-edit"); err == nil {
					d.Merged, d.Resolved = theirs, conflicted
					return d, nil
				}
			}
		}
		for _, f := range conflicted {
			_ = srcCmd(srcDir).Run(ctx, "checkout", "-m", "--", f)
		}
	}
	d.Conflicted = conflicted
	return d, stop("teammates' work conflicts with yours in %s. Your folder is mid-merge, with conflict markers in those files. "+
		"Resolve them and `git commit`, or `git merge --abort` to undo the merge, then `club sync` again.", strings.Join(conflicted, ", "))
}

func resolvedAll(files map[string]string, conflicted []string) bool {
	for _, f := range conflicted {
		body, ok := files[f]
		if !ok || strings.Contains(body, "<<<<<<< ") || strings.Contains(body, ">>>>>>> ") {
			return false
		}
	}
	return true
}

func unmerged(ctx context.Context, dir string) []string {
	out, _ := srcCmd(dir).Output(ctx, "diff", "--name-only", "--diff-filter=U", "-z")
	files := nulList(out)
	sort.Strings(files)
	return files
}

func dirtyPaths(ctx context.Context, dir string) map[string]bool {
	st, _ := srcCmd(dir).Output(ctx, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	out := map[string]bool{}
	for _, p := range porcelainPaths(st) {
		out[p] = true
	}
	return out
}

func SyncHint(n int, twoWay bool) string {
	var b strings.Builder
	switch {
	case n == 1:
		b.WriteString("1 uncommitted change stays on this machine for now. ")
	case n > 1:
		fmt.Fprintf(&b, "%d uncommitted changes stay on this machine for now. ", n)
	}
	if twoWay {
		b.WriteString("Run `club sync` in this folder when ready, and teammates' merged work comes back into this folder.")
	} else {
		b.WriteString("Run `club sync` in this folder when ready to share your changes. Sync is one-way here: teammates' work stays in `club open`.")
	}
	return b.String()
}
