package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

type LoginState int

const (
	LoginUnknown LoginState = iota
	LoggedIn
	LoggedOut
)

func (s LoginState) String() string {
	switch s {
	case LoggedIn:
		return "logged in"
	case LoggedOut:
		return "not logged in"
	default:
		return "login unknown"
	}
}

type Login struct {
	Harness Name
	Bin     string
	State   LoginState
}

func (l Login) Fix() string { return LoginFix(l.Harness, l.Bin) }

func LoginCommand(n Name) string {
	if n == Claude {
		return "claude auth login"
	}
	return string(n) + " login"
}

func LoginFix(n Name, bin string) string {
	switch n {
	case Claude:
		return "run `claude` and type /login (or `claude auth login`)"
	case Codex:
		return "run `codex login`"
	case Grok:
		return "run `grok login` (`grok login --device-auth` over ssh)"
	default:
		return "log in to " + string(n)
	}
}

type LoginError struct {
	Harness Name
	Bin     string
	Err     error
}

func (e *LoginError) Error() string {
	return fmt.Sprintf("%s is not logged in on this machine — %s", e.Harness, LoginFix(e.Harness, e.Bin))
}

func (e *LoginError) Unwrap() error { return e.Err }

const loginCheckTimeout = 10 * time.Second

func CheckLogin(ctx context.Context, n Name) Login {
	n = Name(strings.ToLower(strings.TrimSpace(string(n))))
	bin := defaultBin(n)
	if bin == "" {
		return Login{Harness: n}
	}
	path, err := exec.LookPath(bin)
	if err != nil {
		return Login{Harness: n}
	}
	return checkLogin(ctx, n, path)
}

func (c *Client) CheckLogin(ctx context.Context) Login {
	if c == nil {
		return Login{}
	}
	return checkLogin(ctx, c.Name, c.Bin)
}

func CheckLogins(ctx context.Context, avail []Availability) map[Name]Login {
	out := make(map[Name]Login, len(avail))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, a := range avail {
		if !a.Present {
			continue
		}
		wg.Add(1)
		go func(a Availability) {
			defer wg.Done()
			l := checkLogin(ctx, a.Name, a.Bin)
			mu.Lock()
			out[a.Name] = l
			mu.Unlock()
		}(a)
	}
	wg.Wait()
	return out
}

func checkLogin(ctx context.Context, n Name, bin string) Login {
	l := Login{Harness: n, Bin: bin}
	var args []string
	switch n {
	case Claude:
		args = []string{"auth", "status"}
	case Codex:
		args = []string{"login", "status"}
	case Grok:
		args = []string{"whoami"}
	default:
		return l
	}
	ctx, cancel := context.WithTimeout(ctx, loginCheckTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = time.Second // a child of the CLI can hold its output open after it is killed
	runErr := cmd.Run()
	if ctx.Err() != nil {
		return l
	}
	switch n {
	case Claude:
		l.State = claudeLoginState(stdout.String())
	default:
		l.State = textLoginState(stdout.String()+"\n"+stderr.String(), runErr == nil)
	}
	if l.State == LoggedOut && envAuth(n) {
		l.State = LoginUnknown
	}
	return l
}

var authEnv = map[Name][]string{
	Claude: {"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX"},
	Codex:  {"OPENAI_API_KEY", "CODEX_API_KEY"},
	Grok:   {"XAI_API_KEY"},
}

func envAuth(n Name) bool {
	for _, k := range authEnv[n] {
		if os.Getenv(k) != "" {
			return true
		}
	}
	return false
}

func claudeLoginState(out string) LoginState {
	start := strings.IndexByte(out, '{')
	if start < 0 {
		return LoginUnknown
	}
	var st struct {
		LoggedIn *bool `json:"loggedIn"`
	}
	if err := json.Unmarshal([]byte(out[start:]), &st); err != nil || st.LoggedIn == nil {
		return LoginUnknown
	}
	if *st.LoggedIn {
		return LoggedIn
	}
	return LoggedOut
}

func textLoginState(out string, exitedZero bool) LoginState {
	t := strings.ToLower(out)
	switch {
	case strings.Contains(t, "not logged in"), strings.Contains(t, "not signed in"), strings.Contains(t, "not authenticated"):
		return LoggedOut
	case strings.Contains(t, "logged in") && exitedZero:
		return LoggedIn
	default:
		return LoginUnknown
	}
}

func (c *Client) explainFailure(ctx context.Context, err error) error {
	if err == nil || ctx.Err() != nil {
		return err
	}
	if l := c.CheckLogin(ctx); l.State == LoggedOut {
		return &LoginError{Harness: c.Name, Bin: c.Bin, Err: err}
	}
	return err
}
