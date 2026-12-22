package sandbox_test

import (
	"context"
	"testing"

	"github.com/nwylynko/clubhouse-cli/sandbox"
)

func TestWhetherClubInstallsSrt(t *testing.T) {
	cases := []struct {
		name       string
		env, flag  string
		remembered sandbox.Choice
		want       sandbox.Decision
	}{
		{"never asked: install", "", "", sandbox.NoChoice, sandbox.InstallNow},
		{"CLUB_SANDBOX=install", "install", "", sandbox.NoChoice, sandbox.InstallNow},
		{"--sandbox install", "", "install", sandbox.NoChoice, sandbox.InstallNow},
		{"said yes before on this machine", "", "", sandbox.ChoseInstall, sandbox.InstallNow},
		{"said no before on this machine", "", "", sandbox.ChoseOff, sandbox.Skip},
		{"--sandbox install beats a remembered no", "", "install", sandbox.ChoseOff, sandbox.InstallNow},
		{"--sandbox off beats a remembered yes", "", "off", sandbox.ChoseInstall, sandbox.Skip},
		{"CLUB_SANDBOX=off beats everything", "off", "install", sandbox.ChoseInstall, sandbox.Skip},
		{"CLUB_SANDBOX=OFF in capitals too", "OFF", "", sandbox.NoChoice, sandbox.Skip},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := sandbox.Decide(c.env, c.flag, c.remembered); got != c.want {
				t.Fatalf("Decide(env=%q, flag=%q, remembered=%q) = %v, want %v", c.env, c.flag, c.remembered, got, c.want)
			}
		})
	}
}

func TestTheChoiceIsRememberedPerMachine(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	if got := sandbox.Remembered(a); got != sandbox.NoChoice {
		t.Fatalf("a fresh machine remembers %q", got)
	}
	if err := sandbox.Remember(a, sandbox.ChoseInstall); err != nil {
		t.Fatal(err)
	}
	if got := sandbox.Remembered(a); got != sandbox.ChoseInstall {
		t.Fatalf("remembered %q, want install", got)
	}
	if got := sandbox.Remembered(b); got != sandbox.NoChoice {
		t.Fatalf("another CLUB_HOME picked up the choice: %q", got)
	}
	if err := sandbox.Remember(a, sandbox.ChoseOff); err != nil {
		t.Fatal(err)
	}
	if got := sandbox.Remembered(a); got != sandbox.ChoseOff {
		t.Fatalf("remembered %q, want off", got)
	}
}

func TestLinuxAndMacOSWithNodeAreOfferedTheInstall(t *testing.T) {
	ok := linuxThatCanSandbox()
	if offer, r := sandbox.Offer(context.Background(), ok.machine()); !offer {
		t.Fatalf("Linux with Node 22.12 should be offered the install: %+v", r)
	}
	mac := linuxThatCanSandbox()
	mac.goos = "darwin"
	if offer, r := sandbox.Offer(context.Background(), mac.machine()); !offer {
		t.Fatalf("macOS with Node 22.12 should be offered the install: %+v", r)
	}
	for name, set := range map[string]func(*fakeMachine){
		"windows":   func(f *fakeMachine) { f.goos = "windows" },
		"container": func(f *fakeMachine) { f.files["/.dockerenv"] = "" },
		"off":       func(f *fakeMachine) { f.env["CLUB_SANDBOX"] = "off" },
		"no node":   func(f *fakeMachine) { f.missing["node"] = true },
		"old node":  func(f *fakeMachine) { f.node = "v20.1.0\n" },
	} {
		t.Run(name, func(t *testing.T) {
			f := linuxThatCanSandbox()
			set(f)
			offer, r := sandbox.Offer(context.Background(), f.machine())
			if offer {
				t.Fatalf("%s should never be offered the install", name)
			}
			if r.Case == sandbox.Sandboxed || r.Problem == "" {
				t.Fatalf("%s: want the reason it isn't offered, got %+v", name, r)
			}
		})
	}
}
