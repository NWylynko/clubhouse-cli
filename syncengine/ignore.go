package syncengine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/update"
)

var ignoreRules = []string{
	"node_modules/", ".next/", "dist/", "build/", "target/",
	"__pycache__/", ".venv/", ".env", ".DS_Store",
	".godot/",
	"DerivedData/", "xcuserdata/", "*.xcuserstate", "Pods/",
	".gradle/", ".cxx/", "local.properties",
	".dart_tool/", ".expo/",
}

var unityCaches = []string{"Library/", "Temp/", "Obj/", "Logs/", "UserSettings/"}

const unityMarker = "ProjectSettings/ProjectVersion.txt"

func IgnoreRules() []string { return append([]string(nil), ignoreRules...) }

func UnityRoots(dir string) []string {
	var roots []string
	if isFile(filepath.Join(dir, filepath.FromSlash(unityMarker))) {
		roots = append(roots, "")
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !e.IsDir() || e.Name() == ".git" {
			continue
		}
		if isFile(filepath.Join(dir, e.Name(), filepath.FromSlash(unityMarker))) {
			roots = append(roots, e.Name())
		}
	}
	return roots
}

func IgnoresFor(dir string) []string {
	rules := IgnoreRules()
	for _, root := range UnityRoots(dir) {
		prefix := "/"
		if root != "" {
			prefix = "/" + root + "/"
		}
		for _, c := range unityCaches {
			rules = append(rules, prefix+c)
		}
	}
	return rules
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

const (
	excludeBegin = "# >>> club: caches and build output never sync (club rewrites this block)"
	excludeEnd   = "# <<< club"
)

func WriteExclude(ctx context.Context, work string) error {
	rel, err := sbGit.Output(ctx, work, "rev-parse", "--git-path", "info/exclude")
	if err != nil {
		return err
	}
	path := strings.TrimSpace(rel)
	if !filepath.IsAbs(path) {
		path = filepath.Join(work, path)
	}
	existing, _ := os.ReadFile(path)
	var kept []string
	inBlock := false
	for _, l := range strings.Split(strings.TrimRight(string(existing), "\n"), "\n") {
		switch {
		case l == excludeBegin:
			inBlock = true
		case l == excludeEnd && inBlock:
			inBlock = false
		case !inBlock:
			kept = append(kept, l)
		}
	}
	body := strings.TrimRight(strings.Join(kept, "\n"), "\n")
	if body != "" {
		body += "\n"
	}
	body += excludeBegin + "\n" + strings.Join(IgnoresFor(work), "\n") + "\n" + excludeEnd + "\n"
	if string(existing) == body {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(body), 0o644)
}

const (
	MaxStagedFiles = 4000
	MaxStagedBytes = 40 << 20
)

type PathSize struct {
	Path  string
	Files int
	Bytes int64
}

type TooBigError struct {
	Files   int
	Bytes   int64
	Biggest []PathSize
	Paths   []string
	Verb    string
}

func (e *TooBigError) Error() string {
	return fmt.Sprintf("the staged change is %s / %s — that looks like dependencies, build output or an engine cache, not a project (limits: %d files / %d MiB); biggest: %s",
		countFiles(e.Files), humanSize(e.Bytes), MaxStagedFiles, MaxStagedBytes>>20, e.biggestInline())
}

func (e *TooBigError) biggestInline() string {
	var parts []string
	for _, b := range e.Biggest {
		parts = append(parts, fmt.Sprintf("%s (%s, %s)", b.Path, countFiles(b.Files), humanSize(b.Bytes)))
	}
	return strings.Join(parts, ", ")
}

func countFiles(n int) string {
	if n == 1 {
		return "1 file"
	}
	return fmt.Sprintf("%d files", n)
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KiB", n>>10)
	default:
		return fmt.Sprintf("%d bytes", n)
	}
}

func (e *TooBigError) Refusal() string {
	verb := e.Verb
	if verb == "" {
		verb = "sync"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "nothing was synced: this change is %s / %s, over club's limit of %d files / %d MiB. "+
		"That is usually dependencies, build output or an engine cache, not source.\n", countFiles(e.Files), humanSize(e.Bytes), MaxStagedFiles, MaxStagedBytes>>20)
	b.WriteString("biggest:\n")
	for _, p := range e.Biggest {
		fmt.Fprintf(&b, "  %-32s %s, %s\n", p.Path, countFiles(p.Files), humanSize(p.Bytes))
	}
	example := "Library/"
	if len(e.Biggest) > 0 {
		example = e.Biggest[0].Path
	}
	fmt.Fprintf(&b, "If they don't belong in the project, add them to .gitignore (e.g. `%s`) and `%s` again.\n"+
		"If they do, `%s` syncs them anyway.", example, update.Club(verb), update.Club(verb+" --force"))
	return b.String()
}

func GuardStaged(ctx context.Context, dir string) error {
	return GuardStagedWith(ctx, &sbGit.Cmd{Dir: dir})
}

func GuardStagedWith(ctx context.Context, git *sbGit.Cmd) error {
	dir := git.Dir
	paths, err := stagedAdditions(ctx, git)
	if err != nil {
		return err
	}
	var files int
	var bytes int64
	groups := map[string]*PathSize{}
	for _, p := range paths {
		files++
		var size int64
		if st, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(p))); err == nil {
			size = st.Size()
		}
		bytes += size
		key := p
		if i := strings.IndexByte(p, '/'); i >= 0 {
			key = p[:i+1]
		}
		g := groups[key]
		if g == nil {
			g = &PathSize{Path: key}
			groups[key] = g
		}
		g.Files++
		g.Bytes += size
	}
	if files <= MaxStagedFiles && bytes <= MaxStagedBytes {
		return nil
	}
	biggest := make([]PathSize, 0, len(groups))
	for _, g := range groups {
		biggest = append(biggest, *g)
	}
	sort.Slice(biggest, func(i, j int) bool {
		if biggest[i].Bytes != biggest[j].Bytes {
			return biggest[i].Bytes > biggest[j].Bytes
		}
		if biggest[i].Files != biggest[j].Files {
			return biggest[i].Files > biggest[j].Files
		}
		return biggest[i].Path < biggest[j].Path
	})
	if len(biggest) > 5 {
		biggest = biggest[:5]
	}
	return &TooBigError{Files: files, Bytes: bytes, Biggest: biggest, Paths: paths}
}

func stagedAdditions(ctx context.Context, git *sbGit.Cmd) ([]string, error) {
	hasHead := git.Run(ctx, "rev-parse", "-q", "--verify", "HEAD") == nil
	list := func(against string) (map[string]bool, []string, error) {
		args := []string{"diff", "--cached", "--no-renames", "--diff-filter=d", "--name-only", "-z"}
		if against != "" {
			args = append(args, against)
		}
		out, err := git.Output(ctx, args...)
		if err != nil {
			return nil, nil, err
		}
		set := map[string]bool{}
		var order []string
		for _, p := range strings.Split(out, "\x00") {
			if p = strings.TrimSpace(p); p != "" && !set[p] {
				set[p] = true
				order = append(order, p)
			}
		}
		return set, order, nil
	}
	if !hasHead {
		out, err := git.Output(ctx, "ls-files", "-z", "--cached")
		if err != nil {
			return nil, err
		}
		var paths []string
		for _, p := range strings.Split(out, "\x00") {
			if p != "" {
				paths = append(paths, p)
			}
		}
		return paths, nil
	}
	_, ours, err := list("HEAD")
	if err != nil {
		return nil, err
	}
	if git.Run(ctx, "rev-parse", "-q", "--verify", "MERGE_HEAD") != nil {
		return ours, nil
	}
	theirs, _, err := list("MERGE_HEAD")
	if err != nil {
		return nil, err
	}
	var both []string
	for _, p := range ours {
		if theirs[p] {
			both = append(both, p)
		}
	}
	return both, nil
}
