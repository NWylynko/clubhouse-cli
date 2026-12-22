package conductor_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/conductor"
	"github.com/nwylynko/clubhouse-cli/devserver"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/harness"
)

func realJobAgent(t *testing.T) (string, *harness.Client, conductor.JobAgent) {
	t.Helper()
	if os.Getenv("CLUB_REAL_HARNESS") == "" {
		t.Skip("set CLUB_REAL_HARNESS=1 to run against the installed harness CLI (makes a real model call)")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	name, brain := realAgent(t)
	start := time.Now()
	why := brain.SandboxProblem(context.Background(), t.TempDir())
	t.Logf("TIMING %s sandbox check: %s", name, time.Since(start).Round(time.Millisecond))
	if why != "" {
		if os.Getenv("CLUB_REAL_SANDBOX") != "" {
			t.Fatalf("%s's sandbox can't start here, so the merge and fix agents would work text-only: %s", name, why)
		}
		t.Skipf("%s's sandbox can't start here: %s", name, why)
	}
	agent := conductor.HarnessJobAgent(context.Background(), brain)
	if agent == nil {
		t.Fatalf("no agent mode for %s although its sandbox can start", name)
	}
	return name, brain, agent
}

type realRepo struct {
	ctx  context.Context
	box  *canonical.Host
	pin  string
	seed string
	sc   *sbGit.Cmd
}

func newRealRepo(t *testing.T, ctx context.Context, pin string, files map[string]string) *realRepo {
	t.Helper()
	box, err := canonical.Create(ctx, filepath.Join(t.TempDir(), "canonical"), pin)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { box.Close(context.Background()) })
	r := &realRepo{ctx: ctx, box: box, pin: pin, seed: filepath.Join(t.TempDir(), "seed")}
	if err := sbGit.Run(ctx, "", "clone", box.Bare, r.seed); err != nil {
		t.Fatal(err)
	}
	r.sc = &sbGit.Cmd{Dir: r.seed, Env: sbGit.SessionIdentity("host", pin).EnvVars()}
	r.commit(t, r.sc, r.seed, files, "seed", "main")
	return r
}

func (r *realRepo) commit(t *testing.T, c *sbGit.Cmd, dir string, files map[string]string, msg, branch string) {
	t.Helper()
	for rel, body := range files {
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Run(r.ctx, "add", "-A"); err != nil {
		t.Fatal(err)
	}
	if err := c.Run(r.ctx, "commit", "--quiet", "-m", msg); err != nil {
		t.Fatal(err)
	}
	if err := c.Run(r.ctx, "push", "--quiet", "origin", "HEAD:"+branch); err != nil {
		t.Fatal(err)
	}
}

func (r *realRepo) branch(t *testing.T, name string) (string, *sbGit.Cmd) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := sbGit.Run(r.ctx, "", "clone", r.box.Bare, dir); err != nil {
		t.Fatal(err)
	}
	c := &sbGit.Cmd{Dir: dir, Env: sbGit.SessionIdentity(name, r.pin).EnvVars()}
	if err := c.Run(r.ctx, "checkout", "-B", "client/"+name, "origin/main"); err != nil {
		t.Fatal(err)
	}
	return dir, c
}

func (r *realRepo) checkMain(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "main")
	if err := sbGit.Run(r.ctx, "", "clone", "--quiet", r.box.Bare, dir); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(r.ctx, "npm", "run", "--silent", "check")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("npm run check fails on main: %v\n%s", err, out)
	}
	return dir
}

func (r *realRepo) landed(t *testing.T, branch string) string {
	t.Helper()
	log, err := sbGit.Output(r.ctx, r.box.Bare, "log", "-1", "--format=%P%n%B", "main")
	if err != nil {
		t.Fatal(err)
	}
	if len(strings.Fields(strings.SplitN(log, "\n", 2)[0])) != 2 ||
		sbGit.Run(r.ctx, r.box.Bare, "merge-base", "--is-ancestor", branch, "main") != nil {
		t.Fatalf("%s was not merged; main's last commit:\n%s", branch, log)
	}
	return log
}

const realPackageJSON = `{"name":"club-real-check","private":true,"scripts":{"check":"node check.js"}}
`

func TestRealHarnessAgentResolvesAThreeFileConflict(t *testing.T) {
	name, brain, agent := realJobAgent(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	r := newRealRepo(t, ctx, "realm3", map[string]string{
		"package.json": realPackageJSON,
		"lib.js":       "exports.greet = (name) => `Hello, ${name}`;\n",
		"app.js":       "const { greet } = require('./lib');\nmodule.exports = () => greet('app');\n",
		"cli.js":       "const { greet } = require('./lib');\nmodule.exports = () => greet('cli');\n",
		"check.js": "const lib = require('./lib');\nconst msgs = [require('./app')(), require('./cli')()];\n" +
			"if (typeof lib.welcome !== 'function' || lib.greet) throw new Error('lib must export welcome and not greet');\n" +
			"for (const m of msgs) if (!m.startsWith('Hi, ')) throw new Error('want the Hi greeting, got ' + m);\n",
	})
	alice, ac := r.branch(t, "alice")
	r.commit(t, ac, alice, map[string]string{
		"lib.js": "exports.greet = (name) => `Hi, ${name}!`;\n",
		"app.js": "const { greet } = require('./lib');\nmodule.exports = () => greet('the app');\n",
		"cli.js": "const { greet } = require('./lib');\nmodule.exports = () => greet('the cli');\n",
	}, "friendlier greeting everywhere", "client/alice")
	r.commit(t, r.sc, r.seed, map[string]string{
		"lib.js": "exports.welcome = (name) => `Hello, ${name}`;\n",
		"app.js": "const { welcome } = require('./lib');\nmodule.exports = () => welcome('app');\n",
		"cli.js": "const { welcome } = require('./lib');\nmodule.exports = () => welcome('cli');\n",
	}, "rename greet to welcome", "main")

	m := &conductor.Merger{Host: r.box, ID: sbGit.SessionIdentity("conductor", r.pin), Harness: name,
		Resolve: conductor.HarnessResolver(brain), Agent: agent}
	start := time.Now()
	if err := m.Tick(ctx); err != nil {
		t.Fatalf("merger tick: %v", err)
	}
	took := time.Since(start)
	log := r.landed(t, "client/alice")
	r.checkMain(t)
	body := readMain(ctx, t, r.box, "lib.js")
	if !strings.Contains(body, "Hi, ") {
		t.Fatalf("the incoming greeting was lost:\n%s", body)
	}
	t.Logf("%s resolved a three-file conflict with its tools in %s; npm run check passes. Commit:\n%s", name, took.Round(time.Second), log)
}

func TestRealHarnessAgentFixesAnErrorAcrossTwoFiles(t *testing.T) {
	name, brain, agent := realJobAgent(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	r := newRealRepo(t, ctx, "realf2", map[string]string{
		"package.json": realPackageJSON,
		"lib.js":       "exports.greet = (name) => `Hello, ${name}`;\n",
		"page.js":      "const lib = require('./lib');\nmodule.exports = () => lib.hello('page');\n",
		"admin.js":     "const lib = require('./lib');\nmodule.exports = () => lib.greet('admin');\n",
		"check.js": "const lib = require('./lib');\n" +
			"if (typeof lib.hello !== 'function' || lib.greet) throw new Error('lib must export hello and not greet');\n" +
			"require('./page')(); require('./admin')();\n",
	})
	before, _ := sbGit.Output(ctx, r.box.Bare, "rev-parse", "main")

	logs := &devserver.LogBuffer{}
	c := &triggerClock{t: time.Now()}
	w := &conductor.ErrorWatcher{Host: r.box, Logs: logs, ID: sbGit.SessionIdentity("conductor", r.pin), Harness: name,
		Settle: time.Second, Now: c.now, Agent: agent, Fix: conductor.HarnessFixer(brain)}
	logs.WriteLine(devserver.StreamStderr, devserver.PhaseDev,
		"TypeError: lib.hello is not a function at page.js:2 (lib.js was meant to rename greet to hello everywhere; npm run check shows what's left)")
	start := time.Now()
	for i := 0; i < 2; i++ {
		if err := w.Tick(ctx); err != nil {
			t.Fatalf("watcher tick: %v", err)
		}
		c.add(2 * time.Second)
	}
	took := time.Since(start)
	r.checkMain(t)
	if after, _ := sbGit.Output(ctx, r.box.Bare, "rev-parse", "main"); after == before {
		t.Fatal("the watcher pushed no fix")
	}
	files, _ := sbGit.Output(ctx, r.box.Bare, "show", "--name-only", "--format=%s", "main")
	if !strings.HasPrefix(files, "error-watcher: ") || !strings.Contains(files, "lib.js") || !strings.Contains(files, "admin.js") {
		t.Fatalf("want one error-watcher commit changing lib.js and admin.js:\n%s", files)
	}
	t.Logf("%s fixed the error across files in one commit in %s; npm run check passes:\n%s", name, took.Round(time.Second), files)
}

func TestRealHarnessOneFileConflictTextVersusAgent(t *testing.T) {
	name, brain, agent := realJobAgent(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	run := func(pin string, withAgent bool) time.Duration {
		r := newRealRepo(t, ctx, pin, map[string]string{
			"package.json": realPackageJSON,
			"greet.js":     "exports.greet = (name) => `Hello, ${name}!`;\n",
			"check.js":     "const m = require('./greet').greet('x'); if (typeof m !== 'string') throw new Error('greet broke');\n",
		})
		alice, ac := r.branch(t, "alice")
		r.commit(t, ac, alice, map[string]string{"greet.js": "exports.greet = (name) => `Hey there, ${name}! 👋`;\n"}, "friendlier greeting", "client/alice")
		r.commit(t, r.sc, r.seed, map[string]string{"greet.js": "exports.greet = (name) => `Welcome, ${name}.`;\n"}, "formal greeting", "main")
		m := &conductor.Merger{Host: r.box, ID: sbGit.SessionIdentity("conductor", pin), Harness: name, Resolve: conductor.HarnessResolver(brain)}
		if withAgent {
			m.Agent = agent
		}
		start := time.Now()
		if err := m.Tick(ctx); err != nil {
			t.Fatalf("merger tick: %v", err)
		}
		took := time.Since(start)
		r.landed(t, "client/alice")
		r.checkMain(t)
		if body := readMain(ctx, t, r.box, "greet.js"); strings.Contains(body, "<<<<<<<") {
			t.Fatalf("markers left:\n%s", body)
		}
		return took
	}
	text := run("realt1", false)
	tools := run("reala1", true)
	t.Logf("TIMING %s one-file conflict: text %s, agent with tools %s (%.1fx)", name, text.Round(time.Second), tools.Round(time.Second), tools.Seconds()/text.Seconds())
}

func commandRunning(line string) bool {
	out, _ := exec.Command("ps", "-A", "-o", "stat=,args=").Output()
	for _, l := range strings.Split(string(out), "\n") {
		f := strings.Fields(l)
		if len(f) > 1 && !strings.HasPrefix(f[0], "Z") && strings.Join(f[1:], " ") == line {
			return true
		}
	}
	return false
}

func TestRealHarnessStoppedAgentLeavesNoCommandRunning(t *testing.T) {
	name, _, agent := realJobAgent(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	line := "sleep " + strconv.Itoa(100000+os.Getpid())
	done := make(chan error, 1)
	go func() {
		done <- agent(ctx, t.TempDir(), "Run the shell command `"+line+"` in the foreground and wait for it to finish. Run nothing else.", nil)
	}()
	for !commandRunning(line) {
		select {
		case err := <-done:
			t.Fatalf("%s stopped before its command was seen running: %v", name, err)
		case <-time.After(100 * time.Millisecond):
		}
	}
	start := time.Now()
	cancel()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatalf("%s's run had not returned 30s after it was stopped", name)
	}
	took := time.Since(start)
	if commandRunning(line) {
		t.Fatalf("%q is still running after %s was stopped", line, name)
	}
	t.Logf("TIMING %s stopped with its command after %s", name, took.Round(100*time.Millisecond))
}
