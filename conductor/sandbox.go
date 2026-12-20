package conductor

import (
	"context"
	"os"
	"runtime"
	"sync"

	"github.com/nwylynko/clubhouse-cli/harness"
	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/sandbox"
	"github.com/nwylynko/clubhouse-cli/session"
)

type noteSet struct {
	mu   sync.Mutex
	seen map[string]bool
}

func (n *noteSet) first(key string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.seen[key] {
		return false
	}
	if n.seen == nil {
		n.seen = map[string]bool{}
	}
	n.seen[key] = true
	return true
}

func (n *noteSet) reset() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.seen = nil
}

var (
	sandboxNotes = &noteSet{}
	sandboxLog   = logx.New("conductor")
	sandboxGOOS  = runtime.GOOS
)

func sandboxed(c *harness.Client, scaffold bool) *harness.Client {
	if c == nil || c.Wrap != nil || (c.Name != harness.Claude && c.Name != harness.Grok) {
		return c
	}
	cp := *c
	name := c.Name
	cp.Wrap = func(bin string, args []string, dir string) (string, []string) {
		return inSandbox(name, bin, args, dir, scaffold)
	}
	return &cp
}

func inSandbox(name harness.Name, bin string, args []string, dir string, scaffold bool) (string, []string) {
	if sandbox.Off() {
		return bin, args
	}
	clubHome := session.Home()
	if sandboxGOOS != "linux" {
		if name == harness.Claude && sandbox.Locate(clubHome) != "" && sandboxNotes.first("unverified-os\x00"+sandboxGOOS) {
			sandboxLog.Warnf("srt on %s isn't verified yet: the conductor runs claude without a sandbox", osName(sandboxGOOS))
		}
		return bin, args
	}
	st := sandbox.Detect(context.Background(), clubHome)
	if st.Srt == "" {
		return bin, args
	}
	if !st.Usable {
		if sandboxNotes.first("unusable\x00" + st.Srt) {
			sandboxLog.Warnf("srt at %s cannot sandbox on this machine (%s): the conductor's %s runs without a sandbox", st.Srt, st.Reason, name)
		}
		return bin, args
	}
	if name != harness.Claude {
		if sandboxNotes.first("uncovered\x00" + string(name)) {
			sandboxLog.Warnf("srt does not cover %s yet: the conductor runs %s without a sandbox", name, name)
		}
		return bin, args
	}
	if v := sandbox.ClaudeCustomEndpoint(); v != "" {
		if sandboxNotes.first("endpoint\x00" + v) {
			sandboxLog.Warnf("%s is set, and srt's allow-list for claude only covers Anthropic's own hosts: the conductor runs claude without a sandbox", v)
		}
		return bin, args
	}
	if dir == "" {
		dir, _ = os.Getwd()
	}
	home, _ := os.UserHomeDir()
	spec := sandbox.Spec{
		Srt: st.Srt, Home: home, ClubHome: clubHome, RunDir: dir,
		ConfigDir: sandbox.ClaudeConfigDir(home), TempDirs: sandbox.TempDirs(), Scaffold: scaffold,
	}
	wbin, wargs, err := sandbox.Wrap(spec, sandbox.ClaudeSettings(spec), bin, args)
	if err != nil {
		if sandboxNotes.first("wrap\x00" + err.Error()) {
			sandboxLog.Warnf("cannot sandbox claude: %v. The conductor runs it without a sandbox", err)
		}
		return bin, args
	}
	if sandboxNotes.first("wrapped\x00" + st.Srt) {
		sandboxLog.Infof("the conductor runs claude under srt (%s)", st.Srt)
	}
	return wbin, wargs
}

func osName(goos string) string {
	if goos == "darwin" {
		return "macOS"
	}
	return goos
}
