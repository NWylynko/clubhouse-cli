package share

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/session"
	"github.com/nwylynko/clubhouse-cli/update"
)

type Repo struct {
	Dir         string
	Root        string
	IsRepo      bool
	HasCommits  bool
	Current     string
	Branches    []string
	Uncommitted int
	Files       int
	Guarded     bool
}

func Identify(ctx context.Context, dir string) (Repo, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return Repo{}, err
	}
	r := Repo{Dir: abs, Root: abs}
	top, err := sbGit.Output(ctx, abs, "rev-parse", "--show-toplevel")
	if err != nil {
		return r, nil
	}
	r.IsRepo, r.Root = true, filepath.Clean(strings.TrimSpace(top))
	if cur, err := sbGit.Output(ctx, r.Root, "symbolic-ref", "--short", "-q", "HEAD"); err == nil {
		r.Current = strings.TrimSpace(cur)
	}
	_, err = sbGit.Output(ctx, r.Root, "rev-parse", "-q", "--verify", "HEAD^{commit}")
	r.HasCommits = err == nil
	if refs, err := sbGit.Output(ctx, r.Root, "for-each-ref", "--format=%(refname:short)", "refs/heads"); err == nil {
		for _, b := range strings.Split(strings.TrimSpace(refs), "\n") {
			if b = strings.TrimSpace(b); b != "" {
				r.Branches = append(r.Branches, b)
			}
		}
	}
	return r, nil
}

func Inspect(ctx context.Context, dir string) (Repo, error) {
	r, err := Identify(ctx, dir)
	if err != nil {
		return r, err
	}
	if !r.HasCommits && GuardFolder(r.Root) != nil {
		r.Guarded = true
		return r, nil
	}
	if !r.IsRepo {
		files, _ := folderFiles(r.Dir)
		r.Files = len(files)
		return r, nil
	}
	if st, err := sbGit.Output(ctx, r.Root, "status", "--porcelain=v1", "-z", "--untracked-files=normal"); err == nil {
		for _, e := range porcelainPaths(st) {
			if !IsSecret(e) {
				r.Uncommitted++
			}
		}
	}
	if r.HasCommits {
		if ls, err := sbGit.Output(ctx, r.Root, "ls-tree", "-r", "-z", "--name-only", "HEAD"); err == nil {
			r.Files = len(nulList(ls))
		}
	} else {
		files, _ := candidateFiles(ctx, r)
		r.Files = len(files)
	}
	return r, nil
}

func Shareable(ctx context.Context, dir string) (Repo, bool) {
	r, err := Identify(ctx, dir)
	if err != nil || !r.IsRepo || r.HasCommits && len(r.Branches) == 0 {
		return r, false
	}
	return r, GuardFolder(r.Dir) == nil && GuardFolder(r.Root) == nil
}

// RepoFolder is the folder above dir that looks like a repo someone could
// share, or "". It only looks for .git, so Shareable still has to agree.
func RepoFolder(dir string) string {
	if GuardFolder(dir) != nil {
		return ""
	}
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			if GuardFolder(dir) != nil {
				return ""
			}
			return dir
		}
		up := filepath.Dir(dir)
		if up == dir {
			return ""
		}
		dir = up
	}
}

func (r Repo) RecentBranches(ctx context.Context, n int) []string {
	out := []string{r.DefaultBranch()}
	refs, err := sbGit.Output(ctx, r.Root, "for-each-ref", "--sort=-committerdate",
		fmt.Sprintf("--count=%d", n), "--format=%(refname:short)", "refs/heads")
	if err != nil {
		return out
	}
	for _, b := range strings.Fields(refs) {
		if len(out) < n {
			out = appendUnique(out, b)
		}
	}
	return out
}

func (r Repo) DefaultBranch() string {
	for _, b := range r.Branches {
		if b == r.Current {
			return b
		}
	}
	for _, want := range []string{"main", "master"} {
		for _, b := range r.Branches {
			if b == want {
				return b
			}
		}
	}
	if len(r.Branches) > 0 {
		return r.Branches[0]
	}
	return r.Current
}

func (r Repo) HasBranch(name string) bool {
	for _, b := range r.Branches {
		if b == name {
			return true
		}
	}
	return false
}

func (r Repo) Name() string { return filepath.Base(r.Root) }

func porcelainPaths(z string) []string {
	var out []string
	entries := nulList(z)
	for i := 0; i < len(entries); i++ {
		e := entries[i]
		if len(e) < 4 {
			continue
		}
		out = append(out, e[3:])
		if e[0] == 'R' || e[0] == 'C' {
			i++
		}
	}
	return out
}

func nulList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, "\x00") {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

type Exported struct {
	Dir     string
	Files   int
	LeftOut []string
}

func (e Exported) Cleanup() {
	if e.Dir != "" {
		_ = os.RemoveAll(filepath.Dir(e.Dir))
	}
}

func Export(ctx context.Context, r Repo, branch string) (Exported, error) {
	var tarball bytes.Buffer
	c := &sbGit.Cmd{Dir: r.Root, Stdout: &tarball}
	if err := c.Run(ctx, "archive", "--format=tar", "refs/heads/"+branch); err != nil {
		return Exported{}, fmt.Errorf("read the committed files on %s: %w", branch, err)
	}
	tmp, err := os.MkdirTemp("", "clubhouse-share-*")
	if err != nil {
		return Exported{}, err
	}
	ex := Exported{Dir: filepath.Join(tmp, r.Name())}
	if err := os.MkdirAll(ex.Dir, 0o755); err != nil {
		ex.Cleanup()
		return Exported{}, err
	}
	leftOut := map[string]bool{}
	type link struct{ rel, dst, target string }
	var links []link
	tr := tar.NewReader(&tarball)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			ex.Cleanup()
			return Exported{}, err
		}
		rel := strings.TrimSuffix(h.Name, "/")
		if rel == "" || rel == "pax_global_header" || h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		dep := DependencyDir(rel)
		if dep == "" && h.Typeflag == tar.TypeDir && isDependencyName(path.Base(rel)) {
			dep = path.Base(rel)
		}
		if dep != "" {
			leftOut[dirOf(rel, dep)] = true
			continue
		}
		if h.Typeflag != tar.TypeDir && IsSecret(rel) {
			leftOut[rel] = true
			continue
		}
		dst := filepath.Join(ex.Dir, filepath.FromSlash(rel))
		if !strings.HasPrefix(dst, ex.Dir+string(os.PathSeparator)) {
			continue
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = os.MkdirAll(dst, 0o755)
		case tar.TypeSymlink:
			links = append(links, link{rel: rel, dst: dst, target: h.Linkname})
		case tar.TypeReg:
			_ = os.MkdirAll(filepath.Dir(dst), 0o755)
			err = writeFile(dst, tr, fs.FileMode(h.Mode)&0o777)
			ex.Files++
		}
		if err != nil {
			ex.Cleanup()
			return Exported{}, err
		}
	}
	for _, l := range links {
		if !safeLink(ex.Dir, l.rel, l.target) {
			leftOut[l.rel] = true
			continue
		}
		_ = os.MkdirAll(filepath.Dir(l.dst), 0o755)
		if err := os.Symlink(l.target, l.dst); err != nil {
			ex.Cleanup()
			return Exported{}, err
		}
		ex.Files++
	}
	ex.LeftOut = sortedKeys(leftOut)
	return ex, nil
}

func safeLink(root, rel, target string) bool {
	if target == "" || path.IsAbs(target) || filepath.IsAbs(target) {
		return false
	}
	resolved := path.Clean(path.Join(path.Dir(rel), filepath.ToSlash(target)))
	if resolved == "." || resolved == ".." || strings.HasPrefix(resolved, "../") || IsSecret(resolved) || DependencyDir(resolved+"/x") != "" {
		return false
	}
	st, err := os.Lstat(filepath.Join(root, filepath.FromSlash(resolved)))
	return err == nil && st.Mode().IsRegular()
}

func dirOf(rel, dep string) string {
	parts := strings.Split(rel, "/")
	for i, p := range parts {
		if p == dep {
			return strings.Join(parts[:i+1], "/") + "/"
		}
	}
	return dep + "/"
}

func writeFile(dst string, r io.Reader, mode fs.FileMode) error {
	if mode == 0 {
		mode = 0o644
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	_, cerr := io.Copy(f, r)
	if err := f.Close(); cerr == nil {
		cerr = err
	}
	return cerr
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

type Prepared struct {
	Committed int
	LeftOut   []string
	Ignored   []string
}

var ErrNotAProjectFolder = errors.New("not a project folder")

func GuardFolder(dir string) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	home, _ := os.UserHomeDir()
	if abs == filepath.Dir(abs) || (home != "" && SameFolder(home, abs)) {
		return fmt.Errorf("%w: %s is your home folder or the disk root — cd into the project folder first", ErrNotAProjectFolder, abs)
	}
	return nil
}

func SameFolder(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	x, xerr := os.Stat(a)
	y, yerr := os.Stat(b)
	return xerr == nil && yerr == nil && os.SameFile(x, y)
}

func CommitFirst(ctx context.Context, r Repo) (Repo, Prepared, error) {
	if err := GuardFolder(r.Root); err != nil {
		return r, Prepared{}, err
	}
	if !r.IsRepo {
		if err := sbGit.Run(ctx, r.Dir, "init", "-q", "-b", "main"); err != nil {
			return r, Prepared{}, fmt.Errorf("make %s a git repo: %w", r.Dir, err)
		}
		r.IsRepo, r.Root, r.Current = true, r.Dir, "main"
	}
	files, leftOut := candidateFiles(ctx, r)
	var p Prepared
	p.LeftOut = leftOut
	if len(leftOut) > 0 {
		added, err := ignoreRules(r.Root, leftOut)
		if err != nil {
			return r, p, err
		}
		p.Ignored = added
		if len(added) > 0 {
			files = appendUnique(files, ".gitignore")
		}
	}
	if len(files) == 0 {
		return r, p, errors.New("nothing here to commit — add some files, or start a new blank app instead")
	}
	id, err := userIdentity(ctx, r.Root)
	if err != nil {
		return r, p, err
	}
	for _, s := range leftOut {
		if !strings.HasSuffix(s, "/") {
			_ = sbGit.Run(ctx, r.Root, "rm", "-q", "--cached", "--ignore-unmatch", "--", s)
		}
	}
	add := &sbGit.Cmd{Dir: r.Root, Stdin: []byte(strings.Join(files, "\x00"))}
	if err := add.Run(ctx, "add", "--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
		return r, p, err
	}
	commit := &sbGit.Cmd{Dir: r.Root, Env: id.EnvVars(), ProjectHooks: true}
	if err := commit.Run(ctx, "commit", "-q", "-m", "Initial commit"); err != nil {
		var hook *sbGit.HookError
		if errors.As(err, &hook) {
			return r, p, hookStopped(r.Root, hook)
		}
		return r, p, fmt.Errorf("commit what's in %s: %w", r.Root, err)
	}
	p.Committed = len(files)
	nr, err := Inspect(ctx, r.Root)
	return nr, p, err
}

func hookStopped(root string, h *sbGit.HookError) error {
	path := h.Path
	if filepath.IsAbs(path) {
		if rel, err := filepath.Rel(root, path); err == nil && !strings.HasPrefix(rel, "..") {
			path = rel
		}
	}
	said := ""
	if h.Said != "" {
		said = ":\n  " + strings.ReplaceAll(h.Said, "\n", "\n  ")
	}
	return fmt.Errorf("your project's %s hook (%s) stopped the first commit in %s%s\n"+
		"Fix what it says and run `%s` again, or make the first commit yourself (`git commit`, or `git commit --no-verify` to skip the hook) and then `%s`.",
		h.Hook, filepath.ToSlash(path), root, said, update.Club("share"), update.Club("share"))
}

func candidateFiles(ctx context.Context, r Repo) ([]string, []string) {
	var all []string
	if r.IsRepo {
		ls, err := sbGit.Output(ctx, r.Root, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
		if err == nil {
			all = nulList(ls)
		}
	} else {
		all, _ = folderFiles(r.Dir)
	}
	var keep []string
	left := map[string]bool{}
	for _, f := range all {
		switch {
		case DependencyDir(f) != "":
			left[dirOf(f, DependencyDir(f))] = true
		case IsSecret(f):
			left[f] = true
		default:
			keep = append(keep, f)
		}
	}
	return keep, sortedKeys(left)
}

func folderFiles(dir string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if d.Name() == ".git" {
				return fs.SkipDir
			}
			if rel != "." && isDependencyName(d.Name()) {
				out = append(out, rel+"/.")
				return fs.SkipDir
			}
			return nil
		}
		out = append(out, rel)
		return nil
	})
	return out, err
}

func ignoreRules(root string, leftOut []string) ([]string, error) {
	file := filepath.Join(root, ".gitignore")
	body, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	have := map[string]bool{}
	for _, l := range strings.Split(string(body), "\n") {
		have[strings.TrimSpace(l)] = true
	}
	var add []string
	for _, s := range leftOut {
		rule := "/" + s
		if strings.HasSuffix(s, "/") && !strings.Contains(strings.TrimSuffix(s, "/"), "/") {
			rule = s
		}
		if !have[rule] && !have[strings.TrimPrefix(rule, "/")] {
			add = append(add, rule)
		}
	}
	if len(add) == 0 {
		return nil, nil
	}
	text := string(body)
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	text += strings.Join(add, "\n") + "\n"
	return add, os.WriteFile(file, []byte(text), 0o644)
}

func appendUnique(list []string, s string) []string {
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}

func userIdentity(ctx context.Context, dir string) (sbGit.Identity, error) {
	env := userConfigEnv()
	name, _ := (&sbGit.Cmd{Dir: dir, Env: env}).Output(ctx, "config", "--get", "user.name")
	email, _ := (&sbGit.Cmd{Dir: dir, Env: env}).Output(ctx, "config", "--get", "user.email")
	id := sbGit.Identity{Name: strings.TrimSpace(name), Email: strings.TrimSpace(email)}
	if id.Name == "" {
		id.Name = session.DefaultMemberName()
	}
	if id.Email == "" {
		id.Email = id.Name + "@users.noreply.clubhouse.sh"
	}
	return id, nil
}

func userConfigEnv() []string {
	var env []string
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		if _, err := os.Stat(filepath.Join(x, "git", "config")); err == nil {
			env = append(env, "GIT_CONFIG_GLOBAL="+filepath.Join(x, "git", "config"))
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		if _, err := os.Stat(filepath.Join(home, ".gitconfig")); err == nil {
			env = append(env, "GIT_CONFIG_GLOBAL="+filepath.Join(home, ".gitconfig"))
		}
	}
	return env
}

func SecretsInHistory(ctx context.Context, r Repo, branch string) ([]string, error) {
	out, err := sbGit.Output(ctx, r.Root, "log", "-m", "--format=", "--name-only", "-z", "--no-renames", "refs/heads/"+branch)
	if err != nil {
		return nil, fmt.Errorf("read the history of %s: %w", branch, err)
	}
	found := map[string]bool{}
	for _, f := range strings.FieldsFunc(out, func(r rune) bool { return r == 0 || r == '\n' }) {
		if IsSecret(f) {
			found[f] = true
		}
	}
	return sortedKeys(found), nil
}
