package conductor_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/conductor"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
)

func TestSetupOnAMemberServedFromElsewhereRunsOnce(t *testing.T) {
	captureLog(t)
	ctx := context.Background()
	served := briefedHost(t)
	var runs int
	agent := func(_ context.Context, dir, _ string, _ func(string)) error {
		runs++
		return os.WriteFile(filepath.Join(dir, "app.js"), []byte(fmt.Sprintf("export const run = %d\n", runs)), 0o644)
	}
	newSetup := func() *conductor.Setup {
		replica, err := canonical.OpenRemote(ctx, t.TempDir(), "bkoff1", served.Bare)
		if err != nil {
			t.Fatal(err)
		}
		return &conductor.Setup{Host: replica, ID: sbGit.SessionIdentity("conductor", "bkoff1"), Harness: "claude", Agent: agent}
	}
	first, second := newSetup(), newSetup()
	if err := first.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if err := first.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if err := second.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if runs != 1 {
		t.Fatalf("setup ran %d times; once it has landed on main, neither the next tick nor another setup role may run it again", runs)
	}
}
