package placement_test

import (
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/detect"
	"github.com/nwylynko/clubhouse-cli/placement"
)

func probed(score int, runtimes ...string) *controlplane.MemberCapability {
	p := detect.Profile{Score: score}
	for _, rt := range runtimes {
		p.Stacks = append(p.Stacks, detect.Stack{Runtime: rt})
	}
	return controlplane.CapFromProfile(p)
}

func TestAPythonProjectsDevGoesToTheMemberWhoHasPythonNotTheOneWithOnlyNode(t *testing.T) {
	s := sess("python",
		member("m1", "nodeonly", controlplane.RoleClient, probed(99, "node")),
		member("m2", "both", controlplane.RoleClient, probed(10, "node", "python")),
	)
	got := placement.Rank(s, controlplane.ServiceDev)
	if len(got.Eligible) != 1 || got.Eligible[0].ID != "m2" {
		t.Fatalf("dev for a python project ranked %v, want only the node+python member (%s)", ids(got.Eligible), got.Reason)
	}
}

func TestAMemberWithNodeAndPythonCanRunASessionStartedOnAPythonOnlyMachine(t *testing.T) {
	s := sess("python",
		member("m1", "starter", controlplane.RoleClient, probed(10, "python"), func(m *controlplane.Member) { m.Online = false }),
		member("m2", "both", controlplane.RoleClient, probed(50, "node", "python")),
	)
	if best, ok := placement.Rank(s, controlplane.ServiceDev).Best(); !ok || best.ID != "m2" {
		t.Fatalf("the node+python member is not eligible for a python session: %s",
			placement.Describe(s, controlplane.ServiceDev, time.Now()))
	}
}

func TestAnOldClientThatAdvertisesOneRuntimeStillMatchesOnIt(t *testing.T) {
	oldPython := &controlplane.MemberCapability{Runtime: "python", Version: "3.12", PkgMgr: "uv", Score: 40}
	oldNode := &controlplane.MemberCapability{Runtime: "node", Version: "20", PkgMgr: "npm", Score: 90}
	s := sess("python",
		member("m1", "old-python", controlplane.RoleClient, oldPython),
		member("m2", "old-node", controlplane.RoleClient, oldNode),
		member("m3", "new-both", controlplane.RoleClient, probed(20, "node", "python")),
	)
	got := ids(placement.Rank(s, controlplane.ServiceDev).Eligible)
	if strings.Join(got, ",") != "m1,m3" {
		t.Fatalf("dev ranked %v, want the old python client then the new node+python one", got)
	}
}

func TestANewClientStillLooksLikeItsDefaultRuntimeToAnOldOne(t *testing.T) {
	c := probed(20, "node", "python")
	if c.Runtime != "node" {
		t.Fatalf("capability runtime = %q, want the default stack (node) that an old client compares against", c.Runtime)
	}
}

func TestAProjectWithNoDevCommandHasNoRuntimeRequirementAndNamesNoToolchain(t *testing.T) {
	s := sess("",
		member("m1", "alice", controlplane.RoleClient, probed(10, "node")),
		member("m2", "bob", controlplane.RoleClient, probed(10)),
	)
	if got := placement.Rank(s, controlplane.ServiceDev); len(got.Eligible) != 2 {
		t.Fatalf("with no runtime requirement every online member is eligible, got %v (%s)", ids(got.Eligible), got.Reason)
	}
	none := sess("", member("m1", "alice", controlplane.RoleClient, probed(10, "node"), func(m *controlplane.Member) { m.Online = false }))
	msg := placement.Describe(none, controlplane.ServiceDev, time.Now())
	for _, tool := range []string{"node", "python", "runtime"} {
		if strings.Contains(msg, tool) {
			t.Fatalf("dev status for a project with no runtime names a toolchain: %q", msg)
		}
	}
}

func TestAnOlderClubLeftOutOfDevIsToldToUpdateNotThatItLacksTheRuntime(t *testing.T) {
	s := sess("python",
		member("m1", "bob", controlplane.RoleClient, &controlplane.MemberCapability{Runtime: "node", Score: 90}),
		member("m2", "ana", controlplane.RoleClient, probed(10, "node")),
	)
	got := placement.Rank(s, controlplane.ServiceDev)
	if len(got.Eligible) != 0 {
		t.Fatalf("dev ranked %v, want nobody", ids(got.Eligible))
	}
	if !strings.Contains(got.Reason, "bob (older club, can't tell if it has python: club update)") {
		t.Fatalf("an older club is not told to update: %q", got.Reason)
	}
	if !strings.Contains(got.Reason, "ana (no python)") {
		t.Fatalf("a current club without python is not said to lack it: %q", got.Reason)
	}
}

func TestACurrentClubWithNoToolchainIsNotMistakenForAnOlderOne(t *testing.T) {
	s := sess("python", member("m1", "ana", controlplane.RoleClient, probed(10)))
	if got := placement.Rank(s, controlplane.ServiceDev).Reason; !strings.Contains(got, "ana (no python)") {
		t.Fatalf("a current club with no toolchain is reported as %q, want it said to lack python", got)
	}
}

func TestAMemberThatHasNotReportedItsToolchainsIsNotSaidToLackTheRuntime(t *testing.T) {
	s := sess("python", member("m1", "sharer", controlplane.RoleClient, nil))
	got := placement.Rank(s, controlplane.ServiceDev)
	if len(got.Eligible) != 0 {
		t.Fatalf("a member with no capability yet is eligible for a python project's dev: %v", ids(got.Eligible))
	}
	if !strings.Contains(got.Reason, "sharer (not reported yet)") || strings.Contains(got.Reason, "no python") {
		t.Fatalf("unplaced reason = %q, want sharer as not reported yet and never \"no python\"", got.Reason)
	}
}
