//go:build unix

package devserver_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/devserver"
)

func init() {
	if os.Getenv(modeEnv) != "detached" {
		return
	}
	c := exec.Command("sleep", "60")
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		os.Exit(3)
	}
	_ = os.WriteFile(os.Getenv(pidfileEnv), []byte(strconv.Itoa(c.Process.Pid)), 0o644)
	_ = c.Wait()
	os.Exit(0)
}

func childIn(t *testing.T, pidfile string) int {
	t.Helper()
	killListenerAfter(t, pidfile)
	var pid int
	if !waitUntil(10*time.Second, func() bool {
		b, _ := os.ReadFile(pidfile)
		pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		return pid > 1
	}) {
		t.Fatal("fixture: the child never started")
	}
	return pid
}

func running(pid int) bool {
	out, _ := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	st := strings.TrimSpace(string(out))
	return st != "" && !strings.HasPrefix(st, "Z")
}

func TestCancellingRunToEndStopsAChildThatLeftTheProcessGroup(t *testing.T) {
	pidfile := filepath.Join(t.TempDir(), "child.pid")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var out strings.Builder
	c := exec.CommandContext(ctx, os.Args[0], "-test.run=^$")
	c.Env = append(os.Environ(), modeEnv+"=detached", pidfileEnv+"="+pidfile)
	c.Stdout, c.Stderr = &out, &out
	done := make(chan error, 1)
	go func() { done <- devserver.RunToEnd(c) }()
	pid := childIn(t, pidfile)

	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a cancelled run reported success")
		}
	case <-time.After(15 * time.Second):
		t.Fatal("RunToEnd is still waiting for a child 15s after it was cancelled")
	}
	if running(pid) {
		t.Fatalf("child %d is still running after RunToEnd returned", pid)
	}
}

func TestRunToEndPassesStdinAndLeavesNothingRunningAfterACleanExit(t *testing.T) {
	pidfile := filepath.Join(t.TempDir(), "child.pid")
	var out strings.Builder
	c := exec.CommandContext(context.Background(), "sh", "-c", `sleep 60 & echo $! > "$0"; cat`, pidfile)
	c.Env = os.Environ()
	c.Stdin = strings.NewReader("the prompt")
	c.Stdout, c.Stderr = &out, &out
	start := time.Now()
	if err := devserver.RunToEnd(c); err != nil {
		t.Fatalf("err = %v, output %q", err, out.String())
	}
	if took := time.Since(start); took > 15*time.Second {
		t.Fatalf("a finished run waited %v for its background child", took)
	}
	if out.String() != "the prompt" {
		t.Fatalf("output = %q", out.String())
	}
	if pid := childIn(t, pidfile); running(pid) {
		t.Fatalf("child %d outlived the run", pid)
	}
}
