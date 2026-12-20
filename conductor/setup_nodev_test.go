package conductor_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/conductor"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
)

func seedGodotProject(t *testing.T, h *canonical.Host, pin string) {
	t.Helper()
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "seed")
	if err := sbGit.Run(ctx, "", "clone", "--branch", "main", h.Bare, dir); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "project.godot", "config_version=5\n\n[application]\nconfig/name=\"Platformer\"\nrun/main_scene=\"res://main.tscn\"\n")
	write(t, dir, "main.tscn", "[gd_scene format=3]\n\n[node name=\"Main\" type=\"Node2D\"]\n")
	c := &sbGit.Cmd{Dir: dir, Env: sbGit.SessionIdentity("someone", pin).EnvVars()}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-m", "seed my game"}, {"push", "origin", "main"}} {
		if err := c.Run(ctx, args...); err != nil {
			t.Fatalf("seed %v: %v", args, err)
		}
	}
}

func setupPromptFor(t *testing.T, pin, brief string, seed func(*testing.T, *canonical.Host, string)) string {
	t.Helper()
	ctx := context.Background()
	h := newCanonical(t, pin, "")
	seed(t, h, pin)
	if err := conductor.WriteBrief(ctx, h, sbGit.SessionIdentity("host", pin), brief); err != nil {
		t.Fatal(err)
	}
	var prompt string
	s := &conductor.Setup{
		Host: h, ID: sbGit.SessionIdentity("conductor", pin),
		Agent: func(_ context.Context, _, p string, _ func(string)) error { prompt = p; return nil },
	}
	if err := s.Tick(ctx); err != nil {
		t.Fatalf("setup tick: %v", err)
	}
	if prompt == "" {
		t.Fatal("setup never prompted its agent")
	}
	return prompt
}

func hardRules(prompt string) []string {
	var rules []string
	for _, l := range strings.Split(prompt, "\n") {
		if strings.HasPrefix(l, "- ") {
			rules = append(rules, l)
		}
	}
	return rules
}

func TestTheSetupPromptForAGameDoesNotDemandADevServer(t *testing.T) {
	prompt := setupPromptFor(t, "godot1", "a small 2D platformer in Godot", seedGodotProject)

	for _, rule := range hardRules(prompt) {
		if strings.Contains(rule, "dev script in package.json") && !strings.Contains(rule, "HTTP") {
			t.Errorf("the prompt still asks every project for a package.json dev script:\n%s", rule)
		}
		if strings.Contains(rule, "PORT") && !strings.Contains(rule, "HTTP") {
			t.Errorf("the prompt has a PORT rule that is not scoped to projects that serve HTTP:\n%s", rule)
		}
	}
	lower := strings.ToLower(prompt)
	for _, want := range []string{"game", "native mobile app", "leave `dev` unset", "do not add node"} {
		if !strings.Contains(lower, want) {
			t.Errorf("the prompt does not say %q, so a game gets a web server invented for it:\n%s", want, prompt)
		}
	}
}

func TestTheSetupPromptStillGivesAWebProjectThePortRules(t *testing.T) {
	prompt := setupPromptFor(t, "webp01", "add a dark mode toggle", seedProject)
	for _, want := range []string{
		"read its port from the PORT environment variable",
		"default to 3000 when PORT is unset",
		"accept connections from outside localhost",
		"Never hard-code the port",
		"server: { port: Number(process.env.PORT) || 3000, strictPort: true, host: true }",
		"*.club.localhost",
		"dev script in package.json",
		"committed lockfile",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the web prompt lost %q:\n%s", want, prompt)
		}
	}
}
