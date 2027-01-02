package firstrun_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/nwylynko/clubhouse-cli/firstrun"
)

// slowScreen is the setup screen with its checks held back: each one answers
// only when the test says so, and no time passes.
type slowScreen struct {
	t        *testing.T
	m        tea.Model
	held     []tea.Msg
	boxesOff string
	down     error
	repo     firstrun.RepoOffer
	notARepo bool
	asked    map[string]bool
	quit     bool
}

func slowly(t *testing.T, p firstrun.Plan, r firstrun.Remembered, world ...func(*slowScreen)) *slowScreen {
	t.Helper()
	s := &slowScreen{t: t, repo: p.Repo, asked: map[string]bool{}}
	for _, set := range world {
		set(s)
	}
	checks := firstrun.Checks{Server: func(context.Context) (string, error) { return s.boxesOff, s.down }}
	if p.Repo.Root != "" {
		p.Repo = firstrun.RepoOffer{Root: p.Repo.Root}
		checks.Repo = func(context.Context) (firstrun.RepoOffer, bool) { return s.repo, !s.notARepo }
	}
	s.m = firstrun.NewFormForTest(p, s.asked, r, checks)
	s.holds(s.m.Init())
	s.send(tea.WindowSizeMsg{Width: 80, Height: 40})
	return s
}

func (s *slowScreen) holds(cmd tea.Cmd) {
	for _, msg := range firstrun.AnswersForTest(cmd) {
		if _, ok := msg.(tea.QuitMsg); ok {
			s.quit = true
			continue
		}
		s.held = append(s.held, msg)
	}
}

func (s *slowScreen) send(msg tea.Msg) {
	m, cmd := s.m.Update(msg)
	s.m = m
	s.holds(cmd)
}

func (s *slowScreen) press(keys ...any) {
	for _, k := range keys {
		switch k := k.(type) {
		case string:
			s.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)})
		case tea.KeyType:
			s.send(tea.KeyMsg{Type: k})
		}
	}
}

func (s *slowScreen) start() {
	for range 8 {
		s.press(tea.KeyTab)
	}
	s.press(tea.KeyEnter)
}

// clickStart presses the button without passing through the fields.
func (s *slowScreen) clickStart() {
	s.t.Helper()
	for y, l := range strings.Split(s.m.View(), "\n") {
		if strings.Contains(l, "[ ") {
			s.send(tea.MouseMsg{X: 4, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
			return
		}
	}
	s.t.Fatalf("no start button:\n%s", s.m.View())
}

func answered[M tea.Msg](s *slowScreen) {
	s.t.Helper()
	held := s.held
	s.held = nil
	found := false
	for _, msg := range held {
		if _, ok := msg.(M); ok {
			found = true
			s.send(msg)
		} else {
			s.held = append(s.held, msg)
		}
	}
	if !found {
		s.t.Fatalf("nobody asked for %T; still held: %#v", *new(M), s.held)
	}
}

func (s *slowScreen) allAnswer() {
	held := s.held
	s.held = nil
	for _, msg := range held {
		s.send(msg)
	}
}

func (s *slowScreen) started() (firstrun.Plan, bool) {
	p, done := firstrun.ResultForTest(s.m)
	if done != s.quit {
		s.t.Fatalf("done %v but quit %v", done, s.quit)
	}
	return p, done
}

func (s *slowScreen) mustStart() firstrun.Plan {
	s.t.Helper()
	p, done := s.started()
	if !done {
		s.t.Fatalf("it did not start:\n%s", s.m.View())
	}
	return p
}

func (s *slowScreen) mustNotStart(why string) {
	s.t.Helper()
	if _, done := s.started(); done {
		s.t.Fatalf("it started, want it to say %q", why)
	}
	wants(s.t, s.m.View(), why)
}

func (s *slowScreen) line(text string) int {
	s.t.Helper()
	for i, l := range strings.Split(s.m.View(), "\n") {
		if strings.Contains(l, text) {
			return i
		}
	}
	s.t.Fatalf("no %q on the screen:\n%s", text, s.m.View())
	return 0
}

const (
	loggedInClaude = `echo '{"loggedIn": true}'`
	agentsWait     = "checking your agents…"
	serverWait     = "waiting for Clubhouse to answer"
	haveALook      = "Something changed while checking. Have a look, then start again."
	offLine        = "Cloud dev containers are off, so this session runs on your laptops."
)

func repoPlan(branches ...string) firstrun.Plan {
	p := firstrun.Guess("")
	p.Repo = firstrun.RepoOffer{Root: "/code/shop", Branches: branches}
	return p
}

func TestStartWaitsForEveryCheckThenGoesOnByItself(t *testing.T) {
	agentsOnPath(t, map[string]string{"claude": loggedInClaude})
	s := slowly(t, firstrun.Guess(""), firstrun.Remembered{})
	wants(t, s.m.View(), "Start a new session", "claude/sonnet", "[ start session ]")
	button := s.line("[ start session ]")
	s.start()
	s.mustNotStart(agentsWait)
	s.press(tea.KeyEnter)
	answered[firstrun.LoginsChecked](s)
	s.mustNotStart(serverWait)
	if now := s.line("[ start session ]"); now != button {
		t.Errorf("the button moved from line %d to %d", button, now)
	}
	answered[firstrun.ServerChecked](s)
	if p := s.mustStart(); !p.Box || p.Merger != (firstrun.Agent{Harness: "claude", Model: "sonnet"}) {
		t.Errorf("got %+v", p)
	}
}

func TestTypingWhileStartWaitsTakesTheStartBack(t *testing.T) {
	agentsOnPath(t, map[string]string{"claude": loggedInClaude})
	s := slowly(t, firstrun.Guess(""), firstrun.Remembered{})
	s.press(tea.KeyTab, tea.KeyTab, "a plant")
	s.start()
	s.press(tea.KeyUp, tea.KeyUp, " tracker")
	lacks(t, s.m.View(), agentsWait, serverWait)
	s.allAnswer()
	if _, done := s.started(); done {
		t.Fatal("it started while someone was typing")
	}
	s.start()
	if p := s.mustStart(); p.Brief != "a plant tracker" {
		t.Errorf("the prompt is %q", p.Brief)
	}
}

func TestLateLoginsNeverMoveTheCursorOrAChoice(t *testing.T) {
	agentsOnPath(t, map[string]string{"claude": loggedOutClaude, "codex": loggedInCodex})
	luna := firstrun.Agent{Harness: "codex", Model: "gpt-6-luna"}

	untouched := slowly(t, firstrun.Guess(""), firstrun.Remembered{})
	untouched.allAnswer()
	wants(t, untouched.m.View(), "› Start a new session", "Helper Agents           codex/luna")

	pressed := slowly(t, firstrun.Guess(""), firstrun.Remembered{})
	pressed.clickStart()
	pressed.allAnswer()
	pressed.mustNotStart(haveALook)
	wants(t, pressed.m.View(), "codex/luna")
	pressed.press(tea.KeyEnter)
	if p := pressed.mustStart(); p.Merger != luna {
		t.Errorf("got %+v", p.Merger)
	}

	looking := slowly(t, firstrun.Guess(""), firstrun.Remembered{})
	looking.press(tea.KeyTab)
	looking.allAnswer()
	wants(t, looking.m.View(), "› Helper Agents", "● claude/sonnet   log in: claude auth login", "○ codex/luna")
	looking.press(tea.KeyDown, tea.KeyDown)
	looking.start()
	if p := looking.mustStart(); p.Merger != luna {
		t.Errorf("got %+v", p.Merger)
	}

	chosen := slowly(t, firstrun.Guess(""), firstrun.Remembered{})
	chosen.press(tea.KeyTab, tea.KeyUp, tea.KeyTab, "an idea")
	chosen.allAnswer()
	wants(t, chosen.m.View(), "claude/opus   log in: claude auth login", "› Initial Prompt          an idea")
	chosen.start()
	chosen.mustNotStart(agentsWait)
	chosen.allAnswer()
	chosen.mustNotStart("claude isn't logged in. Run `claude auth login`")
	wants(t, chosen.m.View(), "an idea", "claude/opus")
	agentsOnPath(t, map[string]string{"claude": loggedInClaude, "codex": loggedInCodex})
	chosen.press(tea.KeyEnter)
	chosen.allAnswer()
	if p := chosen.mustStart(); p.Merger.Model != "opus" || p.Brief != "an idea" {
		t.Errorf("got %+v", p)
	}
}

func TestAPromptNobodyLoggedInCanBuildIsNotStarted(t *testing.T) {
	agentsOnPath(t, map[string]string{"claude": loggedOutClaude})
	s := slowly(t, firstrun.Guess(""), firstrun.Remembered{})
	s.allAnswer()
	wants(t, s.m.View(), "Helper Agents           none")
	s.press(tea.KeyTab, tea.KeyTab, "a site")
	s.start()
	s.allAnswer()
	s.mustNotStart("claude isn't logged in")
}

func TestAServerThatCannotBeUsedKeepsTheAnswers(t *testing.T) {
	agentsOnPath(t, map[string]string{"claude": loggedInClaude})
	down := func(s *slowScreen) {
		s.down = errors.New("  can't reach Clubhouse right now.\n  check your internet connection.")
	}

	s := slowly(t, firstrun.Guess(""), firstrun.Remembered{}, down)
	s.press(tea.KeyTab, tea.KeyTab, "a site")
	s.allAnswer()
	wants(t, s.m.View(), "› Initial Prompt          a site", "  can't reach Clubhouse right now.", "  check your internet connection.")
	s.start()
	s.mustNotStart(serverWait)
	lacks(t, s.m.View(), "can't reach")
	s.allAnswer()
	s.mustNotStart("can't reach Clubhouse right now.")
	s.down = nil
	s.press(tea.KeyEnter)
	s.allAnswer()
	if p := s.mustStart(); p.Brief != "a site" || !p.Box {
		t.Errorf("got %+v", p)
	}

	joining := slowly(t, firstrun.Guess(""), firstrun.Remembered{}, down)
	joining.press(tea.KeyDown, tea.KeyTab, "kx7m2p", tea.KeyEnter)
	joining.mustNotStart(serverWait)
	answered[firstrun.ServerChecked](joining)
	joining.mustNotStart("can't reach Clubhouse right now.")
	joining.down = nil
	joining.press(tea.KeyEnter)
	answered[firstrun.ServerChecked](joining)
	if p := joining.mustStart(); p.JoinPIN != "kx7m2p" {
		t.Errorf("joining needs no agent, got %+v", p)
	}
}

func TestTheCloudNeverTurnsIntoLaptopsUnseen(t *testing.T) {
	agentsOnPath(t, map[string]string{"claude": loggedInClaude})
	off := func(s *slowScreen) { s.boxesOff = "off" }

	project := slowly(t, firstrun.Guess(""), firstrun.Remembered{}, off)
	project.start()
	lacks(t, project.m.View(), offLine)
	project.allAnswer()
	project.mustNotStart(haveALook)
	wants(t, project.m.View(), offLine)
	project.press(tea.KeyEnter)
	if p := project.mustStart(); p.Box {
		t.Errorf("the cloud is off, got %+v", p)
	}

	early := slowly(t, firstrun.Guess(""), firstrun.Remembered{}, off)
	early.allAnswer()
	wants(t, early.m.View(), offLine)
	early.start()
	early.mustStart()

	repo := slowly(t, repoPlan("main"), lastTime(firstrun.Plan{}, true), off)
	wants(t, repo.m.View(), "Dev Server              "+cloud)
	repo.start()
	repo.allAnswer()
	repo.mustNotStart("Cloud dev containers are off. Choose your laptops as the Dev Server")
	wants(t, repo.m.View(), "Dev Server              "+cloud+"   off")
	repo.press(tea.KeyUp)
	wants(t, repo.m.View(), "● "+cloud+"   off", "○ "+laptops)
	repo.press(tea.KeyDown, tea.KeyTab, tea.KeyEnter)
	if p := repo.mustStart(); p.Box || !p.ShareRepo {
		t.Errorf("got %+v", p)
	}

	again := slowly(t, repoPlan("main"), lastTime(firstrun.Plan{}, true), off)
	again.start()
	again.allAnswer()
	again.boxesOff = ""
	again.press(tea.KeyEnter)
	again.allAnswer()
	if p := again.mustStart(); !p.Box {
		t.Errorf("the cloud came back, got %+v", p)
	}

	p := firstrun.Guess("")
	p.Box = true
	flag := slowly(t, p, firstrun.Remembered{}, off, func(s *slowScreen) { s.asked[firstrun.QBox] = true })
	flag.start()
	flag.allAnswer()
	flag.mustNotStart("Cloud dev containers are off.")
}

func TestSharingIsOfferedFromTheFirstDrawAndOnlyStartsOnceGitAgrees(t *testing.T) {
	agentsOnPath(t, map[string]string{"claude": loggedInClaude})

	one := slowly(t, repoPlan("main"), firstrun.Remembered{})
	wants(t, one.m.View(), "› Share this repo (shop)", "[ share this repo ]", "Only committed files are shared")
	one.start()
	one.mustNotStart("looking at this repo…")
	one.allAnswer()
	if p := one.mustStart(); !p.ShareRepo || p.Box {
		t.Errorf("got %+v", p)
	}

	branches := slowly(t, repoPlan("feature", "main"), firstrun.Remembered{})
	branches.start()
	branches.allAnswer()
	branches.mustNotStart(haveALook)
	wants(t, branches.m.View(), "Branch                  feature", "› [ share this repo ]")
	branches.press(tea.KeyEnter)
	if p := branches.mustStart(); p.ShareBranch != "feature" {
		t.Errorf("got %+v", p)
	}

	cannot := slowly(t, repoPlan("main"), firstrun.Remembered{}, func(s *slowScreen) { s.notARepo = true })
	cannot.allAnswer()
	wants(t, cannot.m.View(), "› Share this repo (shop)   can't be shared")
	cannot.start()
	cannot.allAnswer()
	cannot.mustNotStart("This repo can't be shared. Choose something else at the top.")

	instead := slowly(t, repoPlan("main"), firstrun.Remembered{})
	instead.press(tea.KeyDown)
	instead.start()
	answered[firstrun.LoginsChecked](instead)
	answered[firstrun.ServerChecked](instead)
	if p := instead.mustStart(); p.ShareRepo {
		t.Errorf("a new session doesn't wait for the repo, got %+v", p)
	}
}

func TestRolesWithoutAFlagGetAnAgentThatIsLoggedIn(t *testing.T) {
	agentsOnPath(t, map[string]string{"claude": loggedOutClaude, "codex": loggedInCodex})
	base := firstrun.Guess("")
	base.Merger = firstrun.Agent{Harness: "codex", Model: "gpt-6.2-sol"}
	s := slowly(t, base, firstrun.Remembered{}, func(s *slowScreen) {
		s.asked[firstrun.QAgents], s.asked[firstrun.QMerger] = true, true
	})
	s.start()
	s.allAnswer()
	if p := s.mustStart(); p.Merger != base.Merger || p.Watcher.Harness != "codex" || p.Setup.Harness != "codex" {
		t.Errorf("got %+v", p)
	}
}

func TestTheWaitingAndRefusingScreensFitTheTerminal(t *testing.T) {
	agentsOnPath(t, map[string]string{"claude": loggedOutClaude, "codex": loggedInCodex, "grok": loggedOutGrok})
	for _, size := range [][2]int{{100, 40}, {80, 24}, {60, 24}, {40, 30}} {
		s := slowly(t, repoPlan("feature", "main"), lastTime(all(firstrun.Agent{Harness: "claude", Model: "opus"}), true),
			func(s *slowScreen) { s.boxesOff = "all in use" })
		s.send(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		fits := func(when string) {
			t.Helper()
			lines := strings.Split(s.m.View(), "\n")
			if len(lines) > size[1] {
				t.Errorf("%v %s: %d lines\n%s", size, when, len(lines), s.m.View())
			}
			for _, l := range lines {
				if w := len([]rune(l)); w > size[0] {
					t.Errorf("%v %s: %d columns: %q", size, when, w, l)
				}
			}
		}
		fits("at first")
		s.start()
		fits("waiting for the agents")
		answered[firstrun.RepoChecked](s)
		fits("waiting for the agents")
		s.allAnswer()
		s.mustNotStart("isn't logged in")
		fits("refusing")
	}
}
