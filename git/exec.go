package git

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/nwylynko/clubhouse-cli/urllogin"
)

var Trace func(dir string, args []string, dur time.Duration, err error)

var hermeticConfig = []string{
	"core.autocrlf=false",
	"core.safecrlf=false",
	"core.eol=lf",
	"core.filemode=true",
	"merge.conflictstyle=merge",
	"merge.ff=false",
	"rerere.enabled=false",
	"rerere.autoupdate=false",
	"advice.detachedHead=false",
	"init.defaultBranch=main",
	noProjectHooks,
}

const noProjectHooks = "core.hooksPath=/dev/null"

func HermeticConfig() []string {
	out := make([]string, len(hermeticConfig))
	copy(out, hermeticConfig)
	return out
}

func Env(extra ...string) []string {
	env := []string{
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_AUTHOR_NAME=" + HermeticIdentity.Name,
		"GIT_AUTHOR_EMAIL=" + HermeticIdentity.Email,
		"GIT_COMMITTER_NAME=" + HermeticIdentity.Name,
		"GIT_COMMITTER_EMAIL=" + HermeticIdentity.Email,
		"LANG=C",
		"LC_ALL=C",
		"PATH=" + userPath(),
	}
	if h := os.Getenv("HOME"); h != "" {
		env = append(env, "HOME="+h)
	}
	if p := os.Getenv("TMPDIR"); p != "" {
		env = append(env, "TMPDIR="+p)
	}
	return append(env, extra...)
}

type Cmd struct {
	Dir          string
	Env          []string
	Stdin        []byte
	Stdout       *bytes.Buffer
	Stderr       *bytes.Buffer
	ProjectHooks bool
}

type HookError struct {
	Hook string
	Path string
	Said string
	Err  error
}

func (e *HookError) Error() string { return e.Err.Error() }
func (e *HookError) Unwrap() error { return e.Err }

func (c *Cmd) Run(ctx context.Context, args ...string) error {
	bin, err := Bin()
	if err != nil {
		return err
	}
	full := make([]string, 0, len(hermeticConfig)*2+len(args))
	for _, kv := range hermeticConfig {
		if c.ProjectHooks && kv == noProjectHooks {
			continue
		}
		full = append(full, "-c", kv)
	}
	full = append(full, args...)

	cmd := exec.CommandContext(ctx, bin, full...)
	cmd.Dir = c.Dir
	cmd.Env = Env(c.Env...)
	var hookTrace string
	if c.ProjectHooks {
		if f, err := os.CreateTemp("", "club-hooks-*.json"); err == nil {
			hookTrace = f.Name()
			f.Close()                  //nolint:errcheck // the file is created only to reserve a name
			defer os.Remove(hookTrace) //nolint:errcheck // best-effort removal of a temp path
			cmd.Env = append(cmd.Env, "GIT_TRACE2_EVENT="+hookTrace)
		}
	}
	if c.Stdin != nil {
		cmd.Stdin = bytes.NewReader(c.Stdin)
	}
	var stdout, stderr bytes.Buffer
	outW, errW := &stdout, &stderr
	if c.Stdout != nil {
		outW = c.Stdout
	}
	if c.Stderr != nil {
		errW = c.Stderr
	}
	cmd.Stdout = outW
	cmd.Stderr = errW

	var start time.Time
	if Trace != nil {
		start = time.Now()
	}
	runErr := RunProcess(cmd)
	if Trace != nil {
		Trace(c.Dir, args, time.Since(start), runErr)
	}
	if runErr != nil {
		msg := strings.TrimSpace(errW.String())
		if msg == "" {
			msg = runErr.Error()
		}
		err := errors.New(urllogin.Strip(fmt.Sprintf("git %s: %s", strings.Join(args, " "), msg)))
		if hook, path, ok := failedHook(hookTrace); ok {
			return &HookError{Hook: hook, Path: path, Said: strings.TrimSpace(errW.String()), Err: err}
		}
		return err
	}
	return nil
}

func failedHook(trace string) (hook, path string, ok bool) {
	if trace == "" {
		return "", "", false
	}
	body, err := os.ReadFile(trace)
	if err != nil {
		return "", "", false
	}
	type event struct {
		Event    string   `json:"event"`
		SID      string   `json:"sid"`
		ChildID  int      `json:"child_id"`
		ChildCls string   `json:"child_class"`
		HookName string   `json:"hook_name"`
		Argv     []string `json:"argv"`
		Code     int      `json:"code"`
	}
	var top string
	started := map[int]event{}
	for _, line := range strings.Split(string(body), "\n") {
		var e event
		if json.Unmarshal([]byte(line), &e) != nil {
			continue
		}
		if top == "" {
			top = e.SID
		}
		if e.SID != top {
			continue
		}
		switch e.Event {
		case "child_start":
			if e.ChildCls == "hook" {
				started[e.ChildID] = e
			}
		case "child_exit":
			if s, isHook := started[e.ChildID]; isHook && e.Code != 0 {
				if len(s.Argv) > 0 {
					path = s.Argv[0]
				}
				return s.HookName, path, true
			}
		}
	}
	return "", "", false
}

func (c *Cmd) Output(ctx context.Context, args ...string) (string, error) {
	var stdout, stderr bytes.Buffer
	c.Stdout = &stdout
	c.Stderr = &stderr
	if err := c.Run(ctx, args...); err != nil {
		return stdout.String(), err
	}
	return stdout.String(), nil
}

func Run(ctx context.Context, dir string, args ...string) error {
	return (&Cmd{Dir: dir}).Run(ctx, args...)
}

func Output(ctx context.Context, dir string, args ...string) (string, error) {
	return (&Cmd{Dir: dir}).Output(ctx, args...)
}

func userPath() string {
	if p := os.Getenv("PATH"); strings.TrimSpace(p) != "" {
		return p
	}
	return "/usr/bin:/bin"
}
