package flows_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/internal/fakecontrol"
)

const unsandboxed = "the merge agent on this machine runs without a sandbox"

func sandboxReason() string {
	switch runtime.GOOS {
	case "linux":
		return "Node 22.12"
	case "darwin":
		return "macOS"
	case "windows":
		return "Windows"
	}
	return runtime.GOOS
}

func TestSetupAndDoctorSayOnceThatTheMergeAgentIsUnsandboxedAndTheSessionStillWorks(t *testing.T) {
	cp := fakecontrol.Start(t)
	host, ana := newMachine(t, cp, "host"), newMachine(t, cp, "ana")
	repo := newRepo(t, map[string]string{"index.js": "console.log(1)\n"})

	pin, shared := share(t, host, repo)
	waitFor(t, "the share's setup screen to finish", time.Minute, func() bool {
		return strings.Contains(shared.output(), unsandboxed)
	})
	setup := shared.output()
	if n := strings.Count(setup, unsandboxed); n != 1 {
		t.Fatalf("the setup screen should say it once, said it %d times:\n%s", n, setup)
	}
	if !strings.Contains(setup, sandboxReason()) {
		t.Fatalf("the setup screen should say why (%q):\n%s", sandboxReason(), setup)
	}

	joined := join(t, cp, host, ana, pin)
	waitFor(t, "ana's join to say the sandbox state", time.Minute, func() bool {
		return strings.Contains(joined.output(), unsandboxed)
	})
	if n := strings.Count(joined.output(), unsandboxed); n != 1 {
		t.Fatalf("join should say it once, said it %d times:\n%s", n, joined.output())
	}

	doctor := ana.mustClub(ana.home, "doctor")
	for _, want := range []string{"sandbox", unsandboxed, sandboxReason(), "fix:"} {
		if !strings.Contains(doctor, want) {
			t.Fatalf("club doctor should say %q:\n%s", want, doctor)
		}
	}

	writeFile(t, ana.work(pin)+"/feature.txt", "still works\n")
	if out := ana.mustClub(ana.work(pin), "sync", "--intent", "the session works unsandboxed"); !strings.Contains(out, "ok sync") {
		t.Fatalf("club sync did not report ok on an unsandboxed machine:\n%s", out)
	}
}

func TestDoctorSaysSoWhenClubSandboxIsOff(t *testing.T) {
	cp := fakecontrol.Start(t)
	m := newMachine(t, cp, "host")
	m.env = append(m.env, "CLUB_SANDBOX=off")
	out := m.mustClub(m.home, "doctor")
	for _, want := range []string{unsandboxed, "CLUB_SANDBOX=off"} {
		if !strings.Contains(out, want) {
			t.Fatalf("club doctor with CLUB_SANDBOX=off should say %q:\n%s", want, out)
		}
	}
}

func TestAScriptedShareInstallsNothingWithoutOptInAndOffChangesNothing(t *testing.T) {
	cp := fakecontrol.Start(t)
	plain, off := newMachine(t, cp, "plain"), newMachine(t, cp, "off")
	off.env = append(off.env, "CLUB_SANDBOX=off")
	for _, m := range []*machine{plain, off} {
		repo := newRepo(t, map[string]string{"index.js": "console.log(1)\n"})
		_, d := share(t, m, repo)
		waitFor(t, m.name+"'s setup screen", time.Minute, func() bool {
			return strings.Contains(d.output(), unsandboxed)
		})
		if _, err := os.Stat(filepath.Join(m.home, "tools")); !os.IsNotExist(err) {
			t.Fatalf("%s: a scripted share wrote club's tools folder (err=%v):\n%s", m.name, err, d.output())
		}
		if strings.Contains(d.output(), "Installing Anthropic's sandbox") {
			t.Fatalf("%s: a scripted share announced an install:\n%s", m.name, d.output())
		}
	}
}
