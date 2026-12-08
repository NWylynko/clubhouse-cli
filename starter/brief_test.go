package starter_test

import (
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/starter"
)

func TestTheBriefNamesTheStarterAndHowItMustRun(t *testing.T) {
	s, _ := starter.Lookup("nextjs")
	b := starter.Brief(s, "")
	for _, want := range []string{"Starter: Next.js", "JavaScript / TypeScript", "official", "non-interactively", "0.0.0.0", "port in PORT, defaulting to 3000"} {
		if !strings.Contains(b, want) {
			t.Errorf("brief does not say %q:\n%s", want, b)
		}
	}
	if strings.Contains(b, "Then:") {
		t.Errorf("no prompt was given, but the brief asks for more:\n%s", b)
	}
	if strings.Contains(b, "\n") {
		t.Errorf("the brief is one line (it is quoted in every agent's contract):\n%s", b)
	}
}

func TestThePromptComesAfterTheStarter(t *testing.T) {
	s, _ := starter.Lookup("fastapi")
	b := starter.Brief(s, "  a todo api with auth  ")
	i, j := strings.Index(b, "Starter: FastAPI"), strings.Index(b, "Then: a todo api with auth")
	if i < 0 || j < 0 || i > j {
		t.Fatalf("brief = %q, want the starter first and then the prompt", b)
	}
}

func TestAHintReachesTheBrief(t *testing.T) {
	for _, s := range starter.Registry {
		if s.Hint == "" {
			continue
		}
		if b := starter.Brief(s, ""); !strings.Contains(b, s.Hint) {
			t.Errorf("%s: hint %q is not in the brief:\n%s", s.ID, s.Hint, b)
		}
	}
}

func TestNoStarterMeansTheBriefIsJustThePrompt(t *testing.T) {
	if b := starter.Brief(starter.Starter{}, "a plant tracker"); b != "a plant tracker" {
		t.Fatalf("brief = %q", b)
	}
	if b := starter.Brief(starter.Starter{}, ""); b != "" {
		t.Fatalf("an empty project produced a brief: %q", b)
	}
}
