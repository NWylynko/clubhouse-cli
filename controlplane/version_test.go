package controlplane_test

import (
	"testing"

	"github.com/nwylynko/clubhouse-cli/controlplane"
)

func TestClientMeetsFloorPinsGitDescribeSemantics(t *testing.T) {
	cases := []struct {
		client, floor string
		want          bool
		why           string
	}{
		{"v1.2.3", "", true, "an empty floor refuses nobody"},
		{"0.0.0-dev", "", true, "an empty floor refuses nobody, dev builds included"},
		{"", "", true, "an empty floor refuses nobody, absent header included"},

		{"v1.0.0", "v1.0.0", true, "exactly at the floor is at the floor"},
		{"v1.0.1", "v1.0.0", true, "patch above"},
		{"v1.1.0", "v1.0.0", true, "minor above"},
		{"v2.0.0", "v1.9.9", true, "major above"},
		{"1.0.0", "v1.0.0", true, "a missing v prefix is the same version"},
		{"v1.0.0-5-g9c88487", "v1.0.0", true, "describe distance means AFTER the tag, not a prerelease of it"},
		{"v1.0.0-5-g9c88487-dirty", "v1.0.0", true, "a dirty build of a post-tag commit is still after the tag"},
		{"v1.0.0-dirty", "v1.0.0", true, "a dirty build of the tag itself is still the tag"},

		{"v0.9.9", "v1.0.0", false, "below the floor"},
		{"v0.9.9-12-gabc1234", "v1.0.0", false, "distance past an OLD tag does not reach a newer floor"},

		{"0.0.0-dev", "v1.0.0", false, "an unstamped build is refused by a real floor — no magic always-accepted version"},
		{"", "v1.0.0", false, "no header at all is a pre-plumbing binary, below every real floor"},
		{"9c88487", "v1.0.0", false, "git describe --always fallback (bare hash, no tag) cannot be ordered — refuse"},
		{"banana", "v1.0.0", false, "garbage is refused"},
		{"v1.0.0-rc1", "v1.0.0", false, "an unknown suffix is not a describe distance — refuse rather than guess"},
	}
	for _, c := range cases {
		if got := controlplane.ClientMeetsFloor(c.client, c.floor); got != c.want {
			t.Errorf("ClientMeetsFloor(%q, %q) = %v, want %v — %s", c.client, c.floor, got, c.want, c.why)
		}
	}
}
