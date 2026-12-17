package console_test

import (
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/console"
	"github.com/nwylynko/clubhouse-cli/controlplane"
)

func TestTheUsersTabShowsTheDisplayNameAndTickBesideTheMemberName(t *testing.T) {
	m := newModel(t, console.Options{PIN: "kx7m2p", Me: "nick"})
	send(m, console.PendingMsg{
		{ID: "m_ada", Name: "ada", Machine: "ada-mbp", State: controlplane.MemberPending, Verified: true, AccountName: "Ada Lovelace"},
		{ID: "m_eve", Name: "eve", Machine: "eve-mbp", State: controlplane.MemberPending},
	})
	send(m, console.SessionMsg(session("kx7m2p",
		controlplane.Member{ID: "m_nick", Name: "nick", Online: true, State: controlplane.MemberAdmitted, Verified: true, AccountName: "Nick W"},
	)))
	goUsers(m)
	out := frame(m)
	for _, want := range []string{"Ada Lovelace ✓ (ada)@ada-mbp", "Nick W ✓ (nick)", "signed in"} {
		if !strings.Contains(out, want) {
			t.Fatalf("users tab missing %q:\n%s", want, out)
		}
	}
	var eve string
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "eve@eve-mbp") {
			eve = l
		}
	}
	if eve == "" || strings.Contains(eve, "✓") || strings.Contains(eve, "signed in") || !strings.Contains(eve, "join request") {
		t.Fatalf("an unsigned join request should read as eve@eve-mbp … join request, with no ✓ and nothing about signing in: %q", eve)
	}
}

func TestAMemberLabelNeverShowsATickWithoutVerification(t *testing.T) {
	for _, c := range []struct {
		name, account string
		verified      bool
		want          string
	}{
		{"nick", "", false, "nick"},
		{"nick", "Ada Lovelace", false, "nick"},
		{"nick", "Ada Lovelace", true, "Ada Lovelace ✓ (nick)"},
		{"nick", "nick", true, "nick ✓"},
		{"nick", "", true, "nick ✓"},
	} {
		if got := controlplane.MemberLabel(c.name, c.verified, c.account); got != c.want {
			t.Fatalf("MemberLabel(%q, %v, %q) = %q, want %q", c.name, c.verified, c.account, got, c.want)
		}
	}
}
