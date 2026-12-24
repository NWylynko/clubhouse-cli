package console_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/nwylynko/clubhouse-cli/console"
	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/devserver"
	"github.com/nwylynko/clubhouse-cli/reach"
)

func frame(m *console.Model) string { return m.View() }

func send(m *console.Model, msgs ...tea.Msg) {
	for _, msg := range msgs {
		m.Update(msg)
	}
}

func newModel(t *testing.T, opt console.Options) *console.Model {
	t.Helper()
	if opt.PIN == "" {
		opt.PIN = "kx7m2p"
	}
	m := console.New(opt)
	send(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	return m
}

func session(pin string, members ...controlplane.Member) controlplane.Session {
	return controlplane.Session{
		PIN: pin, Members: members,
		Endpoints: map[string]controlplane.Endpoint{
			controlplane.EndpointDev: {URL: "http://192.168.1.20:3000"},
		},
	}
}

func member(name string, online bool) controlplane.Member {
	return controlplane.Member{
		ID: "m_" + name, Name: name, Online: online, Branch: "client/" + name,
		LastSeenAt: time.Now(),
	}
}

func TestDashboardShowsThePinMembersAndTheDevURL(t *testing.T) {
	m := newModel(t, console.Options{PIN: "kx7m2p", Me: "nick", WorkPath: "/home/nick/.club/sessions/kx7m2p/work"})
	send(m, console.SessionMsg(session("kx7m2p", member("nick", true), member("ada", true))))
	send(m, console.DevURLMsg("http://kx7m2p.club.localhost:31337"))

	out := frame(m)
	for _, want := range []string{"club join kx7m2p", "kx7m2p", "2", "http://kx7m2p.club.localhost:31337", "/home/nick/.club/sessions/kx7m2p/work", "club open"} {
		if !strings.Contains(out, want) {
			t.Fatalf("dashboard is missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "canonical.git") {
		t.Fatalf("the git host address is a debugging fact, not a dashboard one:\n%s", out)
	}
}

func TestAMemberLeavingDropsTheCountInTheNextFrame(t *testing.T) {
	m := newModel(t, console.Options{PIN: "kx7m2p", Me: "nick"})
	send(m, console.SessionMsg(session("kx7m2p", member("nick", true), member("ada", true))))
	if !strings.Contains(frame(m), "2") {
		t.Fatalf("two online members did not render as 2:\n%s", frame(m))
	}
	send(m, console.SessionMsg(session("kx7m2p", member("nick", true), member("ada", false))))
	out := frame(m)
	if strings.Contains(memberLine(out), "2") {
		t.Fatalf("a member going offline did not drop the count:\n%s", out)
	}
}

func TestRoleDotsShowActivityAndAgeOut(t *testing.T) {
	m := newModel(t, console.Options{PIN: "kx7m2p", Me: "nick"})
	s := session("kx7m2p", member("nick", true))
	s.Conductor = &controlplane.ConductorRecord{
		Elector: "nick",
		Roles: map[string]controlplane.RoleAgent{
			"merger": {
				Harness: "claude", State: controlplane.RoleWorking,
				Activity: "claude resolving 2 conflict(s) on client/ada",
				Since:    time.Now(), UpdatedAt: time.Now(),
			},
		},
	}
	send(m, console.SessionMsg(s))
	if !strings.Contains(frame(m), "resolving 2 conflict(s)") {
		t.Fatalf("a working role did not show what it is doing:\n%s", frame(m))
	}

	stale := s
	stale.Conductor = &controlplane.ConductorRecord{
		Elector: "nick",
		Roles: map[string]controlplane.RoleAgent{
			"merger": {
				Harness: "claude", State: controlplane.RoleWorking,
				Activity:  "claude resolving 2 conflict(s) on client/ada",
				Since:     time.Now().Add(-time.Hour),
				UpdatedAt: time.Now().Add(-time.Hour),
			},
		},
	}
	send(m, console.SessionMsg(stale))
	out := frame(m)
	if strings.Contains(out, "resolving 2 conflict(s)") {
		t.Fatalf("a role nobody has published in an hour still reads as working:\n%s", out)
	}
	if !strings.Contains(strings.ToLower(out), "stale") {
		t.Fatalf("the dashboard did not say why the merger has no state:\n%s", out)
	}
}

func TestBehindCountShowsOnTheDashboard(t *testing.T) {
	m := newModel(t, console.Options{PIN: "kx7m2p", Me: "nick"})
	send(m, console.SessionMsg(session("kx7m2p", member("nick", true))))
	send(m, console.BehindMsg(3))
	if !strings.Contains(frame(m), "3 commit(s) behind main") {
		t.Fatalf("behind count not shown:\n%s", frame(m))
	}
	send(m, console.BehindMsg(0))
	if !strings.Contains(dashboardBody(frame(m)), "level with main") {
		t.Fatalf("level with main not shown after behind reset:\n%s", frame(m))
	}
}

func TestFeedTabRendersMembershipAndWorkInOneList(t *testing.T) {
	m := newModel(t, console.Options{PIN: "kx7m2p", Me: "nick"})
	send(m, console.SessionMsg(session("kx7m2p", member("nick", true))))
	send(m, console.EventsMsg{
		{Seq: 1, Kind: "member.joined", Payload: map[string]any{"name": "ada"}},
		{Seq: 2, Kind: controlplane.EventSyncPushed, Payload: map[string]any{
			"member": "ada", "branch": "client/ada", "intent": "add the login form"}},
		{Seq: 3, Kind: controlplane.EventMergeApplied, Payload: map[string]any{
			"branch": "client/ada", "intent": "add the login form", "conflicts": float64(2)}},
		{Seq: 4, Kind: "member.left", Payload: map[string]any{"name": "ada"}},
	})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})

	out := frame(m)
	for _, want := range []string{"ada", "add the login form", "merge"} {
		if !strings.Contains(out, want) {
			t.Fatalf("feed is missing %q:\n%s", want, out)
		}
	}
}

func TestDevTabShowsFollowedLogLines(t *testing.T) {
	m := newModel(t, console.Options{PIN: "kx7m2p", Me: "nick"})
	send(m, console.LogsMsg{
		{Seq: 1, Stream: devserver.StreamStdout, Phase: devserver.PhaseDev, Text: "ready on :3000"},
		{Seq: 2, Stream: devserver.StreamStderr, Phase: devserver.PhaseDev, Text: "Failed to compile"},
	})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")})
	out := frame(m)
	if !strings.Contains(out, "ready on :3000") || !strings.Contains(out, "Failed to compile") {
		t.Fatalf("dev tab did not show the followed log:\n%s", out)
	}
}

func TestAgentTabsStreamOnTheElectorAndPointElsewhereForEveryoneElse(t *testing.T) {
	mine := newModel(t, console.Options{PIN: "kx7m2p", Me: "nick", Elector: true, Roles: []string{"merger"}})
	send(mine, console.AgentOutputMsg{Role: "merger", Text: "reading client/ada's intent\n"})
	mine.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("5")})
	if !strings.Contains(frame(mine), "reading client/ada's intent") {
		t.Fatalf("the elector's own agent tab did not stream:\n%s", frame(mine))
	}

	theirs := newModel(t, console.Options{PIN: "kx7m2p", Me: "ada", Elector: false, Roles: []string{"merger"}})
	s := session("kx7m2p", member("ada", true))
	s.Conductor = &controlplane.ConductorRecord{Elector: "nick", Roles: map[string]controlplane.RoleAgent{
		"merger": {Harness: "claude", State: controlplane.RoleIdle, UpdatedAt: time.Now()},
	}}
	send(theirs, console.SessionMsg(s))
	theirs.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("5")})
	out := frame(theirs)
	if !strings.Contains(out, "nick") {
		t.Fatalf("a non-elector's agent tab did not say whose machine has the stream:\n%s", out)
	}
}

func TestQuitConfirmsAndNamesWhatItStops(t *testing.T) {
	var left int
	m := newModel(t, console.Options{
		PIN: "kx7m2p", Me: "nick",
		Quit: func(context.Context) error { left++; return nil },
	})
	send(m, console.SessionMsg(session("kx7m2p", member("nick", true), member("ada", true))))

	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	out := frame(m)
	if !strings.Contains(out, "kx7m2p") {
		t.Fatalf("the confirm did not name the session it is about to leave:\n%s", out)
	}
	if left != 0 {
		t.Fatal("q left the session before it was confirmed")
	}

	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("n")})
	if left != 0 || m.Quitting() {
		t.Fatal("declining the confirm still left the session")
	}
	if strings.Contains(frame(m), "[y/N]") {
		t.Fatalf("the confirm did not go away after declining:\n%s", frame(m))
	}

	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	if !m.Quitting() {
		t.Fatal("confirming did not record that the quit was accepted")
	}
	if cmd == nil {
		t.Fatal("confirming the quit did nothing at all")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("confirming the quit did not end the program")
	}
	if left != 1 {
		t.Fatalf("confirming did not leave the session (Quit called %d time(s))", left)
	}
}

func TestNoKeypressDrivesTheSession(t *testing.T) {
	var acted int
	m := newModel(t, console.Options{
		PIN: "kx7m2p", Me: "nick",
		Quit: func(context.Context) error { acted++; return nil },
		Decide: func(context.Context, string, string) error {
			acted++
			return nil
		},
	})
	send(m, console.SessionMsg(session("kx7m2p", member("nick", true))))
	for _, r := range "ermdxsl!a0123456789" {
		_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		if cmd != nil {
			send(m, cmd())
		}
	}
	if acted != 0 {
		t.Fatal("a keystroke other than a confirmed quit acted on the session")
	}
}

func memberLine(out string) string {
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(strings.ToLower(line), "member") {
			return line
		}
	}
	return ""
}

func dashboardBody(out string) string {
	_, body, _ := strings.Cut(out, "\n")
	return body
}

func TestFeedRendersEventTimesInTheLocalZone(t *testing.T) {
	m := newModel(t, console.Options{PIN: "kx7m2p", Me: "nick"})
	send(m, console.SessionMsg(session("kx7m2p", member("nick", true))))
	saved := time.Local
	time.Local = time.FixedZone("test", -4*3600)
	t.Cleanup(func() { time.Local = saved })
	at := time.Date(2026, 7, 29, 16, 35, 26, 0, time.UTC)
	send(m, console.EventsMsg{
		{Seq: 1, Kind: "member.joined", Payload: map[string]any{"name": "ada"}, CreatedAt: at},
	})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})

	want := at.Local().Format("15:04:05")
	if out := frame(m); !strings.Contains(out, want) {
		t.Fatalf("feed did not render the event at local %s:\n%s", want, out)
	}
}

func TestFeedDescribesTransitionEvents(t *testing.T) {
	m := newModel(t, console.Options{PIN: "kx7m2p", Me: "nick"})
	send(m, console.SessionMsg(session("kx7m2p", member("nick", true))))
	send(m, console.EventsMsg{
		{Seq: 1, Kind: "endpoint.changed", Payload: map[string]any{"kind": "git", "url": "club://kx7m2p/git/canonical.git"}},
		{Seq: 2, Kind: "conductor.elected", Payload: map[string]any{"elector": "nick", "harness": "claude"}},
		{Seq: 3, Kind: "role.working", Payload: map[string]any{"role": "merger", "activity": "merging client/ada"}},
		{Seq: 4, Kind: "role.idle", Payload: map[string]any{"role": "merger"}},
	})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})

	out := frame(m)
	for _, want := range []string{"git endpoint", "nick", "claude", "merger working", "merging client/ada", "merger idle"} {
		if !strings.Contains(out, want) {
			t.Fatalf("feed is missing %q:\n%s", want, out)
		}
	}
	for _, unwanted := range []string{"endpoint.changed", "role.working", "role.idle", "conductor.elected"} {
		if strings.Contains(out, unwanted) {
			t.Fatalf("feed still shows the raw kind %q:\n%s", unwanted, out)
		}
	}
}

func TestConsoleFindsItsOwnMemberWhenTheNameDiffers(t *testing.T) {
	m := newModel(t, console.Options{
		PIN: "yzm68v", Me: "nick", MemberID: "m_nick",
	})
	host := controlplane.Member{
		ID: "m_box", Name: "host", Role: controlplane.RoleBox, Online: true,
		Branch: "client/host", LastSeenAt: time.Now(),
	}
	nick := controlplane.Member{
		ID: "m_nick", Name: "nick", Role: controlplane.RoleClient, Online: true,
		Branch: "client/nick", LastSeenAt: time.Now(), MainMirrorHeight: 9,
	}
	send(m, console.SessionMsg(session("yzm68v", host, nick)))
	send(m, console.BehindMsg(2))
	if !strings.Contains(frame(m), "2 commit(s) behind main") {
		t.Fatalf("member id match did not drive behind display:\n%s", frame(m))
	}
}

func TestBoxIsNotListedAsAMember(t *testing.T) {
	m := newModel(t, console.Options{PIN: "yzm68v", Me: "nick", MemberID: "m_nick"})
	host := controlplane.Member{
		ID: "m_box", Name: "host", Role: controlplane.RoleBox, Online: true,
		LastSeenAt: time.Now(),
	}
	nick := member("nick", true)
	nick.ID = "m_nick"
	send(m, console.SessionMsg(session("yzm68v", host, nick)))
	line := memberLine(frame(m))
	if strings.Contains(line, "host") {
		t.Fatalf("box member listed among teammates:\n%s", line)
	}
	if !strings.Contains(line, "1") || !strings.Contains(line, "nick") {
		t.Fatalf("expected one human member nick, got:\n%s", line)
	}
}

func TestBoxLineReportsProvisioningThenReadyThenFailed(t *testing.T) {
	m := newModel(t, console.Options{PIN: "yzm68v", Me: "nick"})
	s := session("yzm68v", member("nick", true))
	s.Box = &controlplane.BoxFacts{State: controlplane.BoxProvisioning, Provider: controlplane.BoxProviderDocker}
	send(m, console.SessionMsg(s))
	if !strings.Contains(frame(m), "provisioning") {
		t.Fatalf("provisioning box not shown:\n%s", frame(m))
	}

	ready := s
	ready.Box = &controlplane.BoxFacts{State: controlplane.BoxReady, Provider: controlplane.BoxProviderDocker}
	send(m, console.SessionMsg(ready))
	send(m, console.BoxMsg{
		Git: reach.Result{Published: true, Reachable: true, Via: "relay wss://relay"},
		Dev: reach.Result{Published: true, Reachable: true},
	})
	if out := frame(m); !strings.Contains(out, "git ok") || !strings.Contains(out, "dev ok") {
		t.Fatalf("ready box reach not shown:\n%s", out)
	}

	failed := s
	failed.Box = &controlplane.BoxFacts{State: controlplane.BoxFailed, Error: "no space left on device\ncontainer log tail"}
	send(m, console.SessionMsg(failed))
	if !strings.Contains(frame(m), "failed — no space left on device") {
		t.Fatalf("failed box not shown:\n%s", frame(m))
	}

	parked := s
	parked.Box = &controlplane.BoxFacts{State: controlplane.BoxParked, Provider: controlplane.BoxProviderDocker}
	send(m, console.SessionMsg(parked))
	if out := frame(m); !strings.Contains(out, "parked") || !strings.Contains(out, "comes back") {
		t.Fatalf("parked box not shown:\n%s", out)
	}
}

func TestBoxReachableForGitButNotDevSaysSo(t *testing.T) {
	m := newModel(t, console.Options{PIN: "yzm68v", Me: "nick"})
	s := session("yzm68v", member("nick", true))
	s.Box = &controlplane.BoxFacts{State: controlplane.BoxReady, Provider: controlplane.BoxProviderDocker}
	send(m, console.SessionMsg(s))
	send(m, console.BoxMsg{
		Git: reach.Result{Published: true, Reachable: true, Via: "relay wss://relay"},
		Dev: reach.Result{Published: true, Reachable: false},
	})
	out := frame(m)
	if !strings.Contains(out, "git ok") || !strings.Contains(out, "dev unreachable from here") {
		t.Fatalf("partial box reach not shown:\n%s", out)
	}
}

func TestDashboardShowsWorkspaceAndOpenHint(t *testing.T) {
	m := newModel(t, console.Options{PIN: "kx7m2p", Me: "nick", WorkPath: "/tmp/work"})
	send(m, console.SessionMsg(session("kx7m2p", member("nick", true))))
	out := frame(m)
	if !strings.Contains(out, "workspace /tmp/work") {
		t.Fatalf("workspace path not shown:\n%s", out)
	}
	if !strings.Contains(out, "club open") {
		t.Fatalf("open hint not shown:\n%s", out)
	}
	if strings.Contains(out, "edit in") {
		t.Fatalf("old edit in label still present:\n%s", out)
	}
}

func TestRoleLineNamesTheHarnessAndModel(t *testing.T) {
	m := newModel(t, console.Options{PIN: "kx7m2p", Me: "nick"})
	s := session("kx7m2p", member("nick", true))
	s.Conductor = &controlplane.ConductorRecord{
		Roles: map[string]controlplane.RoleAgent{
			"merger": {Harness: "cursor", Model: "auto", State: controlplane.RoleIdle, UpdatedAt: time.Now()},
		},
	}
	send(m, console.SessionMsg(s))
	if !strings.Contains(frame(m), "cursor/auto") {
		t.Fatalf("harness/model not shown:\n%s", frame(m))
	}
}

func TestRoleRunningMechanicallySaysSo(t *testing.T) {
	m := newModel(t, console.Options{PIN: "kx7m2p", Me: "nick"})
	s := session("kx7m2p", member("nick", true))
	s.Conductor = &controlplane.ConductorRecord{
		Roles: map[string]controlplane.RoleAgent{
			"setup": {
				Harness: "cursor", Model: "auto", Mechanical: true,
				State: controlplane.RoleWorking, Activity: "scaffolding from the brief",
				Since: time.Now(), UpdatedAt: time.Now(),
			},
		},
	}
	send(m, console.SessionMsg(s))
	if !strings.Contains(frame(m), "mechanical here") {
		t.Fatalf("mechanical suffix not shown:\n%s", frame(m))
	}
}

func TestASessionThatDoesNotExistYetReadsAsStandingUpNotAsAnError(t *testing.T) {
	m := newModel(t, console.Options{PIN: "kx7m2p", Me: "nick"})
	send(m, console.ErrorMsg{Err: fmt.Errorf("read session: %w", controlplane.ErrNoSession)})

	out := frame(m)
	if strings.Contains(out, controlplane.ErrNoSession.Error()) {
		t.Fatalf("a session that has not been created yet was reported as an error:\n%s", out)
	}
	if !strings.Contains(strings.ToLower(out), "standing up") {
		t.Fatalf("the dashboard did not say the session is coming up:\n%s", out)
	}

	if strings.Contains(frame(m), "not running") {
		t.Fatalf("roles read as not running before the session even exists:\n%s", frame(m))
	}

	send(m, console.SessionMsg(session("kx7m2p")))
	if strings.Contains(frame(m), "not running") {
		t.Fatalf("roles read as not running before this machine had even joined:\n%s", frame(m))
	}

	send(m, console.SessionMsg(session("kx7m2p", member("nick", true))))
	if strings.Contains(strings.ToLower(frame(m)), "standing up") {
		t.Fatalf("the session arrived and the console still says it is starting:\n%s", frame(m))
	}
	if !strings.Contains(frame(m), "not running") {
		t.Fatalf("a live session with an unheld conductor lease hid that nothing is running:\n%s", frame(m))
	}
	claimed := session("kx7m2p", member("nick", true))
	claimed.Leases = map[string]controlplane.Lease{
		controlplane.ServiceConductor: {
			Service: controlplane.ServiceConductor, Owner: "m_nick", OwnerName: "nick",
			ExpiresAt: time.Now().Add(30 * time.Second),
		},
	}
	send(m, console.SessionMsg(claimed))
	if strings.Contains(frame(m), "not running") {
		t.Fatalf("a fleet whose lease is held read as not running:\n%s", frame(m))
	}
	if !strings.Contains(frame(m), "starting") {
		t.Fatalf("a fleet coming up did not say so:\n%s", frame(m))
	}
	send(m, console.ErrorMsg{Err: fmt.Errorf("read session: %w", controlplane.ErrNoSession)})
	if !strings.Contains(frame(m), controlplane.ErrNoSession.Error()) {
		t.Fatalf("a session that existed and then vanished was swallowed:\n%s", frame(m))
	}
}

func TestTheBranchAndWorkTreeCanArriveAfterTheFirstFrame(t *testing.T) {
	m := newModel(t, console.Options{PIN: "kx7m2p", Me: "nick"})
	if strings.Contains(frame(m), "client/nick") {
		t.Fatalf("a branch was shown before the standup resolved one:\n%s", frame(m))
	}
	send(m, console.MemberMsg{Branch: "client/nick", WorkPath: "/home/nick/.club/sessions/kx7m2p/work"})
	out := frame(m)
	for _, want := range []string{"client/nick", "/home/nick/.club/sessions/kx7m2p/work", "club open"} {
		if !strings.Contains(out, want) {
			t.Fatalf("the dashboard never picked up %q:\n%s", want, out)
		}
	}
}

func TestThePINCanArriveAfterTheFirstFrame(t *testing.T) {
	m := console.New(console.Options{Me: "nick"})
	send(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	out := frame(m)
	if !strings.Contains(out, "minting session") {
		t.Fatalf("an unnamed session did not say it was minting:\n%s", out)
	}
	if strings.Contains(out, "club join ") {
		t.Fatalf("a join line appeared before any PIN was minted:\n%s", out)
	}
	send(m, console.MemberMsg{PIN: "kx7m2p"})
	out = frame(m)
	if !strings.Contains(out, "club join kx7m2p") {
		t.Fatalf("the join line never picked up the minted PIN:\n%s", out)
	}
}

func TestARoleThatHasNeverPublishedReadsAsStartingNotStale(t *testing.T) {
	m := newModel(t, console.Options{PIN: "kx7m2p", Me: "nick"})
	s := session("kx7m2p", member("nick", true))
	s.Conductor = &controlplane.ConductorRecord{
		Elector: "nick",
		Roles:   map[string]controlplane.RoleAgent{"merger": {Harness: "claude"}},
	}
	send(m, console.SessionMsg(s))

	out := frame(m)
	if strings.Contains(out, "?") {
		t.Fatalf("a role with no timestamp rendered its missing duration as a question mark:\n%s", out)
	}
	if strings.Contains(strings.ToLower(out), "stale") {
		t.Fatalf("a role that has never published was called stale:\n%s", out)
	}
	if !strings.Contains(strings.ToLower(out), "starting") {
		t.Fatalf("the dashboard did not say the merger is coming up:\n%s", out)
	}
}

func TestAFeedErrorClearsWhenThatSourceWorksAgain(t *testing.T) {
	m := newModel(t, console.Options{PIN: "kx7m2p", Me: "nick"})
	send(m, console.SessionMsg(session("kx7m2p", member("nick", true))))

	send(m, console.ErrorMsg{Source: "behind", Err: errors.New("could not read from remote repository")})
	if !strings.Contains(frame(m), "could not read from remote repository") {
		t.Fatalf("a live failure was not shown:\n%s", frame(m))
	}
	send(m, console.ErrorMsg{Source: "behind"})
	if strings.Contains(frame(m), "could not read from remote repository") {
		t.Fatalf("a failure that stopped happening stayed on screen:\n%s", frame(m))
	}

	send(m, console.ErrorMsg{Source: "behind", Err: errors.New("counting is broken")})
	send(m, console.ErrorMsg{Source: "logs", Err: errors.New("logs are unreachable")})
	send(m, console.ErrorMsg{Source: "behind"})
	out := frame(m)
	if strings.Contains(out, "counting is broken") {
		t.Fatalf("the recovered source did not clear:\n%s", out)
	}
	if !strings.Contains(out, "logs are unreachable") {
		t.Fatalf("one source recovering cleared another source's live failure:\n%s", out)
	}
}

func TestABoxWhoseServicesAreNotUpYetDoesNotReadAsBroken(t *testing.T) {
	m := newModel(t, console.Options{PIN: "kx7m2p", Me: "nick"})
	s := session("kx7m2p", member("nick", true))
	s.Box = &controlplane.BoxFacts{State: controlplane.BoxReady, Provider: "docker"}
	send(m, console.SessionMsg(s))
	send(m, console.BoxMsg{})

	out := frame(m)
	if strings.Contains(strings.ToLower(out), "unreachable") {
		t.Fatalf("a box that has not published anything yet was reported as unreachable:\n%s", out)
	}
	if !strings.Contains(out, "ready") {
		t.Fatalf("the box line stopped saying the box is ready:\n%s", out)
	}

	send(m, console.BoxMsg{Git: reach.Result{Published: true, Reachable: true, Via: "relay wss://relay.example.invalid/relay/v1"}})
	out = frame(m)
	if !strings.Contains(out, "git ok") {
		t.Fatalf("a reachable git was not reported:\n%s", out)
	}
	if strings.Contains(strings.ToLower(out), "unreachable") {
		t.Fatalf("dev, which nobody has published, was reported as unreachable:\n%s", out)
	}
	if !strings.Contains(out, "via relay") {
		t.Fatalf("the dashboard hid which path git took:\n%s", out)
	}
	if strings.Contains(out, "relay.example.invalid") {
		t.Fatalf("the relay address is a debugging fact, not a dashboard one:\n%s", out)
	}
}

func TestAPublishedServiceThisMachineCannotReachStillSaysSo(t *testing.T) {
	m := newModel(t, console.Options{PIN: "kx7m2p", Me: "nick"})
	s := session("kx7m2p", member("nick", true))
	s.Box = &controlplane.BoxFacts{State: controlplane.BoxReady, Provider: "docker"}
	send(m, console.SessionMsg(s))
	send(m, console.BoxMsg{
		Git: reach.Result{Published: true, Reachable: true},
		Dev: reach.Result{Published: true, Reachable: false},
	})
	if !strings.Contains(frame(m), "dev unreachable from here") {
		t.Fatalf("a published dev server nobody here can reach was not reported:\n%s", frame(m))
	}
}

func TestALongHarnessLabelStillLeavesTheStateReadable(t *testing.T) {
	m := newModel(t, console.Options{PIN: "kx7m2p", Me: "nick"})
	s := session("kx7m2p", member("nick", true))
	s.Conductor = &controlplane.ConductorRecord{
		Roles: map[string]controlplane.RoleAgent{
			"setup": {
				Harness: "cursor", Model: "composer-2.5-fast",
				State: controlplane.RoleWorking, Activity: "npm install",
				Since: time.Now(), UpdatedAt: time.Now(),
			},
		},
	}
	send(m, console.SessionMsg(s))
	got := frame(m)
	if !strings.Contains(got, "composer-2.5-fast ") {
		t.Fatalf("the state glyph is fused onto the model name:\n%s", got)
	}
}

func TestTheDashboardAndFeedNameTheMachineThatCouldNotStartAService(t *testing.T) {
	m := newModel(t, console.Options{PIN: "kx7m2p", Me: "nick"})
	sess := session("kx7m2p", member("nick", true))
	sess.Leases = map[string]controlplane.Lease{
		controlplane.ServiceConductor: {Service: controlplane.ServiceConductor, StartFailure: &controlplane.StartFailure{
			MemberID: "m_nick", Name: "nick", Machine: "Nicks-MacBook",
			Reason: "git remote update --prune: fatal: unable to access 'http://127.0.0.1:59297/canonical.git/'",
			At:     time.Now(),
		}},
	}
	send(m, console.SessionMsg(sess))

	out := frame(m)
	for _, want := range []string{"conductor", "nick@Nicks-MacBook", "can't start it", "unable to access"} {
		if !strings.Contains(out, want) {
			t.Fatalf("the dashboard does not say %q:\n%s", want, out)
		}
	}

	send(m, console.EventsMsg{{Seq: 1, Kind: controlplane.EventPlacementFailed, Payload: map[string]any{
		"service": "conductor", "member": "nick", "machine": "Nicks-MacBook",
		"reason": "fatal: unable to access 'http://127.0.0.1:59297/canonical.git/'",
	}}})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	out = frame(m)
	if !strings.Contains(out, "nick@Nicks-MacBook") || !strings.Contains(out, "can't start it") {
		t.Fatalf("the feed does not describe the placement failure:\n%s", out)
	}
	if strings.Contains(out, controlplane.EventPlacementFailed) {
		t.Fatalf("the feed shows the raw kind:\n%s", out)
	}
}

func TestTheDashboardSaysWhyTheMirrorIsFailingUntilItRecovers(t *testing.T) {
	m := newModel(t, console.Options{PIN: "kx7m2p", Me: "nick"})
	send(m, console.SessionMsg(session("kx7m2p", member("nick", true))))
	if out := frame(m); strings.Contains(out, "mirror:") {
		t.Fatalf("a session whose mirror never failed shows a mirror line:\n%s", out)
	}

	failed, _ := controlplane.MirrorFailedPayload(controlplane.MirrorAuthFailed, 3, time.Now().Add(-2*time.Minute))
	send(m, console.EventsMsg{{Seq: 1, Kind: controlplane.EventMirrorFailed, Payload: failed}})
	out := frame(m)
	for _, want := range []string{"mirror:", "GITHUB_TOKEN", "3 attempts"} {
		if !strings.Contains(out, want) {
			t.Fatalf("the dashboard does not say %q:\n%s", want, out)
		}
	}

	recovered, _ := controlplane.MirrorRecoveredPayload(3, time.Now().Add(-2*time.Minute))
	send(m, console.EventsMsg{{Seq: 2, Kind: controlplane.EventMirrorRecovered, Payload: recovered}})
	if out := frame(m); strings.Contains(out, "mirror:") {
		t.Fatalf("mirror.recovered did not clear the dashboard line:\n%s", out)
	}
}
