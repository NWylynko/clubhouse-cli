package flows_test

import (
	"bytes"
	"context"
	"flag"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/cli"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/internal/fakecontrol"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"github.com/nwylynko/clubhouse-cli/internal/testhome"
)

const runAsClub = "FLOWS_TEST_RUN_AS_CLUB"

func TestMain(m *testing.M) {
	if os.Getenv(devServeEnv) == "1" {
		serveDev()
	}
	if os.Getenv(runAsClub) == "1" {
		os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
	}
	// Flows mostly wait, so more can run at once than there are CPUs. A -parallel
	// on the command line still wins: it is parsed later.
	if err := flag.Set("test.parallel", "8"); err != nil {
		panic(err)
	}
	// Under nohup SIGHUP is ignored, and every club started here would inherit
	// that and outlive its terminal. A caught signal isn't inherited.
	if signal.Ignored(syscall.SIGHUP) {
		signal.Notify(make(chan os.Signal, 1), syscall.SIGHUP)
	}
	testhome.Main(m)
}

type machine struct {
	t    *testing.T
	name string
	home string
	env  []string
}

func newMachine(t *testing.T, cp *fakecontrol.Server, name string) *machine {
	t.Helper()
	m := newMachineBeforeFirstRun(t, cp, name)
	linkUnpackedGit(t, m.home)
	return m
}

// newMachineBeforeFirstRun is a machine whose club still has to unpack its git,
// which takes seconds of CPU. The others get this process's copy.
func newMachineBeforeFirstRun(t *testing.T, cp *fakecontrol.Server, name string) *machine {
	t.Helper()
	gittest.RequireBin(t)
	m := &machine{t: t, name: name, home: t.TempDir()}
	m.env = append(os.Environ(),
		runAsClub+"=1",
		"CLUB_HOME="+m.home,
		"CLUB_CONTROL="+cp.URL,
		"CLUB_PIN=",
		"HOME="+t.TempDir(),
		"PATH="+t.TempDir(),
	)
	return m
}

// Links, not copies: a git still open for writing when another test forks can't
// be run ("text file busy"). So never write to one of these files in place.
func linkUnpackedGit(t *testing.T, home string) {
	t.Helper()
	unpacked, err := sbGit.Prefix()
	if err != nil {
		t.Fatal(err)
	}
	err = filepath.WalkDir(unpacked, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(unpacked, path)
		if err != nil {
			return err
		}
		to := filepath.Join(home, "git", filepath.Base(unpacked), rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(to, 0o755)
		case d.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(target, to)
		default:
			return os.Link(path, to)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (m *machine) command(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, os.Args[0], args...)
	cmd.Dir = dir
	cmd.Env = m.env
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 30 * time.Second
	return cmd
}

func (m *machine) club(dir string, args ...string) (string, error) {
	m.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := m.command(ctx, dir, args...).CombinedOutput()
	return string(out), err
}

func (m *machine) mustClub(dir string, args ...string) string {
	m.t.Helper()
	out, err := m.club(dir, args...)
	if err != nil {
		m.t.Fatalf("%s: club %s: %v\n%s", m.name, strings.Join(args, " "), err, out)
	}
	return out
}

type daemon struct {
	cmd  *exec.Cmd
	mu   sync.Mutex
	out  bytes.Buffer
	done chan struct{}
	err  error
}

func (d *daemon) Write(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.out.Write(p)
}

func (d *daemon) output() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.out.String()
}

func (d *daemon) exited() bool {
	select {
	case <-d.done:
		return true
	default:
		return false
	}
}

func (m *machine) start(dir string, args ...string) *daemon {
	m.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	d := &daemon{done: make(chan struct{})}
	d.cmd = m.command(ctx, dir, args...)
	d.cmd.Stdout, d.cmd.Stderr = d, d
	if err := d.cmd.Start(); err != nil {
		cancel()
		m.t.Fatal(err)
	}
	go func() {
		d.err = d.cmd.Wait()
		close(d.done)
	}()
	m.t.Cleanup(func() {
		cancel()
		<-d.done
		if m.t.Failed() {
			m.t.Logf("%s: club %s exited (%v):\n%s", m.name, strings.Join(args, " "), d.err, d.output())
		}
	})
	return d
}

func (m *machine) work(pin string) string {
	return filepath.Join(m.home, "sessions", pin, "work")
}

func waitFor(t *testing.T, what string, within time.Duration, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s", within, what)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

var joinLine = regexp.MustCompile(`club join ([a-z0-9]{6,})`)

func share(t *testing.T, host *machine, repo string) (string, *daemon) {
	t.Helper()
	d := host.start(repo, "share", "--agent", "--foreground", "--yes")
	var pin string
	waitFor(t, "club share to print the join line", time.Minute, func() bool {
		if d.exited() {
			t.Fatalf("club share exited: %v\n%s", d.err, d.output())
		}
		if m := joinLine.FindStringSubmatch(d.output()); m != nil {
			pin = m[1]
		}
		return pin != ""
	})
	return pin, d
}

func join(t *testing.T, cp *fakecontrol.Server, host, member *machine, pin string) *daemon {
	t.Helper()
	d := member.start(member.home, "join", pin, "--name", member.name)
	var id string
	waitFor(t, member.name+"'s knock on "+pin, time.Minute, func() bool {
		id = cp.PendingID(pin, member.name)
		return id != ""
	})
	host.mustClub(host.home, "members", "accept", id, "--pin", pin)
	waitFor(t, member.name+"'s work tree", time.Minute, func() bool {
		if d.exited() {
			t.Fatalf("club join exited: %v\n%s", d.err, d.output())
		}
		return strings.Contains(d.output(), "member daemon running")
	})
	return d
}

func newRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	ctx := context.Background()
	id := sbGit.Identity{Name: "owner", Email: "owner@example.invalid"}
	git := func(args ...string) {
		if err := (&sbGit.Cmd{Dir: dir, Env: id.EnvVars()}).Run(ctx, args...); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "-b", "main")
	for rel, body := range files {
		writeFile(t, filepath.Join(dir, rel), body)
	}
	git("add", "-A")
	git("commit", "-q", "-m", "start")
	return dir
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(path string) string {
	b, _ := os.ReadFile(path)
	return string(b)
}

func mainHas(ctx context.Context, gitURL, dir, file, body string) bool {
	if gitURL == "" {
		return false
	}
	if _, err := sbGit.Output(ctx, dir, "fetch", "-q", gitURL, "+refs/heads/main:refs/remotes/flows/main"); err != nil {
		return false
	}
	got, err := sbGit.Output(ctx, dir, "show", "refs/remotes/flows/main:"+file)
	return err == nil && got == body
}
