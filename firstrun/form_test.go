package firstrun_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/firstrun"
)

const (
	enter     = "\r"
	down      = "\x1b[B"
	up        = "\x1b[A"
	ctrlC     = "\x03"
	toTheEnd  = "\t\t\t\t\t\t\t\t\t\t\t\t\t\t\t\t"
	startThis = toTheEnd + enter
)

func fill(t *testing.T, keys string, base firstrun.Plan, r firstrun.Remembered) (firstrun.Plan, string, error) {
	t.Helper()
	type result struct {
		p   firstrun.Plan
		out string
		err error
	}
	done := make(chan result, 1)
	go func() {
		var out strings.Builder
		p, err := firstrun.Form(strings.NewReader(keys), &out, base, map[string]bool{}, r)
		done <- result{p, out.String(), err}
	}()
	select {
	case res := <-done:
		return res.p, res.out, res.err
	case <-time.After(20 * time.Second):
		t.Fatalf("the setup screen did not finish on %q — it ignored the key that should have ended it", keys)
		return firstrun.Plan{}, "", nil
	}
}

func TestTheWholeSetupIsOneScreenAndEnterStartsWithTheDefaults(t *testing.T) {
	onlyHarness(t, "claude")
	p, out, err := fill(t, startThis, firstrun.Detect(""), firstrun.Remembered{})
	if err != nil {
		t.Fatalf("Form: %v\n%s", err, out)
	}
	for _, want := range []string{"welcome to Clubhouse.sh", "clubhouse's agents", "agents", "model", "where", "language", "github backup", "start session"} {
		if !strings.Contains(out, want) {
			t.Errorf("the screen never showed %q:\n%s", want, out)
		}
	}
	if p.Merger.Harness != "claude" || p.Merger.Model != "sonnet" {
		t.Errorf("defaults should be the installed agent on its recommended model, got %+v", p.Merger)
	}
	if p.Merger != p.Watcher || p.Merger != p.Setup {
		t.Errorf("one agent runs every role: %+v", p)
	}
	if !p.Box || p.JoinPIN != "" {
		t.Errorf("a new session defaults to a box we host: %+v", p)
	}
}

func TestArrowsChooseWithinAListAndEnterMovesOn(t *testing.T) {
	onlyHarness(t, "claude")
	keys := enter + enter + down + down + up + enter + down + startThis
	p, out, err := fill(t, keys, firstrun.Detect(""), firstrun.Remembered{})
	if err != nil {
		t.Fatalf("Form: %v\n%s", err, out)
	}
	if p.Merger.Model != "opus" {
		t.Errorf("↓ on the model list should pick the next model, got %q", p.Merger.Model)
	}
	if p.Box {
		t.Errorf("↓ on where should pick laptops: %+v", p)
	}
}

func TestCancellingTheSetupStartsNothing(t *testing.T) {
	onlyHarness(t, "claude")
	_, out, err := fill(t, enter+ctrlC, firstrun.Detect(""), firstrun.Remembered{})
	if !errors.Is(err, firstrun.ErrCancelled) {
		t.Fatalf("ctrl+c must cancel, got %v", err)
	}
	if !strings.Contains(out, "nothing was started") {
		t.Errorf("cancelling should say nothing was started:\n%s", out)
	}
}

func TestJoiningTakesTheTeammatesPINFromWhateverWasPasted(t *testing.T) {
	onlyHarness(t, "claude")
	p, out, err := fill(t, down+enter+"club join KX7M2P"+enter, firstrun.Detect(""), firstrun.Remembered{})
	if err != nil {
		t.Fatalf("Form: %v\n%s", err, out)
	}
	if p.JoinPIN != "kx7m2p" {
		t.Errorf("JoinPIN = %q, want the PIN out of the pasted command", p.JoinPIN)
	}
	if !strings.Contains(out, "you don't make one up") {
		t.Errorf("the PIN field must say the PIN comes from a teammate:\n%s", out)
	}
}

func TestABadPINIsExplainedAndNotSubmitted(t *testing.T) {
	onlyHarness(t, "claude")
	_, out, err := fill(t, down+enter+"asdf"+enter+ctrlC, firstrun.Detect(""), firstrun.Remembered{})
	if !errors.Is(err, firstrun.ErrCancelled) {
		t.Fatalf("a bad PIN must not submit; the run should end at ctrl+c, got %v", err)
	}
	if !strings.Contains(out, "doesn't look like a PIN") {
		t.Errorf("the bad PIN was not explained:\n%s", out)
	}
}

func TestWhenBoxesAreUnavailableTheSessionRunsOnLaptops(t *testing.T) {
	onlyHarness(t, "claude")
	base := firstrun.Detect("")
	base.BoxesOff = "every box is in use right now"

	_, out, _ := fill(t, enter+enter+enter+ctrlC, base, firstrun.Remembered{})
	if !strings.Contains(out, "every box is in use right now") || !strings.Contains(out, "● on our laptops") {
		t.Errorf("the box option should be greyed out with its reason, and laptops chosen:\n%s", out)
	}

	p, out, err := fill(t, enter+enter+enter+down+down+startThis, base, firstrun.Remembered{})
	if err != nil {
		t.Fatalf("Form: %v\n%s", err, out)
	}
	if p.Box {
		t.Errorf("an unavailable box was still chosen: %+v", p)
	}
}

func TestNoneIsNotOfferedWhenAnAgentWorks(t *testing.T) {
	onlyHarness(t, "claude")
	_, out, _ := fill(t, enter+ctrlC, firstrun.Detect(""), firstrun.Remembered{})
	if !strings.Contains(out, "● claude") {
		t.Fatalf("the agent list was never drawn, so this proves nothing:\n%s", out)
	}
	if strings.Contains(out, "○ none") || strings.Contains(out, "● none") {
		t.Errorf("none was offered beside a working agent:\n%s", out)
	}
}

func TestTheAccountsOwnModelsAreOfferedWithTheRecommendedOneFirst(t *testing.T) {
	onlyHarness(t)
	dir := filepath.SplitList(os.Getenv("PATH"))[0]
	catalog := `{"models":[{"slug":"gpt-6.2-sol","visibility":"list","priority":1},{"slug":"gpt-6-luna","visibility":"list","priority":2}]}`
	script := "#!/bin/sh\n[ \"$1 $2\" = \"debug models\" ] && { printf '%s\\n' '" + catalog + "'; exit 0; }\necho 'Logged in using ChatGPT'\n"
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	p, out, err := fill(t, enter+enter+ctrlC, firstrun.Detect(""), firstrun.Remembered{})
	if !errors.Is(err, firstrun.ErrCancelled) {
		t.Fatalf("Form: %v\n%s", err, out)
	}
	_ = p
	luna, sol := strings.Index(out, "gpt-6-luna  recommended"), strings.Index(out, "○ gpt-6.2-sol")
	if luna < 0 || sol < 0 || luna > sol {
		t.Errorf("the account's models should be listed with the recommended one first and marked:\n%s", out)
	}
	if strings.Contains(out, "gpt-6.1-terra") {
		t.Errorf("a model the account did not report was offered:\n%s", out)
	}
}

func TestARememberedChoicePrefillsTheScreen(t *testing.T) {
	onlyHarness(t, "claude")
	r := firstrun.Remembered{Exists: true, Plan: firstrun.Plan{
		Merger:  firstrun.Agent{Harness: "claude", Model: "opus"},
		Watcher: firstrun.Agent{Harness: "claude", Model: "opus"},
		Setup:   firstrun.Agent{Harness: "claude", Model: "opus"},
	}}
	p, out, err := fill(t, startThis, firstrun.Detect(""), r)
	if err != nil {
		t.Fatalf("Form: %v\n%s", err, out)
	}
	if p.Merger.Model != "opus" || p.Box {
		t.Errorf("last session's model and laptops should carry over, got %+v box=%v", p.Merger, p.Box)
	}
	if !strings.Contains(out, "filled in from your last session") {
		t.Errorf("the prefill should say where it came from:\n%s", out)
	}
}

func TestParsePINAcceptsWhatPeopleActuallyPaste(t *testing.T) {
	for in, want := range map[string]string{
		"kx7m2p":                      "kx7m2p",
		"  KX7M2P ":                   "kx7m2p",
		"club join kx7m2p":            "kx7m2p",
		"https://clubhouse.sh/kx7m2p": "kx7m2p",
		"curl -fsSL https://clubhouse.sh/kx7m2p | sh": "kx7m2p",
	} {
		if got, problem := firstrun.ParsePIN(in); got != want || problem != "" {
			t.Errorf("ParsePIN(%q) = %q, %q; want %q", in, got, problem, want)
		}
	}
	for _, bad := range []string{"", "asdf", "kx7m2pq", "kx7-m2"} {
		if got, problem := firstrun.ParsePIN(bad); got != "" || problem == "" {
			t.Errorf("ParsePIN(%q) = %q, %q; want a problem", bad, got, problem)
		}
	}
}

func inRepo(branches ...string) firstrun.Plan {
	p := firstrun.Detect("")
	p.Repo = firstrun.RepoOffer{Root: "/code/shop", Branches: branches}
	return p
}

func TestInARepoSharingItIsTheFirstChoiceAndRunsOnLaptops(t *testing.T) {
	onlyHarness(t, "claude")
	p, out, err := fill(t, startThis, inRepo("main"), firstrun.Remembered{})
	if err != nil {
		t.Fatalf("Form: %v\n%s", err, out)
	}
	if !p.ShareRepo || p.Box || p.ShareBranch != "" || p.Merger != (firstrun.Agent{Harness: "claude", Model: "sonnet"}) {
		t.Errorf("enter on the defaults should share on this laptop with the detected agent, got %+v", p)
	}
	_, first, _ := fill(t, ctrlC, inRepo("main"), firstrun.Remembered{})
	out += first
	for _, want := range []string{"● share this repo (shop)", "○ start a new session in a new repo", "○ join a live session", "[ share this repo ]", "env and secret files are left out"} {
		if !strings.Contains(out, want) {
			t.Errorf("the screen never showed %q:\n%s", want, out)
		}
	}
	for _, gone := range []string{"language", "building", "github backup", "    branch"} {
		if strings.Contains(out, gone) {
			t.Errorf("sharing asked for %q, which it doesn't use:\n%s", gone, out)
		}
	}
}

func TestSharingAsksWhichBranchModelAndPlace(t *testing.T) {
	onlyHarness(t, "claude")
	keys := enter + down + enter + enter + down + enter + up + startThis
	p, out, err := fill(t, keys, inRepo("feature", "main"), firstrun.Remembered{})
	if err != nil {
		t.Fatalf("Form: %v\n%s", err, out)
	}
	if p.ShareBranch != "main" || p.Merger.Model != "opus" || !p.Box {
		t.Errorf("want main, opus and a box, got branch %q, %+v, box %v", p.ShareBranch, p.Merger, p.Box)
	}
}

func TestStartingANewSessionInARepoKeepsTheUsualDefaults(t *testing.T) {
	onlyHarness(t, "claude")
	p, out, err := fill(t, down+startThis, inRepo("feature", "main"), firstrun.Remembered{})
	if err != nil {
		t.Fatalf("Form: %v\n%s", err, out)
	}
	if p.ShareRepo || p.ShareBranch != "" || !p.Box {
		t.Errorf("a new session defaults to a box we host and shares nothing, got %+v", p)
	}
}

func TestTheFormRefusesABackupAddressWithALogin(t *testing.T) {
	onlyHarness(t, "claude")
	const typed = "https://someone:fake-login@git.example.invalid/r.git"
	// The backup field is the one above the start button.
	toTheBackup := toTheEnd + up
	for _, address := range []string{typed, "ssh://git:fake-login@github.com/org/repo.git"} {
		_, out, err := fill(t, toTheBackup+address+startThis+ctrlC, firstrun.Detect(""), firstrun.Remembered{})
		if !errors.Is(err, firstrun.ErrCancelled) {
			t.Fatalf("%s must not start a session, got %v", address, err)
		}
		if !strings.Contains(out, "leave out the login and set GITHUB_TOKEN instead") {
			t.Errorf("the refusal of %s was not explained:\n%s", address, out)
		}
	}

	const corrected, clearField = "https://git.example.invalid/r.git", "\x15"
	p, _, err := fill(t, toTheBackup+typed+startThis+clearField+corrected+startThis, firstrun.Detect(""), firstrun.Remembered{})
	if err != nil || p.MirrorURL != corrected {
		t.Errorf("backup = %q, %v, want the corrected address", p.MirrorURL, err)
	}
}

func TestARememberedBackupAddressWithALoginIsForgotten(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	if err := firstrun.SaveDefaults(firstrun.Plan{
		Brief: "a site", MirrorURL: "https://someone:fake-login@git.example.invalid/r.git",
	}); err != nil {
		t.Fatal(err)
	}
	if r := firstrun.Recall(); r.Plan.Brief != "a site" || r.Plan.MirrorURL != "" {
		t.Errorf("remembered %+v, want the brief and no backup address", r.Plan)
	}
}

const gitOverSSH = "ssh://git@github.com/org/repo.git"

func TestTheFormTakesABackupAddressForGitOverSSH(t *testing.T) {
	onlyHarness(t, "claude")
	p, out, err := fill(t, toTheEnd+up+gitOverSSH+startThis+ctrlC, firstrun.Detect(""), firstrun.Remembered{})
	if err != nil || p.MirrorURL != gitOverSSH {
		t.Errorf("backup = %q, %v, want %q\n%s", p.MirrorURL, err, gitOverSSH, out)
	}
}

func TestARememberedBackupAddressForGitOverSSHIsKept(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	if err := firstrun.SaveDefaults(firstrun.Plan{MirrorURL: gitOverSSH}); err != nil {
		t.Fatal(err)
	}
	if got := firstrun.Recall().Plan.MirrorURL; got != gitOverSSH {
		t.Errorf("remembered %q, want %q", got, gitOverSSH)
	}
}

func TestTheLinePromptsTakeGitOverSSHAndRefuseALogin(t *testing.T) {
	asked := map[string]bool{
		firstrun.QAgents: true, firstrun.QBox: true, firstrun.QStarter: true, firstrun.QBrief: true,
	}
	for address, refused := range map[string]bool{
		gitOverSSH: false,
		"https://someone:fake-login@git.example.invalid/r.git": true,
		"ssh://git:fake-login@github.com/org/repo.git":         true,
		"ssh://git@someone:fake-login@github.com/org/repo.git": true,
	} {
		var out strings.Builder
		p, err := firstrun.Ask(strings.NewReader(address+"\n"), &out, firstrun.Plan{}, asked, firstrun.Remembered{})
		if refused && (err == nil || !strings.Contains(err.Error(), "GITHUB_TOKEN") || strings.Contains(err.Error(), "fake-login")) {
			t.Errorf("%s: err %v, want a refusal that names GITHUB_TOKEN and not the login", address, err)
		}
		if !refused && (err != nil || p.MirrorURL != address) {
			t.Errorf("%s: backup = %q, %v, want it taken", address, p.MirrorURL, err)
		}
	}
}
