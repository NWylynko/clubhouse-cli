package firstrun_test

import (
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/firstrun"
)

func TestInstallAndDevAreNoLongerAsked(t *testing.T) {
	onlyHarness(t, "claude")
	_, out := askRemembered(t, strings.Repeat("\n", 12), firstrun.Detect(""), firstrun.Remembered{})
	for _, gone := range []string{"install command", "dev command"} {
		if strings.Contains(strings.ToLower(out), gone) {
			t.Fatalf("%q is still a prompt:\n%s", gone, out)
		}
	}
}

func TestBriefPrefillIsAbsentUnderSeed(t *testing.T) {
	onlyHarness(t, "claude")
	remembered := firstrun.Remembered{
		Exists: true,
		Plan:   firstrun.Plan{Merger: firstrun.Agent{Harness: "claude"}, Brief: "nextjs site"},
	}

	p, _ := askRemembered(t, "\n\n", firstrun.Detect(""), remembered)
	if p.Brief != "nextjs site" {
		t.Fatalf("brief pre-fill not accepted by Enter: %q", p.Brief)
	}

	seeded := firstrun.Detect("")
	seeded.Seeded = true
	p, out := askRemembered(t, "\n\n", seeded, remembered)
	if p.Brief != "" {
		t.Fatalf("a bare Enter under --seed adopted a remembered brief (%q) — that is a commit "+
			"against a repo the human brought", p.Brief)
	}
	if strings.Contains(out, "nextjs site") {
		t.Fatalf("the seeded brief prompt showed a pre-fill:\n%s", out)
	}
}

func askRemembered(t *testing.T, keystrokes string, base firstrun.Plan, r firstrun.Remembered) (firstrun.Plan, string) {
	t.Helper()
	var out strings.Builder
	p, err := firstrun.Ask(strings.NewReader(keystrokes), &out, base, map[string]bool{}, r)
	if err != nil {
		t.Fatalf("Ask: %v\n%s", err, out.String())
	}
	return p, out.String()
}
