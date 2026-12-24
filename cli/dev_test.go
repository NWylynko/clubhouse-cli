package cli

import (
	"bytes"
	"context"
	"io"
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
	"github.com/nwylynko/clubhouse-cli/sandbox"
	"github.com/nwylynko/clubhouse-cli/session"
)

func TestClubDevOnAProjectWithNoDevServerSaysHowToCheckItInstead(t *testing.T) {
	savedSessionWithWorkTree(t, "gdv123", map[string]string{"project.godot": "config_version=5\n"})
	code, out, errb := run("dev", "--pin", "gdv123")
	if code != 0 {
		t.Fatalf("club dev with no dev server exited %d\nstdout:\n%s\nstderr:\n%s", code, out, errb)
	}
	if !strings.Contains(errb, "no dev server") || !strings.Contains(errb, "the way the project runs") || strings.Contains(out, "http://") {
		t.Fatalf("club dev with no dev server should say how to check it instead:\nstdout:\n%s\nstderr:\n%s", out, errb)
	}
}

func TestClubDevTakesOnlySandboxOffAndNeverRemembersIt(t *testing.T) {
	savedSessionWithWorkTree(t, "sbx123", map[string]string{"project.godot": "config_version=5\n"})
	t.Setenv(sandbox.EnvVar, "")
	if code, _, errb := run("dev", "--pin", "sbx123", "--sandbox", "install"); code == 0 || !strings.Contains(errb, "--sandbox off") {
		t.Fatalf("club dev --sandbox install should be refused, got %d: %s", code, errb)
	}
	if code, out, errb := run("dev", "--pin", "sbx123", "--sandbox", "off"); code != 0 {
		t.Fatalf("club dev --sandbox off exited %d:\n%s%s", code, out, errb)
	}
	if c := sandbox.Remembered(os.Getenv("CLUB_HOME")); c != sandbox.NoChoice {
		t.Fatalf("club dev --sandbox off was remembered for the machine: %v", c)
	}
}

func TestDevSetupIsHiddenAndPointsAtClubDev(t *testing.T) {
	_, help, _ := run("--help")
	if strings.Contains(help, "dev-setup") || !strings.Contains(help, "  dev ") {
		t.Fatalf("help should list dev and not dev-setup:\n%s", help)
	}
	savedSessionWithWorkTree(t, "dsp123", map[string]string{"package.json": `{"scripts":{"dev":"vite"}}`})
	if _, out, _ := run("dev-setup", "--pin", "dsp123"); !strings.HasPrefix(out, "`club dev` runs this for you") {
		t.Fatalf("club dev-setup should start by pointing at club dev:\n%s", out)
	}
}

const ctrlCInPty = `import os, pty, select, signal, sys, time
pid, fd = pty.fork()
if pid == 0:
    signal.signal(signal.SIGHUP, signal.SIG_DFL) # nohup leaves it ignored
    os.execv(sys.argv[1], sys.argv[1:-1])
out, start, sent = b"", time.time(), False
while time.time() - start < 40:
    r, _, _ = select.select([fd], [], [], 0.2)
    if r:
        try:
            chunk = os.read(fd, 4096)
        except OSError:
            chunk = b""
        out += chunk
    if not sent and os.path.exists(sys.argv[-1]):
        time.sleep(0.5)
        if os.environ.get("CLUB_TEST_HANGUP") == "1":
            os.close(fd)
            fd = os.open(os.devnull, os.O_RDONLY)
        else:
            os.write(fd, b"\x03")
        sent = True
    done, status = os.waitpid(pid, os.WNOHANG)
    if done:
        sys.stdout.write(out.decode(errors="replace"))
        sys.stdout.write("\nexit=%d\n" % os.waitstatus_to_exitcode(status))
        sys.exit(0)
sys.stdout.write(out.decode(errors="replace") + "\nstill running\n")
`

func TestCtrlCInATerminalStopsClubDevAndItsDevServer(t *testing.T) {
	stopClubDevInATerminal(t, false)
}

func TestClosingTheTerminalStopsClubDevAndItsDevServer(t *testing.T) {
	stopClubDevInATerminal(t, true)
}

func stopClubDevInATerminal(t *testing.T, hangup bool) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3 to give the test a terminal")
	}
	savedSessionWithWorkTree(t, "ctc123", map[string]string{
		"package.json": `{"scripts":{}}`,
		"node_modules": "",
	})
	work := session.ForPin("ctc123").Work
	pidFile := filepath.Join(filepath.Dir(work), "dev.pid")
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Remove(filepath.Join(work, "node_modules")))
	must(os.MkdirAll(filepath.Join(work, "node_modules"), 0o755))
	must(os.MkdirAll(filepath.Join(work, ".club"), 0o755))
	must(os.WriteFile(filepath.Join(work, ".club", "run.json"),
		[]byte(`{"install": "true", "dev": "echo $$ > ../dev.pid.tmp && mv ../dev.pid.tmp ../dev.pid && exec sleep 300"}`), 0o644))

	cmd := exec.Command(python, "-I", "-c", ctrlCInPty, os.Args[0], "dev", "--pin", "ctc123", pidFile)
	cmd.Env = append(os.Environ(), asClubEnv+"=1")
	if hangup {
		cmd.Env = append(cmd.Env, "CLUB_TEST_HANGUP=1")
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(string(out), "exit=0") {
		t.Fatalf("stopping club dev should exit 0:\n%s", out)
	}
	if !hangup && !strings.Contains(string(out), "without the sandbox, from your work tree") {
		t.Fatalf("with CLUB_SANDBOX=off club dev should say it starts without the sandbox:\n%s", out)
	}
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("the dev server never started:\n%s", out)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	deadline := time.Now().Add(10 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("club dev stopped but its dev server %d still runs:\n%s", pid, out)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestClubDevInstallsOnlyWhenTheDependenciesChanged(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(work, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	installs := func() int {
		b, _ := os.ReadFile(filepath.Join(root, "count"))
		return strings.Count(string(b), "x")
	}
	install := []string{"sh", "-c", `echo x >> ../count && echo '{"lockfileVersion":3}' > package-lock.json`}
	start := func(want int, why string) {
		t.Helper()
		var out strings.Builder
		if err := installForDev(context.Background(), &out, root, work, install); err != nil {
			t.Fatal(err)
		}
		if got := installs(); got != want {
			t.Fatalf("%s: %d installs, want %d\n%s", why, got, want, out.String())
		}
	}

	write("package.json", `{"name":"app","scripts":{"dev":"vite"}}`)
	start(1, "the first start")
	start(1, "a start after an install that wrote the lockfile, with no node_modules and no dependencies")
	write("package.json", `{"name":"app","dependencies":{"left-pad":"1.3.0"}}`)
	start(2, "a dependency added to package.json by hand")
	if err := os.MkdirAll(filepath.Join(work, "node_modules"), 0o755); err != nil {
		t.Fatal(err)
	}
	write("package.json", "{\n  \"name\": \"app\",\n  \"version\": \"2.0.0\",\n  \"dependencies\": { \"left-pad\": \"1.3.0\" }\n}\n")
	start(2, "package.json reformatted, with a new version but the same dependencies")
	if err := os.RemoveAll(filepath.Join(work, "node_modules")); err != nil {
		t.Fatal(err)
	}
	start(3, "node_modules deleted")
	write("package-lock.json", `{"lockfileVersion":3,"pulled":true}`)
	start(4, "a lockfile changed by a pull")
}

func TestClubDevSkipsAPortThatIsBusyOnlyOnIPv6(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	probe, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skipf("no IPv6 loopback on this machine: %v", err)
	}
	_ = probe.Close()
	if ln, err := net.Listen("tcp", "[::1]:"+strconv.Itoa(devserver.DefaultPort)); err == nil { // devport:onpurpose
		defer ln.Close()
	}
	port, release, err := claimDevPort(context.Background(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if port == devserver.DefaultPort {
		t.Fatalf("club dev took port %d while another server has it on [::1]", port)
	}
}

func TestClubDevSaysSoOnceWhenNoPortTurnsUpAndKeepsRunning(t *testing.T) {
	old := noPortNotice
	noPortNotice = 300 * time.Millisecond
	t.Cleanup(func() { noPortNotice = old })
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	port, err := devserver.PickSessionPort()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	sup := &devserver.Supervisor{WorkDir: t.TempDir(), Command: []string{"sleep", "30"}, FixedPort: port}
	if err := sup.Start(ctx); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if err := watchDev(ctx, &out, sup, port); err != nil {
		t.Fatalf("club dev stopped with %v:\n%s", err, &out)
	}
	if ran := time.Since(started); ran < 1900*time.Millisecond {
		t.Errorf("club dev stopped after %s instead of waiting for Ctrl+C:\n%s", ran, &out)
	}
	if n := strings.Count(out.String(), "no port"); n != 1 || strings.Count(out.String(), "\n") != 1 {
		t.Errorf("want one line saying no port was found:\n%s", &out)
	}
}
