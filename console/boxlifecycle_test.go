package console_test

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/nwylynko/clubhouse-cli/console"
	"github.com/nwylynko/clubhouse-cli/controlplane"
)

func feedOf(t *testing.T, events ...controlplane.Event) string {
	t.Helper()
	m := newModel(t, console.Options{PIN: "2lmymb", Me: "nick"})
	send(m, console.SessionMsg(session("2lmymb", member("nick", true))))
	send(m, console.EventsMsg(events))
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	return frame(m)
}

func TestTheFeedTellsTheBoxLifecycleAsSentences(t *testing.T) {
	out := feedOf(t,
		controlplane.Event{Seq: 1, Kind: "lease.released", Payload: map[string]any{"service": "git", "owner": "box"}},
		controlplane.Event{Seq: 2, Kind: "member.left", Payload: map[string]any{"id": "m_box", "name": "box", "role": "box"}},
		controlplane.Event{Seq: 3, Kind: "box.requested", Payload: map[string]any{"provider": "docker", "restart": true}},
		controlplane.Event{Seq: 4, Kind: "member.joined", Payload: map[string]any{"id": "m_box2", "name": "box", "role": "box"}},
		controlplane.Event{Seq: 5, Kind: "lease.claimed", Payload: map[string]any{"service": "git", "owner": "box", "memberId": "m_box2"}},
	)
	for _, want := range []string{
		"box released git",
		"box left",
		"starting the session's box again",
		"box joined",
		"box took git",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("the feed never says %q:\n%s", want, out)
		}
	}
	for _, raw := range []string{"lease.released", "member.left", "box.requested", "lease.claimed"} {
		if strings.Contains(out, raw) {
			t.Fatalf("the feed still shows the raw kind %q:\n%s", raw, out)
		}
	}
}

func TestTheFeedSaysWhyTheBoxCouldNotComeBack(t *testing.T) {
	out := feedOf(t,
		controlplane.Event{Seq: 1, Kind: "member.left", Payload: map[string]any{"id": "m_box", "name": "box", "role": "box"}},
		controlplane.Event{Seq: 2, Kind: "box.requested", Payload: map[string]any{"provider": "docker", "restart": true}},
		controlplane.Event{Seq: 3, Kind: "box.failed", Payload: map[string]any{"reason": "no capacity for a replacement container"}},
	)
	for _, want := range []string{"could not", "no capacity for a replacement container"} {
		if !strings.Contains(out, want) {
			t.Fatalf("the feed never says %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "box.failed") {
		t.Fatalf("the feed still shows the raw kind box.failed:\n%s", out)
	}

	out = feedOf(t,
		controlplane.Event{Seq: 1, Kind: "box.boot-failed", Payload: map[string]any{"reason": "no member is serving git yet"}},
	)
	for _, want := range []string{"could not boot", "no member is serving git yet"} {
		if !strings.Contains(out, want) {
			t.Fatalf("the feed never says %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "box.boot-failed") {
		t.Fatalf("the feed still shows the raw kind box.boot-failed:\n%s", out)
	}
}

func TestAMemberEventWithNoNameStillNamesSomebody(t *testing.T) {
	out := feedOf(t,
		controlplane.Event{Seq: 1, Kind: "member.left", Payload: map[string]any{"id": "m_box"}},
	)
	if !strings.Contains(out, "m_box left") {
		t.Fatalf("a member.left carrying only an id rendered anonymously:\n%s", out)
	}
}

func TestNoKindTheControlPlaneEmitsRendersAsItsRawName(t *testing.T) {
	for _, tc := range []struct {
		kind    string
		payload map[string]any
		want    string
	}{
		{"member.joined", map[string]any{"name": "ada", "role": "client"}, "ada joined"},
		{"member.left", map[string]any{"id": "m_ada", "name": "ada", "role": "client"}, "ada left"},
		{"member.knock", map[string]any{"name": "ada", "machine": "laptop"}, "join request"},
		{"member.declined", map[string]any{"name": "ada"}, "declined"},
		{"session.access", map[string]any{"access": "closed", "by": "m_nick"}, "closed"},
		{"host.cutover", map[string]any{"generation": float64(3), "newGitUrl": "club://2lmymb/git/canonical.git", "from": "nick"}, "git moved"},
		{"endpoint.cleared", map[string]any{"kind": "dev", "generation": float64(2)}, "dev endpoint cleared"},
		{"endpoint.changed", map[string]any{"kind": "git", "url": "club://2lmymb/git/canonical.git"}, "git endpoint"},
		{"lease.claimed", map[string]any{"service": "conductor", "owner": "ada"}, "ada took conductor"},
		{"lease.released", map[string]any{"service": "conductor", "owner": "ada"}, "ada released conductor"},
		{"lease.handover", map[string]any{"service": "git", "to": "ada"}, "git handed to ada"},
		{"box.requested", map[string]any{"provider": "docker"}, "box"},
		{"box.failed", map[string]any{"reason": "image unpullable"}, "image unpullable"},
		{"box.boot-failed", map[string]any{"reason": "no git holder"}, "no git holder"},
		{controlplane.EventSyncPushed, map[string]any{"member": "ada", "branch": "client/ada", "intent": "the login form"}, "the login form"},
		{controlplane.EventMergeApplied, map[string]any{"branch": "client/ada", "intent": "the login form"}, "merge landed"},
		{controlplane.EventPlacementFailed, map[string]any{"service": "git", "member": "ada", "reason": "port busy"}, "port busy"},
		{"main.advanced", map[string]any{}, "main advanced"},
		{"conductor.elected", map[string]any{"elector": "ada"}, "ada is conducting"},
		{"role.working", map[string]any{"role": "merger", "activity": "merging"}, "merger working"},
		{"role.idle", map[string]any{"role": "merger"}, "merger idle"},
		{"error.detected", map[string]any{}, "error detected"},
		{"error.resolved", map[string]any{}, "error resolved"},
		{controlplane.EventMirrorFailed, map[string]any{"reason": "no_token", "attempts": float64(1)}, "no GITHUB_TOKEN"},
		{controlplane.EventMirrorRecovered, map[string]any{"attempts": float64(3)}, "pushing again"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			out := feedOf(t, controlplane.Event{Seq: 1, Kind: tc.kind, Payload: tc.payload})
			if strings.Contains(out, tc.kind) {
				t.Fatalf("%q reaches the feed as its raw kind:\n%s", tc.kind, out)
			}
			if !strings.Contains(out, tc.want) {
				t.Fatalf("%q did not render as %q:\n%s", tc.kind, tc.want, out)
			}
		})
	}
}
