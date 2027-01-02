package firstrun_test

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/nwylynko/clubhouse-cli/firstrun"
	"github.com/nwylynko/clubhouse-cli/harness"
)

const (
	question = "What are you building, and what should it run on?"
	cloud    = "Remote Cloud Dev Container"
	laptops  = "Just on our laptops"

	loggedOutCodex = `echo "Not logged in"; exit 1`
	loggedOutGrok  = `echo "not logged in"; exit 1`
)

func agentsOnPath(t *testing.T, scripts map[string]string) {
	t.Helper()
	bin := t.TempDir()
	for name, script := range scripts {
		harnessOnPath(t, bin, name, script)
	}
	t.Setenv("PATH", bin)
	t.Setenv("CLUB_HOME", t.TempDir())
	for _, key := range []string{"GITHUB_TOKEN", "GH_TOKEN", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN",
		"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "OPENAI_API_KEY", "CODEX_API_KEY", "XAI_API_KEY"} {
		t.Setenv(key, "")
	}
}

func all(a firstrun.Agent) firstrun.Plan {
	var p firstrun.Plan
	p.SetAllAgents(a)
	return p
}

func lastTime(p firstrun.Plan, usedBox bool) firstrun.Remembered {
	return firstrun.Remembered{Exists: true, Plan: p, UsedBox: usedBox}
}

// shown is the screen after some key presses, before anyone starts anything.
func shown(t *testing.T, keys string, base firstrun.Plan, r firstrun.Remembered) string {
	t.Helper()
	_, out, err := fill(t, keys+ctrlC, base, r)
	if !errors.Is(err, firstrun.ErrCancelled) {
		t.Fatalf("Form: %v\n%s", err, out)
	}
	return out
}

func wants(t *testing.T, screen string, lines ...string) {
	t.Helper()
	for _, want := range lines {
		if !strings.Contains(screen, want) {
			t.Errorf("the screen never showed %q:\n%s", want, screen)
		}
	}
}

func lacks(t *testing.T, screen string, lines ...string) {
	t.Helper()
	for _, gone := range lines {
		if strings.Contains(screen, gone) {
			t.Errorf("the screen showed %q:\n%s", gone, screen)
		}
	}
}

func TestANewUserStartsAProjectInTheCloudByPressingEnter(t *testing.T) {
	onlyHarness(t, "claude")
	p, out, err := fill(t, startThis, firstrun.Detect(""), firstrun.Remembered{})
	if err != nil {
		t.Fatalf("Form: %v\n%s", err, out)
	}
	out += shown(t, "", firstrun.Detect(""), firstrun.Remembered{})
	wants(t, out, "▄████  ██ ██  ██ █████▄", "Start a new session", "Join a live session",
		"Helper Agents           claude/sonnet", "Initial Prompt          "+question, "Sync to a GitHub repo   off", "[ start session ]")
	lacks(t, strings.ToLower(out), "welcome to", "clubhouse lets you", "filled in from", "i want to", "language", "framework",
		"github backup", "dev server", "gives you a pin", "recommended")
	if p.Merger != (firstrun.Agent{Harness: "claude", Model: "sonnet"}) || p.Merger != p.Watcher || p.Merger != p.Setup {
		t.Errorf("one agent on its cheaper model should run every role: %+v", p)
	}
	if !p.Box || p.JoinPIN != "" || p.Brief != "" || p.Starter != "" {
		t.Errorf("want an empty project in the cloud, got %+v", p)
	}
}

func TestTheHelperAgentsListIsShortAndGreysOutTheLoggedOut(t *testing.T) {
	agentsOnPath(t, map[string]string{"claude": loggedOutClaude, "codex": loggedInCodex, "grok": loggedOutGrok})
	p, out, err := fill(t, enter+up+up+up+startThis, firstrun.Detect(""), firstrun.Remembered{})
	if err != nil {
		t.Fatalf("Form: %v\n%s", err, out)
	}
	out = shown(t, enter, firstrun.Detect(""), firstrun.Remembered{}) + shown(t, enter+up, firstrun.Detect(""), firstrun.Remembered{})
	wants(t, out, "  claude/opus     log in: claude auth login", "  claude/sonnet   log in: claude auth login",
		"○ codex/sol", "● codex/luna", "● codex/sol", "  grok/grok       log in: grok login")
	lacks(t, out, "● claude", "○ claude", "● grok", "none", "gpt-")
	if p.Merger != (firstrun.Agent{Harness: "codex", Model: "gpt-6.2-sol"}) {
		t.Errorf("↑ past the top should stay on codex/sol, sent by its real id, got %+v", p.Merger)
	}

	p, _, err = fill(t, startThis, firstrun.Detect(""), lastTime(all(firstrun.Agent{Harness: "claude", Model: "opus"}), false))
	if err != nil || p.Merger != (firstrun.Agent{Harness: "codex", Model: "gpt-6-luna"}) {
		t.Errorf("last time's agent is logged out, so want the first logged-in one on its cheaper model, got %+v, %v", p.Merger, err)
	}
}

func TestEachAgentAloneStartsOnItsCheaperModel(t *testing.T) {
	for name, model := range map[string]string{"claude": "sonnet", "codex": "gpt-6-luna", "grok": "grok-4.7"} {
		onlyHarness(t, name)
		p, _, err := fill(t, enter+startThis, firstrun.Detect(""), firstrun.Remembered{})
		if err != nil || p.Merger != (firstrun.Agent{Harness: name, Model: model}) {
			t.Errorf("%s alone: got %+v, %v", name, p.Merger, err)
		}
		out := shown(t, enter, firstrun.Detect(""), firstrun.Remembered{})
		for _, h := range harness.Helpers {
			if string(h.Harness) != name {
				lacks(t, out, h.Label())
			}
		}
	}
}

func TestWithNoUsableAgentTheOnlyChoiceIsNone(t *testing.T) {
	agentsOnPath(t, nil)
	p, _, err := fill(t, enter+startThis, firstrun.Detect(""), firstrun.Remembered{})
	if err != nil || p.Merger != (firstrun.Agent{}) {
		t.Errorf("no agent installed: got %+v, %v", p.Merger, err)
	}
	out := shown(t, enter, firstrun.Detect(""), firstrun.Remembered{})
	wants(t, out, "● none")
	lacks(t, out, "claude", "codex", "grok")

	agentsOnPath(t, map[string]string{"codex": loggedOutCodex})
	p, _, err = fill(t, enter+up+startThis, firstrun.Detect(""), firstrun.Remembered{})
	if err != nil || p.Merger != (firstrun.Agent{}) {
		t.Errorf("only a logged-out agent: got %+v, %v", p.Merger, err)
	}
	out = shown(t, enter, firstrun.Detect(""), firstrun.Remembered{})
	wants(t, out, "codex/luna   log in: codex login", "● none")
}

func TestLastTimesAgentsStayUntilSomeoneChangesThem(t *testing.T) {
	onlyHarness(t, "claude", "codex")
	fable, luna := firstrun.Agent{Harness: "claude", Model: "fable"}, firstrun.Agent{Harness: "codex", Model: "gpt-6-luna"}
	mixed := firstrun.Plan{Merger: fable, Watcher: luna, Setup: fable}

	p, _, err := fill(t, enter+startThis, firstrun.Detect(""), lastTime(mixed, false))
	if err != nil || p.Merger != fable || p.Watcher != luna || p.Setup != fable {
		t.Errorf("untouched, each role should keep its agent, got %+v, %v", p, err)
	}
	wants(t, shown(t, enter, firstrun.Detect(""), lastTime(mixed, false)), "○ claude/sonnet", "● claude/fable", "○ codex/sol")

	p, _, err = fill(t, enter+up+startThis, firstrun.Detect(""), lastTime(mixed, false))
	sonnet := firstrun.Agent{Harness: "claude", Model: "sonnet"}
	if err != nil || p.Merger != sonnet || p.Watcher != sonnet || p.Setup != sonnet {
		t.Errorf("a new choice is for every role, got %+v, %v", p, err)
	}
}

func TestANewProjectUsesTheCloudWhateverLastTimeDid(t *testing.T) {
	onlyHarness(t, "claude")
	opus := all(firstrun.Agent{Harness: "claude", Model: "opus"})
	p, out, err := fill(t, startThis, firstrun.Detect(""), lastTime(opus, false))
	if err != nil || !p.Box || p.Merger.Model != "opus" {
		t.Errorf("want last time's model and the cloud, got %+v, %v", p, err)
	}
	lacks(t, out, "Dev Server")
}

func TestWhenTheCloudIsFullANewProjectSaysSoAndRunsOnLaptops(t *testing.T) {
	onlyHarness(t, "claude")
	const line = "Cloud dev containers are all in use, so this session runs on your laptops."
	base := firstrun.Detect("")
	base.BoxesOff = "all in use"
	p, out, err := fill(t, startThis, base, firstrun.Remembered{})
	if err != nil || p.Box {
		t.Errorf("want laptops, got %+v, %v", p, err)
	}
	wants(t, out, line)

	repo := inRepo("main")
	repo.BoxesOff = "all in use"
	p, _, err = fill(t, enter+enter+up+startThis, repo, lastTime(firstrun.Plan{}, true))
	if err != nil || !p.ShareRepo || p.Box {
		t.Errorf("a full cloud can't be picked, got %+v, %v", p, err)
	}
	out = shown(t, enter+enter+up, repo, lastTime(firstrun.Plan{}, true))
	wants(t, out, cloud+"   all in use", "● "+laptops)
	lacks(t, out, line)
}

func TestInARepoSharingItIsTheFirstChoiceAndRunsOnLaptops(t *testing.T) {
	onlyHarness(t, "claude")
	p, out, err := fill(t, startThis, inRepo("main"), firstrun.Remembered{})
	if err != nil {
		t.Fatalf("Form: %v\n%s", err, out)
	}
	if !p.ShareRepo || p.Box || p.ShareBranch != "" || p.Merger != (firstrun.Agent{Harness: "claude", Model: "sonnet"}) {
		t.Errorf("enter on the defaults should share on this laptop with the detected agent, got %+v", p)
	}
	wants(t, out, "Share this repo (shop)", "Start a new session", "Join a live session", "Dev Server              "+laptops,
		"Only committed files are shared, without env and secret files.", "[ share this repo ]")
	lacks(t, out, "Initial Prompt", "Sync to a GitHub repo", "Branch", "before the first commit")

	unborn := inRepo()
	unborn.Repo.Unborn = true
	_, out, _ = fill(t, ctrlC, unborn, firstrun.Remembered{})
	wants(t, out, "Only committed files are shared, without env and secret files.", "club asks before the first commit")
}

func TestSharingAsksWhichBranchAgentAndPlace(t *testing.T) {
	onlyHarness(t, "claude")
	keys := enter + down + enter + up + enter + up + startThis
	p, out, err := fill(t, keys, inRepo("feature", "main"), firstrun.Remembered{})
	if err != nil {
		t.Fatalf("Form: %v\n%s", err, out)
	}
	if p.ShareBranch != "main" || p.Merger.Model != "opus" || !p.Box {
		t.Errorf("want main, opus and the cloud, got branch %q, %+v, box %v", p.ShareBranch, p.Merger, p.Box)
	}
	p, _, err = fill(t, startThis, inRepo("main"), lastTime(firstrun.Plan{}, true))
	if err != nil || !p.Box {
		t.Errorf("sharing should offer last time's answer again, got %+v, %v", p, err)
	}
}

func TestOnlyWhatSomeoneAnsweredForARepoIsRememberedForTheNextOne(t *testing.T) {
	onlyHarness(t, "claude")
	save := func(p firstrun.Plan) firstrun.Remembered {
		t.Helper()
		p.SetAllAgents(firstrun.Agent{Harness: "claude", Model: "opus"})
		if err := firstrun.SaveDefaults(p); err != nil {
			t.Fatal(err)
		}
		return firstrun.Recall()
	}
	if r := save(firstrun.Plan{Box: true, Brief: "a site", MirrorURL: gitOverSSH}); r.UsedBox || r.Plan.Brief != "a site" || r.Plan.MirrorURL != gitOverSSH {
		t.Errorf("a new project is in the cloud without anyone asking for it, so sharing must not follow it: %+v", r)
	}
	if r := save(firstrun.Plan{ShareRepo: true, Box: true}); !r.UsedBox {
		t.Error("sharing in the cloud was not remembered")
	}
	if r := save(firstrun.Plan{BoxTarget: "me@my-server"}); !r.UsedBox || r.Plan.BoxTarget != "me@my-server" {
		t.Errorf("a new project changed the answer for shared repos, or its machine was not remembered: %+v", r)
	}
	if r := save(firstrun.Plan{ShareRepo: true}); r.UsedBox || r.Plan.BoxTarget != "me@my-server" {
		t.Errorf("sharing on laptops was not remembered, or the machine was forgotten: %+v", r)
	}
}

func TestThePromptSaysWhatToBuildAndTakesAPaste(t *testing.T) {
	onlyHarness(t, "claude")
	const pasted = "\x1b[200~a plant tracker\non Next.js\x1b[201~"
	p, _, err := fill(t, enter+enter+pasted+startThis, firstrun.Detect(""), firstrun.Remembered{})
	if err != nil || p.Brief != "a plant tracker on Next.js" || p.Starter != "" {
		t.Errorf("brief %q, starter %q, %v", p.Brief, p.Starter, err)
	}
	wants(t, shown(t, enter+enter, firstrun.Detect(""), firstrun.Remembered{}), question, "e.g. a plant tracker on Next.js")
}

// screenAt draws the setup screen at a terminal size, after some key presses.
func screenAt(t *testing.T, width, height int, p firstrun.Plan, keys ...tea.KeyType) (tea.Model, []string) {
	t.Helper()
	m := firstrun.SettledFormForTest(p, map[string]bool{}, firstrun.Remembered{})
	m, _ = m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	for _, k := range keys {
		m, _ = m.Update(tea.KeyMsg{Type: k})
	}
	return m, strings.Split(m.View(), "\n")
}

func TestEveryStepFitsTheTerminal(t *testing.T) {
	agentsOnPath(t, map[string]string{"claude": loggedOutClaude, "codex": loggedInCodex, "grok": loggedOutGrok})
	repo := inRepo("feature", "main", "checkout")
	repo.Brief = strings.Repeat("a long description of the project ", 6)
	for _, size := range [][2]int{{100, 40}, {80, 24}, {60, 24}, {40, 30}} {
		for _, downs := range [][]tea.KeyType{nil, {tea.KeyDown}, {tea.KeyDown, tea.KeyDown}} {
			for tabs := range 7 {
				keys := append([]tea.KeyType{}, downs...)
				for range tabs {
					keys = append(keys, tea.KeyTab)
				}
				_, lines := screenAt(t, size[0], size[1], repo, keys...)
				if len(lines) > size[1] {
					t.Errorf("%v after %v: %d lines\n%s", size, keys, len(lines), strings.Join(lines, "\n"))
				}
				for _, l := range lines {
					if w := len([]rune(l)); w > size[0] {
						t.Errorf("%v after %v: %d columns: %q", size, keys, w, l)
					}
				}
			}
		}
	}
}

func TestTheCursorStaysOnTheScreenWhileTyping(t *testing.T) {
	onlyHarness(t, "claude")
	p := firstrun.Detect("")
	for n := range 120 {
		p.Brief = strings.Repeat("x", n+1)
		_, lines := screenAt(t, 80, 24, p, tea.KeyTab, tea.KeyTab)
		for _, l := range lines {
			if w := len([]rune(l)); w > 80 {
				t.Fatalf("%d letters: %d columns: %q", n+1, w, l)
			}
		}
	}
}

func TestAClickPicksTheEntryUnderIt(t *testing.T) {
	onlyHarness(t, "claude")
	click := func(m tea.Model, text string) tea.Model {
		t.Helper()
		for y, l := range strings.Split(m.View(), "\n") {
			if before, _, ok := strings.Cut(l, text); ok {
				m, _ = m.Update(tea.MouseMsg{X: len([]rune(before)), Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
				return m
			}
		}
		t.Fatalf("no %q on the screen:\n%s", text, m.View())
		return nil
	}
	m, _ := screenAt(t, 80, 24, firstrun.Detect(""))
	m = click(m, "Join a live session")
	wants(t, m.View(), "[ join session ]")
	m = click(m, "Start a new session")
	m = click(m, "Helper Agents")
	wants(t, m.View(), "○ claude/opus", "● claude/sonnet")
	m = click(m, "Helper Agents")
	wants(t, m.View(), "● claude/sonnet")
	m = click(m, "claude/opus")
	wants(t, m.View(), "● claude/opus")
}

func TestTheLinePromptsAskTheSameInTheSameWords(t *testing.T) {
	agentsOnPath(t, map[string]string{"claude": loggedOutClaude, "codex": loggedInCodex})
	p, out := askRemembered(t, "claude/opus\ncodex\ncodex/sol\na plant tracker\n"+gitOverSSH+"\n", firstrun.Detect(""),
		lastTime(all(firstrun.Agent{Harness: "codex", Model: "gpt-6-luna"}), false))
	if p.Merger != (firstrun.Agent{Harness: "codex", Model: "gpt-6.2-sol"}) || p.Setup != p.Merger || !p.Box || p.Brief != "a plant tracker" || p.MirrorURL != gitOverSSH {
		t.Errorf("got %+v", p)
	}
	wants(t, out, "Helper Agents", "claude/opus     log in: claude auth login", "codex/luna", "Initial Prompt", question, "Sync to a GitHub repo", "[off]")
	lacks(t, out, "Dev Server", "language", "box", "last time")

	p, _ = ask(t, strings.Repeat("\n", 5), firstrun.Detect(""))
	if p.Merger.Model != "gpt-6-luna" || p.Brief != "" || p.MirrorURL != "" || !p.Box {
		t.Errorf("enter on everything should be an empty project in the cloud, got %+v", p)
	}
	full := firstrun.Detect("")
	full.BoxesOff = "off"
	p, out = ask(t, strings.Repeat("\n", 5), full)
	wants(t, out, "Cloud dev containers are off, so this session runs on your laptops.")
	if p.Box {
		t.Errorf("a cloud that is off was still chosen: %+v", p)
	}
}

func TestSomeonesOwnFolderAsksWhereTheDevServerRuns(t *testing.T) {
	onlyHarness(t, "claude")
	seeded := firstrun.Detect("/code/shop")
	p, out, err := fill(t, startThis, seeded, firstrun.Remembered{})
	if err != nil || p.Box || p.Brief != "" {
		t.Errorf("want the folder unchanged, on laptops, got %+v, %v", p, err)
	}
	wants(t, out, "Dev Server              "+laptops, "Leave empty to keep the repo as it is")
	p, out = ask(t, "\n1\nadd a dark mode\n\n", seeded)
	if !p.Box || p.Brief != "add a dark mode" {
		t.Errorf("want the cloud and the change, got %+v", p)
	}
	wants(t, out, "Dev Server", cloud, laptops, "Leave empty to keep the repo as it is")
}

func TestFlagsAnswerTheirQuestions(t *testing.T) {
	onlyHarness(t, "claude", "codex")
	base := firstrun.Detect("")
	base.SetAllAgents(firstrun.Agent{Harness: "codex", Model: "gpt-5-codex"})
	base.Starter, base.MirrorURL = "nextjs", gitOverSSH
	p, out := ask(t, "with a dark mode\n", base, firstrun.QAgents, firstrun.QStarter, firstrun.QBox, firstrun.QMirror)
	if p.Starter != "nextjs" || p.Brief != "with a dark mode" || p.Box || p.Merger.Model != "gpt-5-codex" || p.MirrorURL != gitOverSSH {
		t.Errorf("got %+v", p)
	}
	wants(t, out, "What are you building with Next.js?")
	lacks(t, out, "Helper Agents", "Sync to", "Cloud")

	base.Brief, base.BoxTarget = "x", "me@my-server"
	p, out = ask(t, "", base, firstrun.QAgents, firstrun.QStarter, firstrun.QBrief, firstrun.QBox, firstrun.QMirror)
	if p.Brief != "x" || p.BoxTarget != "me@my-server" || p.Box || strings.TrimSpace(out) != "" {
		t.Errorf("everything was answered by a flag, got %+v\n%s", p, out)
	}
}

func TestFlagsWinOverLastTime(t *testing.T) {
	onlyHarness(t, "claude", "codex")
	last := all(firstrun.Agent{Harness: "claude", Model: "opus"})
	last.Brief = "last time's idea"
	base := firstrun.Detect("")
	base.SetAllAgents(firstrun.Agent{Harness: "codex"})
	asked := map[string]bool{firstrun.QAgents: true, firstrun.QBox: true, firstrun.QStarter: true,
		firstrun.QMerger: true, firstrun.QWatcher: true, firstrun.QSetup: true}
	var out strings.Builder
	p, err := firstrun.FormAfterChecks(strings.NewReader(startThis), &out, base, asked, lastTime(last, true))
	if err != nil || p.Box || p.Merger != (firstrun.Agent{Harness: "codex"}) || p.Brief != "" {
		t.Errorf("want codex, laptops and an empty project as the flags said, got %+v, %v", p, err)
	}
}
