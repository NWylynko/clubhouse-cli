package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwylynko/clubhouse-cli/projectfs"
	"github.com/nwylynko/clubhouse-cli/sandbox"
)

var credentialPaths = []string{
	".ssh", ".aws", ".azure", ".config/gcloud", ".config/gh", ".config/hub", ".kube", ".docker",
	".gnupg", ".password-store", ".netrc", ".git-credentials", ".npmrc", ".pypirc", ".yarnrc.yml",
	".vault-token", ".terraform.d", ".config/op",
	"Library/Keychains", ".codex",
}

func (c *Client) denyRead(project string) []string {
	home, _ := os.UserHomeDir()
	var paths []string
	if home != "" {
		for _, rel := range credentialPaths {
			paths = append(paths, filepath.Join(home, filepath.FromSlash(rel)))
		}
		paths = append(paths, sandbox.ToolLogins(hostGOOS, home)...)
	}
	paths = append(paths, c.agentDeny(home)...)
	paths = append(paths, c.DenyRead...)
	var out []string
	for _, p := range paths {
		if p != "" && !within(project, p) {
			out = append(out, p)
		}
	}
	return out
}

func claudeConfigDirs(home string) []string {
	var dirs []string
	if home != "" {
		dirs = append(dirs, filepath.Join(home, ".claude"))
	}
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		dirs = append(dirs, d)
	}
	return dirs
}

func (c *Client) agentDeny(home string) []string {
	var out []string
	grokHome := ""
	if home != "" {
		grokHome = filepath.Join(home, ".grok")
	}
	switch c.Name {
	case Claude:
		for _, d := range claudeConfigDirs(home) {
			out = append(out, filepath.Join(d, ".credentials.json"))
		}
		out = append(out, grokHome)
	case Codex:
		out = append(append(out, claudeConfigDirs(home)...), grokHome)
	case Grok:
		out = append(out, claudeConfigDirs(home)...)
	}
	return out
}

func within(path, dir string) bool {
	rel, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(path))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func agentCache() string { return filepath.Join(os.TempDir(), "club-agent-cache") }

func cacheEnv(cache string) []string {
	return []string{
		"npm_config_cache=" + filepath.Join(cache, "npm"),
		"npm_config_store_dir=" + filepath.Join(cache, "pnpm"),
		"YARN_CACHE_FOLDER=" + filepath.Join(cache, "yarn"),
		"BUN_INSTALL_CACHE_DIR=" + filepath.Join(cache, "bun"),
		"PIP_CACHE_DIR=" + filepath.Join(cache, "pip"),
		"UV_CACHE_DIR=" + filepath.Join(cache, "uv"),
		"GOMODCACHE=" + filepath.Join(cache, "go", "mod"),
		"GOCACHE=" + filepath.Join(cache, "go", "build"),
		"XDG_CACHE_HOME=" + filepath.Join(cache, "xdg"),
		"POETRY_CONFIG_DIR=" + filepath.Join(cache, "poetry"),
	}
}

var ErrNoSandbox = errors.New("the agent's own sandbox can't start here")

type NoSandboxError struct {
	Harness Name
	Why     string
}

func (e *NoSandboxError) Error() string        { return string(e.Harness) + ": " + e.Why }
func (e *NoSandboxError) Is(target error) bool { return target == ErrNoSandbox }

func (c *Client) SandboxProblem(ctx context.Context, dir string) string {
	switch c.Name {
	case Claude, Codex:
		if old, fix := outdated(ctx, c.Name, c.Bin); old != "" {
			return old + ". For your security, update it: `" + fix + "`"
		}
	}
	switch c.Name {
	case Claude, Grok:
		if why, fix := hostSandbox(ctx, c.Name, runtime.GOOS, exec.LookPath); why != "" {
			return why + ". To fix it, " + fix
		}
	case Codex:
		if why := checkCodexSandbox(ctx, c.Name, c.Bin, dir, codexProfile(c.denyRead(dir))); why != "" {
			return "Codex says: " + why
		}
	default:
		return "club has no sandbox settings for " + string(c.Name)
	}
	return ""
}

func (c *Client) notice(msg string) {
	if c.Notice != nil {
		c.Notice(msg)
	}
}

const MinSandboxedClaude = "2.1.341"

func (c *Client) claudeSandboxedArgs(dir, prompt string) []string {
	settings := map[string]any{
		"sandbox": map[string]any{
			"enabled":                  true,
			"failIfUnavailable":        true,
			"allowUnsandboxedCommands": false,
			"filesystem": map[string]any{
				"denyRead":   c.denyRead(dir),
				"allowRead":  []string{dir},
				"allowWrite": []string{agentCache()},
			},
		},
	}
	b, _ := json.Marshal(settings)
	args := []string{
		"-p", "--output-format", "stream-json", "--verbose",
		"--tools", "Bash",
		"--disallowedTools", "mcp__*",
		"--strict-mcp-config",
		"--setting-sources", "",
		"--permission-mode", "bypassPermissions",
		"--settings", string(b),
	}
	if c.Model != "" {
		args = append(args, "--model", c.Model)
	}
	return append(args, prompt)
}

func (c *Client) claudeUnsandboxedArgs(prompt string) []string {
	args := []string{"-p", "--output-format", "stream-json", "--verbose", "--dangerously-skip-permissions"}
	if c.Model != "" {
		args = append(args, "--model", c.Model)
	}
	return append(args, prompt)
}

func (c *Client) claudeAgent(ctx context.Context, dir, prompt string, out io.Writer, strict bool) error {
	if w := OutdatedWarning(ctx, Claude, c.Bin); w != "" {
		if strict {
			return &NoSandboxError{Harness: Claude, Why: w}
		}
		c.notice(w)
		return c.runAgent(ctx, dir, c.claudeUnsandboxedArgs(prompt), out, nil)
	}
	if why, fix := hostSandbox(ctx, Claude, runtime.GOOS, exec.LookPath); why != "" {
		if strict {
			return &NoSandboxError{Harness: Claude, Why: "Claude's sandbox can't start on this machine: " + why + ". To fix it, " + fix}
		}
		c.notice("Claude's sandbox can't start on this machine, so club's setup agent runs without a sandbox: " + why + ". To fix it, " + fix + ".")
		return c.runAgent(ctx, dir, c.claudeUnsandboxedArgs(prompt), out, nil)
	}
	w := &startWatch{name: Claude}
	err := c.runAgent(ctx, dir, c.claudeSandboxedArgs(dir, prompt), out, w)
	w.flush()
	if ctx.Err() != nil {
		return err
	}
	if err != nil {
		if why, ok := w.startupError("sandbox required but unavailable"); ok {
			if strict {
				return &NoSandboxError{Harness: Claude, Why: "Claude Code says: " + why}
			}
			c.notice("Claude's sandbox can't start on this machine, so club's setup agent runs without a sandbox. Claude Code says: " + why)
			return c.runAgent(ctx, dir, c.claudeUnsandboxedArgs(prompt), out, nil)
		}
		return err
	}
	if why := w.sandboxBroke(); why != "" {
		if strict {
			return fmt.Errorf("Claude's sandbox stopped working partway through, so club stopped instead of going on without it. Claude Code said: %s. Run `club doctor` to see what's missing", why)
		}
		return fmt.Errorf("Claude's sandbox stopped working partway through setup, so club stopped instead of going on without it. Claude Code said: %s. Run `club doctor` to see what's missing; once it's fixed, setup tries again", why)
	}
	return nil
}

// startWatch reads an agent's raw output. Until the agent's first model
// turn or tool call it keeps the plain (non-JSON) lines it printed; those
// are the only place a startup error is looked for.
type startWatch struct {
	mu      sync.Mutex
	name    Name
	partial []byte
	started bool
	early   []string
	broke   string
}

func (w *startWatch) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.partial = append(w.partial, p...)
	for {
		i := bytes.IndexByte(w.partial, '\n')
		if i < 0 {
			break
		}
		w.line(string(w.partial[:i]))
		w.partial = w.partial[i+1:]
	}
	if len(w.partial) > 1<<20 {
		w.partial = w.partial[:0]
	}
	return len(p), nil
}

func (w *startWatch) flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.line(string(w.partial))
	w.partial = nil
}

type watchFrame struct {
	Type    string `json:"type"`
	Message struct {
		Content []struct {
			Type    string          `json:"type"`
			IsError bool            `json:"is_error"`
			Content json.RawMessage `json:"content"`
		} `json:"content"`
	} `json:"message"`
}

func (w *startWatch) line(s string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return
	}
	var f watchFrame
	if strings.HasPrefix(s, "{") && json.Unmarshal([]byte(s), &f) == nil {
		switch f.Type {
		case "assistant", "user", "result", "tool_call", "thinking":
			w.started = true
		}
		if w.name == Claude && f.Type == "user" && w.broke == "" {
			for _, b := range f.Message.Content {
				if b.Type != "tool_result" || !b.IsError {
					continue
				}
				if t := toolResultText(b.Content); strings.HasPrefix(t, "Sandbox is required but ") {
					w.broke = firstLine(strings.TrimPrefix(t, "Sandbox is required but "))
				}
			}
		}
		return
	}
	if !w.started && len(w.early) < 100 {
		w.early = append(w.early, s)
	}
}

func toolResultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) == nil && len(parts) > 0 {
		return strings.TrimSpace(parts[0].Text)
	}
	return ""
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 300 {
		s = s[:300]
	}
	return strings.TrimSpace(s)
}

// startupError looks for a marker only in what the agent printed before it
// started working, and only as plain text. That whole line is the reason.
func (w *startWatch) startupError(markers ...string) (string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.started {
		return "", false
	}
	for _, l := range w.early {
		for _, m := range markers {
			if strings.Contains(l, m) {
				return firstLine(l), true
			}
		}
	}
	return "", false
}

func (w *startWatch) sandboxBroke() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.broke
}

// hostSandbox is the up-front check that decides whether an agent's own
// sandbox can start here. club doctor uses the same check.
var hostSandbox = func(ctx context.Context, n Name, goos string, lookPath func(string) (string, error)) (why, fix string) {
	if goos != "linux" {
		return "", ""
	}
	need := []string{"bwrap"}
	if n == Claude {
		need = append(need, "socat")
	}
	var missing []string
	for _, bin := range need {
		if _, err := lookPath(bin); err != nil {
			missing = append(missing, bin)
		}
	}
	if len(missing) > 0 {
		if n == Claude {
			return "it needs bubblewrap and socat, and " + strings.Join(missing, " and ") + " isn't installed",
				"install them (for example `sudo apt install bubblewrap socat`)"
		}
		return "it needs bubblewrap, which isn't installed", "install it (for example `sudo apt install bubblewrap`)"
	}
	bwrap, _ := lookPath("bwrap")
	if e := probeUserNamespace(ctx, bwrap); e != "" {
		return "bubblewrap can't create a user namespace here (" + e + ")",
			"allow unprivileged user namespaces on this machine"
	}
	return "", ""
}

var probeUserNamespace = func(ctx context.Context, bwrap string) string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bwrap, "--ro-bind", "/", "/", "--unshare-user", "true").CombinedOutput()
	if err == nil {
		return ""
	}
	if l := firstLine(string(out)); l != "" {
		return l
	}
	return err.Error()
}

var (
	versionMu    sync.Mutex
	versionCache = map[string]string{}
)

var probeVersion = func(ctx context.Context, bin string) string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "--version").Output()
	if err != nil {
		return ""
	}
	return string(out)
}

var versionRe = regexp.MustCompile(`\d+\.\d+\.\d+`)

func toolVersion(ctx context.Context, bin string) string {
	versionMu.Lock()
	v, ok := versionCache[bin]
	versionMu.Unlock()
	if ok {
		return v
	}
	v = versionRe.FindString(probeVersion(ctx, bin))
	if v != "" {
		versionMu.Lock()
		versionCache[bin] = v
		versionMu.Unlock()
	}
	return v
}

func versionBefore(v, min string) bool {
	a, b := strings.Split(v, "."), strings.Split(min, ".")
	for i := range b {
		if i >= len(a) {
			return true
		}
		x, _ := strconv.Atoi(a[i])
		y, _ := strconv.Atoi(b[i])
		if x != y {
			return x < y
		}
	}
	return false
}

func outdated(ctx context.Context, n Name, bin string) (old, fix string) {
	v := toolVersion(ctx, bin)
	if v == "" {
		return "", ""
	}
	switch n {
	case Claude:
		if versionBefore(v, MinSandboxedClaude) {
			return fmt.Sprintf("Claude Code %s is too old for club's sandbox", v), "claude update"
		}
	case Codex:
		if versionBefore(v, MinProfiledCodex) {
			return fmt.Sprintf("Codex %s is too old for club's sandbox settings", v), codexUpdateCommand(v, bin)
		}
	}
	return "", ""
}

func OutdatedWarning(ctx context.Context, n Name, bin string) string {
	old, fix := outdated(ctx, n, bin)
	if old == "" {
		return ""
	}
	so := "so club's setup agent runs without one"
	if n == Codex {
		so = "so club's setup agent runs in Codex's older sandbox, which doesn't hide your credential folders such as ~/.ssh"
	}
	return old + ", " + so + ". For your security, update it: `" + fix + "`"
}

const minSelfUpdatingCodex = "0.128.0"

func codexUpdateCommand(v, bin string) string {
	if !versionBefore(v, minSelfUpdatingCodex) {
		return "codex update"
	}
	real, err := filepath.EvalSymlinks(bin)
	if err != nil {
		real = bin
	}
	switch p := filepath.ToSlash(real); {
	case strings.Contains(p, "/Caskroom/codex/"):
		return "brew upgrade --cask codex"
	case strings.Contains(p, "/Cellar/codex/"):
		return "brew upgrade codex"
	}
	return "npm install -g @openai/codex@latest"
}

const (
	MinProfiledCodex = "0.139.0"
	codexProfileName = "club_setup"
)

func codexProfile(deny []string) []string {
	entries := make([]string, len(deny))
	for i, d := range deny {
		entries[i] = strconv.Quote(d) + `="deny"`
	}
	p := "permissions." + codexProfileName
	return []string{
		"-c", `default_permissions="` + codexProfileName + `"`,
		"-c", p + `.extends=":workspace"`,
		"-c", p + ".network.enabled=true",
		"-c", p + ".filesystem={" + strings.Join(entries, ",") + "}",
	}
}

var checkCodexSandbox = func(ctx context.Context, n Name, bin, dir string, profile []string) string {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	args := append([]string{"sandbox", "-P", codexProfileName}, profile...)
	cmd := exec.CommandContext(ctx, bin, append(args, "-C", dir, "--", "true")...)
	cmd.Dir = dir
	cmd.Env = AgentEnv(n, os.Environ())
	out, err := cmd.CombinedOutput()
	if err == nil {
		return ""
	}
	return codexSandboxReason(string(out), err)
}

func codexSandboxReason(output string, err error) string {
	why := ""
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "WARNING:") {
			continue
		}
		if strings.Contains(line, "bwrap:") {
			why = line
			break
		}
		why = line
	}
	if why == "" && err != nil {
		why = err.Error()
	}
	if len(why) > 300 {
		why = why[:300]
	}
	return why
}

func (c *Client) codexArgs(head []string, prompt string) []string {
	args := append([]string{"exec", "-c", "features.hooks=false"}, head...)
	args = append(args, "--skip-git-repo-check")
	if c.Model != "" {
		args = append(args, "--model", c.Model)
	}
	return append(args, prompt)
}

func (c *Client) codexAgent(ctx context.Context, dir, prompt string, out io.Writer, strict bool) error {
	if w := OutdatedWarning(ctx, Codex, c.Bin); w != "" {
		if strict {
			return &NoSandboxError{Harness: Codex, Why: w}
		}
		c.notice(w)
		return c.runAgent(ctx, dir, c.codexArgs([]string{"--sandbox", "workspace-write",
			"-c", "sandbox_workspace_write.network_access=true", "-c", `approval_policy="never"`}, prompt), out, nil)
	}
	profile := codexProfile(c.denyRead(dir))
	if why := checkCodexSandbox(ctx, c.Name, c.Bin, dir, profile); why != "" {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if strict {
			return &NoSandboxError{Harness: Codex, Why: "Codex says: " + strings.TrimRight(why, ". ")}
		}
		c.notice("Codex's sandbox can't start on this machine, so club's setup agent runs without a sandbox. Codex says: " +
			strings.TrimRight(why, ". ") + ". Once Codex can start its sandbox here, setup uses it again.")
		return c.runAgent(ctx, dir, c.codexArgs([]string{"--json", "--dangerously-bypass-approvals-and-sandbox"}, prompt), out, nil)
	}
	return c.runAgent(ctx, dir, c.codexArgs(append(profile, "--json", "-c", `approval_policy="never"`), prompt), out, nil)
}

func (c *Client) grokArgs(prompt string, sandboxed bool) []string {
	args := []string{"--no-auto-update", "--output-format", "stream-json", "--always-approve"}
	if sandboxed {
		args = append(args, "--sandbox", grokProfileName)
	}
	if c.Model != "" {
		args = append(args, "--model", c.Model)
	}
	return append(args, "-p", prompt)
}

func (c *Client) grokAgent(ctx context.Context, dir, prompt string, out io.Writer, strict bool) error {
	if why, fix := hostSandbox(ctx, Grok, runtime.GOOS, exec.LookPath); why != "" {
		if strict {
			return &NoSandboxError{Harness: Grok, Why: "Grok's sandbox can't start on this machine: " + why + ". To fix it, " + fix}
		}
		c.notice("Grok's sandbox can't start on this machine, so club's setup agent runs without a sandbox: " + why + ". To fix it, " + fix + ".")
		return c.runAgent(ctx, dir, c.grokArgs(prompt, false), out, nil)
	}
	restore, err := grokProfile(dir, c.denyRead(dir))
	if err != nil {
		return err
	}
	w := &startWatch{name: Grok}
	err = c.runAgent(ctx, dir, c.grokArgs(prompt, true), out, w)
	w.flush()
	if rerr := restore(); rerr != nil {
		return errors.Join(err, rerr)
	}
	if err == nil || ctx.Err() != nil {
		return err
	}
	if why, ok := w.startupError("could not enforce its deny list", "bwrap: "); ok {
		if strict {
			return &NoSandboxError{Harness: Grok, Why: "Grok says: " + why}
		}
		c.notice("Grok's sandbox can't start on this machine, so club's setup agent runs without a sandbox. Grok says: " + why)
		return c.runAgent(ctx, dir, c.grokArgs(prompt, false), out, nil)
	}
	return err
}

const (
	grokProfileName = "club-setup"
	grokProfileFile = ".grok/sandbox.toml"
)

func grokProfileTOML(deny []string) string {
	quoted := make([]string, len(deny))
	for i, d := range deny {
		quoted[i] = strconv.Quote(d)
	}
	return fmt.Sprintf("[profiles.%s]\nextends = \"workspace\"\nrestrict_network = false\ndeny = [%s]\n",
		grokProfileName, strings.Join(quoted, ", "))
}

func grokProfile(dir string, deny []string) (restore func() error, err error) {
	orig, rerr := projectfs.ReadFile(dir, grokProfileFile)
	had := rerr == nil
	if rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
		return nil, rerr
	}
	_, derr := os.Lstat(filepath.Join(dir, ".grok"))
	hadDir := derr == nil
	if err := projectfs.WriteFile(dir, grokProfileFile, []byte(grokProfileTOML(deny))); err != nil {
		return nil, err
	}
	return func() error {
		if had {
			return projectfs.WriteFile(dir, grokProfileFile, orig)
		}
		if err := projectfs.Remove(dir, grokProfileFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if !hadDir {
			_ = os.Remove(filepath.Join(dir, ".grok"))
		}
		return nil
	}, nil
}

func SetupSandbox(ctx context.Context, n Name, goos string, lookPath func(string) (string, error)) string {
	c := Lookup(string(n), "")
	if c == nil {
		return ""
	}
	const textOnly = "\nthe merge and fix agents work text-only, without tools, until then"
	switch n {
	case Claude:
		if w := OutdatedWarning(ctx, Claude, c.Bin); w != "" {
			return w + textOnly
		}
		if why, fix := hostSandbox(ctx, Claude, goos, lookPath); why != "" {
			return "the setup agent runs without a sandbox and the merge and fix agents work text-only: Claude's sandbox can't start here: " + why + ".\nfix: " + fix
		}
		return "the setup, merge and fix agents run in Claude Code's own sandbox, with its tools"
	case Codex:
		if w := OutdatedWarning(ctx, Codex, c.Bin); w != "" {
			return w + textOnly
		}
		if why := checkCodexSandbox(ctx, n, c.Bin, os.TempDir(), codexProfile(c.denyRead(os.TempDir()))); why != "" {
			return "the setup agent runs without a sandbox and the merge and fix agents work text-only: Codex's sandbox can't start here.\nCodex says: " + why
		}
		return "the setup, merge and fix agents run in Codex's own sandbox, with its tools"
	case Grok:
		if why, fix := hostSandbox(ctx, Grok, goos, lookPath); why != "" {
			return "the setup agent runs without a sandbox and the merge and fix agents work text-only: Grok's sandbox can't start here: " + why + ".\nfix: " + fix
		}
		return "the setup, merge and fix agents run in Grok's own sandbox, with its tools"
	}
	return ""
}
