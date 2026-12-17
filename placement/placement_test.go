package placement_test

import (
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/placement"
)

func member(id, name, role string, cap *controlplane.MemberCapability, opts ...func(*controlplane.Member)) controlplane.Member {
	m := controlplane.Member{
		ID: id, Name: name, Role: role, Machine: name + "-machine",
		Online: true, LastSeenAt: time.Now(), Capability: cap,
	}
	for _, o := range opts {
		o(&m)
	}
	return m
}

func node(score int) *controlplane.MemberCapability {
	return &controlplane.MemberCapability{Runtime: "node", Version: "20", PkgMgr: "npm", Score: score}
}

func sess(stack string, members ...controlplane.Member) controlplane.Session {
	s := controlplane.Session{PIN: "plc001", Members: members}
	if stack != "" {
		s.Stack = &controlplane.StackInfo{Runtime: stack}
	}
	return s
}

func TestBoxOutranksEveryLaptopForGitAndDev(t *testing.T) {
	s := sess("node",
		member("m1", "alice", controlplane.RoleClient, node(95)),
		member("m2", "boxy", controlplane.RoleBox, node(10)),
		member("m3", "bob", controlplane.RoleClient, node(90)),
	)
	for _, service := range []string{controlplane.ServiceGit, controlplane.ServiceDev} {
		got := placement.Rank(s, service)
		if len(got.Eligible) == 0 || got.Eligible[0].ID != "m2" {
			t.Fatalf("%s ranked %v, want the box first (%s)", service, ids(got.Eligible), got.Reason)
		}
		if len(got.Eligible) != 3 {
			t.Fatalf("%s dropped eligible laptops: %v", service, ids(got.Eligible))
		}
	}
}

func TestBoxIsNeverEligibleForConductor(t *testing.T) {
	s := sess("node",
		member("m2", "boxy", controlplane.RoleBox, node(99), func(m *controlplane.Member) { m.Harness = "claude" }),
		member("m1", "alice", controlplane.RoleClient, node(10), func(m *controlplane.Member) { m.Harness = "claude" }),
	)
	got := placement.Rank(s, controlplane.ServiceConductor)
	for _, m := range got.Eligible {
		if m.Role == controlplane.RoleBox {
			t.Fatalf("the box is eligible for conductor: %v", ids(got.Eligible))
		}
	}
	if len(got.Eligible) != 1 || got.Eligible[0].ID != "m1" {
		t.Fatalf("conductor ranked %v, want only alice", ids(got.Eligible))
	}
}

func TestOnlyMembersWithAHarnessAreEligibleForConductor(t *testing.T) {
	s := sess("node",
		member("m1", "alice", controlplane.RoleClient, node(90)),
		member("m2", "bob", controlplane.RoleClient, node(10), func(m *controlplane.Member) { m.Harness = "codex" }),
	)
	got := placement.Rank(s, controlplane.ServiceConductor)
	if len(got.Eligible) != 1 || got.Eligible[0].ID != "m2" {
		t.Fatalf("conductor ranked %v, want only the member with a harness", ids(got.Eligible))
	}
}

func TestOnlyMembersWithTheRuntimeAreEligibleForDev(t *testing.T) {
	s := sess("node",
		member("m1", "alice", controlplane.RoleClient, &controlplane.MemberCapability{Runtime: "python", Score: 99}),
		member("m2", "bob", controlplane.RoleClient, node(20)),
	)
	got := placement.Rank(s, controlplane.ServiceDev)
	if len(got.Eligible) != 1 || got.Eligible[0].ID != "m2" {
		t.Fatalf("dev ranked %v, want only the node member", ids(got.Eligible))
	}
	if g := placement.Rank(s, controlplane.ServiceGit); len(g.Eligible) != 2 {
		t.Fatalf("git should not care about runtime: %v", ids(g.Eligible))
	}
}

func TestFreshestMirrorWinsGit(t *testing.T) {
	behind := member("m1", "alice", controlplane.RoleClient, node(99))
	behind.MainMirrorSHA = "aaa"
	behind.MainMirrorHeight = 4
	ahead := member("m2", "bob", controlplane.RoleClient, node(10))
	ahead.MainMirrorSHA = "bbb"
	ahead.MainMirrorHeight = 9

	got := placement.Rank(sess("node", behind, ahead), controlplane.ServiceGit)
	if len(got.Eligible) == 0 || got.Eligible[0].ID != "m2" {
		t.Fatalf("git ranked %v, want the freshest mirror first", ids(got.Eligible))
	}
}

func TestRankingIsDeterministicAcrossMembers(t *testing.T) {
	a := member("m2", "alice", controlplane.RoleClient, node(50))
	b := member("m1", "bob", controlplane.RoleClient, node(50))
	first := ids(placement.Rank(sess("node", a, b), controlplane.ServiceGit).Eligible)
	second := ids(placement.Rank(sess("node", b, a), controlplane.ServiceGit).Eligible)
	if strings.Join(first, ",") != strings.Join(second, ",") {
		t.Fatalf("member order changed the ranking: %v vs %v", first, second)
	}
	if first[0] != "m1" {
		t.Fatalf("tie-break is not deterministic by member id: %v", first)
	}
}

func TestNoEligibleMemberLeavesTheServiceUnplacedAndSaysSo(t *testing.T) {
	s := sess("node", member("m1", "alice", controlplane.RoleClient,
		&controlplane.MemberCapability{Runtime: "python", Score: 90}))
	got := placement.Rank(s, controlplane.ServiceDev)
	if len(got.Eligible) != 0 {
		t.Fatalf("expected nobody eligible, got %v", ids(got.Eligible))
	}
	if got.Reason == "" || !strings.Contains(got.Reason, "node") {
		t.Fatalf("an unplaced service must say why: %q", got.Reason)
	}
}

func TestOfflineMembersAreNotEligible(t *testing.T) {
	gone := member("m1", "alice", controlplane.RoleClient, node(99))
	gone.Online = false
	here := member("m2", "bob", controlplane.RoleClient, node(10))
	got := placement.Rank(sess("node", gone, here), controlplane.ServiceGit)
	if len(got.Eligible) != 1 || got.Eligible[0].ID != "m2" {
		t.Fatalf("git ranked %v, want only the online member", ids(got.Eligible))
	}
}

func TestShouldClaimNeverTakesFromALiveOwner(t *testing.T) {
	s := sess("node",
		member("m1", "alice", controlplane.RoleClient, node(99)),
		member("m2", "boxy", controlplane.RoleBox, node(10)),
	)
	s.Leases = map[string]controlplane.Lease{
		controlplane.ServiceGit: {
			Service: controlplane.ServiceGit, Owner: "m2", OwnerName: "boxy",
			ExpiresAt: time.Now().Add(30 * time.Second),
		},
	}
	if placement.ShouldClaim(s, controlplane.ServiceGit, "m1", time.Now()) {
		t.Fatal("a live lease was claimable")
	}
	s.Members[1].Role = controlplane.RoleClient
	s.Members[1].Capability = node(1)
	if placement.ShouldClaim(s, controlplane.ServiceGit, "m1", time.Now()) {
		t.Fatal("a live lease was claimable by the top-ranked member")
	}
}

func TestShouldClaimWhenTheLeaseIsExpiredAndIRankFirst(t *testing.T) {
	s := sess("node",
		member("m1", "alice", controlplane.RoleClient, node(99)),
		member("m2", "bob", controlplane.RoleClient, node(10)),
	)
	s.Leases = map[string]controlplane.Lease{
		controlplane.ServiceGit: {
			Service: controlplane.ServiceGit, Owner: "mgone", OwnerName: "creator",
			ExpiresAt: time.Now().Add(-time.Second),
		},
	}
	if !placement.ShouldClaim(s, controlplane.ServiceGit, "m1", time.Now()) {
		t.Fatal("the best-ranked member did not claim an expired lease")
	}
	if placement.ShouldClaim(s, controlplane.ServiceGit, "m2", time.Now()) {
		t.Fatal("a lower-ranked member claimed ahead of the best one")
	}
}

func TestShouldClaimAnUnheldService(t *testing.T) {
	s := sess("node", member("m1", "alice", controlplane.RoleClient, node(50)))
	if !placement.ShouldClaim(s, controlplane.ServiceGit, "m1", time.Now()) {
		t.Fatal("an unheld service was not claimed")
	}
}

func TestTheOwnerAlwaysKeepsItsOwnLease(t *testing.T) {
	s := sess("node",
		member("m1", "alice", controlplane.RoleClient, node(1)),
		member("m2", "bob", controlplane.RoleClient, node(99)),
	)
	s.Leases = map[string]controlplane.Lease{
		controlplane.ServiceGit: {
			Service: controlplane.ServiceGit, Owner: "m1", ExpiresAt: time.Now().Add(30 * time.Second),
		},
	}
	if !placement.Holds(s, controlplane.ServiceGit, "m1", time.Now()) {
		t.Fatal("the owner does not recognise its own live lease")
	}
	if placement.ShouldClaim(s, controlplane.ServiceGit, "m2", time.Now()) {
		t.Fatal("a better-ranked member evicted a live owner")
	}
}

func TestALeftMemberIsNeverEligible(t *testing.T) {
	alive := member("m1", "alice", controlplane.RoleClient, node(50), func(m *controlplane.Member) {
		m.State = controlplane.MemberAdmitted
	})
	left := member("m2", "bob", controlplane.RoleClient, node(99), func(m *controlplane.Member) {
		m.State = controlplane.MemberLeft
	})
	s := sess("node", alive, left)
	got := placement.Rank(s, controlplane.ServiceGit)
	for _, m := range got.Eligible {
		if m.ID == "m2" {
			t.Fatalf("Rank included left member %s", m.ID)
		}
	}
	if len(got.Eligible) != 1 || got.Eligible[0].ID != "m1" {
		t.Fatalf("eligible = %v, want only alice", ids(got.Eligible))
	}
}

func ids(ms []controlplane.Member) []string {
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		out = append(out, m.ID)
	}
	return out
}
