package harness

import (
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
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwylynko/clubhouse-cli/projectfs"
)

var credentialPaths = []string{
	".ssh", ".aws", ".azure", ".config/gcloud", ".config/gh", ".config/hub", ".kube", ".docker",
	".gnupg", ".password-store", ".netrc", ".git-credentials", ".npmrc", ".pypirc", ".yarnrc.yml",
	".vault-token", ".terraform.d", ".cargo/credentials.toml", ".gem/credentials", ".config/op",
	"Library/Keychains",
}

func (c *Client) denyRead(project string) []string {
	home, _ := os.UserHomeDir()
	var paths []string
	if home != "" {
		for _, rel := range credentialPaths {
			paths = append(paths, filepath.Join(home, filepath.FromSlash(rel)))
		}
	}
	paths = append(paths, c.DenyRead...)
	var out []string
	for _, p := range paths {
		if p != "" && !within(project, p) {
			out = append(out, p)
		}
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
	}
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

func (c *Client) claudeAgent(ctx context.Context, dir, prompt string, out io.Writer) error {
	if v := claudeVersion(ctx, c.Bin); v != "" && versionBefore(v, MinSandboxedClaude) {
		c.notice(fmt.Sprintf("Claude Code %s is too old for club to run its setup agent in Claude's sandbox, so setup runs without one. Run `claude update` to fix this.", v))
		return c.runAgent(ctx, dir, c.claudeUnsandboxedArgs(prompt), out, nil)
	}
	tail := &tailBuffer{max: 64 << 10}
	err := c.runAgent(ctx, dir, c.claudeSandboxedArgs(dir, prompt), out, tail)
	if ctx.Err() != nil {
		return err
	}
	if why := sandboxUnavailable(tail.String()); why != "" {
		c.notice("Claude's sandbox can't start on this machine, so club's setup agent runs without it. Claude Code says: " + why)
		return c.runAgent(ctx, dir, c.claudeUnsandboxedArgs(prompt), out, nil)
	}
	return err
}

func sandboxUnavailable(output string) string {
	markers := []string{"sandbox required but unavailable"}
	if i := strings.Index(output, "Sandbox is required"); i >= 0 {
		output = output[i:]
		markers = append(markers, "failed to initialize:", "stopped being available in this session:", "Sandbox is required")
	}
	for _, marker := range markers {
		i := strings.Index(output, marker)
		if i < 0 {
			continue
		}
		why := output[i+len(marker):]
		if end := strings.IndexAny(why, "\n\""); end >= 0 {
			why = why[:end]
		}
		why = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(why), ":"), `\n`))
		if why == "" {
			return "it gave no reason"
		}
		return why
	}
	return ""
}

type tailBuffer struct {
	mu  sync.Mutex
	max int
	b   []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > t.max {
		t.b = t.b[len(t.b)-t.max:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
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

func claudeVersion(ctx context.Context, bin string) string {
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

func (c *Client) grokAgent(ctx context.Context, dir, prompt string, out io.Writer) error {
	restore, err := grokProfile(dir, c.denyRead(dir))
	if err != nil {
		return err
	}
	tail := &tailBuffer{max: 64 << 10}
	err = c.runAgent(ctx, dir, c.grokArgs(prompt, true), out, tail)
	if rerr := restore(); rerr != nil {
		return errors.Join(err, rerr)
	}
	if err == nil || ctx.Err() != nil {
		return err
	}
	if why := grokSandboxUnavailable(tail.String()); why != "" {
		c.notice("Grok's sandbox can't start on this machine, so club's setup agent runs without it. Grok says: " + why)
		return c.runAgent(ctx, dir, c.grokArgs(prompt, false), out, nil)
	}
	return err
}

func grokSandboxUnavailable(output string) string {
	for _, marker := range []string{"could not enforce its deny list", "bwrap: "} {
		i := strings.Index(output, marker)
		if i < 0 {
			continue
		}
		why := output[i:]
		if end := strings.IndexAny(why, "\n\""); end >= 0 {
			why = why[:end]
		}
		return strings.TrimSpace(why)
	}
	return ""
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
	switch n {
	case Claude:
		if v := claudeVersion(ctx, c.Bin); v != "" && versionBefore(v, MinSandboxedClaude) {
			return fmt.Sprintf("the setup agent runs without a sandbox: Claude Code %s is too old for one.\nfix: run `claude update`", v)
		}
		if goos == "linux" {
			var missing []string
			for _, bin := range []string{"bwrap", "socat"} {
				if _, err := lookPath(bin); err != nil {
					missing = append(missing, bin)
				}
			}
			if len(missing) > 0 {
				return "the setup agent runs without a sandbox: Claude's sandbox needs bubblewrap and socat.\nfix: install them (for example `sudo apt install bubblewrap socat`)"
			}
		}
		return "the setup agent runs in Claude Code's own sandbox; the merge and fix agents run with no tools"
	case Codex:
		return "the setup agent runs in Codex's own sandbox; the merge and fix agents run read-only"
	case Grok:
		return "the setup agent runs in Grok's own sandbox; the merge and fix agents run read-only"
	}
	return ""
}
