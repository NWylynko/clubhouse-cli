package firstrun_test

import (
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/firstrun"
)

func TestQuestionZeroFastPathMatchesTheFullWalk(t *testing.T) {
	onlyHarness(t, "claude", "codex")
	remembered := firstrun.Remembered{
		Exists:  true,
		UsedBox: true,
		Plan: firstrun.Plan{
			Merger:    firstrun.Agent{Harness: "codex", Model: "gpt-5-codex"},
			Watcher:   firstrun.Agent{Harness: "codex", Model: "gpt-5-codex"},
			Setup:     firstrun.Agent{Harness: "codex", Model: "gpt-5-codex"},
			Brief:     "nextjs site",
			BoxTarget: "nick@remote-box",
			MirrorURL: "git@github.com:nick/hack.git",
		},
	}

	fast, out := askRemembered(t, "\n\n", firstrun.Detect(""), remembered)

	slow, _ := askRemembered(t, "y\ncodex\ngpt-5-codex\ny\nnextjs site\ngit@github.com:nick/hack.git\n",
		firstrun.Detect(""), firstrun.Remembered{})

	if fast.Brief != slow.Brief {
		t.Fatalf("fast path brief = %q, full walk = %q", fast.Brief, slow.Brief)
	}
	if fast.Merger != slow.Merger || fast.Watcher != slow.Watcher || fast.Setup != slow.Setup {
		t.Fatalf("fast path agents differ:\n fast %+v\n slow %+v", fast, slow)
	}
	if fast.Box != slow.Box {
		t.Fatalf("fast path box = %v, full walk = %v", fast.Box, slow.Box)
	}
	if fast.MirrorURL != slow.MirrorURL {
		t.Fatalf("fast path mirror = %q, full walk = %q", fast.MirrorURL, slow.MirrorURL)
	}
	for _, want := range []string{"box", "codex", "github.com:nick/hack.git"} {
		if !strings.Contains(out, want) {
			t.Fatalf("question zero did not show %q before accepting it:\n%s", want, out)
		}
	}
}

func TestDecliningTheBlockStillRequiresAYesForABox(t *testing.T) {
	onlyHarness(t, "claude")
	remembered := firstrun.Remembered{
		Exists: true, UsedBox: true,
		Plan: firstrun.Plan{Merger: firstrun.Agent{Harness: "claude"}, BoxTarget: "nick@remote-box"},
	}
	p, _ := askRemembered(t, "n\ny\nclaude\n\nn\n\n\n", firstrun.Detect(""), remembered)
	if p.Box {
		t.Fatal("a remembered box was provisioned without a yes")
	}
}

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

func TestDefaultsRememberMirrorBriefAndWhetherABoxWasUsed(t *testing.T) {
	onlyHarness(t, "claude", "codex")
	t.Setenv("CLUB_HOME", t.TempDir())

	if err := firstrun.SaveDefaults(firstrun.Plan{
		Merger:    firstrun.Agent{Harness: "codex"},
		Brief:     "nextjs site",
		BoxTarget: "nick@remote-box",
		MirrorURL: "git@github.com:nick/hack.git",
	}); err != nil {
		t.Fatal(err)
	}
	r := firstrun.Recall()
	if !r.Exists {
		t.Fatal("saved defaults did not read back as a remembered block")
	}
	if r.Plan.Brief != "nextjs site" || r.Plan.MirrorURL != "git@github.com:nick/hack.git" {
		t.Fatalf("brief/mirror not remembered: %+v", r.Plan)
	}
	if !r.UsedBox || r.Plan.BoxTarget != "nick@remote-box" {
		t.Fatalf("box use not remembered: %+v", r)
	}

	if err := firstrun.SaveDefaults(firstrun.Plan{Merger: firstrun.Agent{Harness: "codex"}}); err != nil {
		t.Fatal(err)
	}
	r = firstrun.Recall()
	if r.UsedBox {
		t.Fatalf("a boxless session remembered a box as used: %+v", r)
	}
	if r.Plan.BoxTarget != "nick@remote-box" {
		t.Fatalf("the ssh prompt lost its pre-fill: %+v", r.Plan)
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
