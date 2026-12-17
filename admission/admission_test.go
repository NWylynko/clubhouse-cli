package admission_test

import (
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/admission"
	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/logx"
)

func TestWaitLineNamesAcceptors(t *testing.T) {
	got := admission.WaitLine("ab12cd", []string{"nick@nicks-macbook", "sam@sam-mbp"})
	if !strings.Contains(got, "waiting to be let into ab12cd") {
		t.Fatalf("missing wait phrase: %s", got)
	}
	if !strings.Contains(got, "nick@nicks-macbook") || !strings.Contains(got, "sam@sam-mbp") {
		t.Fatalf("missing acceptors: %s", got)
	}
}

func TestWaitLineWithNoHumansIsLegible(t *testing.T) {
	got := admission.WaitLine("ab12cd", nil)
	if !strings.Contains(got, "nobody is in this session right now") {
		t.Fatalf("empty acceptors must say so: %s", got)
	}
}

func TestLogEventsSkipsInvitesWithoutAcceptedBy(t *testing.T) {
	admission.LogEvents([]controlplane.Event{
		{Kind: "member.joined", Payload: map[string]any{"name": "box"}},
		{Kind: "member.knock", Payload: map[string]any{"name": "ada", "machine": "ada-mbp", "id": "m_1"}},
		{Kind: "member.joined", Payload: map[string]any{"name": "ada", "acceptedBy": "m_nick"}},
		{Kind: "member.declined", Payload: map[string]any{"name": "bea"}},
	})
}

func TestAJoinRequestFromSomeoneNotSignedInSaysNothingAboutSigningIn(t *testing.T) {
	var buf strings.Builder
	prev := logx.SetOutput(&buf)
	t.Cleanup(func() { logx.SetOutput(prev) })
	admission.LogEvents([]controlplane.Event{
		{Kind: "member.knock", Payload: map[string]any{"name": "eve", "machine": "eve-mbp", "id": "m_eve"}},
		{Kind: "member.knock", Payload: map[string]any{"name": "ada", "machine": "ada-mbp", "id": "m_ada", "verified": true, "accountName": "Ada Lovelace"}},
	})
	var eve, ada string
	for _, l := range strings.Split(buf.String(), "\n") {
		switch {
		case strings.Contains(l, "@eve-mbp"):
			eve = l
		case strings.Contains(l, "@ada-mbp"):
			ada = l
		}
	}
	if eve == "" || strings.Contains(eve, "signed in") || !strings.Contains(eve, "club members accept m_eve") {
		t.Fatalf("an unsigned join request should name eve and the accept command, and nothing about signing in: %q\n%s", eve, buf.String())
	}
	if !strings.Contains(ada, "Ada Lovelace ✓") || !strings.Contains(ada, "signed in") {
		t.Fatalf("a signed-in join request keeps its ✓: %q\n%s", ada, buf.String())
	}
}
