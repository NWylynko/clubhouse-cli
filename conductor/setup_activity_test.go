package conductor_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/conductor"
	"github.com/nwylynko/clubhouse-cli/controlplane"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
)

func TestSetupActivityFollowsTheAgentWhileItWorks(t *testing.T) {
	pin := "act111"
	h := newCanonical(t, pin, "vite react app")
	board := &conductor.StateBoard{}

	seen := make(chan string, 8)
	role := &conductor.Setup{
		Host: h, ID: sbGit.SessionIdentity("conductor", pin),
		Harness: "cursor", States: board,
		Agent: func(ctx context.Context, dir, prompt string, onActivity func(string)) error {
			for _, step := range []string{
				"npm create vite@latest .", "edit vite.config.ts", "npm install",
			} {
				onActivity(step)
				seen <- board.Snapshot()[conductor.RoleSetup].Activity
			}
			return nil
		},
	}
	if err := role.Tick(context.Background()); err != nil {
		t.Fatalf("tick: %v", err)
	}
	close(seen)

	var got []string
	for a := range seen {
		got = append(got, a)
	}
	if len(got) != 3 {
		t.Fatalf("sampled %d activities, want 3: %q", len(got), got)
	}
	for i, want := range []string{"npm create vite@latest .", "edit vite.config.ts", "npm install"} {
		if !strings.Contains(got[i], want) {
			t.Errorf("activity %d = %q, want it to mention %q", i, got[i], want)
		}
	}
}

func TestSinceMeasuresTheWorkNotTheLatestActivity(t *testing.T) {
	board := &conductor.StateBoard{}
	board.Working(conductor.RoleSetup, "npm create vite@latest .")
	first := board.Snapshot()[conductor.RoleSetup].Since

	time.Sleep(10 * time.Millisecond)
	board.Working(conductor.RoleSetup, "npm install")
	got := board.Snapshot()[conductor.RoleSetup]

	if got.Activity != "npm install" {
		t.Errorf("activity = %q, want the newest one", got.Activity)
	}
	if !got.Since.Equal(first) {
		t.Errorf("Since moved from %v to %v — the elapsed timer restarts on every activity change", first, got.Since)
	}

	board.Idle(conductor.RoleSetup)
	board.Working(conductor.RoleSetup, "npm install")
	if board.Snapshot()[conductor.RoleSetup].Since.Equal(first) {
		t.Errorf("Since survived an idle — a new piece of work must restart the timer")
	}
	if board.Snapshot()[conductor.RoleSetup].State != controlplane.RoleWorking {
		t.Errorf("state did not return to working")
	}
}
