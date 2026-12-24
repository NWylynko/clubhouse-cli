package flows_test

import (
	"context"
	"strings"
	"testing"
	"time"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
)

func TestABoxSaysWhichMainItHasEachTimeItMoves(t *testing.T) {
	t.Parallel()
	b := laptopSession(t)
	b.waitForBoxToServe(b.startBox())
	saysItsMain := func(when string) string {
		t.Helper()
		var has string
		waitFor(t, "the box to say which main it has "+when, 30*time.Second, func() bool {
			out, err := sbGit.Output(context.Background(), b.main(b.box), "rev-parse", "refs/heads/main")
			has = strings.TrimSpace(out)
			if err != nil {
				return false
			}
			s, _ := b.cp.Session(b.pin)
			for _, m := range s.Members {
				if m.ID == b.boxID {
					return m.MainMirrorSHA == has && m.MainMirrorHeight > 0
				}
			}
			return false
		})
		return has
	}
	first := saysItsMain("once it serves")
	b.sync("after.txt")
	b.ana.mustClub(b.ana.work(b.pin), "conductor", "--once", "--pin", b.pin)
	b.waitForMain(b.box, "after.txt")
	if second := saysItsMain("after a merge"); second == first {
		t.Fatal("main did not move, so this proves nothing")
	}
}
