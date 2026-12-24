package flows_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/internal/fakecontrol"
	"github.com/nwylynko/clubhouse-cli/session"
)

func TestABoxThatLostTheOnlyCopyOfMainStopsInsteadOfServingAnEmptyOne(t *testing.T) {
	t.Parallel()
	for name, replaced := range map[string]bool{
		"restarted as the same member":        false,
		"replaced by a new box after it left": true,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			const pin = "onlybx"
			ctx := context.Background()
			cp := fakecontrol.Start(t)
			cp.UseRelay()
			if _, err := controlplane.NewClient(cp.URL).Claim(ctx, controlplane.ClaimRequest{PIN: pin, HostMachine: "laptop"}); err != nil {
				t.Fatal(err)
			}
			id, secret := cp.InviteBox(pin)
			boot := func(name string) (*machine, *daemon) {
				m := newMachine(t, cp, name)
				m.env = append(m.env, "CLUB_MEMBER_ID="+id, "CLUB_MEMBER_SECRET="+secret)
				return m, m.start(m.home, "_host", "--pin", pin, "--serve-only", "--takeover")
			}

			_, first := boot("first")
			waitFor(t, "the box to say which main it has", time.Minute, func() bool {
				s, _ := cp.Session(pin)
				for _, m := range s.Members {
					if m.ID == id {
						return m.MainMirrorSHA != ""
					}
				}
				return false
			})
			if err := first.cmd.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			<-first.done
			if replaced {
				old := controlplane.NewClient(cp.URL)
				old.RememberMembership(pin, id, secret)
				if err := old.LeaveMember(ctx, pin, id); err != nil {
					t.Fatal(err)
				}
				id, secret = cp.InviteBox(pin)
			}

			m, second := boot("second")
			waitFor(t, "the box with an empty disk to stop", time.Minute, func() bool {
				if strings.Contains(second.output(), "serving session git at") {
					t.Fatal("it served an empty main over the one that was lost")
				}
				return second.exited()
			})
			if why := cp.BoxBootFailure(pin); !strings.Contains(why, "no live member holds one") {
				t.Errorf("the control plane was told %q, want why the box can't serve", why)
			}
			if session.IsBareRepo((&boxMove{pin: pin}).main(m)) {
				t.Error("the box that refused left a main behind")
			}
		})
	}
}
