package runtime

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/devserver"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/netbind"
	"github.com/nwylynko/clubhouse-cli/session"
)

const SharedEnvPath = ".club/runtime.env"

const ReseedSignal = "club:reseed"

var migrationPrefixes = []string{
	"migrations/",
	"prisma/migrations/",
	"drizzle/",
	"supabase/migrations/",
	"db/migrations/",
	"db/migrate/",
}

type Options struct {
	WorkDir    string
	MigrateCmd []string
	ReseedCmd  []string
	Dev        *devserver.Supervisor
	GitRun     func(ctx context.Context, dir string, args ...string) (string, error)
}

type Result struct {
	Migrated   bool
	Reseeded   bool
	EnvApplied bool
	Restarted  bool
}

type Reconciler struct {
	WorkDir    string
	MigrateCmd []string
	ReseedCmd  []string
	Dev        *devserver.Supervisor
	GitRun     func(ctx context.Context, dir string, args ...string) (string, error)
	Control    *controlplane.Client
	PIN        string
	Generation int

	SessionNetwork bool

	mu               sync.Mutex
	lastHEAD         string
	lastDev          string
	sessionDevURL    string
	sessionDevDirect string
	saidWrongBind    bool
	Migrations       int
	Reseeds          int
	EnvApplies       int
	Restarts         int
}

func (r *Reconciler) Name() string { return "runtime" }

func (r *Reconciler) Tick(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	gitRun := r.git()
	head, err := gitRun(ctx, r.WorkDir, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	head = strings.TrimSpace(head)
	if r.lastHEAD == "" {
		r.lastHEAD = head
		return nil
	}
	if head == r.lastHEAD {
		return nil
	}
	res, err := Reconcile(ctx, Options{
		WorkDir:    r.WorkDir,
		MigrateCmd: r.MigrateCmd,
		ReseedCmd:  r.ReseedCmd,
		Dev:        r.Dev,
		GitRun:     gitRun,
	}, r.lastHEAD, head)
	if err != nil {
		return err
	}
	r.lastHEAD = head
	r.account(res)
	r.announceDev(ctx)
	return nil
}

func (r *Reconciler) ReconcileFromTo(ctx context.Context, oldHEAD, newHEAD string) (*Result, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	oldHEAD = strings.TrimSpace(oldHEAD)
	newHEAD = strings.TrimSpace(newHEAD)
	if oldHEAD == "" || newHEAD == "" || oldHEAD == newHEAD {
		if newHEAD != "" {
			r.lastHEAD = newHEAD
		}
		return &Result{}, nil
	}
	res, err := Reconcile(ctx, Options{
		WorkDir:    r.WorkDir,
		MigrateCmd: r.MigrateCmd,
		ReseedCmd:  r.ReseedCmd,
		Dev:        r.Dev,
		GitRun:     r.git(),
	}, oldHEAD, newHEAD)
	r.lastHEAD = newHEAD
	if err != nil {
		return res, err
	}
	r.account(res)
	r.announceDev(ctx)
	return res, nil
}

func (r *Reconciler) DevURL() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastDev
}

func (r *Reconciler) AnnounceDev(ctx context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.announceDev(ctx)
}

func (r *Reconciler) SetSessionDev(url, direct string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sessionDevURL, r.sessionDevDirect = url, direct
}

func (r *Reconciler) SetGeneration(gen int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Generation = gen
}

func (r *Reconciler) account(res *Result) {
	if res == nil {
		return
	}
	if res.Migrated {
		r.Migrations++
	}
	if res.Reseeded {
		r.Reseeds++
	}
	if res.EnvApplied {
		r.EnvApplies++
	}
	if res.Restarted {
		r.Restarts++
	}
}

func (r *Reconciler) git() func(ctx context.Context, dir string, args ...string) (string, error) {
	if r.GitRun != nil {
		return r.GitRun
	}
	return sbGit.Output
}

func (r *Reconciler) announceDev(ctx context.Context) {
	if r.Control == nil || r.PIN == "" || r.Generation <= 0 {
		return
	}
	log := logx.New("runtime")
	port := r.sessionDevPort()
	if port <= 0 {
		return
	}
	host, err := netbind.AdvertiseHostMode("")
	if err != nil || host == "" {
		host = "127.0.0.1"
	}
	u := fmt.Sprintf("http://%s:%d", host, port)
	supervised := r.Dev == nil || (r.Dev.Running() && !r.Dev.WaitingForPort())
	if !supervised || !LocalPortListening(port) {
		r.diagnoseWrongBind(log, port)
		if r.lastDev != "" {
			_ = r.Control.ClearEndpoint(ctx, r.PIN, controlplane.EndpointDev, r.Generation)
			_ = r.Control.ClearEndpoint(ctx, r.PIN, controlplane.EndpointDemo, r.Generation)
			r.lastDev = ""
		}
		return
	}
	r.saidWrongBind = false
	_ = session.PublishSessionDev(r.PIN, port, "")
	r.lastDev = u
	devURL := u
	if r.sessionDevURL != "" {
		devURL = r.sessionDevURL
	}
	if r.SessionNetwork && r.sessionDevURL == "" {
		log.Debugf("dev is running on :%d but not on the session network yet — not publishing this machine's own address", port)
	} else {
		r.Control.PutEndpointBestEffort(ctx, r.PIN, controlplane.EndpointDev, controlplane.EndpointPut{
			URL: devURL, Direct: r.sessionDevDirect, Host: host, Port: port, Generation: r.Generation, Source: "runtime",
		})
	}
	r.Control.PutEndpointBestEffort(ctx, r.PIN, controlplane.EndpointDemo, controlplane.EndpointPut{
		URL: u, Generation: r.Generation, Source: "runtime",
	})
}

func (r *Reconciler) diagnoseWrongBind(log *logx.Logger, expect int) {
	if r.saidWrongBind || r.Dev == nil || !r.Dev.Running() || r.Dev.Logs == nil {
		return
	}
	other := listenPortClaimedInLogs(r.Dev.Logs.String(), expect)
	if other <= 0 {
		return
	}
	r.saidWrongBind = true
	note := WrongBindNote(other, expect)
	log.Warnf("%s", note)
	r.Dev.Logs.WriteLine(devserver.StreamClub, devserver.PhaseDev, "club: "+note)
	_ = session.PublishSessionDev(r.PIN, expect, note)
}

func WrongBindNote(bound, want int) string {
	return fmt.Sprintf("the session's dev server ignored PORT=%d and is listening on port %d, so the session site does not serve it "+
		"(and never serves whatever else is on %d). The dev command must read the port from PORT and default to %d only when it is unset — "+
		"Vite: server: { port: Number(process.env.PORT) || %d, strictPort: true }",
		want, bound, bound, devserver.DefaultPort, devserver.DefaultPort)
}

func (r *Reconciler) sessionDevPort() int {
	if r.Dev != nil {
		return r.Dev.Port()
	}
	port, _ := LocalDevPort(r.WorkDir)
	return port
}

func listenPortClaimedInLogs(logs string, expect int) int {
	for _, line := range strings.Split(logs, "\n") {
		lower := strings.ToLower(line)
		if !strings.Contains(lower, "localhost:") && !strings.Contains(lower, "127.0.0.1:") &&
			!strings.Contains(lower, "0.0.0.0:") && !strings.Contains(lower, "listening on") {
			continue
		}
		for _, tok := range []string{"localhost:", "127.0.0.1:", "0.0.0.0:"} {
			i := strings.Index(lower, tok)
			if i < 0 {
				continue
			}
			rest := lower[i+len(tok):]
			n := 0
			for _, c := range rest {
				if c < '0' || c > '9' {
					break
				}
				n = n*10 + int(c-'0')
				if n > 65535 {
					n = 0
					break
				}
			}
			if n > 0 && n != expect {
				return n
			}
		}
	}
	return 0
}

const DevPort = devserver.DefaultPort

func LocalDevPort(workDir string) (int, string) {
	_ = workDir
	return devserver.ResolveLocalPort()
}

func LocalPortListening(port int) bool {
	if port <= 0 {
		return false
	}
	c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 200*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

func Reconcile(ctx context.Context, opt Options, oldHEAD, newHEAD string) (*Result, error) {
	res := &Result{}
	if opt.WorkDir == "" || oldHEAD == "" || newHEAD == "" || oldHEAD == newHEAD {
		return res, nil
	}
	gitRun := opt.GitRun
	if gitRun == nil {
		gitRun = sbGit.Output
	}
	changed, err := changedFiles(ctx, opt.WorkDir, oldHEAD, newHEAD, gitRun)
	if err != nil {
		return res, err
	}

	needRestart := false

	if migrationChanged(changed) {
		cmd := opt.MigrateCmd
		if len(cmd) == 0 {
			cmd = detectMigrate(opt.WorkDir)
		}
		if len(cmd) > 0 {
			if err := runCmd(ctx, opt.WorkDir, cmd); err != nil {
				logFailure(opt.Dev, "migrate", err)
				return res, fmt.Errorf("migrate: %w", err)
			}
			res.Migrated = true
			needRestart = true
		}
	}

	if contains(changed, SharedEnvPath) {
		changedEnv, err := materializeEnv(opt.WorkDir)
		if err != nil {
			return res, err
		}
		if changedEnv {
			res.EnvApplied = true
			needRestart = true
		}
	}

	if reseedRequested(ctx, opt.WorkDir, oldHEAD, newHEAD, gitRun) {
		cmd := opt.ReseedCmd
		if len(cmd) == 0 {
			cmd = detectReseed(opt.WorkDir)
		}
		if len(cmd) > 0 {
			if err := runCmd(ctx, opt.WorkDir, cmd); err != nil {
				logFailure(opt.Dev, "reseed", err)
				return res, fmt.Errorf("reseed: %w", err)
			}
			res.Reseeded = true
			needRestart = true
		}
	}

	if needRestart && opt.Dev != nil {
		if err := opt.Dev.Reload(ctx); err != nil {
			return res, err
		}
		res.Restarted = true
	}
	return res, nil
}

func changedFiles(ctx context.Context, dir, oldH, newH string, gitRun func(context.Context, string, ...string) (string, error)) ([]string, error) {
	out, err := gitRun(ctx, dir, "diff", "--name-only", oldH, newH)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			paths = append(paths, line)
		}
	}
	return paths, nil
}

func migrationChanged(paths []string) bool {
	for _, p := range paths {
		p = filepath.ToSlash(p)
		for _, prefix := range migrationPrefixes {
			if strings.HasPrefix(p, prefix) {
				return true
			}
		}
		if strings.HasSuffix(p, ".sql") && strings.Contains(p, "migrat") {
			return true
		}
	}
	return false
}

func contains(paths []string, want string) bool {
	want = filepath.ToSlash(want)
	for _, p := range paths {
		if filepath.ToSlash(p) == want {
			return true
		}
	}
	return false
}

func reseedRequested(ctx context.Context, dir, oldH, newH string, gitRun func(context.Context, string, ...string) (string, error)) bool {
	out, err := gitRun(ctx, dir, "log", "--format=%B", oldH+".."+newH)
	if err != nil {
		return false
	}
	return strings.Contains(out, ReseedSignal)
}

func materializeEnv(workDir string) (bool, error) {
	src := filepath.Join(workDir, SharedEnvPath)
	body, err := os.ReadFile(src)
	if err != nil {
		return false, err
	}
	dst := filepath.Join(workDir, ".env")
	if cur, err := os.ReadFile(dst); err == nil && bytes.Equal(cur, body) {
		return false, nil
	}
	return true, os.WriteFile(dst, body, 0o644)
}

func logFailure(dev *devserver.Supervisor, what string, err error) {
	if dev != nil && dev.Logs != nil {
		fmt.Fprintf(dev.Logs, "ERROR: club runtime %s failed: %v\n", what, err)
	}
}

func detectMigrate(workDir string) []string {
	if exists(workDir, ".club/migrate") {
		return []string{filepath.Join(workDir, ".club/migrate")}
	}
	if exists(workDir, "package.json") {
		b, _ := os.ReadFile(filepath.Join(workDir, "package.json"))
		s := string(b)
		if strings.Contains(s, `"migrate"`) {
			return []string{"npm", "run", "migrate"}
		}
		if exists(workDir, "prisma") {
			return []string{"npx", "prisma", "migrate", "deploy"}
		}
	}
	if exists(workDir, "manage.py") {
		return []string{"python", "manage.py", "migrate"}
	}
	return nil
}

func detectReseed(workDir string) []string {
	if exists(workDir, ".club/reseed") {
		return []string{filepath.Join(workDir, ".club/reseed")}
	}
	if exists(workDir, "package.json") {
		b, _ := os.ReadFile(filepath.Join(workDir, "package.json"))
		if strings.Contains(string(b), `"seed"`) {
			return []string{"npm", "run", "seed"}
		}
	}
	return nil
}

func exists(dir, name string) bool {
	_, err := os.Stat(filepath.Join(dir, name))
	return err == nil
}

func runCmd(ctx context.Context, dir string, cmd []string) error {
	args, env, _ := devserver.InSandbox(ctx, dir, cmd, os.Environ())
	c := exec.CommandContext(ctx, args[0], args[1:]...)
	c.Dir = dir
	c.Env = env
	out, err := c.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %w\n%s", cmd, err, out)
	}
	return nil
}
