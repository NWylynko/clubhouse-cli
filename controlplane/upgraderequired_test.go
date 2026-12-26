package controlplane_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
)

func TestA426BecomesTheOneUpgradeSentenceOnEveryClientPath(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		http.Error(w, "club is too old for this control plane\n\n"+
			"  your version: 0.0.0-dev\n  minimum:      v9.4.0\n\n"+
			"Fix: re-run install.sh to upgrade club, then rejoin the session.\n",
			http.StatusUpgradeRequired)
	}))
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var c *controlplane.Client

	claimErr := func() error {
		_, err := c.Claim(ctx, controlplane.ClaimRequest{PIN: "upgrd1", MemberName: "host"})
		return err
	}
	sessionErr := func() error {
		_, err := c.Session(ctx, "upgrd1")
		return err
	}
	cycleErr := func() error {
		_, err := c.MemberSync(ctx, "upgrd1", "m-old", controlplane.MemberSync{})
		return err
	}
	leaseErr := func() error {
		_, err := c.ClaimLease(ctx, "upgrd1", controlplane.LeaseRequest{Service: controlplane.ServiceGit, MemberID: "m-old"})
		return err
	}
	knockErr := func() error {
		_, err := c.Redeem(ctx, "upgrd1", controlplane.RedeemRequest{Name: "alice", RequestID: "req-upgrd"}, nil)
		return err
	}

	for _, tc := range []struct {
		door string
		call func() error
	}{
		{"claim", claimErr},
		{"session GET", sessionErr},
		{"the member cycle", cycleErr},
		{"a lease claim", leaseErr},
		{"the knock", knockErr},
	} {
		c = controlplane.NewClient(srv.URL)
		c.RememberMembership("upgrd1", "m-old", "secret-old")
		asked.Store(0)
		err := tc.call()
		if n := asked.Load(); n != 1 {
			t.Fatalf("%s: asked %d times, want once", tc.door, n)
		}
		if err == nil {
			t.Fatalf("%s: a 426 produced no error at all", tc.door)
		}
		if !errors.Is(err, controlplane.ErrUpgradeRequired) {
			t.Fatalf("%s: 426 mapped to %v, want ErrUpgradeRequired — nothing downstream can tell "+
				"\"you are too old\" from an ordinary failure", tc.door, err)
		}
		if err.Error() != controlplane.ErrUpgradeRequired.Error() {
			t.Fatalf("%s renders:\n\t%s\nwant exactly one sentence:\n\t%s",
				tc.door, err.Error(), controlplane.ErrUpgradeRequired.Error())
		}
	}
}

func TestTheHeldStreamMapsA426ToTheUpgradeSentence(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	var opens int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/events") {
			opens++
		}
		http.Error(w, "club is too old for this control plane\n\n  your version: 0.0.0-dev\n",
			http.StatusUpgradeRequired)
	}))
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c := controlplane.NewClient(srv.URL)
	c.RememberMembership("upgrd2", "m-old", "secret-old")
	_, err := c.WatchOnce(ctx, "upgrd2", 0)
	if !errors.Is(err, controlplane.ErrUpgradeRequired) {
		t.Fatalf("the events stream mapped a 426 to %v, want ErrUpgradeRequired", err)
	}
	if err.Error() != controlplane.ErrUpgradeRequired.Error() {
		t.Fatalf("the events stream renders:\n\t%s\nwant exactly:\n\t%s", err.Error(), controlplane.ErrUpgradeRequired.Error())
	}
	if opens != 1 {
		t.Fatalf("one WatchOnce opened the stream %d times", opens)
	}
}
