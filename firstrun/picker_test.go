package firstrun_test

import (
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/firstrun"
	"github.com/nwylynko/clubhouse-cli/starter"
)

func pick(t *testing.T, keystrokes string, base firstrun.Plan, asked ...string) (firstrun.Plan, string) {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
	t.Setenv("CLUB_HOME", t.TempDir())
	set := map[string]bool{firstrun.QAgents: true, firstrun.QMirror: true}
	for _, a := range asked {
		set[a] = true
	}
	var out strings.Builder
	p, err := firstrun.Ask(strings.NewReader(keystrokes), &out, base, set, firstrun.Remembered{})
	if err != nil {
		t.Fatalf("Ask: %v\n%s", err, out.String())
	}
	return p, out.String()
}

var nodeOnly = starter.Set{"node": true, "npm": true, "npx": true}

func TestPickLanguageThenFrameworkThenPrompt(t *testing.T) {
	p, out := pick(t, "1\n1\na todo app with auth\n", firstrun.Plan{Toolchain: nodeOnly}, firstrun.QBox)
	if p.Starter != "nextjs" {
		t.Fatalf("starter = %q, want nextjs\n%s", p.Starter, out)
	}
	if p.Brief != "a todo app with auth" {
		t.Fatalf("prompt = %q", p.Brief)
	}
	for _, want := range []string{"Next.js", "describe it yourself", "empty project"} {
		if !strings.Contains(out, want) {
			t.Errorf("the picker never showed %q:\n%s", want, out)
		}
	}
}

func TestSkippingThePromptLeavesJustTheStarter(t *testing.T) {
	p, _ := pick(t, "1\n2\n\n", firstrun.Plan{Toolchain: nodeOnly}, firstrun.QBox)
	if p.Starter != "vite-react" || p.Brief != "" {
		t.Fatalf("plan = starter %q brief %q, want vite-react and no prompt", p.Starter, p.Brief)
	}
}

func TestAMissingToolchainIsShownGreyedAndCannotBePicked(t *testing.T) {
	p, out := pick(t, "3\ne\n", firstrun.Plan{Toolchain: nodeOnly}, firstrun.QBox)
	if !strings.Contains(out, "python3 not found") {
		t.Fatalf("the python row does not say why it is greyed out:\n%s", out)
	}
	if !strings.Contains(out, "Python") {
		t.Fatalf("the greyed row was hidden instead of shown:\n%s", out)
	}
	if p.Starter != "" || p.Brief != "" {
		t.Fatalf("plan = %+v, want the refused pick dropped and then the empty project", p)
	}
}

func TestAMissingFrameworkToolIsRefusedWithinALanguage(t *testing.T) {
	p, out := pick(t, "5\nlaravel\nphp\n\n", firstrun.Plan{Toolchain: starter.Set{"php": true}}, firstrun.QBox)
	if !strings.Contains(out, "composer not found") {
		t.Fatalf("laravel was not marked as missing composer:\n%s", out)
	}
	if p.Starter != "php" {
		t.Fatalf("starter = %q, want the plain php the user fell back to", p.Starter)
	}
}

func TestDescribeItYourselfIsTodaysFreeTextBrief(t *testing.T) {
	p, _ := pick(t, "d\na pomodoro timer in svelte\n", firstrun.Plan{Toolchain: nodeOnly}, firstrun.QBox)
	if p.Starter != "" || p.Brief != "a pomodoro timer in svelte" {
		t.Fatalf("plan = starter %q brief %q", p.Starter, p.Brief)
	}
}

func TestTypingABriefStraightAwayStillWorks(t *testing.T) {
	p, _ := pick(t, "a pomodoro timer\n", firstrun.Plan{Toolchain: nodeOnly}, firstrun.QBox)
	if p.Starter != "" || p.Brief != "a pomodoro timer" {
		t.Fatalf("plan = starter %q brief %q", p.Starter, p.Brief)
	}
}

func TestTypingAStarterIDSkipsTheMenus(t *testing.T) {
	p, _ := pick(t, "express\n\n", firstrun.Plan{Toolchain: nodeOnly}, firstrun.QBox)
	if p.Starter != "express" {
		t.Fatalf("starter = %q", p.Starter)
	}
}

func TestBlankIsAnEmptyProject(t *testing.T) {
	p, _ := pick(t, "\n", firstrun.Plan{Toolchain: nodeOnly}, firstrun.QBox)
	if p.Starter != "" || p.Brief != "" {
		t.Fatalf("plan = %+v", p)
	}
}

func TestAManagedBoxOffersEveryToolchain(t *testing.T) {
	p, out := pick(t, "y\n3\n1\n\n", firstrun.Plan{Toolchain: starter.Set{}})
	if !p.Box {
		t.Fatalf("box not chosen:\n%s", out)
	}
	if p.Starter != "fastapi" {
		t.Fatalf("starter = %q — a managed box has python, so it must be pickable\n%s", p.Starter, out)
	}
	if strings.Contains(out, "not found") {
		t.Fatalf("a managed box greyed something out:\n%s", out)
	}
}

func TestTheBoxQuestionComesBeforeThePicker(t *testing.T) {
	_, out := pick(t, "\n\n", firstrun.Plan{Toolchain: nodeOnly})
	box := strings.Index(out, "run this session on a box")
	what := strings.Index(out, "what are we building")
	if box < 0 || what < 0 || box > what {
		t.Fatalf("the picker must know where the session runs before it greys anything out:\n%s", out)
	}
}

func TestAStackFlagAsksOnlyForThePrompt(t *testing.T) {
	p, out := pick(t, "with a dark mode\n", firstrun.Plan{Toolchain: nodeOnly, Starter: "nextjs"}, firstrun.QBox, firstrun.QStarter)
	if strings.Contains(out, "describe it yourself") {
		t.Fatalf("--stack was given, but the picker was shown:\n%s", out)
	}
	if p.Starter != "nextjs" || p.Brief != "with a dark mode" {
		t.Fatalf("plan = starter %q brief %q", p.Starter, p.Brief)
	}
}

func TestASeededRepoKeepsTheTurnThisRepoIntoQuestion(t *testing.T) {
	p, out := pick(t, "add a dark mode\n", firstrun.Plan{Toolchain: nodeOnly, Seeded: true}, firstrun.QBox)
	if strings.Contains(out, "describe it yourself") {
		t.Fatalf("a seeded repo was offered a starter:\n%s", out)
	}
	if p.Brief != "add a dark mode" || p.Starter != "" {
		t.Fatalf("plan = %+v", p)
	}
}
