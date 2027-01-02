package firstrun_test

import (
	"errors"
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
		p, err := firstrun.FormAfterChecks(strings.NewReader(keys), &out, base, map[string]bool{}, r)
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
	wants(t, shown(t, down+enter, firstrun.Detect(""), firstrun.Remembered{}), "the code on your teammate's screen")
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
	p, out, err := fill(t, toTheEnd+up+gitOverSSH+startThis, firstrun.Detect(""), firstrun.Remembered{})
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
