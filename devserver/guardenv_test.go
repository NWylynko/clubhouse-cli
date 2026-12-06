//go:build unix

package devserver_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/devserver"
)

func TestTheGuardStripsItsTriggerFromTheDevCommandsEnvironment(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(dir, "env")
	parentFile := filepath.Join(dir, "parent")
	sup := &devserver.Supervisor{Command: []string{"sh", "-c",
		`ps -o args= -p $PPID > "$1"; env > "$0"`, envFile, parentFile}}
	if err := sup.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer sup.Stop()
	select {
	case <-sup.Done():
	case <-time.After(15 * time.Second):
		t.Fatal("the dev command never finished")
	}

	parent, _ := os.ReadFile(parentFile)
	self, _ := os.Executable()
	if !strings.Contains(string(parent), filepath.Base(self)) {
		t.Fatalf("the dev command's parent is %q, not the guard (%s) — the guard was never exercised", strings.TrimSpace(string(parent)), filepath.Base(self))
	}
	env, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(env), "\n") {
		if strings.HasPrefix(line, "CLUB_DEVSERVER_GUARD") {
			t.Fatalf("the dev command inherited %q — anything it runs that links devserver would turn into a guard", line)
		}
	}
}

func TestAStrayGuardVariableDoesNotHijackAClubRun(t *testing.T) {
	for _, value := range []string{"1", strings.Repeat("ab", 32)} {
		cmd := exec.Command(os.Args[0], "-test.run=^$")
		cmd.Env = append(os.Environ(), "CLUB_DEVSERVER_GUARD="+value)
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stdin = r
		out, err := cmd.CombinedOutput()
		r.Close()
		w.Close()
		if err != nil || !strings.Contains(string(out), "PASS") {
			t.Fatalf("with CLUB_DEVSERVER_GUARD=%s exported, the binary ran as a dev guard instead of itself: %v\n%s", value, err, out)
		}
	}
}
