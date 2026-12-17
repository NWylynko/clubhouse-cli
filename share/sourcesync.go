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
	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/update"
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
	NotSynced   []string
}

type StopError struct{ Msg string }

func (e *StopError) Error() string { return e.Msg }

var syncLog = logx.New("sync")

func stop(format string, a ...any) error { return &StopError{Msg: fmt.Sprintf(format, a...)} }

func srcCmd(dir string, extra ...string) *sbGit.Cmd {
	return &sbGit.Cmd{Dir: dir, Env: append(userConfigEnv(), extra...)}
}

func CheckBranch(ctx context.Context, src Source) error {
	cur, err := srcCmd(src.Dir).Output(ctx, "symbolic-ref", "--short", "-q", "HEAD")
	cur = strings.TrimSpace(cur)
	if err != nil || cur == "" {
		return stop("%s is not on a branch (detached HEAD). The session shares %s: run `git switch %s`, then `"+update.Club("sync")+"` again.", src.Dir, src.Branch, src.Branch)
	}
	if cur != src.Branch {
		return stop("you're on %s, and this session shares %s. Nothing was synced. Run `git switch %s`, then `"+update.Club("sync")+"` again.", cur, src.Branch, src.Branch)
	}
	if st, err := os.Stat(filepath.Join(src.Dir, ".git", "MERGE_HEAD")); err == nil && !st.IsDir() {
		return stop("%s is in the middle of a merge. Finish it (resolve and `git commit`) or `git merge --abort`, then `"+update.Club("sync")+"` again.", src.Dir)
	}
	return nil
}

func TakeSnapshot(ctx context.Context, dir, prev string) (Snapshot, error) {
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
	idx.Close()              //nolint:errcheck // the file is created only to reserve a name
	os.Remove(idxPath)       //nolint:errcheck // best-effort removal of a temp path
	defer os.Remove(idxPath) //nolint:errcheck // best-effort removal of a temp path
	c := func() *sbGit.Cmd { return srcCmd(dir, "GIT_INDEX_FILE="+idxPath) }
	if err := c().Run(ctx, "read-tree", "HEAD"); err != nil {
		return snap, err
	}
	if err := c().Run(ctx, "add", "-u"); err != nil {
		return snap, fmt.Errorf("read your uncommitted changes: %w", err)
	}
	if staged, err := srcCmd(dir).Output(ctx, "diff", "--cached", "--no-renames", "--name-only", "-z", "--diff-filter=A", "HEAD"); err != nil {
		return snap, err
	} else if added := onDisk(dir, nulList(staged)); len(added) > 0 {
		a := c()
		a.Stdin = []byte(strings.Join(added, "\x00"))
		if err := a.Run(ctx, "add", "-A", "--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
			return snap, fmt.Errorf("read your staged files: %w", err)
		}
	}
	left := map[string]bool{}
	untracked, err := srcCmd(dir).Output(ctx, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return snap, err
	}
	for _, f := range nulList(untracked) {
		switch {
		case DependencyDir(f) != "":
			left[dirOf(f, DependencyDir(f))] = true
		case IsSecret(f):
			left[f] = true
		default:
			snap.NotSynced = append(snap.NotSynced, f)
		}
	}
	sort.Strings(snap.NotSynced)
	ls, err := c().Output(ctx, "ls-files", "-z")
	if err != nil {
		return snap, err
	}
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
	snap.Uncommitted = tree != strings.TrimSpace(headTree)
	outstanding := prev != "" && prev != snap.Head && isCommit(ctx, dir, prev) &&
		srcCmd(dir).Run(ctx, "merge-base", "--is-ancestor", prev, "HEAD") != nil
	if !outstanding {
		if !snap.Uncommitted {
			snap.Commit = snap.Head
			return snap, nil
		}
	} else if p, _ := srcCmd(dir).Output(ctx, "rev-parse", prev+"^{tree}", prev+"^1"); p == tree+"\n"+snap.Head+"\n" {
		snap.Commit = prev
		return snap, nil
	}
	args := []string{"commit-tree", tree, "-p", "HEAD"}
	msg := "uncommitted work from " + filepath.Base(dir)
	if outstanding {
		args = append(args, "-p", prev)
		if !snap.Uncommitted {
			msg = "sync point from " + filepath.Base(dir)
		}
	}
	id, _ := userIdentity(ctx, dir)
	sha, err := srcCmd(dir, id.EnvVars()...).Output(ctx, append(args, "-m", msg)...)
	if err != nil {
		return snap, err
	}
	snap.Commit = strings.TrimSpace(sha)
	return snap, nil
}

func UndoneSynced(ctx context.Context, dir, prev, next string) []string {
	if prev == "" || prev == next || !isCommit(ctx, dir, prev) || !isCommit(ctx, dir, prev+"^1") {
		return nil
	}
	layer, err := srcCmd(dir).Output(ctx, "diff", "--name-only", "-z", "--no-renames", prev+"^1", prev)
	if err != nil {
		return nil
	}
	var undone []string
	for _, f := range nulList(layer) {
		was, now := blobAt(ctx, dir, prev+"^1", f), blobAt(ctx, dir, next, f)
		if was == now && blobAt(ctx, dir, prev, f) != now {
			undone = append(undone, f)
		}
	}
	sort.Strings(undone)
	return undone
}

func blobAt(ctx context.Context, dir, rev, path string) string {
	out, err := srcCmd(dir).Output(ctx, "rev-parse", "-q", "--verify", rev+":"+path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func isCommit(ctx context.Context, dir, rev string) bool {
	return srcCmd(dir).Run(ctx, "cat-file", "-e", rev+"^{commit}") == nil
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
		if aerr := c.Run(ctx, "merge", "--abort"); aerr != nil {
			syncLog.Warnf("undoing the failed merge in %s: %v", work, aerr)
		}
		return stop("your folder's changes conflict with work already on your session branch (%s). Nothing was synced. "+
			"Resolve it in the session's work tree (`"+update.Club("open")+"`), `"+update.Club("sync")+"` there, then `"+update.Club("sync")+"` here again.", strings.Join(files, ", "))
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
			"(`"+update.Club("open")+"`): resolve them there and `"+update.Club("sync")+"` there. Your own folder was not touched.", strings.Join(files, ", "))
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
	idx.Close()        //nolint:errcheck // the file is created only to reserve a name
	os.Remove(p)       //nolint:errcheck // best-effort removal of a temp path
	defer os.Remove(p) //nolint:errcheck // best-effort removal of a temp path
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

func MergeDown(ctx context.Context, srcDir, work, mainRef, pin, ours string, resolve Resolver) (Down, error) {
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
	if _, err := srcCmd(srcDir).Output(ctx, "merge-base", "HEAD", theirs); err != nil {
		return d, stop("this folder's history and the session's main have nothing in common, so teammates' work can't be merged in here.")
	}
	head, err := srcCmd(srcDir).Output(ctx, "rev-parse", "HEAD")
	if err != nil {
		return d, err
	}
	head = strings.TrimSpace(head)
	id, _ := userIdentity(ctx, srcDir)
	from := head
	if ours != "" && ours != head {
		from, err = keepAside(ctx, srcDir, head, ours, id)
		if err != nil {
			return d, err
		}
	}
	merged, conflicts, err := dryMerge(ctx, srcDir, from, theirs)
	if err != nil {
		return d, err
	}
	changes, _ := srcCmd(srcDir).Output(ctx, "diff", "--name-only", "-z", head, merged)
	dirty := dirtyPaths(ctx, srcDir)
	touchedSet := map[string]bool{}
	for _, f := range append(nulList(changes), conflicts...) {
		if dirty[f] {
			touchedSet[f] = true
		}
	}
	if touched := sortedKeys(touchedSet); len(touched) > 0 {
		return d, stop("teammates changed %s, which you have uncommitted edits in. Your folder was not updated. "+
			"Commit your edits (`git commit`), then `"+update.Club("sync")+"` again to merge teammates' work in.", strings.Join(touched, ", "))
	}
	msg := "Merge teammates' work from club session " + pin
	if len(conflicts) == 0 {
		if headTree, _ := srcCmd(srcDir).Output(ctx, "rev-parse", "HEAD^{tree}"); strings.TrimSpace(headTree) == merged {
			d.UpToDate = true
			return d, nil
		}
		next := theirs
		if from != head || srcCmd(srcDir).Run(ctx, "merge-base", "--is-ancestor", head, theirs) != nil {
			sha, err := srcCmd(srcDir, id.EnvVars()...).Output(ctx, "commit-tree", merged, "-p", from, "-p", theirs, "-m", msg)
			if err != nil {
				return d, err
			}
			next = strings.TrimSpace(sha)
		}
		if err := srcCmd(srcDir).Run(ctx, "read-tree", "-m", "-u", head, next); err != nil {
			return d, stop("git could not bring teammates' work into %s without touching your changes, so nothing was changed. Commit your changes, then `"+update.Club("sync")+"` again.", srcDir)
		}
		if err := srcCmd(srcDir).Run(ctx, "update-ref", "-m", msg, "HEAD", next, head); err != nil {
			return d, err
		}
		d.Merged = theirs
		return d, nil
	}
	if srcCmd(srcDir).Run(ctx, "diff", "--cached", "--quiet") != nil {
		return d, stop("teammates' work conflicts with yours in %s, and git can't start a merge while you have staged changes. Nothing was changed. "+
			"Commit your changes (`git commit`), then `"+update.Club("sync")+"` again.", strings.Join(conflicts, ", "))
	}
	if from != head {
		if err := srcCmd(srcDir).Run(ctx, "update-ref", "-m", "club sync: record your synced work", "HEAD", from, head); err != nil {
			return d, err
		}
	}
	m := srcCmd(srcDir, id.EnvVars()...)
	if err := m.Run(ctx, "merge", "--ff", "--no-edit", "-m", msg, theirs); err == nil {
		d.Merged = theirs
		return d, nil
	}
	conflicted := unmerged(ctx, srcDir)
	if len(conflicted) == 0 {
		if from != head {
			if uerr := srcCmd(srcDir).Run(ctx, "update-ref", "HEAD", head, from); uerr != nil {
				syncLog.Warnf("putting HEAD in %s back to %s: %v", srcDir, head, uerr)
			}
		}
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
			if cerr := srcCmd(srcDir).Run(ctx, "checkout", "-m", "--", f); cerr != nil {
				syncLog.Warnf("restoring the conflict markers in %s: %v", f, cerr)
			}
		}
	}
	d.Conflicted = conflicted
	return d, stop("teammates' work conflicts with yours in %s. Your folder is mid-merge, with conflict markers in those files. "+
		"Resolve them and `git commit`, or `git merge --abort` to undo the merge, then `"+update.Club("sync")+"` again.", strings.Join(conflicted, ", "))
}

func keepAside(ctx context.Context, dir, head, ours string, id sbGit.Identity) (string, error) {
	sha, err := srcCmd(dir, id.EnvVars()...).Output(ctx, "commit-tree", head+"^{tree}", "-p", head, "-p", ours,
		"-m", "club sync: your synced work (uncommitted changes stay uncommitted here)")
	return strings.TrimSpace(sha), err
}

func dryMerge(ctx context.Context, dir, ours, theirs string) (string, []string, error) {
	out, err := srcCmd(dir).Output(ctx, "merge-tree", "--write-tree", "--name-only", "--no-messages", "-z", ours, theirs)
	fields := strings.Split(out, "\x00")
	if len(fields) == 0 || len(strings.TrimSpace(fields[0])) < 40 {
		return "", nil, fmt.Errorf("work out the merge of teammates' work: %v", err)
	}
	var conflicts []string
	if err != nil {
		for _, f := range fields[1:] {
			if f != "" {
				conflicts = append(conflicts, f)
			}
		}
	}
	return strings.TrimSpace(fields[0]), conflicts, nil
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
		b.WriteString("Run `" + update.Club("sync") + "` in this folder when ready, and teammates' merged work comes back into this folder.")
	} else {
		b.WriteString("Run `" + update.Club("sync") + "` in this folder when ready to share your changes. Sync is one-way here: teammates' work stays in `" + update.Club("open") + "`.")
	}
	return b.String()
}

func NotSyncedLine(files []string) string {
	if len(files) == 0 {
		return ""
	}
	if len(files) == 1 {
		return "not synced: 1 new file: " + files[0] + " — `git add` it to share it"
	}
	shown := files
	more := ""
	if len(files) > 5 {
		shown, more = files[:5], fmt.Sprintf(" and %d more", len(files)-5)
	}
	return fmt.Sprintf("not synced: %d new files: %s%s — `git add` them to share them", len(files), strings.Join(shown, ", "), more)
}

func onDisk(dir string, rels []string) []string {
	var out []string
	for _, r := range rels {
		if _, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(r))); err == nil {
			out = append(out, r)
		}
	}
	return out
}
