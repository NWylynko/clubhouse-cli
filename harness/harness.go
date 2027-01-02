package harness

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/nwylynko/clubhouse-cli/devserver"
)

type Name string

const (
	Claude Name = "claude"
	Codex  Name = "codex"
	Grok   Name = "grok"
)

type Client struct {
	Name  Name
	Model string
	Bin   string

	DenyRead []string

	Notice func(string)

	CompleteFn func(ctx context.Context, system, user string) (string, error)

	Run func(ctx context.Context, bin string, args []string, dir, stdin string) (stdout string, err error)

	AgentFn func(ctx context.Context, dir, prompt string, out io.Writer) error

	SandboxedAgentFn func(ctx context.Context, dir, prompt string, out io.Writer) error

	OnEvent func(Event)

	RunAgent func(ctx context.Context, bin string, args []string, dir string, out io.Writer) error
}

func Fake(fn func(ctx context.Context, system, user string) (string, error)) *Client {
	return &Client{Name: "fake", Bin: "fake", CompleteFn: fn}
}

func Lookup(name, model string) *Client {
	n := Name(strings.ToLower(strings.TrimSpace(name)))
	if n == "" {
		return nil
	}
	bin := defaultBin(n)
	if bin == "" {
		return nil
	}
	path, err := exec.LookPath(bin)
	if err != nil {
		return nil
	}
	return &Client{Name: n, Model: model, Bin: path}
}

func FirstAvailable() *Client {
	for _, a := range Available() {
		if a.Present {
			return Lookup(string(a.Name), "")
		}
	}
	return nil
}

func FirstUsable(ctx context.Context) *Client {
	avail := Available()
	logins := CheckLogins(ctx, avail)
	for _, a := range avail {
		if a.Present && logins[a.Name].State != LoggedOut {
			return Lookup(string(a.Name), "")
		}
	}
	return nil
}

type Availability struct {
	Name    Name
	Bin     string
	Present bool
}

var All = []Name{Claude, Codex, Grok}

func Available() []Availability {
	out := make([]Availability, 0, len(All))
	for _, n := range All {
		a := Availability{Name: n}
		if bin := defaultBin(n); bin != "" {
			if path, err := exec.LookPath(bin); err == nil {
				a.Bin, a.Present = path, true
			}
		}
		out = append(out, a)
	}
	return out
}

func IsAvailable(name string) bool {
	want := Name(strings.ToLower(strings.TrimSpace(name)))
	for _, a := range Available() {
		if a.Name == want {
			return a.Present
		}
	}
	return false
}

type Helper struct {
	Harness      Name
	Short, Model string
	Cheaper      bool
}

func (h Helper) Label() string { return string(h.Harness) + "/" + h.Short }

var Helpers = []Helper{
	{Harness: Claude, Short: "opus", Model: "opus"},
	{Harness: Claude, Short: "sonnet", Model: "sonnet", Cheaper: true},
	{Harness: Codex, Short: "sol", Model: "gpt-6.2-sol"},
	{Harness: Codex, Short: "luna", Model: "gpt-6-luna", Cheaper: true},
	{Harness: Grok, Short: "grok", Model: "grok-4.7", Cheaper: true},
}

func IsCheaper(n Name, model string) bool {
	return slices.ContainsFunc(Helpers, func(h Helper) bool { return h.Harness == n && h.Model == model && h.Cheaper })
}

func defaultBin(n Name) string {
	switch n {
	case Claude:
		return "claude"
	case Codex:
		return "codex"
	case Grok:
		return "grok"
	default:
		return ""
	}
}

func (c *Client) Complete(ctx context.Context, system, user string) (string, error) {
	if c == nil {
		return "", fmt.Errorf("harness: nil client")
	}
	if c.CompleteFn != nil {
		return c.CompleteFn(ctx, system, user)
	}
	sandboxed := true
	if c.Name == Grok {
		why, _ := hostSandbox(ctx, Grok, hostGOOS, exec.LookPath)
		sandboxed = why == ""
	}
	args, stdin, err := c.buildArgs(system, user, sandboxed)
	if err != nil {
		return "", err
	}
	run := c.Run
	if run == nil {
		run = func(ctx context.Context, bin string, args []string, dir, stdin string) (string, error) {
			return defaultRun(ctx, c.Name, bin, args, dir, stdin)
		}
	}
	empty, err := os.MkdirTemp("", "club-agent-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(empty) //nolint:errcheck // best-effort removal of a temp path
	if i := slices.Index(args, grokPromptFile); i >= 0 {
		f, err := os.CreateTemp("", "club-prompt-*")
		if err != nil {
			return "", err
		}
		defer os.Remove(f.Name()) //nolint:errcheck // best-effort removal of a temp path
		_, werr := f.WriteString(stdin)
		if err := errors.Join(werr, f.Close()); err != nil {
			return "", err
		}
		args[i], stdin = f.Name(), ""
	}
	out, err := run(ctx, c.Bin, args, empty, stdin)
	if err != nil {
		return "", c.explainFailure(ctx, err)
	}
	return strings.TrimSpace(out), nil
}

var hostGOOS = runtime.GOOS

const grokPromptFile = "\x00prompt-file"

func (c *Client) buildArgs(system, user string, sandboxed bool) (args []string, stdin string, err error) {
	switch c.Name {
	case Claude:
		args = []string{
			"-p",
			"--tools", "",
			"--disallowedTools", "mcp__*",
			"--strict-mcp-config",
			"--setting-sources", "",
			"--output-format", "text",
			"--system-prompt", system,
		}
		if c.Model != "" {
			args = append(args, "--model", c.Model)
		}
		return args, user, nil
	case Grok:
		args = []string{"--no-auto-update", "--output-format", "plain", "--always-approve"}
		if sandboxed {
			args = append(args, "--sandbox", "read-only")
		}
		args = append(args, "--tools", "", "--disable-web-search", "--no-subagents", "--no-memory")
		if c.Model != "" {
			args = append(args, "--model", c.Model)
		}
		prompt := user
		if system != "" {
			prompt = system + "\n\n" + user
		}
		return append(args, "--prompt-file", grokPromptFile), prompt, nil
	case Codex:
		args = []string{"exec", "--sandbox", "read-only", "-c", "features.hooks=false", "-c", `approval_policy="never"`, "--skip-git-repo-check"}
		if c.Model != "" {
			args = append(args, "--model", c.Model)
		}
		args = append(args, "-")
		stdin = system + "\n\n" + user
		return args, stdin, nil
	case "fake":
		return nil, "", fmt.Errorf("harness fake client requires CompleteFn")
	default:
		return nil, "", fmt.Errorf("harness: unknown name %q", c.Name)
	}
}

func (c *Client) Agent(ctx context.Context, dir, prompt string, out io.Writer) error {
	if c == nil {
		return fmt.Errorf("harness: nil client")
	}
	if c.AgentFn != nil {
		return c.AgentFn(ctx, dir, prompt, out)
	}
	if out == nil {
		out = io.Discard
	}
	return c.agent(ctx, dir, prompt, out, false)
}

func (c *Client) SandboxedAgent(ctx context.Context, dir, prompt string, out io.Writer) error {
	if c == nil {
		return fmt.Errorf("harness: nil client")
	}
	if c.SandboxedAgentFn != nil {
		return c.SandboxedAgentFn(ctx, dir, prompt, out)
	}
	if out == nil {
		out = io.Discard
	}
	return c.agent(ctx, dir, prompt, out, true)
}

func (c *Client) agent(ctx context.Context, dir, prompt string, out io.Writer, strict bool) error {
	var err error
	switch c.Name {
	case Claude:
		err = c.claudeAgent(ctx, dir, prompt, out, strict)
	case Grok:
		err = c.grokAgent(ctx, dir, prompt, out, strict)
	case Codex:
		err = c.codexAgent(ctx, dir, prompt, out, strict)
	case "fake":
		return fmt.Errorf("harness fake client requires AgentFn")
	default:
		return fmt.Errorf("harness: unknown name %q", c.Name)
	}
	if errors.Is(err, ErrNoSandbox) {
		return err
	}
	return c.explainFailure(ctx, err)
}

func (c *Client) runAgent(ctx context.Context, dir string, args []string, out io.Writer, raw io.Writer) error {
	run := c.RunAgent
	if run == nil {
		run = func(ctx context.Context, bin string, args []string, dir string, out io.Writer) error {
			return defaultRunAgent(ctx, c.Name, bin, args, dir, out)
		}
	}
	dec := newStreamDecoder(c.Name, func(e Event) {
		if c.OnEvent != nil {
			c.OnEvent(e)
		}
		_, _ = io.WriteString(out, e.Line()+"\n")
	})
	if c.Name == Codex {
		dec.cwd = dir // its events don't say where it runs
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			dec.cwd = real
		}
	}
	var w io.Writer = dec
	if raw != nil {
		w = io.MultiWriter(dec, raw)
	}
	err := run(ctx, c.Bin, args, dir, w)
	dec.Close()
	return err
}

func defaultRunAgent(ctx context.Context, n Name, bin string, args []string, dir string, out io.Writer) error {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.Env = append(AgentEnv(n, os.Environ()), cacheEnv(agentCache())...)
	cmd.Stdout = out
	cmd.Stderr = out
	if err := devserver.RunToEnd(cmd); err != nil {
		return fmt.Errorf("harness %s: %w", bin, err)
	}
	return nil
}

func defaultRun(ctx context.Context, n Name, bin string, args []string, dir, stdin string) (string, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.Env = AgentEnv(n, os.Environ())
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := devserver.RunToEnd(cmd); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("harness %s: %s", bin, msg)
	}
	return stdout.String(), nil
}
