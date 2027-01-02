package firstrun

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/nwylynko/clubhouse-cli/devserver"
	"github.com/nwylynko/clubhouse-cli/durability"
	"github.com/nwylynko/clubhouse-cli/harness"
	"github.com/nwylynko/clubhouse-cli/session"
	"github.com/nwylynko/clubhouse-cli/starter"
)

type Agent struct {
	Harness string `json:"harness,omitempty"`
	Model   string `json:"model,omitempty"`
}

func (a Agent) String() string {
	if a.Harness == "" {
		return "none"
	}
	if a.Model == "" {
		return a.Harness
	}
	return a.Harness + "/" + a.Model
}

type Plan struct {
	Merger, Watcher, Setup Agent
	Brief                  string
	Starter                string
	Toolchain              starter.Toolchain
	Box                    bool
	BoxTarget              string
	Install                []string
	Dev                    []string
	MirrorURL              string
	Seeded                 bool
	JoinPIN                string
	BoxesOff               string
	Repo                   RepoOffer
	ShareRepo              bool
	ShareBranch            string
	LoginsChecked          bool
}

type RepoOffer struct {
	Root         string
	Branches     []string
	MoreBranches bool
	Unborn       bool
}

func (p Plan) Agents() map[string]Agent {
	return map[string]Agent{
		"merger":        p.Merger,
		"error-watcher": p.Watcher,
		"setup":         p.Setup,
	}
}

func (p *Plan) SetAllAgents(a Agent) { p.Merger, p.Watcher, p.Setup = a, a, a }

const (
	QAgents  = "agents"
	QMerger  = "merger"
	QWatcher = "watcher"
	QSetup   = "setup"
	QBrief   = "brief"
	QStarter = "starter"
	QBox     = "box"
	QInstall = "install"
	QDev     = "dev"
	QMirror  = "mirror"
)

// Detect asks the installed agent CLIs for their login and picks the first usable one.
func Detect(seedDir string) Plan {
	return detected(seedDir, harness.CheckLogins(context.Background(), harness.Available()))
}

// Guess is Detect without asking anyone: the first installed agent CLI.
func Guess(seedDir string) Plan { return detected(seedDir, nil) }

func detected(seedDir string, logins map[harness.Name]harness.Login) Plan {
	p := Plan{Seeded: seedDir != ""}
	p.SetAllAgents(firstUsable(logins))
	return p
}

func Ask(in io.Reader, out io.Writer, base Plan, asked map[string]bool, remembered Remembered) (Plan, error) {
	f := newForm(base, asked, remembered)
	if agents := f.get(QAgents); agents != nil {
		agents.markLoggedOut(harness.CheckLogins(context.Background(), harness.Available()))
		agents.sel = agents.suggested(f.plan.Merger)
	}
	f.get("mode").sel = len(f.get("mode").options) - 2
	s := bufio.NewScanner(in)
	s.Buffer(make([]byte, 0, 4096), 1<<20)
	q := &prompter{in: s, out: out}
	for _, fl := range f.fields {
		switch {
		case fl.key == "mode" || !f.visible(fl):
		case fl.kind == kindChoice:
			q.choose(fl)
		case fl.kind == kindText:
			q.write(fl)
		}
	}
	if err := s.Err(); err != nil {
		return f.plan, err
	}
	p := f.result()
	if durability.BackupAddressHasLogin(p.MirrorURL) {
		return p, errors.New(durability.LoginInBackup)
	}
	if !asked[QBox] && !p.Seeded && p.BoxesOff != "" {
		fmt.Fprintf(out, "\n  %s\n", cloudOffLine(p))
	}
	if !asked[QMirror] {
		sayMirrorCredential(out, p)
	}
	return p, nil
}

func sayMirrorCredential(out io.Writer, p Plan) {
	if p.MirrorURL == "" || p.ShareRepo {
		return
	}
	if name, tok := MirrorCredential(); tok != "" {
		fmt.Fprintf(out, "  ✓ %s found — syncing from this machine (the token never leaves it)\n", name)
		return
	}
	fmt.Fprint(out, "  ! no GitHub token here (GITHUB_TOKEN / GH_TOKEN) — the repo's URL is saved,\n"+
		"    but syncing waits until one is set\n")
}

func MirrorCredential() (string, string) {
	for _, name := range []string{"GITHUB_TOKEN", "GH_TOKEN"} {
		if v := os.Getenv(name); v != "" {
			return name, v
		}
	}
	return "", ""
}

type prompter struct {
	in  *bufio.Scanner
	out io.Writer
}

func (q *prompter) line(def string) string {
	fmt.Fprint(q.out, "  > ")
	if def != "" {
		fmt.Fprintf(q.out, "[%s] ", def)
	}
	if !q.in.Scan() {
		fmt.Fprintln(q.out)
		return ""
	}
	return strings.TrimSpace(q.in.Text())
}

func (q *prompter) write(fl *field) {
	fmt.Fprintf(q.out, "\n  %s\n", fl.label)
	def := fl.text.value()
	if fl.typing != "" && def == "" {
		def = fl.placeholder
	}
	if fl.typing == "" {
		fmt.Fprintf(q.out, "  %s\n", fl.placeholder)
	}
	if fl.example != "" {
		fmt.Fprintf(q.out, "  %s\n", fl.example)
	}
	if ans := q.line(def); ans != "" {
		fl.text.set(ans)
	}
}

func (q *prompter) choose(fl *field) {
	fmt.Fprintf(q.out, "\n  %s\n", fl.label)
	usable := 0
	for i, l := range optionLines(fl) {
		number := "   "
		if fl.options[i].off == "" {
			usable++
			number = fmt.Sprintf("[%d]", i+1)
		}
		fmt.Fprintf(q.out, "  %s %s\n", number, l)
	}
	if usable < 2 {
		return
	}
	for {
		ans := q.line(fl.options[fl.sel].label)
		if ans == "" {
			return
		}
		picked := slices.IndexFunc(fl.options, func(o option) bool {
			return strings.EqualFold(ans, o.label) || o.agent.Model != "" && strings.EqualFold(ans, o.agent.String())
		})
		if n, err := strconv.Atoi(ans); err == nil && n >= 1 && n <= len(fl.options) {
			picked = n - 1
		}
		switch {
		case picked < 0:
			fmt.Fprintf(q.out, "  %q isn't in the list\n", ans)
		case fl.options[picked].off != "":
			fmt.Fprintf(q.out, "  %s can't be used here — %s\n", fl.options[picked].label, fl.options[picked].off)
		default:
			fl.sel = picked
			return
		}
	}
}

func defaultsFile() string { return filepath.Join(session.Home(), "defaults.json") }

type machineDefaults struct {
	Merger    Agent  `json:"merger,omitempty"`
	Watcher   Agent  `json:"watcher,omitempty"`
	Setup     Agent  `json:"setup,omitempty"`
	Brief     string `json:"brief,omitempty"`
	BoxTarget string `json:"boxTarget,omitempty"`
	MirrorURL string `json:"mirrorUrl,omitempty"`
	Telemetry string `json:"telemetry,omitempty"`
	UsedBox   bool   `json:"usedBox,omitempty"`
}

type Remembered struct {
	Plan    Plan
	UsedBox bool
	Exists  bool
}

func Recall() Remembered {
	d, err := loadDefaults()
	if err != nil {
		return Remembered{}
	}
	if durability.BackupAddressHasLogin(d.MirrorURL) {
		d.MirrorURL = ""
	}
	return Remembered{
		Exists:  d.choseSomething(),
		UsedBox: d.UsedBox,
		Plan: Plan{
			Merger: d.Merger, Watcher: d.Watcher, Setup: d.Setup,
			Brief: d.Brief, BoxTarget: d.BoxTarget, MirrorURL: d.MirrorURL,
		},
	}
}

func (r Remembered) apply(p Plan, asked map[string]bool) Plan {
	last := r.Plan
	if asked[QAgents] {
		last.Merger, last.Watcher, last.Setup = Agent{}, Agent{}, Agent{}
	}
	if asked[QStarter] && p.Starter == "" {
		last.Brief = ""
	}
	if !asked[QBox] {
		p.Box = r.UsedBox
	}
	return ApplyDefaults(p, last)
}

func (d machineDefaults) choseSomething() bool {
	return d.Merger.Harness != "" || d.Watcher.Harness != "" || d.Setup.Harness != "" ||
		d.UsedBox || d.MirrorURL != ""
}

func loadDefaults() (machineDefaults, error) {
	var d machineDefaults
	data, err := os.ReadFile(defaultsFile())
	if err != nil {
		return d, err
	}
	if err := json.Unmarshal(data, &d); err != nil {
		return d, err
	}
	return d, nil
}

func Defaults() Plan { return Recall().Plan }

func SaveDefaults(p Plan) error {
	if err := os.MkdirAll(session.Home(), 0o755); err != nil {
		return err
	}
	d := machineDefaults{
		Merger: p.Merger, Watcher: p.Watcher, Setup: p.Setup,
		Brief: p.Brief, BoxTarget: p.BoxTarget, MirrorURL: p.MirrorURL,
		UsedBox: p.Box || p.BoxTarget != "",
	}
	if prev, err := loadDefaults(); err == nil {
		d.Telemetry = prev.Telemetry
		if d.BoxTarget == "" {
			d.BoxTarget = prev.BoxTarget
		}
		if !p.ShareRepo && !p.Seeded {
			d.UsedBox = prev.UsedBox
		}
	} else if !p.ShareRepo && !p.Seeded {
		d.UsedBox = false
	}
	data, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(defaultsFile(), append(data, '\n'), 0o644)
}

func ApplyDefaults(base, d Plan) Plan {
	if d.Merger.Harness != "" && harness.IsAvailable(d.Merger.Harness) {
		base.Merger = d.Merger
	}
	if d.Watcher.Harness != "" && harness.IsAvailable(d.Watcher.Harness) {
		base.Watcher = d.Watcher
	}
	if d.Setup.Harness != "" && harness.IsAvailable(d.Setup.Harness) {
		base.Setup = d.Setup
	}
	if d.MirrorURL != "" && base.MirrorURL == "" {
		base.MirrorURL = d.MirrorURL
	}
	if d.Brief != "" && base.Brief == "" && !base.Seeded {
		base.Brief = d.Brief
	}
	return base
}

func ResolveCommands(p Plan, workDir string) Plan {
	if len(p.Install) == 0 {
		p.Install = devserver.DetectInstall(workDir)
	}
	if len(p.Dev) == 0 {
		p.Dev = devserver.DetectDev(workDir)
	}
	return p
}
