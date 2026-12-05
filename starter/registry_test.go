package starter_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/starter"
)

var idShape = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

func TestEveryStarterIsAUsableEntry(t *testing.T) {
	seen := map[string]bool{}
	langs := map[string]bool{}
	for _, l := range starter.Languages {
		langs[l.Key] = true
	}
	for _, s := range starter.Registry {
		if !idShape.MatchString(s.ID) {
			t.Errorf("%q is not a flag-safe id", s.ID)
		}
		if seen[s.ID] {
			t.Errorf("%q is in the registry twice", s.ID)
		}
		seen[s.ID] = true
		if s.ID == starter.Empty {
			t.Errorf("%q is reserved for the empty project", s.ID)
		}
		if !langs[s.Lang] {
			t.Errorf("%s: language %q is not in starter.Languages, so the picker never shows it", s.ID, s.Lang)
		}
		if s.Label == "" {
			t.Errorf("%s has no label", s.ID)
		}
	}
}

func TestEveryLanguageHasAStarter(t *testing.T) {
	for _, l := range starter.Languages {
		if len(starter.ForLanguage(l.Key)) == 0 {
			t.Errorf("language %s has no starters, so its picker row leads nowhere", l.Key)
		}
	}
}

func TestTheTicketsStartersAreAllOffered(t *testing.T) {
	for _, id := range []string{
		"nextjs", "vite-react", "vite-vue", "sveltekit", "astro", "nuxt", "react-router", "express", "hono", "nestjs", "node",
		"bun-hono", "bun", "fastapi", "django", "flask", "python", "go-nethttp", "gin", "echo", "go",
		"laravel", "symfony", "php", "rails", "sinatra", "static",
	} {
		if _, ok := starter.Lookup(id); !ok {
			t.Errorf("starter %q is missing", id)
		}
	}
}

func TestResolveRejectsAnUnknownIDNamingTheChoices(t *testing.T) {
	_, err := starter.Resolve("nextjss")
	if err == nil {
		t.Fatal("an unknown id resolved")
	}
	for _, id := range []string{"nextjs", "fastapi", starter.Empty} {
		if !strings.Contains(err.Error(), id) {
			t.Errorf("the error does not list %q:\n%v", id, err)
		}
	}
	s, err := starter.Resolve(starter.Empty)
	if err != nil || s.ID != "" {
		t.Fatalf("empty must resolve to no starter: %+v %v", s, err)
	}
	s, err = starter.Resolve("NextJS")
	if err != nil || s.ID != "nextjs" {
		t.Fatalf("ids are case-insensitive: %+v %v", s, err)
	}
}

func TestKnownIDNeverPassesUserText(t *testing.T) {
	if got := starter.KnownID("NextJS"); got != "nextjs" {
		t.Fatalf("KnownID(NextJS) = %q", got)
	}
	for _, text := range []string{"a todo app with my api key sk-123", "empty", ""} {
		if got := starter.KnownID(text); got != "" {
			t.Fatalf("KnownID(%q) = %q, want nothing", text, got)
		}
	}
}
