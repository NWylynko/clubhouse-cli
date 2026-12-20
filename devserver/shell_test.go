package devserver_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/devserver"
)

func TestShellCommandKeepsPlainCommandsAsArgv(t *testing.T) {
	for in, want := range map[string][]string{
		"npm run dev":     {"npm", "run", "dev"},
		"  go   run .  ":  {"go", "run", "."},
		"":                {},
		"PORT=8000 serve": {"sh", "-c", "PORT=8000 serve"},
		"a && b | c":      {"sh", "-c", "a && b | c"},
	} {
		if got := devserver.ShellCommand(in); !reflect.DeepEqual(got, want) {
			t.Errorf("ShellCommand(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCommandTextRoundTripsAShellCommand(t *testing.T) {
	const line = `python3 -m venv .venv && (.venv/bin/python -m pip --version >/dev/null 2>&1 || echo "no  pip") && echo ok`
	if got := devserver.CommandText(devserver.ShellCommand(line)); got != line {
		t.Fatalf("CommandText = %q, want %q", got, line)
	}
	if got := devserver.CommandText([]string{"npm", "run", "dev"}); got != "npm run dev" {
		t.Fatalf("CommandText(argv) = %q", got)
	}
}

func TestInstallRunsAndAndPipesThroughTheShell(t *testing.T) {
	dir := t.TempDir()
	cmd := devserver.ShellCommand(`mkdir -p .venv && (false || echo piped | tr a-z A-Z > .venv/out) && echo "done  twice" >> .venv/out`)
	var buf bytes.Buffer
	if err := devserver.Install(context.Background(), dir, cmd, &buf); err != nil {
		t.Fatalf("install: %v\n%s", err, buf.String())
	}
	b, err := os.ReadFile(filepath.Join(dir, ".venv", "out"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(b), "PIPED\ndone  twice\n"; got != want {
		t.Fatalf("out = %q, want %q", got, want)
	}
}

func TestStoppingAShellDevServerKillsItsChildren(t *testing.T) {
	dir := t.TempDir()
	s := &devserver.Supervisor{
		WorkDir: dir,
		Command: devserver.ShellCommand(`sleep 300 & echo $! > child.pid; sleep 300 | cat; wait`),
		Logs:    &devserver.LogBuffer{},
	}
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	var child int
	waitFor(t, 5*time.Second, func() bool {
		b, err := os.ReadFile(filepath.Join(dir, "child.pid"))
		if err != nil {
			return false
		}
		child, err = strconv.Atoi(strings.TrimSpace(string(b)))
		return err == nil && child > 1
	}, "the dev command never started its child")
	t.Cleanup(func() { _ = syscall.Kill(child, syscall.SIGKILL) })
	if !processAlive(child) {
		t.Fatal("child not running before Stop")
	}

	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("stop did not reap the dev server")
	}
	waitFor(t, 10*time.Second, func() bool { return !processAlive(child) },
		"the dev server's child outlived Stop (orphaned by sh -c)")
}

func processAlive(pid int) bool {
	out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return false
	}
	st := strings.TrimSpace(string(out))
	return st != "" && !strings.HasPrefix(st, "Z")
}
