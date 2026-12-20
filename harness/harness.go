package harness

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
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

	Dir string

	CompleteFn func(ctx context.Context, system, user string) (string, error)

	Run func(ctx context.Context, bin string, args []string, dir, stdin string) (stdout string, err error)

	AgentFn func(ctx context.Context, dir, prompt string, out io.Writer) error

	OnEvent func(Event)

	RunAgent func(ctx context.Context, bin string, args []string, dir string, out io.Writer) error

	Wrap func(bin string, args []string, dir string) (string, []string)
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

func SuggestedModels(n Name) []string {
	switch Name(strings.ToLower(string(n))) {
	case Claude:
		return []string{"opus", "fable", "sonnet", "haiku"}
	case Codex:
		return []string{"gpt-6.2-sol", "gpt-6.2-astra", "gpt-6.1-sol", "gpt-6.1-terra", "gpt-6-luna"}
	case Grok:
		return []string{"grok-4.7", "composer-2.5", "claude-opus-5-5", "claude-sonnet-5-5", "gpt-6.2-sol", "gpt-6.2-astra", "gemini-4-carbon"}
	default:
		return nil
	}
}

func CheapModel(n Name) string {
	switch n {
	case Claude:
		return "sonnet"
	case Codex:
		return "gpt-6-luna"
	case Grok:
		return "grok-4.7"
	}
	return ""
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
	args, stdin, err := c.buildArgs(system, user)
	if err != nil {
		return "", err
	}
	run := c.Run
	if run == nil {
		run = defaultRun
	}
	bin, args := c.command(args, c.Dir)
	out, err := run(ctx, bin, args, c.Dir, stdin)
	if err != nil {
		return "", c.explainFailure(ctx, err)
	}
	return strings.TrimSpace(out), nil
}

func (c *Client) buildArgs(system, user string) (args []string, stdin string, err error) {
	switch c.Name {
	case Claude:
		args = []string{
			"-p",
			"--output-format", "text",
			"--system-prompt", system,
			"--dangerously-skip-permissions",
		}
		if c.Model != "" {
			args = append(args, "--model", c.Model)
		}
		args = append(args, user)
		return args, "", nil
	case Grok:
		args = []string{"--no-auto-update", "--output-format", "plain", "--always-approve"}
		if c.Model != "" {
			args = append(args, "--model", c.Model)
		}
		prompt := user
		if system != "" {
			prompt = system + "\n\n" + user
		}
		return append(args, "-p", prompt), "", nil
	case Codex:
		args = []string{"exec", "--skip-git-repo-check"}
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
	args, err := c.agentArgs(prompt)
	if err != nil {
		return err
	}
	run := c.RunAgent
	if run == nil {
		run = defaultRunAgent
	}
	if out == nil {
		out = io.Discard
	}
	dec := newStreamDecoder(c.Name, func(e Event) {
		if c.OnEvent != nil {
			c.OnEvent(e)
		}
		_, _ = io.WriteString(out, e.Line()+"\n")
	})
	bin, args := c.command(args, dir)
	err = run(ctx, bin, args, dir, dec)
	dec.Close()
	return c.explainFailure(ctx, err)
}

func (c *Client) command(args []string, dir string) (string, []string) {
	if c.Wrap == nil {
		return c.Bin, args
	}
	return c.Wrap(c.Bin, args, dir)
}

func (c *Client) agentArgs(prompt string) ([]string, error) {
	var args []string
	switch c.Name {
	case Claude:
		args = []string{"-p", "--output-format", "stream-json", "--verbose", "--dangerously-skip-permissions"}
	case Codex:
		args = []string{"exec", "--sandbox", "workspace-write", "-c", `approval_policy="never"`, "--skip-git-repo-check"}
	case Grok:
		args = []string{"--no-auto-update", "--output-format", "stream-json", "--always-approve"}
		if c.Model != "" {
			args = append(args, "--model", c.Model)
		}
		return append(args, "-p", prompt), nil
	case "fake":
		return nil, fmt.Errorf("harness fake client requires AgentFn")
	default:
		return nil, fmt.Errorf("harness: unknown name %q", c.Name)
	}
	if c.Model != "" {
		args = append(args, "--model", c.Model)
	}
	return append(args, prompt), nil
}

func defaultRunAgent(ctx context.Context, bin string, args []string, dir string, out io.Writer) error {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("harness %s: %w", bin, err)
	}
	return nil
}

func defaultRun(ctx context.Context, bin string, args []string, dir, stdin string) (string, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("harness %s: %s", bin, msg)
	}
	return stdout.String(), nil
}
