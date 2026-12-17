package console_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/nwylynko/clubhouse-cli/console"
	"github.com/nwylynko/clubhouse-cli/controlplane"
)

func TestUsersTabAcceptsAJoinRequestByKeypress(t *testing.T) {
	var gotID, gotDecision string
	m := newModel(t, console.Options{
		PIN: "kx7m2p", Me: "nick",
		Decide: func(_ context.Context, id, decision string) error {
			gotID, gotDecision = id, decision
			return nil
		},
	})
	send(m, console.PendingMsg{
		{ID: "m_ada", Name: "ada", Machine: "ada-mbp", State: controlplane.MemberPending},
	})
	send(m, console.SessionMsg(session("kx7m2p",
		controlplane.Member{ID: "m_nick", Name: "nick", Online: true, State: controlplane.MemberAdmitted},
	)))

	goUsers(m)
	out := frame(m)
	if !strings.Contains(out, "ada") {
		t.Fatalf("users tab missing ada:\n%s", out)
	}
	if !strings.Contains(out, "pending") && !strings.Contains(out, "join request") {
		t.Fatalf("users tab missing pending join request state:\n%s", out)
	}

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")})
	if cmd != nil {
		send(m, cmd())
	}
	if gotID != "m_ada" || gotDecision != controlplane.DecisionAccept {
		t.Fatalf("accept keypress decided id=%q decision=%q, want m_ada/accept", gotID, gotDecision)
	}

	send(m, console.PendingMsg{})
	send(m, console.SessionMsg(session("kx7m2p",
		controlplane.Member{ID: "m_nick", Name: "nick", Online: true, State: controlplane.MemberAdmitted},
		controlplane.Member{ID: "m_ada", Name: "ada", Online: true, State: controlplane.MemberAdmitted, Machine: "ada-mbp"},
	)))
	out = frame(m)
	if !strings.Contains(out, "ada") || !strings.Contains(out, "active") {
		t.Fatalf("accepted member did not become active on the roster:\n%s", out)
	}
}

func TestUsersTabSelectionPinsToRequestID(t *testing.T) {
	var decided string
	m := newModel(t, console.Options{
		PIN: "kx7m2p", Me: "nick",
		Decide: func(_ context.Context, id, _ string) error {
			decided = id
			return nil
		},
	})
	send(m, console.SessionMsg(session("kx7m2p",
		controlplane.Member{ID: "m_nick", Name: "nick", Online: true, State: controlplane.MemberAdmitted},
	)))
	send(m, console.PendingMsg{
		{ID: "m_sam", Name: "sam", Machine: "sam-mbp", State: controlplane.MemberPending},
	})
	goUsers(m)

	for i := 0; i < 5; i++ {
		if strings.Contains(frame(m), "> nick") {
			break
		}
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	}
	if !strings.Contains(frame(m), "> nick") {
		t.Fatalf("could not select nick:\n%s", frame(m))
	}

	send(m, console.PendingMsg{
		{ID: "m_sam", Name: "sam", Machine: "sam-mbp", State: controlplane.MemberPending},
		{ID: "m_zoe", Name: "zoe", Machine: "zoe-air", State: controlplane.MemberPending},
	})
	if !strings.Contains(frame(m), "> nick") {
		t.Fatalf("a new knock moved the selection off nick:\n%s", frame(m))
	}

	send(m, console.PendingMsg{
		{ID: "m_zoe", Name: "zoe", Machine: "zoe-air", State: controlplane.MemberPending},
	})
	out := frame(m)
	if !strings.Contains(out, "> nick") {
		t.Fatalf("withdrawing a request moved the selection:\n%s", out)
	}
	if !strings.Contains(out, "sam") || !strings.Contains(out, "declined") {
		t.Fatalf("withdrawn request did not stay marked on the roster:\n%s", out)
	}

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")})
	if cmd != nil {
		send(m, cmd())
	}
	if decided != "m_nick" {
		t.Fatalf("accept followed the selection id=%q, want m_nick (pinned)", decided)
	}
}

func TestUsersTabKeepsLeftMembersOffTheDashboardCount(t *testing.T) {
	m := newModel(t, console.Options{PIN: "kx7m2p", Me: "nick"})
	send(m, console.SessionMsg(session("kx7m2p",
		controlplane.Member{ID: "m_nick", Name: "nick", Online: true, State: controlplane.MemberAdmitted},
		controlplane.Member{ID: "m_ada", Name: "ada", Online: true, State: controlplane.MemberAdmitted},
	)))
	if !strings.Contains(memberLine(frame(m)), "2") {
		t.Fatalf("want 2 online:\n%s", frame(m))
	}
	send(m, console.SessionMsg(session("kx7m2p",
		controlplane.Member{ID: "m_nick", Name: "nick", Online: true, State: controlplane.MemberAdmitted},
	)))
	goUsers(m)
	out := frame(m)
	if !strings.Contains(out, "ada") || !strings.Contains(out, "left") {
		t.Fatalf("left member missing from roster:\n%s", out)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("1")})
	line := memberLine(frame(m))
	if strings.Contains(line, "2") {
		t.Fatalf("left member still counted on the dashboard:\n%s", line)
	}
	if !strings.Contains(line, "1") {
		t.Fatalf("dashboard should show 1 online:\n%s", line)
	}
}

func TestUsersTabRefusedDecisionShowsAndClearsOnTheBanner(t *testing.T) {
	fail := true
	m := newModel(t, console.Options{
		PIN: "kx7m2p", Me: "nick",
		Decide: func(context.Context, string, string) error {
			if fail {
				return errors.New("join request already decided")
			}
			return nil
		},
	})
	send(m, console.PendingMsg{
		{ID: "m_ada", Name: "ada", State: controlplane.MemberPending},
	})
	send(m, console.SessionMsg(session("kx7m2p",
		controlplane.Member{ID: "m_nick", Name: "nick", Online: true, State: controlplane.MemberAdmitted},
	)))
	goUsers(m)
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")})
	if cmd != nil {
		send(m, cmd())
	}
	if !strings.Contains(frame(m), "already decided") {
		t.Fatalf("refused decision missing from banner:\n%s", frame(m))
	}
	fail = false
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")})
	if cmd != nil {
		send(m, cmd())
	}
	if strings.Contains(frame(m), "already decided") {
		t.Fatalf("banner fossilised after a successful decision:\n%s", frame(m))
	}
}

func TestDashboardAndTabHeaderShowPendingJoinRequests(t *testing.T) {
	m := newModel(t, console.Options{PIN: "kx7m2p", Me: "nick"})
	send(m, console.PendingMsg{
		{ID: "m_a", Name: "ada", State: controlplane.MemberPending},
		{ID: "m_b", Name: "bea", State: controlplane.MemberPending},
	})
	send(m, console.SessionMsg(session("kx7m2p",
		controlplane.Member{ID: "m_nick", Name: "nick", Online: true, State: controlplane.MemberAdmitted},
	)))
	out := frame(m)
	if !strings.Contains(out, "users (2)") {
		t.Fatalf("tab bar missing users (2):\n%s", out)
	}
	if !strings.Contains(memberLine(out), "2 join request") {
		t.Fatalf("dashboard missing pending count:\n%s", memberLine(out))
	}
}

func TestUsersTabFlipsAccessByKeypress(t *testing.T) {
	var got string
	m := newModel(t, console.Options{
		PIN: "kx7m2p", Me: "nick",
		SetAccess: func(_ context.Context, access string) error {
			got = access
			return nil
		},
	})
	s := session("kx7m2p", controlplane.Member{ID: "m_nick", Name: "nick", Online: true, State: controlplane.MemberAdmitted})
	s.Access = controlplane.AccessOpen
	send(m, console.SessionMsg(s))
	goUsers(m)
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("c")})
	if cmd != nil {
		send(m, cmd())
	}
	if got != controlplane.AccessClosed {
		t.Fatalf("access flip = %q, want closed", got)
	}
}

func goUsers(m *console.Model) {
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("4")})
}
