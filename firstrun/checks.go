package firstrun

import (
	"context"
	"reflect"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/nwylynko/clubhouse-cli/harness"
)

// Checks are what the setup screen asks while it is already open. A nil one is
// already known from the Plan.
type Checks struct {
	// Repo looks closer at the Plan's Repo.Root, and says whether it can be shared.
	Repo func(context.Context) (RepoOffer, bool)
	// Server says why cloud containers can't be used, or "" when they can.
	Server func(context.Context) (boxesOff string, err error)
}

type check int

const (
	checkRepo check = iota
	checkLogins
	checkServer
)

var waitingFor = map[check]string{
	checkRepo:   "looking at this repo…",
	checkLogins: "checking your agents…",
	checkServer: "waiting for Clubhouse to answer (up to 30 seconds)…",
}

const changedMeanwhile = "Something changed while checking. Have a look, then start again."

type repoChecked struct {
	offer RepoOffer
	ok    bool
}

type loginsChecked map[harness.Name]harness.Login

type serverChecked struct {
	boxesOff string
	err      error
}

func (f *form) begin(c check) tea.Cmd {
	ctx := f.ctx
	var ask tea.Cmd
	switch c {
	case checkRepo:
		if f.checks.Repo == nil {
			return nil
		}
		ask = func() tea.Msg {
			offer, ok := f.checks.Repo(ctx)
			return repoChecked{offer, ok}
		}
	case checkServer:
		if f.checks.Server == nil {
			return nil
		}
		ask = func() tea.Msg {
			off, err := f.checks.Server(ctx)
			return serverChecked{off, err}
		}
	case checkLogins:
		out := f.loggedOut()
		avail := slices.DeleteFunc(harness.Available(), func(a harness.Availability) bool {
			return !a.Present || f.logins != nil && !slices.ContainsFunc(out, func(l harness.Login) bool { return l.Harness == a.Name })
		})
		ask = func() tea.Msg { return loginsChecked(harness.CheckLogins(ctx, avail)) }
	}
	f.waiting[c] = true
	return ask
}

func (f *form) learn(msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case repoChecked:
		delete(f.waiting, checkRepo)
		f.applyRepo(m)
	case loginsChecked:
		delete(f.waiting, checkLogins)
		f.applyLogins(m)
	case serverChecked:
		delete(f.waiting, checkServer)
		f.serverErr = m.err
		if m.err == nil {
			f.plan.BoxesOff = m.boxesOff
			if b := f.get(QBox); b != nil {
				b.options[0].off = m.boxesOff
			}
		}
	}
	return f.startWhenReady()
}

func (f *form) applyRepo(m repoChecked) {
	share := &f.get("mode").options[0]
	if !m.ok {
		share.off = "can't be shared"
		return
	}
	share.off = ""
	f.plan.Repo = m.offer
	f.get(shareBranch).offerBranches(m.offer)
}

func (f *form) applyLogins(logins map[harness.Name]harness.Login) {
	if f.logins == nil {
		f.logins = map[harness.Name]harness.Login{}
	}
	for n, l := range logins {
		f.logins[n] = l
	}
	if fl := f.get(QAgents); fl != nil {
		fl.markLoggedOut(f.logins)
		if !fl.touched && fl != f.fields[f.focus] {
			fl.sel = fl.suggested(f.plan.Merger)
		}
		return
	}
	// Flags named some roles' agents; the others get the first one that is logged in.
	first := firstUsable(f.logins)
	for role, p := range map[string]*[2]*Agent{
		QMerger:  {&f.plan.Merger, &f.pressed.Merger},
		QWatcher: {&f.plan.Watcher, &f.pressed.Watcher},
		QSetup:   {&f.plan.Setup, &f.pressed.Setup},
	} {
		if f.guessed[role] {
			*p[0], *p[1] = first, first
		}
	}
}

func firstUsable(logins map[harness.Name]harness.Login) Agent {
	for _, a := range harness.Available() {
		if a.Present && logins[a.Name].State != harness.LoggedOut {
			return Agent{Harness: string(a.Name)}
		}
	}
	return Agent{}
}

// needed are the checks that what is on the screen can't start without.
func (f *form) needed() []check {
	switch {
	case f.joining():
		return []check{checkServer}
	case f.sharing():
		return []check{checkRepo, checkLogins, checkServer}
	}
	return []check{checkLogins, checkServer}
}

// trouble is why the answers can't start with what c found, or "".
func (f *form) trouble(c check) string {
	switch c {
	case checkRepo:
		if f.get("mode").options[0].off != "" {
			return "This repo can't be shared. Choose something else at the top."
		}
	case checkLogins:
		var lines []string
		for _, l := range f.loggedOut() {
			lines = append(lines, string(l.Harness)+" isn't logged in. Run `"+harness.LoginCommand(l.Harness)+"` in another terminal, then start again.")
		}
		return strings.Join(lines, "\n")
	case checkServer:
		if f.serverErr != nil {
			return plainLines(f.serverErr)
		}
		if p := f.result(); p.Box && p.BoxTarget == "" && p.BoxesOff != "" {
			if f.boxAnswered {
				return "Cloud dev containers are " + p.BoxesOff + ". Start again to check once more, or run club with --box=false."
			}
			return "Cloud dev containers are " + p.BoxesOff + ". Choose your laptops as the Dev Server, or start again to check once more."
		}
	}
	return ""
}

func plainLines(err error) string {
	lines := strings.Split(err.Error(), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(l)
	}
	return strings.Join(lines, "\n")
}

func (f *form) loggedOut() []harness.Login {
	if f.logins == nil || f.joining() {
		return nil
	}
	p := f.result()
	if p.ShareRepo {
		p.Brief = ""
	}
	return MissingLogins(p, func([]harness.Availability) map[harness.Name]harness.Login { return f.logins })
}

// start checks again what stands in the way, and waits for what is still being
// checked. Only answers that were on the screen when it was pressed go through.
func (f *form) start() tea.Cmd {
	if f.starting {
		return nil
	}
	var cmds []tea.Cmd
	for _, c := range f.needed() {
		if !f.waiting[c] && f.trouble(c) != "" {
			cmds = append(cmds, f.begin(c))
		}
	}
	f.starting, f.stopped, f.pressed = true, "", f.answers()
	return tea.Batch(append(cmds, f.startWhenReady())...)
}

func (f *form) startWhenReady() tea.Cmd {
	if !f.starting {
		return nil
	}
	waiting := false
	for _, c := range f.needed() {
		if f.waiting[c] {
			waiting = true
		} else if why := f.trouble(c); why != "" {
			f.starting, f.stopped = false, why
			return nil
		}
	}
	if waiting {
		return nil
	}
	if !reflect.DeepEqual(f.answers(), f.pressed) {
		f.starting, f.stopped = false, changedMeanwhile
		return nil
	}
	f.done = true
	return tea.Quit
}

// answers is what would start now, without what was only learned about it.
func (f *form) answers() Plan {
	p := f.result()
	p.Repo, p.BoxesOff = RepoOffer{}, ""
	return p
}

// status is the line beside the start button while it waits, and why it can't
// start otherwise.
func (f *form) status() (waiting, trouble string) {
	if f.starting {
		for _, c := range f.needed() {
			if f.waiting[c] {
				return waitingFor[c], ""
			}
		}
	}
	if f.stopped == "" && f.serverErr != nil && !f.waiting[checkServer] {
		return "", plainLines(f.serverErr)
	}
	return "", f.stopped
}

// MissingLogins are the agents the plan can't start without that are logged
// out. ask gets only the CLIs that matter.
func MissingLogins(p Plan, ask func([]harness.Availability) map[harness.Name]harness.Login) []harness.Login {
	chosen := map[harness.Name]bool{}
	for _, a := range p.Agents() {
		if n := harness.Name(strings.ToLower(strings.TrimSpace(a.Harness))); n != "" {
			chosen[n] = true
		}
	}
	var matter []harness.Availability
	for _, a := range harness.Available() {
		if a.Present && chosen[a.Name] {
			matter = append(matter, a)
		}
	}
	anyWillDo := len(matter) == 0
	if anyWillDo {
		if p.Brief == "" {
			return nil
		}
		matter = slices.DeleteFunc(harness.Available(), func(a harness.Availability) bool { return !a.Present })
	}
	logins := ask(matter)
	var out []harness.Login
	for _, a := range matter {
		if l := logins[a.Name]; l.State == harness.LoggedOut {
			out = append(out, l)
		} else if anyWillDo {
			return nil
		}
	}
	return out
}
