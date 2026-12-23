package devserver_test

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/devserver"
	"github.com/nwylynko/clubhouse-cli/internal/testhome"
)

const (
	modeEnv    = "CLUB_DEVTEST_MODE"
	portEnv    = "CLUB_DEVTEST_PORT"
	pidfileEnv = "CLUB_DEVTEST_PIDFILE"
)

func TestMain(m *testing.M) {
	switch os.Getenv(modeEnv) {
	case "listen":
		listen()
	case "club":
		fakeClub()
	case "install":
		foregroundInstall()
	case "ttyinstall":
		ttyInstall()
	case "ttydev":
		ttyDev()
	}
	testhome.Main(m)
}

func listen() {
	ln, err := net.Listen("tcp", "127.0.0.1:"+os.Getenv("PORT"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "listen:", err)
		os.Exit(3)
	}
	if f := os.Getenv(pidfileEnv); f != "" {
		_ = os.WriteFile(f, []byte(strconv.Itoa(os.Getpid())), 0o644)
	}
	for {
		c, err := ln.Accept()
		if err != nil {
			os.Exit(0)
		}
		c.Close()
	}
}

func fakeClub() {
	port, _ := strconv.Atoi(os.Getenv(portEnv))
	devserver.SetTestLocalPort(port)
	os.Setenv(modeEnv, "listen")
	sup := &devserver.Supervisor{Command: npmLike()}
	if err := sup.Start(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, "start:", err)
		os.Exit(4)
	}
	select {}
}

func npmLike() []string {
	self, _ := os.Executable()
	return []string{"sh", "-c", `"$0" & wait`, self}
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func accepting(port int) bool {
	c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 200*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

func waitUntil(d time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return cond()
}

func killListenerAfter(t *testing.T, pidfile string) {
	t.Cleanup(func() {
		b, err := os.ReadFile(pidfile)
		if err != nil {
			return
		}
		if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid > 1 {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
}

func TestTheDevServerDiesWithTheClubThatSupervisedIt(t *testing.T) {
	port := freePort(t)
	pidfile := filepath.Join(t.TempDir(), "listener.pid")
	killListenerAfter(t, pidfile)

	club := exec.Command(os.Args[0], "-test.run=^$")
	club.Env = append(os.Environ(), modeEnv+"=club", portEnv+"="+strconv.Itoa(port), pidfileEnv+"="+pidfile)
	club.Stderr = os.Stderr
	if err := club.Start(); err != nil {
		t.Fatal(err)
	}
	if !waitUntil(15*time.Second, func() bool { return accepting(port) }) {
		_ = club.Process.Kill()
		t.Fatal("fixture: the supervised dev server never listened")
	}

	if err := club.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_ = club.Wait()

	if !waitUntil(10*time.Second, func() bool { return !accepting(port) }) {
		t.Fatalf("club was kill -9'd and its dev server is still listening on :%d — an orphan that holds the port the next dev holder needs", port)
	}
}

func TestStopTakesDownTheWholeDevProcessTree(t *testing.T) {
	port := freePort(t)
	restore := devserver.SetTestLocalPort(port)
	defer restore()
	pidfile := filepath.Join(t.TempDir(), "listener.pid")
	killListenerAfter(t, pidfile)
	t.Setenv(modeEnv, "listen")
	t.Setenv(pidfileEnv, pidfile)

	sup := &devserver.Supervisor{Command: npmLike()}
	if err := sup.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !waitUntil(15*time.Second, func() bool { return accepting(port) }) {
		_ = sup.Stop()
		t.Fatal("fixture: the supervised dev server never listened")
	}
	_ = sup.Stop()
	if !waitUntil(10*time.Second, func() bool { return !accepting(port) }) {
		t.Fatalf("Stop returned but the dev server's child still listens on :%d", port)
	}
}

func TestAPortHeldByAnotherProcessIsWaitedOutNotGivenUpOn(t *testing.T) {
	port := freePort(t)
	restore := devserver.SetTestLocalPort(port)
	defer restore()
	pidfile := filepath.Join(t.TempDir(), "listener.pid")
	killListenerAfter(t, pidfile)
	t.Setenv(modeEnv, "listen")
	t.Setenv(pidfileEnv, pidfile)

	squatter, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	defer squatter.Close()

	ctx := context.Background()
	sup := &devserver.Supervisor{Command: npmLike()}
	defer sup.Stop()
	if err := sup.Start(ctx); err != nil {
		t.Fatal(err)
	}
	keepDevPublished := func() error {
		if sup.Running() || !sup.NeedsRestart() {
			return nil
		}
		return sup.Restart(ctx)
	}
	for range 12 {
		if err := keepDevPublished(); err != nil {
			t.Fatalf("while another process held :%d the supervisor gave up: %v — once it frees, nothing would ever start dev", port, err)
		}
		waitUntil(500*time.Millisecond, func() bool { return !sup.Running() })
	}

	squatter.Close()
	started := waitUntil(15*time.Second, func() bool {
		if err := keepDevPublished(); err != nil {
			t.Fatalf("after the port freed: %v", err)
		}
		_, err := os.Stat(pidfile)
		return err == nil && accepting(port)
	})
	if !started {
		t.Fatalf("the port freed but the supervisor never started the dev server on :%d", port)
	}
}
