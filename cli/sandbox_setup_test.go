package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/sandbox"
	"github.com/nwylynko/clubhouse-cli/session"
)

const installNoticeWant = "Installing Anthropic's sandbox (srt) so your project's dev server, installs and migrations can't read your private files. To turn it off: --sandbox off."

type fakeInstall struct {
	calls atomic.Int32
	err   error
	block bool
}

func withSandboxFakes(t *testing.T, offer bool) *fakeInstall {
	t.Helper()
	t.Setenv("CLUB_HOME", t.TempDir())
	t.Setenv("CLUB_SANDBOX", "")
	f := &fakeInstall{}
	prevInstall, prevOffer, prevDiag := installSrt, offerSandbox, diagnoseSandbox
	installSrt = func(ctx context.Context, clubHome string) error {
		f.calls.Add(1)
		if f.block {
			<-ctx.Done()
			return ctx.Err()
		}
		return f.err
	}
	offerSandbox = func(context.Context) (bool, sandbox.Report) {
		if offer {
			return true, sandbox.Report{}
		}
		return false, sandbox.Report{Case: sandbox.Windows, Problem: "club doesn't sandbox them on Windows."}
	}
	diagnoseSandbox = func(context.Context) sandbox.Report {
		return sandbox.Report{Case: sandbox.NotInstalled, Problem: "srt isn't installed."}
	}
	t.Cleanup(func() { installSrt, offerSandbox, diagnoseSandbox = prevInstall, prevOffer, prevDiag })
	return f
}

func toolsUntouched(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(session.Home(), "tools")); !os.IsNotExist(err) {
		t.Fatalf("club's tools folder was touched (err=%v)", err)
	}
}

func TestClubSandboxOffInstallsNothingAndRemembersNothing(t *testing.T) {
	f := withSandboxFakes(t, true)
	t.Setenv("CLUB_SANDBOX", "off")
	code, out, errb := run("doctor", "--sandbox", "install")
	if code != 0 {
		t.Fatalf("club doctor exited %d: %s", code, errb)
	}
	if f.calls.Load() != 0 {
		t.Fatalf("CLUB_SANDBOX=off still installed srt (%d calls)", f.calls.Load())
	}
	if strings.Contains(out, installNoticeWant) {
		t.Fatalf("CLUB_SANDBOX=off still announced an install:\n%s", out)
	}
	toolsUntouched(t)
}

func TestAScriptedRunInstallsByItselfAndSaysSoInOneLine(t *testing.T) {
	f := withSandboxFakes(t, true)
	code, out, errb := run("doctor")
	if code != 0 {
		t.Fatalf("club doctor exited %d: %s", code, errb)
	}
	if f.calls.Load() != 1 {
		t.Fatalf("a run with no choice made should install srt by itself, installed %d times", f.calls.Load())
	}
	if n := strings.Count(out, installNoticeWant); n != 1 {
		t.Fatalf("the install should be announced in one line, said it %d times:\n%s", n, out)
	}
	if got := sandbox.Remembered(session.Home()); got != sandbox.NoChoice {
		t.Fatalf("installing by itself should not record a choice: %q", got)
	}
}

func TestTheOptInFlagInstallsAndIsRememberedForLaterScriptedRuns(t *testing.T) {
	f := withSandboxFakes(t, true)
	code, out, errb := run("doctor", "--sandbox", "install")
	if code != 0 || f.calls.Load() != 1 {
		t.Fatalf("club doctor --sandbox install: exit %d, %d installs: %s%s", code, f.calls.Load(), out, errb)
	}
	if !strings.Contains(out, installNoticeWant) {
		t.Fatalf("the install should be announced in one line, said:\n%s", out)
	}
	if got := sandbox.Remembered(session.Home()); got != sandbox.ChoseInstall {
		t.Fatalf("the choice was not remembered: %q", got)
	}
	if code, _, _ := run("doctor"); code != 0 || f.calls.Load() != 2 {
		t.Fatalf("a later scripted run on the same machine didn't install: %d installs", f.calls.Load())
	}
}

func TestClubSandboxInstallInstallsWithoutRememberingIt(t *testing.T) {
	f := withSandboxFakes(t, true)
	t.Setenv("CLUB_SANDBOX", "install")
	if code, _, errb := run("doctor"); code != 0 || f.calls.Load() != 1 {
		t.Fatalf("CLUB_SANDBOX=install: exit %d, %d installs: %s", code, f.calls.Load(), errb)
	}
	if got := sandbox.Remembered(session.Home()); got != sandbox.NoChoice {
		t.Fatalf("an environment variable was remembered as the machine's choice: %q", got)
	}
}

func TestTheSandboxOffFlagIsRememberedAndInstallsNothing(t *testing.T) {
	f := withSandboxFakes(t, true)
	if code, _, errb := run("doctor", "--sandbox", "off"); code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if got := sandbox.Remembered(session.Home()); got != sandbox.ChoseOff {
		t.Fatalf("--sandbox off was not remembered: %q", got)
	}
	if f.calls.Load() != 0 {
		t.Fatal("--sandbox off installed srt")
	}
	code, out, errb := run("doctor")
	if code != 0 || f.calls.Load() != 0 {
		t.Fatalf("a later run after --sandbox off: exit %d, %d installs: %s", code, f.calls.Load(), errb)
	}
	if strings.Contains(out, installNoticeWant) {
		t.Fatalf("a later run after --sandbox off announced an install:\n%s", out)
	}
}

func TestNothingIsInstalledWhereClubWontSandbox(t *testing.T) {
	f := withSandboxFakes(t, false)
	if code, _, errb := run("doctor", "--sandbox", "install"); code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if f.calls.Load() != 0 {
		t.Fatal("installed srt on a machine where club doesn't sandbox")
	}
}

func TestAFailedInstallDoesNotBreakAnything(t *testing.T) {
	f := withSandboxFakes(t, true)
	f.err = errors.New("registry.npmjs.org: no such host")
	code, out, errb := run("doctor", "--sandbox", "install")
	if code != 0 {
		t.Fatalf("a failed install made club doctor fail (%d): %s", code, errb)
	}
	for _, want := range []string{"no such host", "tries again the next time it starts", "run without a sandbox"} {
		if !strings.Contains(out, want) {
			t.Fatalf("a failed install should say %q:\n%s", want, out)
		}
	}
}

func TestASlowInstallIsTimeBoxed(t *testing.T) {
	f := withSandboxFakes(t, true)
	f.block = true
	prev := sandboxInstallBudget
	sandboxInstallBudget = 300 * time.Millisecond
	t.Cleanup(func() { sandboxInstallBudget = prev })
	start := time.Now()
	code, out, errb := run("doctor", "--sandbox", "install")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("a hung install held club for %s", d)
	}
	if !strings.Contains(out, "run without a sandbox") {
		t.Fatalf("a timed-out install should fall back and say so:\n%s", out)
	}
}

func shortReportWait(t *testing.T) time.Duration {
	t.Helper()
	prev := sandboxReportWait
	sandboxReportWait = 300 * time.Millisecond
	t.Cleanup(func() { sandboxReportWait = prev })
	return sandboxReportWait
}

// A first install over a slow network must not hold up the session: the
// setup line waits a few seconds at most, then says srt is still on its way
// while the install carries on.
func TestASlowInstallHoldsTheSetupLineOnlyBrieflyAndCarriesOn(t *testing.T) {
	f := withSandboxFakes(t, true)
	f.block = true
	bound := shortReportWait(t)
	t.Setenv("CLUB_SANDBOX", "install")
	root := NewRootCmd()
	var out bytes.Buffer
	sb := startSandboxSetup(context.Background(), root, &out)
	start := time.Now()
	sb.report(context.Background(), &out)
	if d := time.Since(start); d > bound+2*time.Second {
		t.Fatalf("the setup line waited %s for a hung install (bound %s)", d, bound)
	}
	if !strings.Contains(out.String(), "still installing") || !strings.Contains(out.String(), "once it's in") {
		t.Fatalf("the setup line should say srt is still on its way:\n%s", out.String())
	}
	select {
	case <-sb.done:
		t.Fatal("the install was given up when the setup line was printed; it should carry on")
	default:
	}
	if f.calls.Load() != 1 {
		t.Fatalf("install calls = %d, want 1", f.calls.Load())
	}
}

// club share --agent returns to the agent once the session is live. It
// leaves the install to the background session it starts, which inherits
// the choice, so a slow install never delays the share.
func TestABackgroundShareLeavesTheInstallToTheSessionAndIsNotDelayed(t *testing.T) {
	f := withSandboxFakes(t, true)
	f.block = true
	shareRepo(t)
	shortReportWait(t)
	bg := fakeBackgroundShare(t, liveSessionScript)
	start := time.Now()
	out, _ := runShareCmd(t, "", "--agent", "--sandbox", "install")
	if d := time.Since(start); d > 15*time.Second {
		t.Fatalf("club share --agent took %s with a hung install", d)
	}
	if len(*bg) != 1 || !strings.Contains(out, "https://clubhouse.sh/482913") {
		t.Fatalf("the session didn't start: bg %v\n%s", *bg, out)
	}
	if f.calls.Load() != 0 {
		t.Fatalf("the share's own process installed srt (%d calls); the background session should", f.calls.Load())
	}
	if got := sandbox.Remembered(session.Home()); got != sandbox.ChoseInstall {
		t.Fatalf("the background session can't inherit the choice: remembered %q", got)
	}
	for _, want := range []string{"installing in the background", "once it's in"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if n := strings.Count(out, installNoticeWant); n > 0 {
		t.Errorf("the share's own process printed the install notice (%d times); the background session prints it and its output is relayed:\n%s", n, out)
	}
}

func TestABackgroundShareWithJSONPrintsOnlyJSONWhenItInstalls(t *testing.T) {
	withSandboxFakes(t, true).block = true
	shareRepo(t)
	fakeBackgroundShare(t, liveSessionScript)
	out, _ := runShareCmd(t, "", "--agent", "--json", "--sandbox", "install")
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("club share --agent --json --sandbox install printed more than JSON: %v\n%s", err, out)
	}
}
