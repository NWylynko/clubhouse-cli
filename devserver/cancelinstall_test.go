//go:build unix

package devserver_test

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/devserver"
)

const leftBehind = "sleep 300 & echo $! > pid; wait"

func foregroundInstall() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := devserver.Install(ctx, os.Getenv(pidfileEnv), devserver.ShellCommand(leftBehind), io.Discard)
	if err == nil {
		os.Exit(0)
	}
	os.Exit(1)
}

func childPID(t *testing.T, dir string) int {
	t.Helper()
	var pid int
	waitFor(t, 10*time.Second, func() bool {
		b, err := os.ReadFile(filepath.Join(dir, "pid"))
		if err != nil {
			return false
		}
		pid, err = strconv.Atoi(strings.TrimSpace(string(b)))
		return err == nil && pid > 1
	}, "the install never wrote its child's pid")
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	return pid
}

func gone(pid int) bool {
	if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
		return true
	}
	out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	return err != nil || strings.HasPrefix(strings.TrimSpace(string(out)), "Z")
}

func cancelInstall(t *testing.T, dir string, cmd []string) int {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- devserver.Install(ctx, dir, cmd, io.Discard) }()
	pid := childPID(t, dir)
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a cancelled install must report an error")
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the cancelled install did not return")
	}
	return pid
}

func TestACancelledInstallLeavesNoChildRunning(t *testing.T) {
	dir := t.TempDir()
	pid := cancelInstall(t, dir, devserver.ShellCommand(leftBehind))
	if !waitUntil(5*time.Second, func() bool { return gone(pid) }) {
		t.Fatalf("the install was cancelled but its child %d is still running", pid)
	}
}

func TestACancelledInstallInsideTheSandboxHelperLeavesNoChildRunning(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	runner, err := filepath.Abs(filepath.Join("..", "sandbox", "devrun.mjs"))
	if err != nil {
		t.Fatal(err)
	}
	srt := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(srt, "dist"), 0o755))
	must(t, os.WriteFile(filepath.Join(srt, "package.json"), []byte(`{"type":"module"}`), 0o644))
	must(t, os.WriteFile(filepath.Join(srt, "dist", "index.js"), []byte(`
const q = s => "'" + s.replace(/'/g, "'\\''") + "'"
export const SandboxManager = {
  checkDependencies: () => ({ errors: [] }),
  updateConfig() {},
  wrapWithSandbox: async c => '/bin/sh -c ' + q(c),
  cleanupAfterCommand() {},
}
`), 0o644))
	policy := filepath.Join(t.TempDir(), "policy.json")
	must(t, os.WriteFile(policy, []byte(`{"filesystem":{}}`), 0o644))

	dir := t.TempDir()
	pid := cancelInstall(t, dir, []string{node, runner, srt, policy, "--", "sh", "-c", leftBehind})
	if !waitUntil(5*time.Second, func() bool { return gone(pid) }) {
		t.Fatalf("the sandboxed install was cancelled but its child %d is still running", pid)
	}
}

func TestCtrlCOnAForegroundClubStopsTheInstall(t *testing.T) {
	dir := t.TempDir()
	club := exec.Command(os.Args[0], "-test.run=^$")
	club.Env = append(os.Environ(), modeEnv+"=install", pidfileEnv+"="+dir)
	club.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	club.Stderr = os.Stderr
	if err := club.Start(); err != nil {
		t.Fatal(err)
	}
	pid := childPID(t, dir)
	if err := syscall.Kill(-club.Process.Pid, syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- club.Wait() }()
	select {
	case err := <-exited:
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 1 {
			t.Fatalf("club should report the install as interrupted, got %v", err)
		}
	case <-time.After(15 * time.Second):
		_ = club.Process.Kill()
		t.Fatal("Ctrl+C did not stop club's install")
	}
	if !waitUntil(5*time.Second, func() bool { return gone(pid) }) {
		t.Fatalf("Ctrl+C stopped club but the install's child %d is still running", pid)
	}
}
