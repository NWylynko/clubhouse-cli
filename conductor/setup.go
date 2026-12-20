package conductor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/contracts"
	"github.com/nwylynko/clubhouse-cli/controlplane"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/harness"
	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/runtime"
)

var setupLog = logx.New("setup")

const MarkerFile = ".club/setup.done"

const setupTimeout = 10 * time.Minute

const (
	setupFirstBackoff = 10 * time.Second
	setupMaxBackoff   = 5 * time.Minute
	loginRecheck      = 30 * time.Second
)

type Scaffolder func(ctx context.Context, dir, prompt string, onActivity func(string)) error

type Setup struct {
	Host    *canonical.Host
	ID      sbGit.Identity
	Agent   Scaffolder
	Harness string
	Control *controlplane.Client
	PIN     string
	States  *StateBoard

	Login func(ctx context.Context) harness.Login
	Now   func() time.Time

	mu           sync.Mutex
	saidDisabled bool
	failures     int
	nextTry      time.Time
	loggedOut    *harness.LoginError

	LeftForTeam []string
	Unfinished  []string
}

func (s *Setup) Name() string { return "setup" }

func (s *Setup) harnessName() string {
	if s.Harness == "" {
		return "harness"
	}
	return s.Harness
}

func (s *Setup) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Setup) waiting(ctx context.Context) bool {
	now := s.now()
	if now.Before(s.nextTry) {
		return true
	}
	if s.loggedOut == nil || s.Login == nil {
		return false
	}
	if s.Login(ctx).State == harness.LoggedOut {
		s.nextTry = now.Add(loginRecheck)
		return true
	}
	setupLog.Infof("%s is logged in again — setup resuming", s.harnessName())
	s.loggedOut = nil
	return false
}

func (s *Setup) failed(mode string, err error) {
	var le *harness.LoginError
	if errors.As(err, &le) {
		if s.loggedOut == nil {
			setupLog.Warnf("%s — setup is paused until it is; main untouched", le.Error())
		}
		s.loggedOut = le
		s.nextTry = s.now().Add(loginRecheck)
		return
	}
	s.failures++
	delay := setupFirstBackoff << min(s.failures-1, 8)
	if delay > setupMaxBackoff {
		delay = setupMaxBackoff
	}
	s.nextTry = s.now().Add(delay)
	setupLog.Warnf("%s could not %s the project: %v — main untouched, retrying in %s", s.harnessName(), mode, err, delay)
}

func (s *Setup) Tick(ctx context.Context) error {
	if s.Host == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	brief := strings.TrimSpace(s.showMain(ctx, contracts.BriefFile))
	if brief == "" {
		return nil
	}
	if s.marked(ctx) {
		return nil
	}
	if s.Agent == nil {
		if !s.saidDisabled {
			s.saidDisabled = true
			setupLog.Infof("setup disabled: no harness CLI — the brief stays on main, so every joined agent's contract still carries it")
		}
		return nil
	}

	if s.waiting(ctx) {
		return nil
	}
	if err := s.Host.Refresh(ctx); err != nil {
		setupLog.Debugf("not starting setup yet: could not check main for %s: %v", MarkerFile, err)
		return nil
	}
	if s.marked(ctx) {
		return nil
	}

	files := s.projectFiles(ctx)
	mode := "scaffold"
	if len(files) > 0 {
		mode = "adapt"
	}
	setupLog.Infof("%s mode — %s working from the brief: %s", mode, s.harnessName(), oneLine(brief))
	s.States.Working(RoleSetup, fmt.Sprintf("%s (%s): %s", s.harnessName(), mode, oneLine(brief)))
	defer s.States.Idle(RoleSetup)
	onActivity := func(a string) {
		if a = strings.TrimSpace(a); a != "" {
			s.States.Working(RoleSetup, fmt.Sprintf("%s: %s", s.harnessName(), oneLine(a)))
		}
	}

	src := s.Host.Bare
	if s.Host.Remote != "" {
		src = s.Host.Remote
	}
	tmp, err := os.MkdirTemp("", "clubhouse-setup-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp) //nolint:errcheck // best-effort removal of a temp path
	leftPath := tmp + ".left-for-team"
	defer os.Remove(leftPath) //nolint:errcheck // best-effort removal of a temp path
	prompt := scaffoldPrompt(brief, leftPath)
	if mode == "adapt" {
		prompt = adaptPrompt(brief, leftPath)
	}
	s.LeftForTeam, s.Unfinished = nil, nil
	if err := sbGit.Run(ctx, "", "clone", src, tmp); err != nil {
		return err
	}
	c := &sbGit.Cmd{Dir: tmp, Env: s.ID.EnvVars()}
	if err := c.Run(ctx, "checkout", "main"); err != nil {
		return err
	}

	if err := ensureIgnore(tmp); err != nil {
		return err
	}

	runCtx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	run := func() error { return s.Agent(runCtx, tmp, prompt, onActivity) }
	if mode == "scaffold" {
		run = func() error { return s.scaffoldHandover(runCtx, tmp, prompt, onActivity) }
	}
	if err := run(); err != nil {
		s.failed(mode, err)
		return err
	}
	s.failures, s.nextTry, s.loggedOut = 0, time.Time{}, nil

	if err := ensureIgnore(tmp); err != nil {
		return err
	}
	if err := c.Run(ctx, "add", "-A"); err != nil {
		return err
	}
	if err := guardStaged(ctx, tmp); err != nil {
		setupLog.Errorf("refusing to commit the %s: %v", mode, err)
		return err
	}
	if found := addedPlaceholders(ctx, tmp); len(found) > 0 {
		setupLog.Infof("%s left %d placeholder(s) — asking it to finish them", s.harnessName(), len(found))
		if err := s.Agent(runCtx, tmp, finishPrompt(found, leftPath), onActivity); err != nil {
			s.failed(mode, err)
			return err
		}
		if err := ensureIgnore(tmp); err != nil {
			return err
		}
		if err := c.Run(ctx, "add", "-A"); err != nil {
			return err
		}
		if err := guardStaged(ctx, tmp); err != nil {
			setupLog.Errorf("refusing to commit the %s: %v", mode, err)
			return err
		}
		if s.Unfinished = addedPlaceholders(ctx, tmp); len(s.Unfinished) > 0 {
			setupLog.Warnf("%s still left placeholders: %s", s.harnessName(), strings.Join(s.Unfinished, " | "))
		}
	}
	s.LeftForTeam = readLeftForTeam(leftPath)
	if line := LeftForTeamLine(s.LeftForTeam); line != "" {
		setupLog.Infof("%s", line)
	}
	if err := os.MkdirAll(filepath.Join(tmp, ".club"), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(tmp, filepath.FromSlash(runtime.SharedEnvPath)), []byte("PORT=3000\n"), 0o644); err != nil {
		return err
	}
	marker := fmt.Sprintf("%s by club's setup role from .club/brief.md\n", mode)
	if err := os.WriteFile(filepath.Join(tmp, filepath.FromSlash(MarkerFile)), []byte(marker), 0o644); err != nil {
		return err
	}
	if err := c.Run(ctx, "add", runtime.SharedEnvPath, MarkerFile); err != nil {
		return err
	}
	if err := c.Run(ctx, "commit", "-m", "setup: "+mode+" the project from the brief"); err != nil {
		return err
	}
	if err := c.Run(ctx, "push", "origin", "main"); err != nil {
		return err
	}
	setupLog.Infof("%s landed on main — every client's next sync pulls the project", mode)
	return nil
}

func (s *Setup) showMain(ctx context.Context, path string) string {
	out, err := sbGit.Output(ctx, s.Host.Bare, "show", "main:"+path)
	if err != nil {
		return ""
	}
	return out
}

func (s *Setup) marked(ctx context.Context) bool {
	_, err := sbGit.Output(ctx, s.Host.Bare, "show", "main:"+MarkerFile)
	return err == nil
}

func (s *Setup) projectFiles(ctx context.Context) []string {
	out, err := sbGit.Output(ctx, s.Host.Bare, "ls-tree", "-r", "--name-only", "main")
	if err != nil {
		return nil
	}
	return projectPaths(out, s.Host.PIN, func(p string) string { return s.showMain(ctx, p) })
}

func projectPaths(lsFiles, pin string, read func(string) string) []string {
	var paths []string
	for _, p := range strings.Split(lsFiles, "\n") {
		p = strings.TrimSpace(p)
		if p == "" || isClubArtifact(p) {
			continue
		}
		if p == "README.md" && strings.TrimSpace(read(p)) == strings.TrimSpace(canonical.SeedReadme(pin)) {
			continue
		}
		paths = append(paths, p)
	}
	return paths
}

func HasProject(ctx context.Context, work, pin string) bool {
	out, err := sbGit.Output(ctx, work, "ls-tree", "-r", "--name-only", "HEAD")
	if err != nil {
		return false
	}
	return len(projectPaths(out, pin, func(p string) string {
		b, _ := sbGit.Output(ctx, work, "show", "HEAD:"+p)
		return b
	})) > 0
}

func MarkSetUp(work, reason string) error {
	path := filepath.Join(work, filepath.FromSlash(MarkerFile))
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(reason+"\n"), 0o644)
}

func isClubArtifact(p string) bool {
	return strings.HasPrefix(p, ".club/") ||
		strings.HasPrefix(p, ".cursor/") ||
		p == "AGENTS.md" || p == "CLAUDE.md" || p == ".gitignore"
}

func WriteBrief(ctx context.Context, host *canonical.Host, id sbGit.Identity, brief string) error {
	brief = strings.TrimSpace(brief)
	if host == nil || brief == "" {
		return nil
	}
	if _, err := sbGit.Output(ctx, host.Bare, "show", "main:"+contracts.BriefFile); err == nil {
		return nil
	}
	src := host.Bare
	if host.Remote != "" {
		src = host.Remote
	}
	tmp, err := os.MkdirTemp("", "clubhouse-brief-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp) //nolint:errcheck // best-effort removal of a temp path
	if err := sbGit.Run(ctx, "", "clone", src, tmp); err != nil {
		return err
	}
	c := &sbGit.Cmd{Dir: tmp, Env: id.EnvVars()}
	if err := c.Run(ctx, "checkout", "main"); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(tmp, ".club"), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(tmp, filepath.FromSlash(contracts.BriefFile)), []byte(brief+"\n"), 0o644); err != nil {
		return err
	}
	if err := c.Run(ctx, "add", contracts.BriefFile); err != nil {
		return err
	}
	if err := c.Run(ctx, "commit", "-m", "brief: what we're building"); err != nil {
		return err
	}
	return c.Run(ctx, "push", "origin", "main")
}

func WriteContracts(ctx context.Context, host *canonical.Host, id sbGit.Identity) error {
	if host == nil {
		return nil
	}
	src := host.Bare
	if host.Remote != "" {
		src = host.Remote
	}
	tmp, err := os.MkdirTemp("", "clubhouse-contracts-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp) //nolint:errcheck // best-effort removal of a temp path
	if err := sbGit.Run(ctx, "", "clone", src, tmp); err != nil {
		return err
	}
	c := &sbGit.Cmd{Dir: tmp, Env: id.EnvVars()}
	if err := c.Run(ctx, "checkout", "main"); err != nil {
		return err
	}
	if err := contracts.Install(tmp, host.PIN); err != nil {
		return err
	}
	if err := c.Run(ctx, "add", "-A"); err != nil {
		return err
	}
	staged, err := sbGit.Output(ctx, tmp, "diff", "--cached", "--name-only")
	if err != nil {
		return err
	}
	if strings.TrimSpace(staged) == "" {
		return nil
	}
	if err := c.Run(ctx, "commit", "-m", "contracts: how agents work in this session"); err != nil {
		return err
	}
	return c.Run(ctx, "push", "origin", "main")
}

var ignoreRules = []string{
	"node_modules/", ".next/", "dist/", "build/", "target/",
	"__pycache__/", ".venv/", ".env", ".DS_Store",
}

func IgnoreRules() []string { return append([]string(nil), ignoreRules...) }

func ensureIgnore(dir string) error {
	path := filepath.Join(dir, ".gitignore")
	existing, _ := os.ReadFile(path)
	have := map[string]bool{}
	for _, l := range strings.Split(string(existing), "\n") {
		have[strings.TrimSpace(l)] = true
	}
	var add []string
	for _, rule := range ignoreRules {
		if !have[rule] && !have[strings.TrimSuffix(rule, "/")] {
			add = append(add, rule)
		}
	}
	if len(add) == 0 {
		return nil
	}
	body := string(existing)
	if body != "" && !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	if body != "" {
		body += "\n"
	}
	body += "# club: never sync dependencies or build output\n" + strings.Join(add, "\n") + "\n"
	return os.WriteFile(path, []byte(body), 0o644)
}

const (
	maxStagedFiles = 4000
	maxStagedBytes = 40 << 20
)

func guardStaged(ctx context.Context, dir string) error {
	out, err := sbGit.Output(ctx, dir, "diff", "--cached", "--name-only")
	if err != nil {
		return err
	}
	var files int
	var bytes int64
	for _, p := range strings.Split(out, "\n") {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		files++
		if st, err := os.Stat(filepath.Join(dir, filepath.FromSlash(p))); err == nil {
			bytes += st.Size()
		}
	}
	if files > maxStagedFiles || bytes > maxStagedBytes {
		return fmt.Errorf("staged tree is %d files / %d MiB — that looks like committed dependencies, not a project (limits: %d files / %d MiB)",
			files, bytes>>20, maxStagedFiles, maxStagedBytes>>20)
	}
	return nil
}

func oneLine(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	if len(s) > 120 {
		return s[:117] + "…"
	}
	return s
}

const sharedSetupRules = `
Hard rules:
- Work IN THE CURRENT DIRECTORY. It is an existing git work tree (it has dotfiles). Do not create a subdirectory for the project, do not run "git init", and NEVER run any git command — club makes the commit.
- Do not create, edit or delete anything under .club/.
- Leave the project runnable the way its kind of project runs, with a committed lockfile if it has dependencies. A project that serves over HTTP (a web app, an API) gets a dev script in package.json (or the ecosystem's equivalent).
- A dev server is only for projects that serve something over HTTP. If this is a game, a native mobile app or a program that serves no HTTP (a bot, a worker, a CLI), it has no dev server: leave `+"`dev`"+` unset (write no dev script), do not invent a web server or a web export to stand in for one, and do not add Node, a package.json or any other toolchain to a project that does not already use it.
- Do not start a dev server or any other long-running process. Install dependencies if you need to, but exit when the files are written.
- Dependencies and build output are already gitignored; leave those rules alone.
- If the project serves HTTP, its dev server must read its port from the PORT environment variable, default to 3000 when PORT is unset, and accept connections from outside localhost — club runs it on the port it passes in PORT, which is often not 3000. Never hard-code the port. Next.js and similar stacks honor PORT already; Vite does NOT — in vite.config set server: { port: Number(process.env.PORT) || 3000, strictPort: true, host: true } (or the ecosystem equivalent).
- If the project serves HTTP, teammates open its dev server through club, so it will see requests with a Host header like "<pin>.club.localhost:<port>" rather than localhost. If the framework gates on that (Next.js allowedDevOrigins, Vite server.allowedHosts), allow "*.club.localhost" in the dev config.`

func finishRule(leftPath string) string {
	return "\n- Finish what you build. No TODO or FIXME comments, no placeholder text (lorem ipsum, \"coming soon\"), no stubs that throw \"not implemented\". " +
		"If part of the brief has to wait, leave it out of the code entirely and write one short line per item to " + leftPath +
		" (outside the repo; club shows those lines to the team)."
}

func scaffoldPrompt(brief, leftPath string) string {
	return fmt.Sprintf(`You are club's setup role-agent. Several AI agents are about to build one product together, and the repository is empty. Create the project they will build in, from this brief:

%s

Prefer the ecosystem's own generator over hand-writing files (for example: npx create-next-app@latest ., npm create vite@latest ., cargo new --vcs none .). Pick sensible defaults rather than asking questions — nothing can answer an interactive prompt.

The directory has been cleared for you: club's own files are held aside so generators that refuse a non-empty directory will run. They come back after this turn, so do not recreate them — if you want to write an AGENTS.md of your own, do, and you will be asked to merge the two.
%s%s`, brief, sharedSetupRules, finishRule(leftPath))
}

func adaptPrompt(brief, leftPath string) string {
	return fmt.Sprintf(`You are club's setup role-agent. This is someone's EXISTING PROJECT, which they brought into a club session. Move it toward this brief:

%s

Guardrails, because this is not your repository:
- Read the project first and follow its conventions.
- Make the SMALLEST COHERENT SET OF CHANGES that moves it toward the brief.
- NEVER delete or rewrite files the brief does not reach. Prefer additive work — new routes, components, config — over restructuring.
- If the brief is already satisfied, change nothing.
%s%s`, brief, sharedSetupRules, finishRule(leftPath))
}

func LeftForTeamLine(items []string) string {
	if len(items) == 0 {
		return ""
	}
	return "left for the team: " + strings.Join(items, "; ")
}

func readLeftForTeam(path string) []string {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "-*• ")); l != "" {
			out = append(out, l)
		}
	}
	return out
}

var placeholderMarker = regexp.MustCompile(`\b(TODO|FIXME)\b|(?i)lorem ipsum|(?i)\bnot (yet )?implemented\b`)

var lockfiles = map[string]bool{
	"package-lock.json": true, "pnpm-lock.yaml": true, "yarn.lock": true, "bun.lock": true, "bun.lockb": true,
	"Cargo.lock": true, "go.sum": true, "poetry.lock": true, "uv.lock": true, "composer.lock": true, "Gemfile.lock": true,
}

func addedPlaceholders(ctx context.Context, dir string) []string {
	diff, err := sbGit.Output(ctx, dir, "diff", "--cached", "--no-color", "--no-ext-diff", "-U0", "HEAD")
	if err != nil {
		return nil
	}
	var out []string
	file, skip, line := "", false, 0
	for _, l := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(l, "+++ "):
			file = strings.TrimPrefix(strings.TrimPrefix(l, "+++ "), "b/")
			skip = file == "/dev/null" || lockfiles[path.Base(file)]
		case strings.HasPrefix(l, "@@ "):
			line = hunkStart(l)
		case strings.HasPrefix(l, "+"):
			if !skip && placeholderMarker.MatchString(l) {
				out = append(out, fmt.Sprintf("%s:%d: %s", file, line, strings.TrimSpace(l[1:])))
			}
			line++
		}
	}
	return out
}

func hunkStart(h string) int {
	plus := strings.Index(h, " +")
	if plus < 0 {
		return 0
	}
	rest := h[plus+2:]
	if end := strings.IndexAny(rest, ", "); end >= 0 {
		rest = rest[:end]
	}
	n, _ := strconv.Atoi(rest)
	return n
}

func finishPrompt(found []string, leftPath string) string {
	if len(found) > 30 {
		found = append(found[:30], fmt.Sprintf("… and %d more", len(found)-30))
	}
	return fmt.Sprintf(`You are club's setup role-agent, finishing your own work. You left these placeholders in the project:

%s

Finish each one: write the real code or text. If one is part of the brief that has to wait, remove it from the code entirely and write one short line per item to %s instead (outside the repo; club shows those lines to the team). Change nothing else, do not create or edit anything under .club/, and NEVER run any git command.`, strings.Join(found, "\n"), leftPath)
}
