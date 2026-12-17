package placement_test

import (
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/placement"
)

func TestTheConductorIsShownOffWhenNoMemberHasALoggedInHarness(t *testing.T) {
	s := sess("node",
		member("m1", "host", controlplane.RoleHost, node(50)),
		member("m2", "alice", controlplane.RoleClient, node(40)),
	)
	got := placement.Describe(s, controlplane.ServiceConductor, time.Now())
	if !strings.HasPrefix(got, "off — no member has a logged-in harness") {
		t.Fatalf("conductor with no harness anywhere described as %q, want it plainly off", got)
	}
	if !placement.ConductorOff(s, time.Now()) {
		t.Fatal("ConductorOff should report a session where nobody can conduct")
	}

	s.Members[1].Harness = "codex"
	got = placement.Describe(s, controlplane.ServiceConductor, time.Now())
	if strings.HasPrefix(got, "off") || !strings.Contains(got, "alice") {
		t.Fatalf("with alice logged in to codex the conductor should be hers to take, got %q", got)
	}
	if placement.ConductorOff(s, time.Now()) {
		t.Fatal("a member with a harness can conduct, so the conductor is not off")
	}
}
